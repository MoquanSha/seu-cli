package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 全部为合成测试数据，不来自任何真实账户页面。
// 必须与 internal/cli/browser/portal.js 里的 portalProbeKeyword 保持一致。
const portalProbeKeyword = "__seu_cli_probe__"

func TestPortalProbeKeywordMatchesScript(t *testing.T) {
	if !strings.Contains(readPortalApps, `"`+portalProbeKeyword+`"`) {
		t.Fatalf("portal.js must use %q as the probe keyword", portalProbeKeyword)
	}
}

func stubPortalBrowser(t *testing.T, reply string) string {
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

func invokePortal(args ...string) (int, string, string) {
	return invoke(append([]string{"portal"}, args...)...)
}

func readPortalResult(t *testing.T, status int, args ...string) object {
	t.Helper()
	code, output, diagnostics := invokePortal(args...)
	if code != status || diagnostics != "" {
		t.Fatalf("%v: status %d, stderr %q", args, code, diagnostics)
	}
	var body object
	if err := json.Unmarshal([]byte(output), &body); err != nil {
		t.Fatalf("%v: decode %q: %v", args, output, err)
	}
	return body
}

func TestPortalSchema(t *testing.T) {
	code, output, stderr := invoke("schema", "portal", "apps")
	var schema struct {
		Command                []string
		Authentication, Effect string
		Parameters             []object
	}
	if err := json.Unmarshal([]byte(output), &schema); code != 0 || stderr != "" || err != nil ||
		schema.Authentication != "browser_session" || schema.Effect != "read" ||
		!slices.Equal(schema.Command, []string{"portal", "apps"}) || len(schema.Parameters) != 3 {
		t.Fatal(code, output, stderr, err)
	}
	keyword := schema.Parameters[0]
	if keyword["name"] != "keyword" || keyword["nargs"] != "?" || keyword["required"] != false || keyword["default"] != "" {
		t.Fatal(keyword)
	}

}

func TestPortalKeywordFlag(t *testing.T) {
	for _, test := range []struct {
		name          string
		args          []string
		keyword, wire string
	}{
		{"no keyword", nil, "", `{"keyword":"","resume":false,"space":null,"url":"https://i.seu.edu.cn/"}`},
		{"keyword", []string{"课表"}, "课表", `{"keyword":"课表","resume":false,"space":null,"url":"https://i.seu.edu.cn/"}`},
		{"trimmed", []string{"  课表  "}, "课表", `{"keyword":"课表","resume":false,"space":null,"url":"https://i.seu.edu.cn/"}`},
		{"resume", []string{"课表", "--resume", "--space", "08"}, "课表", `{"keyword":"课表","resume":true,"space":8,"url":"https://i.seu.edu.cn/"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubPortalBrowser(t, `{"state":"empty","keyword":"`+test.keyword+`","services":[]}`)
			reply := readPortalResult(t, 0, append([]string{"apps"}, test.args...)...)
			if reply["state"] != "empty" || reply["keyword"] != test.keyword || reply["count"] != float64(0) ||
				reply["scope"] != "portal_visible_results" || len(reply["services"].([]any)) != 0 {
				t.Fatal(reply)
			}
			if _, leaked := reply["new_space"]; leaked {
				t.Fatalf("driver-only field leaked: %v", reply)
			}
			wire, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if want := "const input = " + test.wire + ";\n"; string(wire) != want {
				t.Fatalf("browser input = %q, want %q", wire, want)
			}
		})
	}
}

func TestPortalServices(t *testing.T) {
	const names = `["本研课表","全校课表查询","我的课表","研究生本研课表","研究生课表"]`
	stubPortalBrowser(t, `{"state":"ok","keyword":"课表","space":8,"services":`+names+`}`)
	body := readPortalResult(t, 0, "apps", "课表")
	if body["state"] != "ok" || body["keyword"] != "课表" || body["count"] != float64(5) ||
		body["scope"] != "portal_visible_results" || body["space"] != float64(8) {
		t.Fatal(body)
	}
	if _, present := body["truncated"]; present {
		t.Fatalf("unexpected truncated flag: %v", body)
	}
	services := body["services"].([]any)
	if len(services) != 5 || services[0] != "本研课表" || services[4] != "研究生课表" {
		t.Fatal(services)
	}
	for _, service := range services {
		if _, isObject := service.(map[string]any); isObject {
			t.Fatalf("services must only carry application names: %v", services)
		}
	}
}

func TestPortalTruncated(t *testing.T) {
	stubPortalBrowser(t, `{"state":"ok","keyword":"","truncated":true,"services":["一","二"]}`)
	body := readPortalResult(t, 0, "apps")
	if body["truncated"] != true || body["count"] != float64(2) {
		t.Fatal(body)
	}
}

func TestPortalKeywordUsage(t *testing.T) {
	calls := stubPortalBrowser(t, `{"state":"empty","keyword":"","services":[]}`)
	for _, test := range []struct {
		name       string
		args       []string
		diagnostic string
	}{
		{"blank keyword", []string{""}, "关键词不能为空"},
		{"newline keyword", []string{"课\n表"}, "换行"},
		{"too long", []string{strings.Repeat("课", portalKeywordLimit+1)}, "不能超过"},
		{"too many UTF-16 units", []string{strings.Repeat("🚎", portalKeywordLimit/2+1)}, "不能超过"},
		{"two keywords", []string{"课表", "成绩"}, "accepts at most 1"},
		{"resume without space", []string{"--resume"}, "--space"},
		{"zero space", []string{"--space=0"}, "正整数"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, output, stderr := invokePortal(append([]string{"apps"}, test.args...)...)
			if code != 2 || output != "" || !strings.Contains(stderr, test.diagnostic) {
				t.Fatalf("status %d, stdout %q, stderr %q", code, output, stderr)
			}
			if _, err := os.Stat(calls); !os.IsNotExist(err) {
				t.Fatalf("browser was called for a usage error: %v", err)
			}
		})
	}
	if keyword, err := portalKeyword([]string{strings.Repeat("课", portalKeywordLimit)}); err != nil || keyword == "" {
		t.Fatalf("%q %v", keyword, err)
	}
}

func TestPortalUnverified(t *testing.T) {
	for _, test := range []struct{ name, fields, reason string }{
		{"keyword mismatch", `"state":"ok","keyword":"成绩","services":["本研课表"]`, "关键词"},
		{"keyword missing", `"state":"ok","services":["本研课表"]`, "关键词"},
		{"services missing", `"state":"empty","keyword":""`, "结构无法核验"},
		{"services null", `"state":"empty","keyword":"","services":null`, "结构无法核验"},
		{"services not a list", `"state":"ok","keyword":"","services":{"name":"本研课表"}`, "结构无法核验"},
		{"empty with services", `"state":"empty","keyword":"","services":["本研课表"]`, "数量不一致"},
		{"ok without services", `"state":"ok","keyword":"","services":[]`, "数量不一致"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubPortalBrowser(t, `{`+test.fields+`}`)
			body := readPortalResult(t, 1, "apps")
			if body["state"] != "portal_unverified" || !strings.Contains(body["reason"].(string), test.reason) {
				t.Fatal(body)
			}
		})
	}
}

func TestPortalBrowserStates(t *testing.T) {
	for _, state := range []string{
		"login_required", "login_pending", "resume_required", "portal_space_missing",
		"origin_unverified", "route_unverified", "entry_unverified", "panel_unverified",
		"keyword_unverified", "empty_unverified", "list_ambiguous", "stale_unverified",
		"search_unverified", "portal_tab_ambiguous", "browser_error", "browser_timeout",
	} {
		t.Run(state, func(t *testing.T) {
			stubPortalBrowser(t, `{"state":"`+state+`","space":8}`)
			body := readPortalResult(t, 1, "apps", "课表")
			if body["state"] != state || body["space"] != float64(8) {
				t.Fatal(body)
			}
			if _, leaked := body["new_space"]; leaked {
				t.Fatalf("driver-only field leaked: %v", body)
			}
		})
	}
}

// 页面结构来自公开门户静态模板，应用名全部为合成数据。
func TestPortalBrowserScript(t *testing.T) {
	const fixture = `
const input = { url: "https://i.seu.edu.cn/", keyword: "课表" };
const framePath = "/SYS_TEMPLATE_DESIGN/pc/index.html";
const authHosts = ["auth.seu.edu.cn", "newids.seu.edu.cn", "ids.seu.edu.cn"];
const state = { clock: 0, pending: [] };
const Date = { now: () => state.clock };
function setTimeout(callback, wait) {
  state.clock += wait;
  while (state.pending[0]?.at <= state.clock) state.pending.shift().complete();
  callback();
}
function defer(delay, complete) {
  state.pending.push({ at: state.clock + delay, complete });
  state.pending.sort((a, b) => a.at - b.at);
}
const clicks = [];
const visible = { getClientRects: () => [1] };
const define = (name, get) => Object.defineProperty(globalThis, name, { configurable: true, get });
define("location", () => ({ origin: state.origin, pathname: state.path }));
const contentWindow = {
  get location() { return { origin: state.frameOrigin, pathname: state.framePath }; },
  HTMLInputElement: { prototype: {} },
  Event: class { constructor(type, init) { this.type = type; Object.assign(this, init); } },
};
const inputNode = {
  ownerDocument: { defaultView: contentWindow },
  dispatchEvent() { return true; },
  setAttribute(name, value) { state.inputMarks[name] = value; },
  getAttribute(name) { return state.inputMarks[name] ?? null; },
  get value() { return state.inputValue; },
  set value(value) { state.inputValue = value; },
};
const buttonNode = {
  click() {
    clicks.push("search:" + state.inputValue);
    state.loading = true;
    const keyword = state.inputValue;
    if (state.loginAfterSearch) state.login = true;
    defer(200, () => {
      state.loading = state.stuckLoading;
      if (state.resetInput) state.inputValue = "";
      state.items = state.nextItems(keyword);
      state.emptyText = state.nextEmpty(keyword);
      // 结果稳定之前页面转到了认证页。
      if (state.loginDuringSettle) {
        state.origin = "https://auth.seu.edu.cn";
        state.path = "/dist/";
        state.panel = false;
        state.login = true;
      }
    });
    // 门户首次加载后重新渲染应用中心：换一个新的空输入框，列表回到未搜索的样子。
    if (state.remounts > 0) {
      state.remounts--;
      defer(state.remountDelay, () => {
        state.pending.length = 0;
        state.panel = false;
        defer(300, () => {
          state.panel = true;
          state.loading = false;
          state.inputValue = "";
          state.inputMarks = {};
          state.items = state.remountItems();
          state.emptyText = null;
        });
      });
    }
  },
};
const card = {
  getClientRects: () => [1],
  querySelector: selector => selector.startsWith("input[placeholder=") ? inputNode : null,
  querySelectorAll: selector => {
    if (selector.startsWith("input[placeholder=")) return [inputNode];
    if (selector === ".allServiceItem_input_button") return [buttonNode];
    if (selector === '[class*="loading"]') return state.loading ? [visible] : [];
    if (selector === ".favoriteapp-center .we-tooltip.item") {
      return state.items.map(text => ({ getClientRects: () => [1], textContent: text }));
    }
    return [];
  },
};
const navNode = () => ({
  getClientRects: () => [1],
  textContent: "应用中心",
  closest: selector => selector === "li.el-menu-item"
    ? { classList: { contains: name => name === "is-active" && state.active } }
    : null,
});
const frameDocument = {
  querySelector: selector => selector === ".allServiceCard" && state.panel ? card : null,
  querySelectorAll: selector => {
    if (selector === ".nav__title") return Array.from({ length: state.entry }, navNode);
    if (selector === ".city_list") {
      return state.emptyText === null ? [] : [{ getClientRects: () => [1], textContent: state.emptyText }];
    }
    return [];
  },
};
const frameNode = { contentWindow, contentDocument: frameDocument };
define("document", () => ({
  querySelectorAll: selector => selector === "iframe" ? [frameNode] : [],
}));
const reset = patch => {
  Object.assign(state, {
    origin: portalOrigin, path: "/index.html", gotoOrigin: portalOrigin, gotoPath: "/index.html",
    frameOrigin: portalOrigin, framePath, panelPath: framePath,
    entry: 1, active: false, activeAfterClick: true,
    panel: false, panelOnLoad: false, panelOnClick: true, inputValue: "",
    items: ["默认应用一", "默认应用二"], emptyText: null, loading: false, stuckLoading: false, resetInput: false,
    clock: 0, pending: [], inputMarks: {},
    remounts: 0, remountDelay: 100, remountItems: () => [],
    login: false, loginAfterSearch: false, loginDuringSettle: false, throwSearch: false,
    nextItems: () => [], nextEmpty: () => null,
  }, patch);
  // 进入页面时应用中心可能已经就绪。
  state.panel = state.panelOnLoad;
};
// 哨兵词不可能命中任何服务：除非搜索被页面丢掉，否则必须读到空结果。
const withProbe = patch => {
  const items = patch.nextItems ?? (() => []);
  const empty = patch.nextEmpty ?? (() => null);
  const probeItems = patch.probeItems;
  return {
    ...patch,
    nextItems: keyword => keyword === portalProbeKeyword
      ? (typeof probeItems === "function" ? probeItems() : probeItems ?? [])
      : items(keyword),
    nextEmpty: keyword => keyword === portalProbeKeyword ? "未找到相关服务" : empty(keyword),
  };
};
const page = {
  async goto() { state.origin = state.gotoOrigin; state.path = state.gotoPath; },
  async click(selector) {
    clicks.push(selector);
    if (selector.includes("应用中心")) {
      state.panel = state.panelOnClick;
      state.framePath = state.panelPath;
      state.active = state.activeAfterClick;
    }
  },
  async evaluate(fn, arg) {
    // 重新渲染的中途文档会被替换：evaluate 可能抛错。
    if (state.throwSearch && fn === portalSearch) {
      state.throwSearch = false;
      throw new Error("document replaced");
    }
    return fn(arg);
  },
};
async function lookupTask() { return null; }
async function atLogin() { return state.login === true; }
async function open(target, url) { await target.goto(url); }
const schedule = () => ["本研课表", "全校课表查询", "我的课表", "研究生本研课表", "研究生课表"];
const defaults = () => ["默认应用一", "默认应用二"];
async function scenarios() {
  const scenario = async (name, keyword, patch, timeout = 1500) => {
    reset(withProbe(patch));
    clicks.length = 0;
    const outcome = await readPortal(page, keyword, timeout);
    return { name, keyword, clicks: clicks.slice(), ...outcome };
  };
  return [
    await scenario("search", "课表", { path: "/", nextItems: schedule }),
    await scenario("panel ready", "课表", { panelOnLoad: true, active: true, nextItems: schedule }),
    // 复用空间时输入框还留着上一次的关键词，空词查询必须先清空再提交。
    await scenario("unfiltered", "", { panelOnLoad: true, active: true, inputValue: "课表", nextItems: defaults }),
    await scenario("empty", "不存在", { nextEmpty: () => "未找到相关服务" }),
    await scenario("no marker", "不存在", {}),
    await scenario("truncated", "课表", { nextItems: () => Array.from({ length: 60 }, (_, index) => "应用" + index) }),
    await scenario("keyword reset", "课表", { resetInput: true }),
    // 搜索提交后应用中心被重新渲染：关键词和搜索都丢了，必须重新提交。
    await scenario("remount", "课表", { remounts: 1, nextItems: schedule, remountItems: defaults }),
    // 空词时新输入框同样是空的，只有标记能说明眼前不是本次搜索的结果。
    await scenario("remount unfiltered", "", {
      panelOnLoad: true, active: true, remounts: 1, nextItems: defaults, remountItems: () => ["默认应用一"],
    }),
    // 搜索结果已经显示后才重新渲染，同样不能把旧列表当成结果。
    await scenario("late remount", "课表", {
      remounts: 1, remountDelay: 300, nextItems: schedule, remountItems: defaults,
    }, 3000),
    await scenario("remount forever", "课表", { remounts: 99, nextItems: schedule, remountItems: defaults }),
    // 提交搜索时文档正在被替换：evaluate 抛错不能在时限内直接判失败。
    await scenario("search throws once", "课表", { path: "/", nextItems: schedule, throwSearch: true }),
    // 重试之前会话已过期：必须报 login_required，而不是路由类的状态。
    await scenario("login while retrying", "课表", { resetInput: true, loginAfterSearch: true }),
    // 结果稳定之前页面转到了认证页：同样要报 login_required。
    await scenario("login while settling", "课表", { path: "/", nextItems: schedule, loginDuringSettle: true }),
    // 空词结果与提交前相同，且哨兵词竟然读到列表：搜索通道已失效，不能把默认列表当结果。
    await scenario("probe fails", "", {
      panelOnLoad: true, active: true, nextItems: defaults, probeItems: () => ["默认应用一"],
    }),
    await scenario("loading", "课表", { nextItems: schedule, stuckLoading: true }),
    await scenario("entry ambiguous", "课表", { entry: 2 }),
    await scenario("panel missing", "课表", { panelOnClick: false }),
    await scenario("inactive panel", "课表", { panelOnLoad: true, active: false, activeAfterClick: false }),
    await scenario("frame route", "课表", { framePath: "/other/index.html", panelPath: "/other/index.html" }),
    await scenario("frame origin", "课表", { frameOrigin: "https://i.seu.example.com" }),
    await scenario("route", "课表", { path: "/", gotoPath: "/login" }),
    await scenario("origin", "课表", { path: "/", gotoOrigin: "https://i.seu.example.com" }),
  ];
}
`
	output := runNodeScript(t, fixture+readPortalApps+"\nconsole.log(JSON.stringify(await scenarios()));\n", nil)
	var outcomes []struct {
		Name, State, Keyword string
		Services             []string
		Truncated            bool
		Clicks               []string
	}
	if err := json.Unmarshal(output, &outcomes); err != nil || len(outcomes) != 23 {
		t.Fatalf("browser script returned %q: %v", output, err)
	}
	var raw []map[string]any
	if err := json.Unmarshal(output, &raw); err != nil || len(raw) != len(outcomes) {
		t.Fatalf("browser script returned %q: %v", output, err)
	}
	byName := map[string]int{}
	for index, outcome := range outcomes {
		byName[outcome.Name] = index
	}
	search := outcomes[byName["search"]]
	if search.State != "ok" || search.Keyword != "课表" || !slices.Equal(search.Services, scheduleNames()) {
		t.Fatalf("search scenario: %+v", search)
	}
	if search.Truncated {
		t.Fatalf("search scenario must not be truncated: %+v", search)
	}
	// 只点开「应用中心」和搜索按钮，从不打开任何应用。
	if want := []string{`text="应用中心"`, "search:课表"}; !slices.Equal(search.Clicks, want) {
		t.Fatalf("search scenario clicks %v, want %v", search.Clicks, want)
	}
	// 应用中心已就绪时直接读，不再点入口。
	if ready := outcomes[byName["panel ready"]]; ready.State != "ok" ||
		!slices.Equal(ready.Clicks, []string{"search:课表"}) {
		t.Fatalf("panel ready scenario: %+v", ready)
	}
	// 空词必须重新提交并清空输入，不能读到上一次「课表」的结果。
	// 读到的列表与提交前相同时，用哨兵词确认搜索通道有效。
	if unfiltered := outcomes[byName["unfiltered"]]; unfiltered.State != "ok" || unfiltered.Keyword != "" ||
		!slices.Equal(unfiltered.Services, []string{"默认应用一", "默认应用二"}) ||
		!slices.Equal(unfiltered.Clicks, []string{"search:", "search:" + portalProbeKeyword}) {
		t.Fatalf("unfiltered scenario: %+v", unfiltered)
	}
	// 重新渲染后恰好再提交一次，读到的是本次搜索的结果而不是未搜索的默认列表。
	for _, name := range []string{"remount", "late remount"} {
		if got := outcomes[byName[name]]; got.State != "ok" || !slices.Equal(got.Services, scheduleNames()) ||
			!slices.Equal(got.Clicks, []string{`text="应用中心"`, "search:课表", "search:课表"}) {
			t.Fatalf("%s scenario: %+v", name, got)
		}
	}
	if got := outcomes[byName["remount unfiltered"]]; got.State != "ok" ||
		!slices.Equal(got.Services, []string{"默认应用一", "默认应用二"}) ||
		!slices.Equal(got.Clicks, []string{"search:", "search:", "search:" + portalProbeKeyword}) {
		t.Fatalf("remount unfiltered scenario: %+v", got)
	}
	// 提交时文档被替换：重试一次就成功，不能直接报失败。
	if got := outcomes[byName["search throws once"]]; got.State != "ok" ||
		!slices.Equal(got.Services, scheduleNames()) ||
		!slices.Equal(got.Clicks, []string{`text="应用中心"`, "search:课表"}) {
		t.Fatalf("search throws once scenario: %+v", got)
	}
	// 重试或等结果期间会话过期，都要报 login_required。
	for _, name := range []string{"login while retrying", "login while settling"} {
		if got := outcomes[byName[name]]; got.State != "login_required" || len(got.Services) != 0 {
			t.Fatalf("%s scenario: %+v", name, got)
		}
	}
	// 搜索通道失效时，宁可报不可核验，也不能把未搜索的默认列表当成结果。
	if got := outcomes[byName["probe fails"]]; got.State != "search_unverified" || len(got.Services) != 0 {
		t.Fatalf("probe fails scenario: %+v", got)
	}
	// 一直在重新渲染时不能把任何一次中间列表当成结果。
	if got := outcomes[byName["remount forever"]]; !slices.Contains([]string{"search_unverified", "panel_unverified"}, got.State) ||
		len(got.Services) != 0 {
		t.Fatalf("remount forever scenario: %+v", got)
	}
	if empty := outcomes[byName["empty"]]; empty.State != "empty" || len(empty.Services) != 0 || empty.Keyword != "不存在" {
		t.Fatalf("empty scenario: %+v", empty)
	}
	if truncated := outcomes[byName["truncated"]]; truncated.State != "ok" || !truncated.Truncated || len(truncated.Services) != 50 {
		t.Fatalf("truncated scenario: %+v", truncated)
	}
	failures := map[string]string{
		"no marker":       "empty_unverified",
		"keyword reset":   "keyword_unverified",
		"loading":         "stale_unverified",
		"entry ambiguous": "entry_unverified",
		"panel missing":   "panel_unverified",
		"inactive panel":  "panel_unverified",
		"frame route":     "entry_unverified",
		"frame origin":    "entry_unverified",
		"route":           "route_unverified",
		"origin":          "origin_unverified",
	}
	for name, state := range failures {
		index, known := byName[name]
		if !known {
			t.Fatalf("missing scenario %q", name)
		}
		if got := outcomes[index]; got.State != state {
			t.Fatalf("%s scenario: %+v, want %s", name, got, state)
		}
		// 失败分支只回状态和诊断计数：不带页面地址，也不带页面文本。
		for key, value := range raw[index] {
			if slices.Contains([]string{"name", "keyword", "state", "clicks"}, key) {
				continue
			}
			if _, isNumber := value.(float64); !isNumber {
				t.Fatalf("%s scenario leaked %q = %v", name, key, value)
			}
		}
	}
}

func scheduleNames() []string {
	return []string{"本研课表", "全校课表查询", "我的课表", "研究生本研课表", "研究生课表"}
}
