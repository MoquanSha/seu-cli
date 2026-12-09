package cli

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 守卫：脚本只读、只发白名单接口、不带写操作接口。
// ---------------------------------------------------------------------------

// 会写数据或改页面状态的调用，一个都不许出现在 evaluation.js 里。
var evaluationForbiddenCalls = []string{
	".click(", ".submit(", ".fill(", ".type(", ".press(", "setAttribute", "innerHTML",
	"outerHTML", "insertAdjacentHTML", "document.write", "setItem", "document.cookie",
	".value =", "location.href =", "location.assign", "location.replace",
}

// 门户的埋点、收藏与打开类接口：一个都不许出现在 evaluation.js 里；授权查询只用 serviceShow。
var evaluationForbiddenPortalCalls = []string{
	"visitService", "collectService", "serviceCollect", "checkServiceHealth",
	"openService(", "openServiceItem", ".click(", ".submit(",
}

// 测试里的假票据地址：只有它可以出现在断言里，真票据一律不许。
const evaluationFakeGrant = "https://pjxt.example/app?gid_=x"

// 脚本里出现的门户 shell 方法只能是这一个。
var evaluationShellCall = regexp.MustCompile(`shell\s*\??\.\s*([A-Za-z0-9_]+)`)

// 写操作相关的中文按钮字样：只读脚本里不许出现。
var evaluationForbiddenWords = []string{
	"提交", "保存", "确定", "评价", "报名", "删除", "修改", "新增", "填写", "上传", "确认",
}

// 写操作接口的名字片段：一个都不许出现在脚本里。
var evaluationForbiddenFragments = []string{
	"gxxssfydts", "xswj", "submit", "save", "update", "insert", "delete", "modify",
}

// 脚本里出现的 .do 接口后缀必须是它们的子集。
var evaluationAllowedSuffixes = []string{
	"/cxxtcs.do", "/cxdqfwqsj.do", "/xnxqzd.do", "/cxxspjwcqk.do", "/cxxslsjlsl.do",
	"/cxwckfksl.do", "/cxdwpj.do",
}

var evaluationSuffixLiteral = regexp.MustCompile(`"/[A-Za-z0-9_]+\.do"`)

func evaluationScriptSource(t *testing.T) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("browser", "evaluation.js"))
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

func TestEvaluationScriptIsReadOnly(t *testing.T) {
	source := evaluationScriptSource(t)
	for _, forbidden := range evaluationForbiddenCalls {
		if strings.Contains(source, forbidden) {
			t.Errorf("evaluation.js 出现了写操作调用 %q", forbidden)
		}
	}
	for _, word := range evaluationForbiddenWords {
		if strings.Contains(source, word) {
			t.Errorf("evaluation.js 出现了写操作相关的字样 %q", word)
		}
	}
	lower := strings.ToLower(source)
	for _, fragment := range evaluationForbiddenFragments {
		if strings.Contains(lower, fragment) {
			t.Errorf("evaluation.js 提到了写操作接口片段 %q", fragment)
		}
	}
}

func TestEvaluationScriptOnlyCallsAllowedEndpoints(t *testing.T) {
	source := evaluationScriptSource(t)
	found := map[string]bool{}
	for _, literal := range evaluationSuffixLiteral.FindAllString(source, -1) {
		suffix := strings.Trim(literal, `"`)
		found[suffix] = true
		if !slices.Contains(evaluationAllowedSuffixes, suffix) {
			t.Errorf("evaluation.js 出现了白名单之外的接口 %q", suffix)
		}
	}
	for _, allowed := range evaluationAllowedSuffixes {
		if !found[allowed] {
			t.Errorf("evaluation.js 缺少白名单接口 %q", allowed)
		}
	}
	// 模块路径只能有一个：所有接口都从它拼出来。
	if strings.Count(source, `"/pjfwapp/sys/wspjyyapp/modules/xspj"`) != 1 {
		t.Fatal("evaluation.js 的模块路径应当只出现一次")
	}
}

func TestEvaluationScriptOnlyQueriesPortalGrant(t *testing.T) {
	source := evaluationScriptSource(t)
	for _, forbidden := range evaluationForbiddenPortalCalls {
		if strings.Contains(source, forbidden) {
			t.Errorf("evaluation.js 出现了门户写/埋点接口 %q", forbidden)
		}
	}
	seen := map[string]int{}
	for _, match := range evaluationShellCall.FindAllStringSubmatch(source, -1) {
		seen[match[1]]++
	}
	if len(seen) != 1 || seen["serviceShow"] == 0 {
		t.Fatalf("门户接口只许调只读的 serviceShow：%v", seen)
	}
	if !strings.Contains(source, "isMobile: 0") {
		t.Fatal("授权查询必须按门户自己的参数发（isMobile: 0）")
	}
}

