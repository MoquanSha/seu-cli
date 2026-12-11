package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Synthetic stand-ins for the page APIs the embedded script touches.
const portalTasksFixture = `
const emitted = [];
const emit = value => emitted.push(value);
const input = { view: "pending", space: null, resume: false };
const opened = [];
async function open(_page, url) { opened.push(url); return atLoginReply; }
let atLoginReply = false;
async function atLogin() { return atLoginReply; }
let lookupReply = null;
async function lookupTask() { return lookupReply; }
let location = { origin: "https://todo.seu.edu.cn", pathname: "/h5/pages/my/TodoList" };
let document = null;
let resources = [];
const performance = {
  timeOrigin: 1000,
  now: () => 5,
  getEntriesByType: () => resources,
};

const node = (text, attrs = {}, children = {}) => ({
  textContent: text,
  classList: { contains: name => (attrs.classes ?? []).includes(name) },
  querySelectorAll: selector => children[selector] ?? [],
  querySelector: selector => (children[selector] ?? [])[0] ?? null,
  getClientRects: () => (attrs.hidden ? [] : [{ width: 1, height: 1 }]),
});
const tab = (text, active) => node(text, { classes: active ? ["pc-tab-item", "pc-tab-act"] : ["pc-tab-item"] });
const card = (fields, hidden = false) => node("", { hidden }, {
  ".name": fields.name === null ? [] : [node(fields.name)],
  ".source": fields.source === null ? [] : [node(fields.source)],
  ".applyAt": fields.applyAt === null ? [] : [node(fields.applyAt)],
  ".card-right .card-btn": [node("查看")],
  ".applyBy": [node("某申请人")],
});
const makeDocument = ({ tabs = [], mobileTabs = [], cards = [], empty = null, loading = false }) => ({
  querySelectorAll: selector => {
    if (selector === ".pc-tab-item") return tabs;
    if (selector === ".common-tab .tab") return mobileTabs;
    if (selector === ".list-wrapper > .card") return cards;
    if (selector === '[class*="loading"]') return loading ? [node("加载中")] : [];
    return [];
  },
  querySelector: selector => (selector === ".common-empty" ? empty : null),
});
const request = (url, over = {}) => ({
  name: url, initiatorType: "xmlhttprequest", responseStatus: 200,
  startTime: 10, responseEnd: 20, ...over,
});
const applyUrl = "https://todo.seu.edu.cn/api/v1/flow/flowTaskInfo/flowTaskInfos/my/apply/page?pageNum=1";
const todoUrl = "https://todo.seu.edu.cn/api/v1/flow/flowTaskInfo/flowTaskInfos/my/todo/page?pageNum=1";
`

func TestPortalTasksMobileLayout(t *testing.T) {
	reply := portalTasksScript(t, `
const selected = node("我的申请", { classes: ["tab", "tab-active"] });
const pending = node("我的待办", { classes: ["tab"] });
document = makeDocument({ mobileTabs: [selected, pending], empty: node("暂无数据") });
resources = [request(applyUrl)];
const page = { async evaluate(fn, args) { return fn(args); } };
console.log(JSON.stringify(await readTasks(page, "applications", 1500)));
`)
	if reply["state"] != "ok" || reply["count"] != float64(0) {
		t.Fatal(reply)
	}
}

// portalTasksScript runs the embedded script against a synthetic page and
// decodes the JSON line the scenario prints.
func portalTasksScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, portalTasksFixture+readPortalTasks+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

const portalTasksViewProbe = `
const options = {
  origin: "https://todo.seu.edu.cn", path: "/h5/pages/my/TodoList", wanted: WANTED,
  baseline: BASELINE, listPath: LIST, params: { pageNum: "1" }, emptyText: "暂无数据",
};
const view = tasksView(options);
console.log(JSON.stringify(view === null ? { state: null } : view));
`

func portalTasksView(t *testing.T, wanted, list, setup string) object {
	t.Helper()
	scenario := strings.ReplaceAll(portalTasksViewProbe, "WANTED", `"`+wanted+`"`)
	scenario = strings.ReplaceAll(scenario, "LIST", `"`+list+`"`)
	scenario = strings.ReplaceAll(scenario, "BASELINE", "null")
	return portalTasksScript(t, setup+scenario)
}

