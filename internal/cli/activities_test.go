package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 守卫：脚本只读、只发白名单接口、不带令牌与个人信息。
// ---------------------------------------------------------------------------

// 会写数据或改页面状态的调用，一个都不许出现在 activities.js 里。
var activitiesForbiddenCalls = []string{
	".click(", ".submit(", ".fill(", ".type(", ".press(", "setAttribute", "innerHTML",
	"outerHTML", "insertAdjacentHTML", "document.write", "setItem", "document.cookie",
	".value =", "location.href =", "location.assign", "location.replace",
}

// 写操作相关的中文按钮字样：只读脚本里不许出现。
var activitiesForbiddenWords = []string{
	"提交", "保存", "确定", "评价", "报名", "删除", "修改", "新增", "填写", "上传", "确认",
}

// 脚本里出现的 /zhtw/ 路径必须是它们的子集。
var activitiesAllowedPaths = []string{
	"/zhtw/",
	"/zhtw/ctx",
	"/zhtw/index/loadXywhhd",
	"/zhtw/zyz/hdzx",
	"/zhtw/zyz/wdhd",
	"/zhtw/zyz/zyzck",
	"/zhtw/zyz/hdzx/ajaxList",
	"/zhtw/zyz/wdhd/ajaxList",
	"/zhtw/zyz/zyzck/ajaxList",
}

var activitiesPathLiteral = regexp.MustCompile(`"/zhtw[^"]*"`)

func activitiesScriptSource(t *testing.T) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("browser", "activities.js"))
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

func TestActivitiesScriptIsReadOnly(t *testing.T) {
	source := activitiesScriptSource(t)
	for _, forbidden := range activitiesForbiddenCalls {
		if strings.Contains(source, forbidden) {
			t.Errorf("activities.js 出现了写操作调用 %q", forbidden)
		}
	}
	for _, word := range activitiesForbiddenWords {
		if strings.Contains(source, word) {
			t.Errorf("activities.js 出现了写操作相关的字样 %q", word)
		}
	}
}

func TestActivitiesScriptOnlyCallsAllowedPaths(t *testing.T) {
	source := activitiesScriptSource(t)
	found := map[string]bool{}
	for _, literal := range activitiesPathLiteral.FindAllString(source, -1) {
		path := strings.Trim(literal, `"`)
		found[path] = true
		if !slices.Contains(activitiesAllowedPaths, path) {
			t.Errorf("activities.js 出现了白名单之外的路径 %q", path)
		}
	}
	for _, allowed := range activitiesAllowedPaths {
		if !found[allowed] {
			t.Errorf("activities.js 缺少白名单路径 %q", allowed)
		}
	}
}

// 令牌只在页面里用：脚本不得把 .me 参数放进任何输出字段。
func TestActivitiesScriptKeepsTokenInPage(t *testing.T) {
	source := activitiesScriptSource(t)
	if !strings.Contains(source, `searchParams.set(".me"`) {
		t.Fatal("activities.js 没有按页面自己的方式带上访问令牌")
	}
	for _, leak := range []string{`".me":`, `"me":`, `token:`, `token,`} {
		if strings.Contains(source, leak) {
			t.Errorf("activities.js 看起来会把令牌放进输出：%q", leak)
		}
	}
	// ctx 里含姓名、学号、院系：脚本只许回菜单数量。
	for _, forbidden := range []string{"userId", "departmentName", "decoded.name", "decoded.userId"} {
		if strings.Contains(source, forbidden) {
			t.Errorf("activities.js 提到了 %q：ctx 里的个人信息一律不进结果", forbidden)
		}
	}
}

// ---------------------------------------------------------------------------
// node 合成台：脚本按真实逻辑跑，页面接口用假的。
// ---------------------------------------------------------------------------