// ---------------------------------------------------------------------------
// node 合成台：脚本按真实逻辑跑，页面接口用假的。
// ---------------------------------------------------------------------------

const evaluationFixture = `
const emitted = [];
const emit = value => emitted.push(value);
let input = { space: null, resume: false };
let location = {
  origin: "https://pjxt.seu.edu.cn",
  pathname: "/pjfwapp/sys/wspjyyapp/*default/index.do",
  href: "https://pjxt.seu.edu.cn/pjfwapp/sys/wspjyyapp/*default/index.do",
};
const fetchCalls = [];
const routes = {};
async function fetch(url, options) {
  const body = options?.body ?? null;
  fetchCalls.push({ url: String(url), method: options?.method ?? "GET", body, headers: options?.headers ?? null });
  const route = routes[String(url)];
  if (!route) return { status: 404, async text() { return "404 Not Found"; } };
  const reply = typeof route === "function" ? route(String(url), body) : route;
  return { status: reply.status ?? 200, async text() { return reply.text ?? ""; } };
}
const module = "/pjfwapp/sys/wspjyyapp/modules/xspj";
const emapText = (name, rows, extra) => JSON.stringify({
  code: "0",
  datas: {
    [name]: {
      extParams: { code: 1, logId: "L1", msg: "", totalPage: rows.length ? 1 : 0 },
      pageSize: 20, rows, totalSize: rows.length, ...(extra ?? {}),
    },
  },
});
const pendingRow = {
  WJDM: "W2", WJMC: "待评问卷", WJMC_EN: "pending", PCDM: "P2", PGLXDM: "01", PJFS: "1",
  SFPG: "0", SFWC: "0", KSSJ: "2026-12-01", JSSJ: "2026-12-20", PJYS: 3600, BPJS: "测试教师",
};
const historyRow = {
  WJDM: "W1", WJMC: "已评问卷", WJMC_EN: "done", PCDM: "P1", PGLXDM: "01", PJFS: "1",
  SFPG: "1", SFWC: "1", KSSJ: "2026-11-01", JSSJ: "2026-11-20", PJYS: 3600, BPJS: "测试教师",
};
const installDefaults = () => {
  installPortal();
  routes[module + "/cxxtcs.do"] = { text: emapText("cxxtcs", [
    { CSZA: "2026-2027-1", CSZB: "2026-2027学年第一学期", BZ: "2026-2027-1" },
  ]) };
  routes[module + "/cxdqfwqsj.do"] = { text: emapText("cxdqfwqsj", [{ CURRTIME: "2026-12-10 10:00:00" }]) };
  routes[module + "/xnxqzd.do"] = { text: emapText("xnxqzd", [
    { XNXQDM: "2026-2027-1", XNXQMC: "2026-2027学年第一学期", PX: 1 },
  ]) };
  routes[module + "/cxxspjwcqk.do"] = { text: emapText("cxxspjwcqk", [
    { XSPJSL: 2, STPJSL: 0, GCXPJSL: 0, KTPJSL: 0, WPS: 2, YPS: 1, ZS: 3 },
  ]) };
  routes[module + "/cxxslsjlsl.do"] = { text: emapText("cxxslsjlsl", [
    { XSPJSL: 1, GCXPJSL: 0, KTPJSL: 0, YPS: 1 },
  ]) };
  routes[module + "/cxwckfksl.do"] = { text: emapText("cxwckfksl", [{ NUM: 0 }]) };
  routes[module + "/cxdwpj.do"] = (_url, body) => {
    const params = new URLSearchParams(body ?? "");
    return { text: emapText("cxdwpj", params.get("SFPG") === "1" ? [historyRow] : [pendingRow]) };
  };
};
let openReply = false;
let handedOff = 0;
let lookupReply = null;
const authHosts = ["auth.seu.edu.cn", "newids.seu.edu.cn", "ids.seu.edu.cn"];
const openedUrls = [];
const portalLocation = () => ({
  origin: "https://i.seu.edu.cn", pathname: "/", href: "https://i.seu.edu.cn/",
});
const appLocation = () => ({
  origin: "https://pjxt.seu.edu.cn",
  pathname: "/pjfwapp/sys/wspjyyapp/*default/index.do",
  href: "https://pjxt.seu.edu.cn/pjfwapp/sys/wspjyyapp/*default/index.do",
});
// 假票据：地址与参数值都是编的，只用来验证它不会进回执。
const fakeGrantUrl = "https://pjxt.example/app?gid_=x";
const shellCalls = [];
let portalFrames = [];
const document = {
  readyState: "complete",
  querySelectorAll(selector) { return selector === "iframe" ? portalFrames : []; },
};
const portalEntry = (overrides) => ({
  serviceName: "本科评教",
  serviceWid: "831556450663817216",
  permission: "true",
  ...(overrides ?? {}),
});
const portalFrame = (options) => {
  const settings = {
    text: "应用中心 本科评教",
    entries: [portalEntry()],
    shell: true,
    reply: { errcode: "0", data: { grantData: [{ modelName: "本研-学生组", serviceUrl: fakeGrantUrl }] } },
    ...(options ?? {}),
  };
  const doc = {
    body: { innerText: settings.text },
    querySelector(selector) {
      return selector === "#app" ? { __vue__: { services: settings.entries } } : null;
    },
  };
  const win = {};
  if (settings.shell) {
    win.shell = {
      async serviceShow(args) {
        shellCalls.push({ name: "serviceShow", args });
        if (settings.throws) throw new Error("boom");
        return settings.reply;
      },
    };
    // 门户的埋点、收藏与打开类接口：调了就算越界。
    for (const name of ["visitService", "collectService", "serviceCollect", "checkServiceHealth", "openService", "openServiceItem"]) {
      win.shell[name] = async () => { shellCalls.push({ name, args: null }); return {}; };
    }
  }
  return { contentDocument: doc, contentWindow: win };
};
const installPortal = (options) => { portalFrames = [portalFrame(options)]; };
const page = { async evaluate(fn, args) { return await fn(args); } };
const task = {
  spaceId: 12,
  async tabs() { return [{ url: "about:blank", label: null, page: "p0" }]; },
  async pages() { return [page]; },
  async adopt() { return page; },
  page() { return page; },
  async handOff() { handedOff++; },
};
const useSpace = () => { lookupReply = { task, newSpace: true }; };
async function lookupTask() { return lookupReply; }
async function open(_page, url) {
  const target = String(url ?? "");
  openedUrls.push(target);
  location = target.startsWith("https://i.seu.edu.cn") ? portalLocation() : appLocation();
  return openReply;
}
async function atLogin() { return openReply; }
const lastEmitted = () => emitted[emitted.length - 1] ?? null;
const collectOptions = () => ({
  origin: "https://pjxt.seu.edu.cn",
  endpoints: evaluationEndpoints,
  allowed: evaluationAllowedPaths,
  termSetting: evaluationTermSetting,
  termOrder: evaluationTermOrder,
  listFilters: evaluationListFilters,
  fields: evaluationFields,
});
`

func evaluationScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, evaluationFixture+readEvaluation+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

func TestEvaluationCollectReadsPendingAndHistory(t *testing.T) {
	reply := evaluationScript(t, `
installDefaults();
const collected = await evaluationCollect(collectOptions());
console.log(JSON.stringify({ collected, calls: fetchCalls }));
`)
	collected := object(reply["collected"].(map[string]any))
	if collected["state"] != "ok" {
		t.Fatalf("unexpected state: %v", collected)
	}
	term := object(collected["term"].(map[string]any))
	if term["code"] != "2026-2027-1" || term["name"] != "2026-2027学年第一学期" {
		t.Fatalf("the current term must come from the service: %v", term)
	}
	pending := object(collected["pending"].(map[string]any))
	if pending["state"] != "ok" || pending["empty"] != false {
		t.Fatalf("pending list was not read: %v", pending)
	}
	pendingRow := object(pending["rows"].([]any)[0].(map[string]any))
	if pendingRow["WJDM"] != "W2" || pendingRow["SFPG"] != "0" {
		t.Fatalf("pending row lost declared fields: %v", pendingRow)
	}
	if pending["fields_source"] != "app_code_unverified" {
		t.Fatalf("field names are not measured yet and must say so: %v", pending)
	}
	history := object(collected["history"].(map[string]any))
	if history["state"] != "ok" || history["empty"] != false {
		t.Fatalf("history list was not read: %v", history)
	}
	counts := object(collected["counts"].(map[string]any))
	pendingCounts := object(counts["pending"].(map[string]any))
	countRow := object(pendingCounts["rows"].([]any)[0].(map[string]any))
	if countRow["XSPJSL"] != float64(2) || countRow["WPS"] != float64(2) {
		t.Fatalf("pending counts were not read: %v", countRow)
	}
	// 只发白名单接口，且问卷列表按应用自己的筛选发两次（待评与历史）。
	calls := reply["calls"].([]any)
	seen := map[string]int{}
	for _, entry := range calls {
		call := object(entry.(map[string]any))
		url := call["url"].(string)
		if !slices.Contains(evaluationEndpoints, url) {
			t.Fatalf("a request went outside the allowlist: %v", call)
		}
		if call["method"] != "POST" {
			t.Fatalf("the application queries with POST: %v", call)
		}
		seen[url]++
	}
	if seen["/pjfwapp/sys/wspjyyapp/modules/xspj/cxdwpj.do"] != 2 {
		t.Fatalf("the questionnaire list must be queried for pending and history: %v", seen)
	}
	bodies := map[string]string{}
	for _, entry := range calls {
		call := object(entry.(map[string]any))
		if strings.HasSuffix(call["url"].(string), "/cxdwpj.do") {
			body, _ := call["body"].(string)
			params := parseForm(t, body)
			bodies[params["SFPG"]] = body
		}
	}
	for _, want := range []string{"0", "1"} {
		body, present := bodies[want]
		if !present {
			t.Fatalf("no questionnaire request for SFPG=%s: %v", want, bodies)
		}
		params := parseForm(t, body)
		if params["XNXQDM"] != "2026-2027-1" || params["PGLXDM"] != "01" ||
			params["SFKF"] != "1" || params["SFFB"] != "1" {
			t.Fatalf("the list filters must match the application: %v", params)
		}
	}
}