// Only name, source and the displayed time are read; the 「查看」 entry in
// .card-btn and the applicant are never reported.
func TestPortalTasksViewReadsFirstVisibleCards(t *testing.T) {
	reply := portalTasksView(t, "我的申请", "/api/v1/flow/flowTaskInfo/flowTaskInfos/my/apply/page", `
resources = [request(applyUrl)];
document = makeDocument({
  tabs: [tab("我的待办", false), tab("我的申请", true)],
  cards: [
    card({ name: " 测试事项甲 ", source: "测试服务中心", applyAt: "2026-11-20 10:00" }),
    card({ name: "测试事项乙", source: "测试服务中心", applyAt: null }),
    card({ name: "隐藏事项", source: "测试服务中心", applyAt: "2026-11-19 09:00" }, true),
  ],
});
`)
	if reply["state"] != "ok" || reply["empty"] != false {
		t.Fatal(reply)
	}
	records := reply["records"].([]any)
	if len(records) != 2 {
		t.Fatalf("only the first visible cards may be read: %v", records)
	}
	first := object(records[0].(map[string]any))
	second := object(records[1].(map[string]any))
	if len(first) != 3 || first["name"] != "测试事项甲" || first["source"] != "测试服务中心" ||
		first["apply_at"] != "2026-11-20 10:00" {
		t.Fatalf("unexpected first record: %v", first)
	}
	if len(second) != 3 || second["apply_at"] != nil {
		t.Fatalf("an absent time must stay null: %v", second)
	}
	for _, record := range []object{first, second} {
		for _, forbidden := range []string{"status", "card_btn", "apply_by", "applyBy", "url", "link", "id"} {
			if _, present := record[forbidden]; present {
				t.Fatalf("record must not carry %q: %v", forbidden, record)
			}
		}
	}
}

func TestPortalTasksViewEmpty(t *testing.T) {
	// The personal to-do tab shows exactly 「暂无数据」 with a real 200 list call.
	reply := portalTasksView(t, "我的待办", "/api/v1/flow/flowTaskInfo/flowTaskInfos/my/todo/page", `
resources = [request(todoUrl)];
document = makeDocument({
  tabs: [tab("我的待办", true), tab("我的申请", false)],
  cards: [],
  empty: node("暂无数据"),
});
`)
	if reply["state"] != "ok" || reply["empty"] != true || len(reply["records"].([]any)) != 0 {
		t.Fatalf("the empty marker must be an empty result: %v", reply)
	}

	// Any other placeholder text is not the empty result.
	reply = portalTasksView(t, "我的待办", "/api/v1/flow/flowTaskInfo/flowTaskInfos/my/todo/page", `
resources = [request(todoUrl)];
document = makeDocument({
  tabs: [tab("我的待办", true), tab("我的申请", false)],
  cards: [],
  empty: node("没有数据"),
});
`)
	if reply["state"] != nil {
		t.Fatalf("a different placeholder must not be read as empty: %v", reply)
	}
}