const activitiesFixture = `
const emitted = [];
const emit = value => emitted.push(value);
let input = { space: null, resume: false };
let location = {
  origin: "https://dekt.seu.edu.cn", pathname: "/zhtw/", href: "https://dekt.seu.edu.cn/zhtw/",
};
const fetchCalls = [];
const routes = {};
const routeKey = url => String(url).split("?")[0];
async function fetch(url, options) {
  fetchCalls.push({
    url: String(url), method: options?.method ?? "GET",
    body: options?.body ?? null, headers: options?.headers ?? null,
  });
  const route = routes[String(url)] ?? routes[routeKey(url)];
  if (!route) return { status: 404, async text() { return "404 Not Found"; } };
  const reply = typeof route === "function" ? route(String(url), options) : route;
  return { status: reply.status ?? 200, async text() { return reply.text ?? ""; } };
}
const menuIds = {
  hdzx: "09eeef36-2b09-4e1e-adbf-c8d763c59115",
  wdhd: "8b9dfce3-e128-4251-833e-d4cb59f6d474",
  zyzck: "44f803478-26b7-47e1-a95e-1ba0fb21c28a",
};
const defaultMenus = Object.entries(menuIds).map(([name, id]) => ({
  id, urlN: "/zyz/" + name, type: "PC", name, moduleEntityName: "zyz",
}));
const toBase64 = text => {
  const bytes = new TextEncoder().encode(text);
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary);
};
const ctxText = (menus, extra) => JSON.stringify({
  code: 0, success: true, msg: null, extend: {},
  data: toBase64(JSON.stringify({
    menus: menus ?? defaultMenus, name: "test-user", userId: "U1", departmentName: "test-department",
  })),
  ...(extra ?? {}),
});
const hdzxHtml = "var queryType = 'zmz'; var xmmc = $('#xmmc').val() || \"\"; var fqdw = $('#fqdw').val() || \"\";"
  + " var fqzz = $('#fqzz').val() || \"\";"
  + " _url = 'zyz/hdzx/ajaxList?queryType=' + queryType + '&xmmc=' + xmmc + '&fqdw=' + fqdw + '&fqzz=' + fqzz;"
  + " cols: [ [{ title: '活动名称', field: \"hdmc\" }, { title: '招募人数', field: \"zmrs\" }] ]";
const wdhdHtml = "var queryType = 'all'; var xmmc = $('#xmmc').val() || \"\"; var fqdw = $('#fqdw').val() || \"\";"
  + " _url = 'zyz/wdhd/ajaxList?queryType=' + queryType + '&xmmc=' + xmmc + '&fqdw=' + fqdw;"
  + " cols: [ [{ title: '活动名称', field: \"hdmc\" }, { title: '服务总时长', field: \"fwzsc\" }] ]";
const zyzckHtml = "var cxnj = \"2026,2025,2024,2023\";"
  + " var mainTable = table.render({ url: 'zyz/zyzck/ajaxList?nj=' + cxnj + '&sfzx=' + 1,"
  + " cols: [ [{ title: '一卡通号', field: \"xh\" }, { title: '姓名', field: \"xm\" },"
  + " { title: '服务总时长', field: \"fwzsc\" }, { title: '参加活动数', field: \"hds\" }] ] });";
const listText = (rows, extra) => JSON.stringify({
  code: 0, success: true, msg: null, extend: {},
  data: rows, count: rows.length, pageIndex: 1, pageSize: 20, totalPages: rows.length ? 1 : 0,
  ...(extra ?? {}),
});
const campusText = rows => JSON.stringify({
  code: 0, success: true, msg: "", data: null,
  extend: { hdList: rows, hdzxMe: "TOKEN" },
});
const installPages = () => {
  routes["/zhtw/ctx"] = { text: ctxText() };
  routes["/zhtw/index/loadXywhhd"] = { text: campusText([{ mc: "测试活动", id: "A1", zmrs: 10, surprise: 1 }]) };
  routes["/zhtw/zyz/hdzx"] = { text: hdzxHtml };
  routes["/zhtw/zyz/wdhd"] = { text: wdhdHtml };
  routes["/zhtw/zyz/zyzck"] = { text: zyzckHtml };
  routes["/zhtw/zyz/hdzx/ajaxList"] = { text: listText([]) };
  routes["/zhtw/zyz/wdhd/ajaxList"] = { text: listText([]) };
  routes["/zhtw/zyz/zyzck/ajaxList"] = { text: listText([]) };
};
let openReply = false;
let handedOff = 0;
let lookupReply = null;
const authHosts = ["auth.seu.edu.cn", "newids.seu.edu.cn", "ids.seu.edu.cn"];
const page = { async evaluate(fn, args) { return await fn(args); } };
const task = {
  spaceId: 11,
  async tabs() { return [{ url: "about:blank", label: null, page: "p0" }]; },
  async pages() { return [page]; },
  async adopt() { return page; },
  page() { return page; },
  async handOff() { handedOff++; },
};
const useSpace = () => { lookupReply = { task, newSpace: true }; };
async function lookupTask() { return lookupReply; }
async function open() { return openReply; }
async function atLogin() { return openReply; }
const lastEmitted = () => emitted[emitted.length - 1] ?? null;
`

func activitiesScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, activitiesFixture+readActivities+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

func TestActivitiesCollectReadsPageDefaults(t *testing.T) {
	reply := activitiesScript(t, `
installPages();
routes["/zhtw/zyz/hdzx/ajaxList"] = { text: listText([{ hdmc: "测试活动", zmrs: 3, id: "H1" }]) };
routes["/zhtw/zyz/zyzck/ajaxList"] = { text: listText([{ xh: "1", xm: "测试", fwzsc: 12.5, hds: 2, nj: "2026" }]) };
const collected = await activitiesCollect({
  origin: "https://dekt.seu.edu.cn", ctxPath: "/zhtw/ctx", campusPath: "/zhtw/index/loadXywhhd",
  targets: activitiesTargets, allowed: activitiesAllowedListPaths, limit: 20,
  campusFields: activitiesCampusFields, hoursFields: activitiesHoursFields,
  hoursWithheld: activitiesHoursWithheld, notRegisteredMarker: activitiesNotRegisteredMarker,
});
console.log(JSON.stringify({ collected, calls: fetchCalls.map(call => call.url) }));
`)
	collected := object(reply["collected"].(map[string]any))
	if collected["state"] != "ok" {
		t.Fatalf("unexpected state: %v", collected)
	}
	campus := object(collected["campus_activities"].(map[string]any))
	if campus["state"] != "ok" || campus["empty"] != false {
		t.Fatalf("campus activities were not read: %v", campus)
	}
	rows := campus["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("unexpected campus rows: %v", rows)
	}
	row := object(rows[0].(map[string]any))
	if row["mc"] != "测试活动" || row["zmrs"] != float64(10) {
		t.Fatalf("campus row lost measured fields: %v", row)
	}
	if extra, _ := row["extra_fields"].([]any); len(extra) != 1 || extra[0] != "surprise" {
		t.Fatalf("unknown campus fields must be listed by name: %v", row)
	}
	lists := collected["lists"].([]any)
	byKey := map[string]object{}
	for _, entry := range lists {
		node := object(entry.(map[string]any))
		byKey[node["key"].(string)] = node
	}
	center := byKey["activity_center"]
	if center["state"] != "ok" || center["empty"] != false {
		t.Fatalf("activity center was not read: %v", center)
	}
	filters := object(center["filters"].(map[string]any))
	if filters["queryType"] != "zmz" || filters["xmmc"] != "" || filters["fqdw"] != "" || filters["fqzz"] != "" ||
		filters["page"] != "1" || filters["limit"] != "20" {
		t.Fatalf("filters must come from the page defaults: %v", filters)
	}
	if _, leaked := filters[".me"]; leaked {
		t.Fatalf("the access token must never reach the output: %v", filters)
	}
	hours := byKey["my_hours"]
	if hours["state"] != "ok" {
		t.Fatalf("hours were not read: %v", hours)
	}
	hoursFilters := object(hours["filters"].(map[string]any))
	if hoursFilters["nj"] != "2026,2025,2024,2023" || hoursFilters["sfzx"] != "1" {
		t.Fatalf("the year list must come from the page: %v", hoursFilters)
	}
	hoursRow := object(hours["rows"].([]any)[0].(map[string]any))
	if hoursRow["fwzsc"] != 12.5 || hoursRow["hds"] != float64(2) || hoursRow["nj"] != "2026" {
		t.Fatalf("hours row lost declared fields: %v", hoursRow)
	}
	for _, withheld := range []string{"xh", "xm"} {
		if _, present := hoursRow[withheld]; present {
			t.Fatalf("withheld field %q leaked into the output: %v", withheld, hoursRow)
		}
	}
	withheld := hours["withheld_fields"].([]any)
	if len(withheld) != len(activitiesHoursWithheld) {
		t.Fatalf("withheld fields must be listed by name: %v", withheld)
	}
	// 令牌只出现在请求地址里，绝不出现在结果里。
	encoded := mustJSON(t, reply)
	if strings.Contains(encoded, ".me=") && strings.Contains(encoded, "09eeef36") {
		t.Fatalf("the token leaked into the result: %s", encoded)
	}
	// 三个列表请求都带上了页面自己的访问令牌。
	calls := reply["calls"].([]any)
	for _, want := range []string{"/zhtw/zyz/hdzx/ajaxList", "/zhtw/zyz/wdhd/ajaxList", "/zhtw/zyz/zyzck/ajaxList"} {
		found := false
		for _, call := range calls {
			text := call.(string)
			if strings.HasPrefix(text, want+"?") && strings.Contains(text, ".me=") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no tokenized request for %s: %v", want, calls)
		}
	}
}