func parseForm(t *testing.T, body string) map[string]string {
	t.Helper()
	values, err := url.ParseQuery(body)
	if err != nil {
		t.Fatalf("malformed form body %q: %v", body, err)
	}
	params := map[string]string{}
	for key, list := range values {
		if len(list) > 0 {
			params[key] = list[0]
		}
	}
	return params
}

func TestEvaluationCollectReportsEmptyOnlyWhenServerSaysSo(t *testing.T) {
	reply := evaluationScript(t, `
installDefaults();
routes[module + "/cxdwpj.do"] = { text: emapText("cxdwpj", []) };
const collected = await evaluationCollect(collectOptions());
console.log(JSON.stringify(collected));
`)
	if reply["state"] != "ok" {
		t.Fatalf("server-declared empty lists must be accepted: %v", reply)
	}
	for _, key := range []string{"pending", "history"} {
		node := object(reply[key].(map[string]any))
		if node["state"] != "ok" || node["empty"] != true {
			t.Fatalf("%s was not accepted as empty: %v", key, node)
		}
	}

	changed := evaluationScript(t, `
installDefaults();
routes[module + "/cxdwpj.do"] = { text: emapText("cxdwpj", [], { totalSize: 4 }) };
const collected = await evaluationCollect(collectOptions());
console.log(JSON.stringify(collected));
`)
	pending := object(changed["pending"].(map[string]any))
	if pending["state"] != "structure_unverified" || pending["reason"] != "empty_without_zero_total" {
		t.Fatalf("an empty list without a zero total must not pass: %v", pending)
	}
}

func TestEvaluationCollectFailsExplicitly(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		state    string
		group    string
	}{
		{
			name: "application forbids the session",
			scenario: `installDefaults();
routes[module + "/cxxtcs.do"] = { status: 403, text: "<html>403</html>" };`,
			state: "app_forbidden",
		},
		{
			name: "endpoint missing",
			scenario: `installDefaults();
routes[module + "/cxxtcs.do"] = { status: 404, text: "404" };`,
			state: "endpoint_missing",
		},
		{
			name: "not json",
			scenario: `installDefaults();
routes[module + "/cxxtcs.do"] = { text: "<html>login</html>" };`,
			state: "response_unverified",
		},
		{
			name: "unknown envelope",
			scenario: `installDefaults();
routes[module + "/cxxtcs.do"] = { text: JSON.stringify({ code: "0", result: [] }) };`,
			state: "structure_unverified",
		},
		{
			name: "service rejected the query",
			scenario: `installDefaults();
routes[module + "/cxxtcs.do"] = { text: JSON.stringify({ code: "500", msg: "boom" }) };`,
			state: "request_rejected",
		},
		{
			name: "term parameters not confirmed",
			scenario: `installDefaults();
routes[module + "/cxxtcs.do"] = { text: emapText("cxxtcs", [{ CSZA: "2026-2027-1" }], { extParams: { code: 0 } }) };`,
			state: "term_unverified",
		},
		{
			name: "no current term",
			scenario: `installDefaults();
routes[module + "/cxxtcs.do"] = { text: emapText("cxxtcs", []) };`,
			state: "no_current_term",
		},
		{
			name: "row is not an object",
			scenario: `installDefaults();
routes[module + "/cxxspjwcqk.do"] = { text: emapText("cxxspjwcqk", ["oops"]) };`,
			state: "fields_unverified",
			group: "counts.pending",
		},
		{
			name:     "foreign origin",
			scenario: `location = { origin: "https://auth.seu.edu.cn", pathname: "/dist/", href: "https://auth.seu.edu.cn/dist/" };`,
			state:    "origin_unverified",
			group:    "",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := evaluationScript(t, test.scenario+`
const collected = await evaluationCollect(collectOptions());
console.log(JSON.stringify(collected));
`)
			node := reply
			for _, part := range strings.Split(test.group, ".") {
				if part == "" {
					continue
				}
				child, ok := node[part].(map[string]any)
				if !ok {
					t.Fatalf("%s: %s is missing: %v", test.name, test.group, reply)
				}
				node = object(child)
			}
			if node["state"] != test.state {
				t.Fatalf("%s: want %q, got %v", test.name, test.state, node)
			}
		})
	}
}