func TestPortalTasksViewRejectsUnverified(t *testing.T) {
	const tabs = `tabs: [tab("我的待办", false), tab("我的申请", true)],`
	for _, test := range []struct {
		name  string
		setup string
		want  any
	}{
		{"no list request", `
resources = [];
document = makeDocument({ ` + tabs + ` cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"failed list request", `
resources = [request(applyUrl, { responseStatus: 500 })];
document = makeDocument({ ` + tabs + ` cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"other tab's request", `
resources = [request(todoUrl)];
document = makeDocument({ ` + tabs + ` cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"second page", `
resources = [request(applyUrl.replace("pageNum=1", "pageNum=2"))];
document = makeDocument({ ` + tabs + ` cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"foreign request origin", `
resources = [request("https://evil.example.com/api/v1/flow/flowTaskInfo/flowTaskInfos/my/apply/page?pageNum=1")];
document = makeDocument({ ` + tabs + ` cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"tab not selected", `
resources = [request(applyUrl)];
document = makeDocument({ tabs: [tab("我的待办", false), tab("我的申请", false)],
  cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"two selected tabs", `
resources = [request(applyUrl)];
document = makeDocument({ tabs: [tab("我的待办", true), tab("我的申请", true)],
  cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"loading mask", `
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` loading: true,
  cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, nil},
		{"card without a name", `
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` cards: [card({ name: null, source: "乙", applyAt: null })] });`, nil},
		{"card without a source", `
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` cards: [card({ name: "甲", source: null, applyAt: null })] });`, nil},
		{"no cards and no empty marker", `
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` cards: [] });`, nil},
		{"empty marker beside cards", `
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` empty: node("暂无数据"),
  cards: [card({ name: "甲", source: "乙", applyAt: null })] });`, "list_ambiguous"},
		{"hidden empty marker", `
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` cards: [], empty: node("暂无数据", { hidden: true }) });`, nil},
		{"other route", `
location = { origin: "https://todo.seu.edu.cn", pathname: "/h5/pages/my/Other" };
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` cards: [] });`, "route_unverified"},
		{"other origin", `
location = { origin: "https://evil.example.com", pathname: "/h5/pages/my/TodoList" };
resources = [request(applyUrl)];
document = makeDocument({ ` + tabs + ` cards: [] });`, "origin_unverified"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := portalTasksView(t, "我的申请", "/api/v1/flow/flowTaskInfo/flowTaskInfos/my/apply/page", test.setup)
			if reply["state"] != test.want {
				t.Fatalf("want %v, got %v", test.want, reply)
			}
			if _, present := reply["records"]; present && test.want != "list_ambiguous" {
				t.Fatalf("an unverified page must not report records: %v", reply)
			}
		})
	}
}

func TestPortalTasksFlow(t *testing.T) {
	const probe = `
const page = {
  clicks: [],
  async click(selector) { this.clicks.push(selector); },
  async evaluate(fn, arg) {
    if (fn === tasksRoute) return { origin: location.origin, path: location.pathname };
    if (fn === tasksTabs) return TABS;
    if (fn === tasksGate) return { documentStarted: 1000, startedAt: 5 };
    if (fn === tasksView) return arg.wanted === SELECTED ? FIRST : SECOND;
    return null;
  },
};
const result = await readTasks(page, VIEW, 800);
console.log(JSON.stringify({ ...result, clicks: page.clicks, opened }));
`
	const list = `{ state: "ok", load: [1000, 1, 10, 20], empty: false,
  records: [{ name: "甲", source: "乙", apply_at: null }] }`
	const empty = `{ state: "ok", load: [1000, 1, 10, 20], empty: true, records: [] }`
	const one = `{ matches: [0], selected: [SELECTED] }`
	for _, test := range []struct {
		name     string
		view     string
		selected string
		tabs     string
		first    string
		second   string
		state    string
		clicks   int
		opened   int
	}{
		{"already selected", `"applications"`, `"我的申请"`, one, list, list, "ok", 0, 0},
		{"switch to pending", `"pending"`, `"我的申请"`, one, list, list, "ok", 1, 0},
		{"switch to an empty tab", `"pending"`, `"我的申请"`, one, list, empty, "ok", 1, 0},
		{"unknown view", `"unknown"`, `"我的申请"`, one, list, list, "unknown_view", 0, 0},
		{"tab not unique", `"pending"`, `"我的申请"`,
			`{ matches: [0, 1], selected: ["我的申请", "我的待办"] }`, list, list, "tab_unverified", 0, 0},
		{"no selected tab", `"pending"`, `"我的申请"`, `{ matches: [0], selected: [] }`, list, list, "tab_unverified", 0, 0},
		{"first read rejected", `"applications"`, `"我的申请"`, one, `{ state: "list_ambiguous" }`, list, "list_ambiguous", 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.ReplaceAll(probe, "VIEW", test.view)
			scenario = strings.ReplaceAll(scenario, "TABS", test.tabs)
			scenario = strings.ReplaceAll(scenario, "SELECTED", test.selected)
			scenario = strings.ReplaceAll(scenario, "FIRST", test.first)
			scenario = strings.ReplaceAll(scenario, "SECOND", test.second)
			reply := portalTasksScript(t, scenario)
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
			clicks, _ := reply["clicks"].([]any)
			opened, _ := reply["opened"].([]any)
			if len(clicks) != test.clicks || len(opened) != test.opened {
				t.Fatalf("clicks %v, opened %v: %v", clicks, opened, reply)
			}
			if test.state != "ok" {
				return
			}
			if reply["scope"] != "first_visible_page" {
				t.Fatalf("unexpected scope: %v", reply)
			}
			records := reply["records"].([]any)
			if reply["count"] != float64(len(records)) {
				t.Fatalf("count must agree with records: %v", reply)
			}
			if test.view == `"pending"` && reply["view"] != "pending" {
				t.Fatalf("the reply must name the requested view: %v", reply)
			}
		})
	}
}

// The tab bar is rendered by the page script after the document loads, so the
// first look can find no tabs at all.
func TestPortalTasksFlowWaitsForTabs(t *testing.T) {
	const probe = `
let looks = 0;
const page = {
  async evaluate(fn) {
    if (fn === tasksRoute) return { origin: location.origin, path: location.pathname };
    if (fn === tasksTabs) {
      looks++;
      if (looks === LOGIN_AT) atLoginReply = true;
      return looks < READY_AT ? { matches: [], selected: [] } : { matches: [1], selected: ["我的待办"] };
    }
    if (fn === tasksView) return { state: "ok", load: [1000, 1, 10, 20], empty: true, records: [] };
    return null;
  },
};
const result = await readTasks(page, "pending", 2000);
console.log(JSON.stringify({ ...result, looks }));
`
	for _, test := range []struct {
		name    string
		readyAt string
		loginAt string
		state   string
		looks   float64
	}{
		{"tabs already rendered", "1", "0", "ok", 1},
		{"tabs render late", "3", "0", "ok", 3},
		{"login appears while waiting", "9", "2", "login_required", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.ReplaceAll(probe, "READY_AT", test.readyAt)
			scenario = strings.ReplaceAll(scenario, "LOGIN_AT", test.loginAt)
			reply := portalTasksScript(t, scenario)
			if reply["state"] != test.state || reply["looks"] != test.looks {
				t.Fatalf("want %q after %v looks, got %v", test.state, test.looks, reply)
			}
		})
	}
}

func TestPortalTasksFlowRouteAndLogin(t *testing.T) {
	const probe = `
const page = {
  async evaluate(fn, arg) {
    if (fn === tasksRoute) return ROUTE;
    if (fn === tasksTabs) return { matches: [0], selected: ["我的申请"] };
    if (fn === tasksView) return { state: "ok", load: [1000, 1, 10, 20], empty: true, records: [] };
    return null;
  },
};
const result = await readTasks(page, "applications");
console.log(JSON.stringify({ ...result, opened }));
`
	for _, test := range []struct {
		name   string
		route  string
		login  bool
		state  string
		opened int
	}{
		{"already on the page", `{ origin: "https://todo.seu.edu.cn", path: "/h5/pages/my/TodoList" }`, false, "ok", 0},
		{"elsewhere", `{ origin: "https://todo.seu.edu.cn", path: "/h5/pages/my/Other" }`, false, "route_unverified", 1},
		{"foreign origin", `{ origin: "https://i.seu.edu.cn", path: "/" }`, false, "route_unverified", 1},
		{"login page", `{ origin: "https://auth.seu.edu.cn", path: "/authserver/login" }`, true, "login_required", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.ReplaceAll(probe, "ROUTE", test.route)
			if test.login {
				scenario = "atLoginReply = true;\n" + scenario
			}
			reply := portalTasksScript(t, scenario)
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
			opened, _ := reply["opened"].([]any)
			if len(opened) != test.opened {
				t.Fatalf("unexpected navigation: %v", opened)
			}
			if test.opened == 1 && opened[0] != "https://todo.seu.edu.cn/h5/pages/my/TodoList" {
				t.Fatalf("only the task page may be opened: %v", opened)
			}
		})
	}
}

// A tab the user opened elsewhere is never navigated.
func TestPortalTasksRunLeavesUnrelatedTabsAlone(t *testing.T) {
	const probe = `
lookupReply = { newSpace: NEW, task: {
  spaceId: 5,
  async tabs() { return TABS; },
  async pages() { return [{}]; },
} };
await run();
console.log(JSON.stringify({ ...emitted.at(-1), opened }));
`
	for _, test := range []struct {
		name   string
		tabs   string
		new    string
		state  string
		opened int
	}{
		{"unrelated tab", `[{ url: "https://www.seu.edu.cn/", label: "a" }]`, "false", "tasks_tab_ambiguous", 0},
		{"two service tabs", `[{ url: "https://todo.seu.edu.cn/h5/pages/my/TodoList", label: "a" }, { url: "https://todo.seu.edu.cn/h5/pages/my/TodoList", label: "b" }]`, "false", "tasks_tab_ambiguous", 0},
		{"fresh space", `[{ url: "chrome://newtab", label: "a" }]`, "true", "browser_error", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.ReplaceAll(probe, "TABS", test.tabs)
			scenario = strings.ReplaceAll(scenario, "NEW", test.new)
			reply := portalTasksScript(t, scenario)
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
			opened, _ := reply["opened"].([]any)
			if len(opened) != test.opened {
				t.Fatalf("an unrelated tab must not be navigated: %v", opened)
			}
			if reply["new_space"] != (test.new == "true") {
				t.Fatalf("new_space must reflect the lookup: %v", reply)
			}
		})
	}
}

func runPortalTasks(args ...string) (int, string, string) {
	return invoke(append([]string{"portal"}, args...)...)
}

func readPortalTasksResult(t *testing.T, status int, args ...string) object {
	t.Helper()
	code, output, diagnostics := runPortalTasks(args...)
	if code != status || diagnostics != "" {
		t.Fatalf("%v: status %d, stderr %q", args, code, diagnostics)
	}
	var body object
	if err := json.Unmarshal([]byte(output), &body); err != nil {
		t.Fatalf("%v: decode %q: %v", args, output, err)
	}
	return body
}

func stubPortalTasksBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installBrowserHook(t, stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Rules: []stubRule{
			{ContainsLine: `"space":8};`, Reply: `{"state":"finished"}`},
		},
		Default: stubRule{Reply: reply},
	})
	t.Setenv("PATH", bin)
	return calls
}

const portalTasksReply = `{"state":"ok","view":"pending","scope":"first_visible_page",` +
	`"records":[{"name":"测试事项甲","source":"测试服务中心","apply_at":"2026-11-20 10:00"}],` +
	`"count":1,"space":8,"new_space":true}`

func TestPortalTasksInput(t *testing.T) {
	for _, test := range []struct {
		name  string
		flags []string
		input string
	}{
		{"default", nil, `{"resume":false,"space":null,"view":"pending"}`},
		{"applications", []string{"--view", "applications"}, `{"resume":false,"space":null,"view":"applications"}`},
		{"space only", []string{"--space", "8"}, `{"resume":false,"space":8,"view":"pending"}`},
		{"resume with space", []string{"--resume", "--space", "08"}, `{"resume":true,"space":8,"view":"pending"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			view := "pending"
			if test.name == "applications" {
				view = "applications"
			}
			// The reply must name the view that was asked for.
			calls := stubPortalTasksBrowser(t,
				strings.ReplaceAll(portalTasksReply, `"view":"pending"`, `"view":"`+view+`"`))
			// The default case passes no --view at all.
			reply := readPortalTasksResult(t, 0, append([]string{"tasks"}, test.flags...)...)
			if reply["state"] != "ok" || reply["view"] != view || reply["space"] != nil {
				t.Fatalf("a freshly created space must be cleaned up: %v", reply)
			}
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if want := "const input = " + test.input + ";\n"; !strings.HasPrefix(string(got), want) {
				t.Fatalf("browser input = %q, want prefix %q", got, want)
			}
		})
	}
}