func TestActivitiesCollectReportsEmptyOnlyWhenServerSaysSo(t *testing.T) {
	reply := activitiesScript(t, `
installPages();
const collected = await activitiesCollect({
  origin: "https://dekt.seu.edu.cn", ctxPath: "/zhtw/ctx", campusPath: "/zhtw/index/loadXywhhd",
  targets: activitiesTargets, allowed: activitiesAllowedListPaths, limit: 20,
  campusFields: activitiesCampusFields, hoursFields: activitiesHoursFields,
  hoursWithheld: activitiesHoursWithheld, notRegisteredMarker: activitiesNotRegisteredMarker,
});
console.log(JSON.stringify(collected));
`)
	if reply["state"] != "ok" {
		t.Fatalf("server-declared empty lists must be accepted: %v", reply)
	}
	for _, entry := range reply["lists"].([]any) {
		node := object(entry.(map[string]any))
		if node["state"] != "ok" || node["empty"] != true {
			t.Fatalf("empty list was not accepted: %v", node)
		}
	}

	// 空列表但服务端计数不是 0：结构对不上，绝不能当成「没有数据」。
	changed := activitiesScript(t, `
installPages();
routes["/zhtw/zyz/wdhd/ajaxList"] = { text: listText([], { count: 7 }) };
const collected = await activitiesCollect({
  origin: "https://dekt.seu.edu.cn", ctxPath: "/zhtw/ctx", campusPath: "/zhtw/index/loadXywhhd",
  targets: activitiesTargets, allowed: activitiesAllowedListPaths, limit: 20,
  campusFields: activitiesCampusFields, hoursFields: activitiesHoursFields,
  hoursWithheld: activitiesHoursWithheld, notRegisteredMarker: activitiesNotRegisteredMarker,
});
console.log(JSON.stringify(collected));
`)
	for _, entry := range changed["lists"].([]any) {
		node := object(entry.(map[string]any))
		if node["key"] == "my_activities" {
			if node["state"] != "structure_unverified" || node["reason"] != "empty_without_zero_count" {
				t.Fatalf("an empty list without a zero counter must not pass: %v", node)
			}
			return
		}
	}
	t.Fatalf("my_activities was not reported: %v", changed)
}