func TestEvaluationRunStates(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		state    string
		handOff  bool
	}{
		{
			name:     "ok",
			scenario: `useSpace(); installDefaults();`,
			state:    "ok",
		},
		{
			name: "truncated first page",
			scenario: `useSpace(); installDefaults();
routes[module + "/cxdwpj.do"] = { text: emapText("cxdwpj", [pendingRow], { totalSize: 5 }) };`,
			state: "partial",
		},
		{
			name: "one group failed",
			scenario: `useSpace(); installDefaults();
routes[module + "/cxwckfksl.do"] = { text: JSON.stringify({ code: "0", datas: {} }) };`,
			state: "structure_unverified",
		},
		{
			name:     "not logged in",
			scenario: `useSpace(); installDefaults(); openReply = true;`,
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
			reply := evaluationScript(t, test.scenario+`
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
				if reply["service"] != "本科评教" || reply["entry"] != evaluationEntry {
					t.Fatalf("%s: service and entry must be reported: %v", test.name, reply)
				}
				if notes, _ := reply["notes"].([]any); len(notes) == 0 {
					t.Fatalf("%s: notes must say what is unverified: %v", test.name, reply)
				}
			}
		})
	}
}

func TestEvaluationRunReportsApplicationForbidden(t *testing.T) {
	reply := evaluationScript(t, `useSpace(); installDefaults();
routes[module + "/cxxtcs.do"] = { status: 403, text: "<html>403</html>" };
await run();
console.log(JSON.stringify(lastEmitted()));
`)
	if reply["state"] != "app_forbidden" || reply["service"] != "本科评教" {
		t.Fatalf("a forbidden application must be reported explicitly: %v", reply)
	}
	if hint, _ := reply["hint"].(string); hint == "" {
		t.Fatalf("the reason must be explained: %v", reply)
	}
}

// ---------------------------------------------------------------------------
// 门户入口：授权查询的每个分支都要如实报错，票据只在脚本内部用。
// ---------------------------------------------------------------------------

func TestEvaluationPortalGrantStates(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		state    string
	}{
		{
			name:     "portal frame missing",
			scenario: `location = portalLocation(); portalFrames = [];`,
			state:    "pending",
		},
		{
			name:     "application entry missing",
			scenario: `location = portalLocation(); installPortal({ entries: [{ serviceName: "别的应用", serviceWid: "1" }] });`,
			state:    "pending",
		},
		{
			name:     "no permission",
			scenario: `location = portalLocation(); installPortal({ entries: [portalEntry({ permission: "false" })] });`,
			state:    "permission_denied",
		},
		{
			name:     "portal rejects the query",
			scenario: `location = portalLocation(); installPortal({ reply: { errcode: "1", data: { grantData: [] } } });`,
			state:    "grant_unverified",
		},
		{
			name:     "reply without data",
			scenario: `location = portalLocation(); installPortal({ reply: { errcode: "0" } });`,
			state:    "grant_unverified",
		},
		{
			name:     "grant list is not a list",
			scenario: `location = portalLocation(); installPortal({ reply: { errcode: "0", data: { grantData: {} } } });`,
			state:    "grant_unverified",
		},
		{
			name:     "portal query throws",
			scenario: `location = portalLocation(); installPortal({ throws: true });`,
			state:    "grant_unverified",
		},
		{
			name:     "no grant",
			scenario: `location = portalLocation(); installPortal({ reply: { errcode: "0", data: { grantData: [] } } });`,
			state:    "grant_missing",
		},
		{
			name: "two grants",
			scenario: `location = portalLocation(); installPortal({ reply: { errcode: "0", data: { grantData: [
  { modelName: "甲", serviceUrl: fakeGrantUrl }, { modelName: "乙", serviceUrl: fakeGrantUrl } ] } } });`,
			state: "grant_ambiguous",
		},
		{
			name:     "one grant",
			scenario: `location = portalLocation(); installPortal();`,
			state:    "ok",
		},
		{
			name:     "not on the portal",
			scenario: `location = appLocation(); installPortal();`,
			state:    "portal_frame_missing",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := evaluationScript(t, test.scenario+`
const probe = await evaluationPortalGrant({ service: evaluationService, origin: evaluationPortalOrigin });
console.log(JSON.stringify({ probe, shell: shellCalls }));
`)
			probe := object(reply["probe"].(map[string]any))
			if probe["state"] != test.state {
				t.Fatalf("%s: want %q, got %v", test.name, test.state, probe)
			}
			if test.state == "grant_ambiguous" {
				models, _ := probe["models"].([]any)
				if len(models) != 2 || models[0] != "甲" || models[1] != "乙" {
					t.Fatalf("%s: only the model names may be listed: %v", test.name, probe)
				}
			}
			// 门户接口只许调只读的 serviceShow，且至多一次；没查到授权时一次都不许发。
			calls, _ := reply["shell"].([]any)
			queried := test.state != "pending" && test.state != "portal_frame_missing" && test.state != "permission_denied"
			if queried != (len(calls) == 1) || len(calls) > 1 {
				t.Fatalf("%s: at most one read-only grant query is allowed: %v", test.name, calls)
			}
			for _, entry := range calls {
				call := object(entry.(map[string]any))
				if call["name"] != "serviceShow" {
					t.Fatalf("%s: only serviceShow may be called: %v", test.name, call)
				}
				args, ok := call["args"].(map[string]any)
				if !ok {
					t.Fatalf("%s: the grant query arguments must be recorded: %v", test.name, call)
				}
				params, _ := args["params"].(map[string]any)
				if params["serviceId"] != "831556450663817216" || params["isMobile"] != float64(0) {
					t.Fatalf("%s: the grant query must use the portal parameters: %v", test.name, params)
				}
			}
		})
	}
}

func TestEvaluationRunUsesPortalGrant(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		state    string
		granted  bool
	}{
		{
			name:     "portal frame missing",
			scenario: `useSpace(); installDefaults(); portalFrames = [];`,
			state:    "portal_frame_missing",
		},
		{
			name:     "application entry missing",
			scenario: `useSpace(); installDefaults(); installPortal({ entries: [{ serviceName: "别的应用", serviceWid: "1" }] });`,
			state:    "service_not_found",
		},
		{
			name:     "no permission",
			scenario: `useSpace(); installDefaults(); installPortal({ entries: [portalEntry({ permission: "false" })] });`,
			state:    "permission_denied",
		},
		{
			name:     "portal rejects the query",
			scenario: `useSpace(); installDefaults(); installPortal({ reply: { errcode: "1", data: { grantData: [] } } });`,
			state:    "grant_unverified",
		},
		{
			name:     "no grant",
			scenario: `useSpace(); installDefaults(); installPortal({ reply: { errcode: "0", data: { grantData: [] } } });`,
			state:    "grant_missing",
		},
		{
			name: "two grants",
			scenario: `useSpace(); installDefaults(); installPortal({ reply: { errcode: "0", data: { grantData: [
  { modelName: "甲", serviceUrl: fakeGrantUrl }, { modelName: "乙", serviceUrl: fakeGrantUrl } ] } } });`,
			state: "grant_ambiguous",
		},
		{
			name:     "one grant",
			scenario: `useSpace(); installDefaults();`,
			state:    "ok",
			granted:  true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := evaluationScript(t, `
evaluationGrantWait = 0; evaluationGrantPoll = 0; evaluationAppWait = 0;
`+test.scenario+`
await run();
console.log(JSON.stringify({ reply: lastEmitted(), emitted, opened: openedUrls, shell: shellCalls }));
`)
			body := object(reply["reply"].(map[string]any))
			if body["state"] != test.state {
				t.Fatalf("%s: want %q, got %v", test.name, test.state, body)
			}
			if body["service"] != "本科评教" || body["entry"] != evaluationEntry {
				t.Fatalf("%s: service and entry must be reported: %v", test.name, body)
			}
			// 票据保护：回执里不许出现授权地址或它的参数。
			emitted, err := json.Marshal(reply["emitted"])
			if err != nil {
				t.Fatal(err)
			}
			for _, marker := range []string{"gid_", "sec_version_", evaluationFakeGrant, "service_url", "serviceUrl"} {
				if strings.Contains(string(emitted), marker) {
					t.Fatalf("%s: the granted address must never reach the output: %s", test.name, emitted)
				}
			}
			// 门户接口只许调只读的 serviceShow，且至多一次。
			calls, _ := reply["shell"].([]any)
			if len(calls) > 1 {
				t.Fatalf("%s: at most one read-only grant query is allowed: %v", test.name, calls)
			}
			for _, entry := range calls {
				if object(entry.(map[string]any))["name"] != "serviceShow" {
					t.Fatalf("%s: only serviceShow may be called: %v", test.name, calls)
				}
			}
			opened, _ := reply["opened"].([]any)
			if len(opened) == 0 || opened[0] != "https://i.seu.edu.cn/" {
				t.Fatalf("%s: the entry must start at the portal: %v", test.name, opened)
			}
			if test.granted {
				if len(opened) != 2 || opened[1] != evaluationFakeGrant {
					t.Fatalf("%s: the application must be opened with the granted address: %v", test.name, opened)
				}
			} else if len(opened) != 1 {
				t.Fatalf("%s: the application must not be opened without a grant: %v", test.name, opened)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 命令层：假 ego-browser 放 PATH，覆盖退出码与结构核验。
// ---------------------------------------------------------------------------

func stubEvaluationBrowser(t *testing.T, reply string) string {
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

const evaluationOkReply = `{
  "state": "ok", "service": "本科评教",
  "entry": "https://pjxt.seu.edu.cn/pjfwapp/sys/wspjyyapp/*default/index.do",
  "app": "wspjyyapp", "module": "xspj",
  "term": {
    "code": "2026-2027-1", "name": "2026-2027学年第一学期", "name_en": null,
    "source": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxxtcs.do"
  },
  "server_time": {
    "key": "server_time", "state": "ok",
    "endpoint": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxdqfwqsj.do", "code": "0",
    "total_size": 1, "page_size": 20, "ext_params": {"code": 1, "total_page": 1},
    "empty": false, "rows": [{"CURRTIME": "2026-12-10 10:00:00"}],
    "missing_fields": [], "fields_source": "app_code_unverified"
  },
  "terms": {
    "key": "terms", "state": "ok",
    "endpoint": "/pjfwapp/sys/wspjyyapp/modules/xspj/xnxqzd.do", "code": "0",
    "total_size": 1, "page_size": 20, "ext_params": {"code": 1, "total_page": 1},
    "empty": false, "rows": [{"XNXQDM": "2026-2027-1"}],
    "missing_fields": [], "fields_source": "unverified"
  },
  "counts": {
    "pending": {
      "key": "counts.pending", "state": "ok",
      "endpoint": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxxspjwcqk.do", "code": "0",
      "total_size": 1, "page_size": 20, "ext_params": {"code": 1, "total_page": 1},
      "empty": false, "rows": [{"XSPJSL": 2, "WPS": 2}],
      "missing_fields": [], "fields_source": "app_code_unverified"
    },
    "history": {
      "key": "counts.history", "state": "ok",
      "endpoint": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxxslsjlsl.do", "code": "0",
      "total_size": 1, "page_size": 20, "ext_params": {"code": 1, "total_page": 1},
      "empty": false, "rows": [{"XSPJSL": 1, "YPS": 1}],
      "missing_fields": [], "fields_source": "app_code_unverified"
    },
    "unread_feedback": {
      "key": "counts.unread_feedback", "state": "ok",
      "endpoint": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxwckfksl.do", "code": "0",
      "total_size": 1, "page_size": 20, "ext_params": {"code": 1, "total_page": 1},
      "empty": false, "rows": [{"NUM": 0}],
      "missing_fields": [], "fields_source": "app_code_unverified"
    }
  },
  "pending": {
    "key": "pending", "state": "ok",
    "endpoint": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxdwpj.do", "code": "0",
    "total_size": 1, "page_size": 20, "ext_params": {"code": 1, "total_page": 1},
    "empty": false, "rows": [{"WJDM": "W2", "WJMC": "待评问卷", "SFPG": "0"}],
    "missing_fields": [], "fields_source": "app_code_unverified"
  },
  "history": {
    "key": "history", "state": "ok",
    "endpoint": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxdwpj.do", "code": "0",
    "total_size": 1, "page_size": 20, "ext_params": {"code": 1, "total_page": 1},
    "empty": false, "rows": [{"WJDM": "W1", "WJMC": "已评问卷", "SFPG": "1"}],
    "missing_fields": [], "fields_source": "app_code_unverified"
  },
  "failures": [], "truncated": false, "pagination_semantics": "unverified",
  "notes": ["接口地址与行字段取自应用自己的模块脚本。"], "new_space": false
}`

func TestEvaluationSchema(t *testing.T) {
	schema := readResult(t, 0, "schema", "evaluation")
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

func TestEvaluationCommandReportsVerifiedResult(t *testing.T) {
	calls := stubEvaluationBrowser(t, compactBrowserReply(t, evaluationOkReply))
	data := readResult(t, 0, "evaluation")
	if data["state"] != "ok" || data["service"] != "本科评教" {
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

func TestEvaluationCommandFailsExplicitly(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
		state string
	}{
		{"login pending", `{"state":"login_required","space":9}`, "login_required"},
		{"application forbidden", `{"state":"app_forbidden","endpoint":"/pjfwapp/sys/wspjyyapp/modules/xspj/cxxtcs.do"}`, "app_forbidden"},
		{"no current term", `{"state":"no_current_term"}`, "no_current_term"},
		{"tab ambiguous", `{"state":"evaluation_tab_ambiguous","tabs":3,"service_tabs":2}`, "evaluation_tab_ambiguous"},
		{"browser error", `{"state":"browser_error"}`, "browser_error"},
		{"portal frame missing", `{"state":"portal_frame_missing","portal":"https://i.seu.edu.cn/"}`, "portal_frame_missing"},
		{"service not found", `{"state":"service_not_found"}`, "service_not_found"},
		{"permission denied", `{"state":"permission_denied","permission":"false"}`, "permission_denied"},
		{"grant unverified", `{"state":"grant_unverified","reason":"errcode"}`, "grant_unverified"},
		{"grant missing", `{"state":"grant_missing","count":0}`, "grant_missing"},
		{"grant ambiguous", `{"state":"grant_ambiguous","count":2,"models":["甲","乙"]}`, "grant_ambiguous"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubEvaluationBrowser(t, compactBrowserReply(t, test.reply))
			data := readResult(t, 1, "evaluation")
			if data["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, data)
			}
		})
	}
}

func TestEvaluationCommandRejectsUnverifiedReplies(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
	}{
		{
			name:  "endpoint outside the allowlist",
			reply: strings.Replace(evaluationOkReply, "/pjfwapp/sys/wspjyyapp/modules/xspj/cxdwpj.do", "/pjfwapp/sys/wspjyyapp/modules/xspj/cxdwpj_export.do", 1),
		},
		{
			name:  "term source outside the allowlist",
			reply: strings.Replace(evaluationOkReply, `"source": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxxtcs.do"`, `"source": "/pjfwapp/sys/wspjyyapp/modules/xspj/cxxtcs2.do"`, 1),
		},
		{
			name:  "term without a code",
			reply: strings.Replace(evaluationOkReply, `"code": "2026-2027-1", "name"`, `"code": "", "name"`, 1),
		},
		{
			name:  "unexpected top level key",
			reply: strings.Replace(evaluationOkReply, `"failures": []`, `"failures": [], "user_id": "U1"`, 1),
		},
		{
			name: "empty marker disagrees with rows",
			reply: strings.Replace(evaluationOkReply,
				`"empty": false, "rows": [{"WJDM": "W2", "WJMC": "待评问卷", "SFPG": "0"}]`,
				`"empty": true, "rows": [{"WJDM": "W2", "WJMC": "待评问卷", "SFPG": "0"}]`, 1),
		},
		{
			name: "field source claims to be measured",
			reply: strings.Replace(evaluationOkReply, `"fields_source": "app_code_unverified"`,
				`"fields_source": "measured"`, 1),
		},
		{
			name:  "partial without truncation",
			reply: strings.Replace(evaluationOkReply, `"state": "ok"`, `"state": "partial"`, 1),
		},
		{
			name:  "truncated flag disagrees with the totals",
			reply: strings.Replace(evaluationOkReply, `"truncated": false`, `"truncated": true`, 1),
		},
		{
			name: "granted address in the notes",
			reply: strings.Replace(evaluationOkReply, `"notes": ["接口地址与行字段取自应用自己的模块脚本。"]`,
				`"notes": ["入口 https://pjxt.example/app?gid_=x"]`, 1),
		},
		{
			name:  "granted address in a failure reply",
			reply: `{"state":"grant_ambiguous","count":2,"models":["甲"],"service_url":"https://pjxt.example/app?gid_=x"}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubEvaluationBrowser(t, compactBrowserReply(t, test.reply))
			data := readResult(t, 1, "evaluation")
			if data["state"] != "evaluation_unverified" {
				t.Fatalf("want evaluation_unverified, got %v", data)
			}
			if reason, _ := data["reason"].(string); reason == "" {
				t.Fatalf("the reason must be reported: %v", data)
			}
		})
	}
}