func TestPortalTasksUsage(t *testing.T) {
	for _, test := range []struct {
		name        string
		flags       []string
		diagnostics []string
	}{
		{"unknown view", []string{"--view", "all"}, []string{"--view", "pending", "applications"}},
		{"empty view", []string{"--view", ""}, []string{"--view"}},
		{"resume without space", []string{"--resume"}, []string{"--resume", "--space"}},
		{"zero space", []string{"--space", "0"}, []string{"--space", "正整数"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubPortalTasksBrowser(t, portalTasksReply)
			code, output, stderr := runPortalTasks(append([]string{"tasks"}, test.flags...)...)
			if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("expected no browser call, stat %q returned %v", calls, err)
			}
			if code != 2 || output != "" {
				t.Fatalf("expected a usage error, got status %d, stdout %q, stderr %q", code, output, stderr)
			}
			for _, diagnostic := range test.diagnostics {
				if !strings.Contains(stderr, diagnostic) {
					t.Errorf("expected stderr to mention %q, got %q", diagnostic, stderr)
				}
			}
		})
	}
}

func TestPortalTasksShapeCheck(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
		state string
	}{
		{"view disagrees", `{"state":"ok","view":"applications","scope":"first_visible_page","records":[],"count":0,"space":8,"new_space":true}`, "error"},
		{"wrong scope", `{"state":"ok","view":"pending","scope":"all_pages","records":[],"count":0,"space":8,"new_space":true}`, "error"},
		{"count disagrees", `{"state":"ok","view":"pending","scope":"first_visible_page","records":[{"name":"甲","source":"乙"}],"count":2,"space":8,"new_space":true}`, "error"},
		{"record without a name", `{"state":"ok","view":"pending","scope":"first_visible_page","records":[{"source":"乙"}],"count":1,"space":8,"new_space":true}`, "error"},
		{"record without a source", `{"state":"ok","view":"pending","scope":"first_visible_page","records":[{"name":"甲"}],"count":1,"space":8,"new_space":true}`, "error"},
		{"record with a status", `{"state":"ok","view":"pending","scope":"first_visible_page","records":[{"name":"甲","source":"乙","status":"查看"}],"count":1,"space":8,"new_space":true}`, "error"},
		{"record with an applicant", `{"state":"ok","view":"pending","scope":"first_visible_page","records":[{"name":"甲","source":"乙","apply_by":"某人"}],"count":1,"space":8,"new_space":true}`, "error"},
		{"record with a link", `{"state":"ok","view":"pending","scope":"first_visible_page","records":[{"name":"甲","source":"乙","url":"https://todo.seu.edu.cn/x"}],"count":1,"space":8,"new_space":true}`, "error"},
		{"records missing", `{"state":"ok","view":"pending","scope":"first_visible_page","count":0,"space":8,"new_space":true}`, "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubPortalTasksBrowser(t, test.reply)
			if reply := readPortalTasksResult(t, 1, "tasks"); reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
		})
	}

	// An empty first page is a result, not a failure.
	stubPortalTasksBrowser(t, `{"state":"ok","view":"pending","scope":"first_visible_page","records":[],"count":0,"space":8,"new_space":true}`)
	if reply := readPortalTasksResult(t, 0, "tasks"); reply["state"] != "ok" || reply["count"] != float64(0) {
		t.Fatalf("an empty first page must succeed: %v", reply)
	}
}