func TestActivitiesCollectFailsExplicitly(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		key      string
		state    string
	}{
		{
			name: "unknown envelope",
			scenario: `installPages();
routes["/zhtw/zyz/hdzx/ajaxList"] = { text: JSON.stringify({ code: 0, success: true, result: [] }) };`,
			key:   "activity_center",
			state: "structure_unverified",
		},
		{
			name: "not json",
			scenario: `installPages();
routes["/zhtw/zyz/wdhd/ajaxList"] = { text: "<html>login</html>" };`,
			key:   "my_activities",
			state: "response_unverified",
		},
		{
			name: "row is not an object",
			scenario: `installPages();
routes["/zhtw/zyz/zyzck/ajaxList"] = { text: listText(["oops"]) };`,
			key:   "my_hours",
			state: "fields_unverified",
		},
		{
			name: "rejected by the service",
			scenario: `installPages();
routes["/zhtw/zyz/hdzx/ajaxList"] = { text: JSON.stringify({ code: -99, success: false, data: null }) };`,
			key:   "activity_center",
			state: "request_rejected",
		},
		{
			name: "endpoint missing",
			scenario: `installPages();
routes["/zhtw/zyz/hdzx/ajaxList"] = { status: 404, text: "404" };`,
			key:   "activity_center",
			state: "endpoint_missing",
		},
		{
			name: "page has no list template",
			scenario: `installPages();
routes["/zhtw/zyz/wdhd"] = { text: "<html>nothing here</html>" };`,
			key:   "my_activities",
			state: "page_config_unverified",
		},
		{
			name: "page points somewhere else",
			scenario: `installPages();
routes["/zhtw/zyz/hdzx"] = { text: "var queryType = 'zmz'; _url = 'zyz/other/ajaxList?queryType=' + queryType;" };`,
			key:   "activity_center",
			state: "endpoint_not_allowed",
		},
		{
			name: "template uses an unknown variable",
			scenario: `installPages();
routes["/zhtw/zyz/hdzx"] = { text: "var queryType = 'zmz'; _url = 'zyz/hdzx/ajaxList?queryType=' + mystery;" };`,
			key:   "activity_center",
			state: "page_config_unverified",
		},
		{
			name: "menu missing",
			scenario: `installPages();
routes["/zhtw/ctx"] = { text: ctxText(defaultMenus.filter(menu => !menu.urlN.includes("wdhd"))) };`,
			key:   "my_activities",
			state: "menu_unverified",
		},
		{
			name: "page is gone",
			scenario: `installPages();
routes["/zhtw/zyz/zyzck"] = { status: 500, text: "boom" };`,
			key:   "my_hours",
			state: "page_unverified",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := activitiesScript(t, test.scenario+`
const collected = await activitiesCollect({
  origin: "https://dekt.seu.edu.cn", ctxPath: "/zhtw/ctx", campusPath: "/zhtw/index/loadXywhhd",
  targets: activitiesTargets, allowed: activitiesAllowedListPaths, limit: 20,
  campusFields: activitiesCampusFields, hoursFields: activitiesHoursFields,
  hoursWithheld: activitiesHoursWithheld, notRegisteredMarker: activitiesNotRegisteredMarker,
});
console.log(JSON.stringify(collected));
`)
			found := false
			for _, entry := range reply["lists"].([]any) {
				node := object(entry.(map[string]any))
				if node["key"] != test.key {
					continue
				}
				found = true
				if node["state"] != test.state {
					t.Fatalf("%s: want %q, got %v", test.name, test.state, node)
				}
			}
			if !found {
				t.Fatalf("%s: %s was not reported: %v", test.name, test.key, reply)
			}
		})
	}
}

func TestActivitiesCollectReportsContextAndOriginFailures(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		state    string
	}{
		{
			name:     "context rejected",
			scenario: `routes["/zhtw/ctx"] = { text: JSON.stringify({ code: 500, success: false, data: null }) };`,
			state:    "ctx_unverified",
		},
		{
			name:     "context payload is not base64 json",
			scenario: `routes["/zhtw/ctx"] = { text: JSON.stringify({ code: 0, success: true, data: "not base64 json" }) };`,
			state:    "ctx_unverified",
		},
		{
			name:     "context has no menus",
			scenario: `routes["/zhtw/ctx"] = { text: JSON.stringify({ code: 0, success: true, data: btoa(JSON.stringify({ name: "x" })) }) };`,
			state:    "ctx_unverified",
		},
		{
			name:     "foreign origin",
			scenario: `location = { origin: "https://auth.seu.edu.cn", pathname: "/dist/", href: "https://auth.seu.edu.cn/dist/" };`,
			state:    "origin_unverified",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := activitiesScript(t, test.scenario+`
const collected = await activitiesCollect({
  origin: "https://dekt.seu.edu.cn", ctxPath: "/zhtw/ctx", campusPath: "/zhtw/index/loadXywhhd",
  targets: activitiesTargets, allowed: activitiesAllowedListPaths, limit: 20,
  campusFields: activitiesCampusFields, hoursFields: activitiesHoursFields,
  hoursWithheld: activitiesHoursWithheld, notRegisteredMarker: activitiesNotRegisteredMarker,
});
console.log(JSON.stringify(collected));
`)
			if reply["state"] != test.state {
				t.Fatalf("%s: want %q, got %v", test.name, test.state, reply)
			}
		})
	}
}