func TestPortalTasksFailureStates(t *testing.T) {
	for _, test := range []struct {
		name   string
		reply  string
		status int
		state  string
	}{
		{"login required", `{"state":"login_required","space":8,"new_space":true}`, 1, "login_required"},
		{"route unverified", `{"state":"route_unverified","space":8,"new_space":true}`, 1, "route_unverified"},
		{"origin unverified", `{"state":"origin_unverified","space":8,"new_space":true}`, 1, "origin_unverified"},
		{"tab unverified", `{"state":"tab_unverified","selected":[],"space":8,"new_space":true}`, 1, "tab_unverified"},
		{"list ambiguous", `{"state":"list_ambiguous","space":8,"new_space":true}`, 1, "list_ambiguous"},
		{"stale unverified", `{"state":"stale_unverified","space":8,"new_space":true}`, 1, "stale_unverified"},
		{"tab ambiguous", `{"state":"tasks_tab_ambiguous","space":8,"new_space":false}`, 1, "tasks_tab_ambiguous"},
		{"space missing", `{"state":"tasks_space_missing","space":9}`, 1, "tasks_space_missing"},
		{"unknown view", `{"state":"unknown_view","space":8,"new_space":true}`, 1, "unknown_view"},
		{"browser error", `{"state":"browser_error","space":8,"new_space":true}`, 1, "browser_error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubPortalTasksBrowser(t, test.reply)
			if reply := readPortalTasksResult(t, test.status, "tasks"); reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
		})
	}
}

// A login hand-off and a reused space must both survive: no finish call.
func TestPortalTasksKeepsSpaceForUser(t *testing.T) {
	for _, test := range []struct {
		name   string
		reply  string
		status int
	}{
		{"login required", `{"state":"login_required","space":8,"new_space":true}`, 1},
		{"reused space", strings.ReplaceAll(portalTasksReply, `"new_space":true`, `"new_space":false`), 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubPortalTasksBrowser(t, test.reply)
			reply := readPortalTasksResult(t, test.status, "tasks")
			if reply["space"] != float64(8) {
				t.Fatalf("the space must be left for the user: %v", reply)
			}
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(got), `{"space":8}`) {
				t.Fatalf("the space must not be finished: %q", got)
			}
		})
	}
}