func TestActivitiesRunStates(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		state    string
		handOff  bool
	}{
		{
			name: "ok",
			scenario: `useSpace(); installPages();
routes["/zhtw/zyz/wdhd/ajaxList"] = { text: listText([{ hdmc: "测试活动" }]) };`,
			state: "ok",
		},
		{
			name: "truncated first page",
			scenario: `useSpace(); installPages();
routes["/zhtw/zyz/hdzx/ajaxList"] = { text: listText([{ hdmc: "测试活动" }], { count: 57 }) };`,
			state: "partial",
		},
		{
			name: "one group failed",
			scenario: `useSpace(); installPages();
routes["/zhtw/index/loadXywhhd"] = { text: JSON.stringify({ code: 0, success: true, extend: {} }) };`,
			state: "structure_unverified",
		},
		{
			name:     "not logged in",
			scenario: `useSpace(); installPages(); openReply = true;`,
			state:    "login_required",
			handOff:  true,
		},
		{
			name:     "no task space",
			scenario: `lookupReply = null;`,
			state:    "no_space",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := activitiesScript(t, test.scenario+`
await run();
console.log(JSON.stringify({ ...(lastEmitted() ?? {}), emitted: emitted.length, handed_off: handedOff }));
`)
			if test.state == "no_space" {
				if reply["emitted"] != float64(0) {
					t.Fatalf("%s: nothing may be emitted without a task space: %v", test.name, reply)
				}
				return
			}
			if reply["state"] != test.state {
				t.Fatalf("%s: want %q, got %v", test.name, test.state, reply)
			}
			if test.handOff && reply["handed_off"] != float64(1) {
				t.Fatalf("%s: the space must be handed back for login: %v", test.name, reply)
			}
			if !test.handOff && reply["handed_off"] != float64(0) {
				t.Fatalf("%s: no hand-off expected: %v", test.name, reply)
			}
			if test.state == "ok" || test.state == "partial" {
				if reply["service"] != "第二课堂" || reply["entry"] != activitiesEntry {
					t.Fatalf("%s: service and entry must be reported: %v", test.name, reply)
				}
				if notes, _ := reply["notes"].([]any); len(notes) == 0 {
					t.Fatalf("%s: notes must say what is unverified: %v", test.name, reply)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 命令层：假 ego-browser 放 PATH，覆盖退出码与结构核验。
// ---------------------------------------------------------------------------

// 假驱动只会打印一行结果：多行的回执先压成一行。
func compactBrowserReply(t *testing.T, raw string) string {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func stubActivitiesBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installBrowserHook(t, stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Default:    stubRule{Reply: reply},
	})
	t.Setenv("PATH", bin)
	return calls
}

const activitiesOkReply = `{
  "state": "ok", "service": "第二课堂", "entry": "https://dekt.seu.edu.cn/zhtw/",
  "ctx": {"code": 0, "success": true, "menu_count": 47},
  "campus_activities": {
    "key": "campus_activities", "state": "ok", "endpoint": "/zhtw/index/loadXywhhd",
    "code": 0, "success": true, "empty": false,
    "rows": [{"mc": "测试活动", "id": "A1", "zmrs": 10}],
    "missing_fields": [], "fields_source": "measured", "extend_keys": ["hdList", "hdzxMe"]
  },
  "lists": [
    {
      "key": "activity_center", "state": "ok", "endpoint": "/zhtw/zyz/hdzx/ajaxList",
      "code": 0, "success": true, "count": 0, "page_index": 1, "page_size": 20, "total_pages": 0,
      "empty": true, "rows": [], "filters": {"queryType": "zmz", "page": "1", "limit": "20"},
      "query_keys": ["fqdw", "fqzz", "limit", "page", "queryType", "xmmc"],
      "page_fields": ["hdmc", "zmrs"], "row_keys": [], "not_registered": true,
      "fields_source": "page_declared_unverified"
    },
    {
      "key": "my_activities", "state": "ok", "endpoint": "/zhtw/zyz/wdhd/ajaxList",
      "code": 0, "success": true, "count": 1, "page_index": 1, "page_size": 20, "total_pages": 1,
      "empty": false, "rows": [{"hd": {"mc": "测试活动"}}],
      "filters": {"queryType": "all", "page": "1", "limit": "20"},
      "query_keys": ["fqdw", "limit", "page", "queryType", "xmmc"],
      "page_fields": ["hdmc"], "row_keys": ["hd"], "not_registered": true,
      "fields_source": "page_declared_unverified"
    },
    {
      "key": "my_hours", "state": "ok", "endpoint": "/zhtw/zyz/zyzck/ajaxList",
      "code": 0, "success": true, "count": 1, "page_index": 1, "page_size": 20, "total_pages": 1,
      "empty": false, "rows": [{"nj": "2026", "fwzsc": 12.5, "hds": 2, "cgs": 1}],
      "filters": {"nj": "2026,2025,2024,2023", "sfzx": "1", "page": "1", "limit": "20"},
      "query_keys": ["limit", "nj", "page", "sfzx"],
      "page_fields": ["xh", "xm", "fwzsc", "hds"], "row_keys": ["cgs", "fwzsc", "hds", "nj"],
      "not_registered": true, "missing_fields": [],
      "withheld_fields": ["xh", "xm", "sjh", "dzxx", "yyjnmc", "qtyymc", "qtjnmc"],
      "fields_source": "page_declared"
    }
  ],
  "failures": [], "truncated": false,
  "amount_unit": "unverified", "pagination_semantics": "unverified",
  "notes": ["学时单位未实测。"], "new_space": false
}`

func TestActivitiesSchema(t *testing.T) {
	schema := readResult(t, 0, "schema", "activities")
	if schema["authentication"] != "browser_session" || schema["effect"] != "read" {
		t.Fatal(schema)
	}
	flags := map[string]object{}
	for _, parameter := range schema["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	if len(flags) != 2 || flags["space"]["default"] != nil || flags["resume"]["type"] != "boolean" {
		t.Fatal(flags)
	}
}

func TestActivitiesCommandReportsVerifiedResult(t *testing.T) {
	calls := stubActivitiesBrowser(t, compactBrowserReply(t, activitiesOkReply))
	data := readResult(t, 0, "activities")
	if data["state"] != "ok" || data["service"] != "第二课堂" {
		t.Fatal(data)
	}
	if _, present := data["new_space"]; present {
		t.Fatalf("new_space must not reach the output: %v", data)
	}
	input, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(input), `"resume":false`) {
		t.Fatalf("session flags must reach the browser: %s", input)
	}
}

func TestActivitiesCommandFailsExplicitly(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
		state string
	}{
		{"login pending", `{"state":"login_required","space":8}`, "login_required"},
		{"tab ambiguous", `{"state":"activities_tab_ambiguous","tabs":3,"service_tabs":2}`, "activities_tab_ambiguous"},
		{"group failed", `{"state":"structure_unverified","endpoint":"/zhtw/zyz/wdhd/ajaxList"}`, "structure_unverified"},
		{"browser error", `{"state":"browser_error"}`, "browser_error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubActivitiesBrowser(t, compactBrowserReply(t, test.reply))
			data := readResult(t, 1, "activities")
			if data["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, data)
			}
		})
	}
}

func TestActivitiesCommandRejectsUnverifiedReplies(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
	}{
		{
			name:  "token parameter leaked",
			reply: strings.Replace(activitiesOkReply, `"query_keys": ["fqdw", "fqzz", "limit", "page", "queryType", "xmmc"]`, `"query_keys": [".me"]`, 1),
		},
		{
			name:  "unexpected top level key",
			reply: strings.Replace(activitiesOkReply, `"failures": []`, `"failures": [], "user_id": "U1"`, 1),
		},
		{
			name:  "endpoint outside the allowlist",
			reply: strings.Replace(activitiesOkReply, "/zhtw/zyz/wdhd/ajaxList", "/zhtw/zyz/wdhd/export", 1),
		},
		{
			name:  "withheld field leaked",
			reply: strings.Replace(activitiesOkReply, `{"nj": "2026", "fwzsc": 12.5, "hds": 2, "cgs": 1}`, `{"nj": "2026", "fwzsc": 12.5, "hds": 2, "cgs": 1, "xm": "测试"}`, 1),
		},
		{
			name: "empty marker disagrees with rows",
			reply: strings.Replace(activitiesOkReply,
				`"empty": false,
    "rows": [{"mc": "测试活动", "id": "A1", "zmrs": 10}]`,
				`"empty": true,
    "rows": [{"mc": "测试活动", "id": "A1", "zmrs": 10}]`, 1),
		},
		{
			name:  "context carries personal data",
			reply: strings.Replace(activitiesOkReply, `"ctx": {"code": 0, "success": true, "menu_count": 47}`, `"ctx": {"code": 0, "success": true, "menu_count": 47, "name": "测试用户"}`, 1),
		},
		{
			name:  "partial without truncation",
			reply: strings.Replace(activitiesOkReply, `"state": "ok"`, `"state": "partial"`, 1),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubActivitiesBrowser(t, compactBrowserReply(t, test.reply))
			data := readResult(t, 1, "activities")
			if data["state"] != "activities_unverified" {
				t.Fatalf("want activities_unverified, got %v", data)
			}
			if reason, _ := data["reason"].(string); reason == "" {
				t.Fatalf("the reason must be reported: %v", data)
			}
		})
	}
}

// 新空间第一次进站时 ctx 会先回空菜单：隔一会儿重读，最多三次；有菜单或不是 ok 就立刻停。
func TestActivitiesRetriesAnEmptyMenu(t *testing.T) {
	reply := activitiesScript(t, `
input.menu_pause = 1;
const replay = sequence => {
  let calls = 0;
  return { calls: () => calls, page: { async evaluate() { const next = sequence[Math.min(calls, sequence.length - 1)]; calls += 1; if (next === "throw") throw new Error("x"); return next; } } };
};
const empty = { state: "ok", ctx: { code: 0, success: true, menu_count: 0 }, lists: [] };
const full = { state: "ok", ctx: { code: 0, success: true, menu_count: 47 }, lists: [] };
const out = {};
for (const [name, sequence] of Object.entries({
  settles: [empty, full], alwaysEmpty: [empty], immediate: [full],
  failure: [{ state: "ctx_unverified" }], crash: ["throw"],
})) {
  const run = replay(sequence);
  const got = await activitiesCollectSettled(run.page, {});
  out[name] = { calls: run.calls(), state: got?.state ?? null, menus: got?.ctx?.menu_count ?? null };
}
console.log(JSON.stringify(out));`)
	want := map[string][3]any{
		"settles":     {float64(2), "ok", float64(47)},
		"alwaysEmpty": {float64(3), "ok", float64(0)},
		"immediate":   {float64(1), "ok", float64(47)},
		"failure":     {float64(1), "ctx_unverified", nil},
		"crash":       {float64(1), nil, nil},
	}
	for name, expected := range want {
		got := reply[name].(map[string]any)
		if got["calls"] != expected[0] || got["state"] != expected[1] || got["menus"] != expected[2] {
			t.Fatalf("%s: %v", name, got)
		}
	}
}
