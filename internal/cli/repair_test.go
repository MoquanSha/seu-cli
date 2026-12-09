package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// 合成页面：一个状态机模拟报修入口的路由、标签栏、限流弹窗和统一认证跳转。
// 状态由测试通过占位符注入，脚本本身不改动。
const repairFixture = `
const input = { space: @@SPACE@@, resume: @@RESUME@@, url: "https://jsjb.seu.edu.cn/h5/", draft: null };
const logged = [];
const realLog = console.log;
console.log = (...args) => { logged.push(args.join(" ")); };
let location = null;
let document = null;
const clicks = [];
const created = [];
let handedOff = 0;
let state = @@INITIAL@@;
const planQueue = @@QUEUE@@;
const planClicks = @@CLICKS@@;
const planSpaces = @@SPACES@@;
const planTabs = @@TABS@@;
const planPages = @@PAGES@@;
const node = text => ({ textContent: text, getClientRects: () => [1] });
function sync() {
  const origin = state.origin;
  const path = state.path ?? "/";
  const search = state.search ?? "";
  location = {
    origin,
    hostname: origin.includes("://") ? new URL(origin).hostname : "",
    pathname: path, search, hash: "",
    get href() { return origin + path + search; },
  };
  document = {
    readyState: state.readyState ?? "complete",
    querySelectorAll: selector => {
      if (selector === ".tabTitle") return state.home ? [node("总务报修")] : [];
      if (selector === ".uni-modal") return state.limited ? [node("操作的太频繁")] : [];
      if (selector === 'input:not([type="hidden"])') {
        return (state.inputs ?? []).map(type => ({ type, getClientRects: () => [1] }));
      }
      return [];
    },
  };
}
const page = {
  visited: [],
  async goto(url) { this.visited.push(url); state = @@GOTO_STATE@@; },
  async evaluate(fn, arg) {
    // 浏览器自己往前走：队列里的状态按顺序生效。
    if (planQueue.length) state = planQueue.shift();
    sync();
    return fn(arg);
  },
  async click(selector) {
    clicks.push(selector);
    const next = planClicks[selector];
    if (next) state = next;
  },
  async waitForFunction(fn, arg) {
    sync();
    if (!fn(arg)) throw new Error("TimeoutError");
  },
  async waitForSelector() { return null; },
};
function makeTask(id) {
  return {
    spaceId: id,
    async tabs() { return planTabs; },
    async pages() { return planPages; },
    page() { return page; },
    async adopt() { return page; },
    async handOff() { handedOff++; },
  };
}
async function listTaskSpaces() { return planSpaces; }
async function taskSpace(name) {
  created.push(String(name));
  return makeTask(typeof name === "number" ? name : 9);
}
async function takeOverTaskSpace(id) { return makeTask(id); }
async function claimTaskSpace(id) { return makeTask(id); }
`

const repairProbe = `
console.log = realLog;
console.log(JSON.stringify({ logged, clicks, created, handedOff, visited: page.visited }));
`

// 页面状态：全部为合成数据。
const (
	repairHome         = `{ origin: "https://jsjb.seu.edu.cn", path: "/h5/", home: true }`
	repairConversation = `{ origin: "https://jsjb.seu.edu.cn", path: "/h5/pages/conversation/Conversation", search: "?subjectType=zwc" }`
	repairForm         = `{ origin: "https://jsjb.seu.edu.cn", path: "/h5/pages/repair/addRepair/AddRepair", search: "?subjectType=zwc" }`
	repairLimited      = `{ origin: "https://jsjb.seu.edu.cn", path: "/h5/pages/conversation/Conversation", search: "?subjectType=zwc", limited: true }`
	repairTicket       = `{ origin: "https://jsjb.seu.edu.cn", path: "/h5/pages/login/LoginSso", search: "?ticket=ST-test" }`
	authPassing        = `{ origin: "https://auth.seu.edu.cn", path: "/dist/" }`
	authForm           = `{ origin: "https://auth.seu.edu.cn", path: "/dist/", inputs: ["text", "password"] }`
	idsPassing         = `{ origin: "https://ids.seu.edu.cn", path: "/dist/" }`
	idsForm            = `{ origin: "https://ids.seu.edu.cn", path: "/dist/", inputs: ["text", "password"] }`
)

const repairClicks = `{
  'text="总务报修"': ` + repairConversation + `,
  'css=.sendType > uni-view:text-is("工单报修")': ` + repairForm + `,
}`

type repairOutcome struct {
	Result    object
	Progress  object
	Clicks    []string
	Created   []string
	HandedOff float64
	Visited   []string
}

func repairScript(t *testing.T, plan map[string]string) repairOutcome {
	t.Helper()
	replacer := strings.NewReplacer(
		"@@SPACE@@", plan["space"], "@@RESUME@@", plan["resume"], "@@SPACES@@", plan["spaces"],
		"@@TABS@@", plan["tabs"], "@@PAGES@@", plan["pages"], "@@INITIAL@@", plan["initial"],
		"@@GOTO_STATE@@", plan["goto"], "@@QUEUE@@", plan["queue"], "@@CLICKS@@", plan["clicks"],
	)
	output := runNodeScript(t, replacer.Replace(repairFixture)+plan["form_fixture"]+campusBrowser+openRepair+repairProbe, nil)
	var probe struct {
		Logged    []string
		Clicks    []string
		Created   []string
		HandedOff float64
		Visited   []string
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &probe); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	outcome := repairOutcome{Clicks: probe.Clicks, Created: probe.Created, HandedOff: probe.HandedOff, Visited: probe.Visited}
	for _, line := range probe.Logged {
		switch {
		case strings.HasPrefix(line, "SEU_CLI_RESULT "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "SEU_CLI_RESULT ")), &outcome.Result); err != nil {
				t.Fatalf("decode result %q: %v", line, err)
			}
		case strings.HasPrefix(line, "SEU_CLI_PROGRESS "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "SEU_CLI_PROGRESS ")), &outcome.Progress); err != nil {
				t.Fatalf("decode progress %q: %v", line, err)
			}
		default:
			t.Fatalf("unexpected script output %q", line)
		}
	}
	return outcome
}

func repairPlan(over map[string]string) map[string]string {
	plan := map[string]string{
		"space":   "null",
		"resume":  "false",
		"spaces":  "[]",
		"tabs":    `[{ url: "chrome://newtab/", label: "t1" }]`,
		"pages":   `[{ label: "p1" }]`,
		"initial": repairHome,
		"goto":    repairHome,
		"queue":   "[]",
		"clicks":  repairClicks,
	}
	for key, value := range over {
		plan[key] = value
	}
	return plan
}

const repairExistingSpace = `[{ id: 5, name: "东南大学报修", ownership: "agent" }]`

var repairFormClicks = []string{`text="总务报修"`, `css=.sendType > uni-view:text-is("工单报修")`}

func TestRepairPrepareFillsWithoutSubmitting(t *testing.T) {
	outcome := repairScript(t, repairPlan(map[string]string{
		"form_fixture": `
input.draft = { campus: "测试校区", category: "测试类", building: "测试楼", room: "101", description: "测试描述" };
const formValues = { ...input.draft, room: "", description: "", photo_required: true };
const evaluateRoute = page.evaluate.bind(page);
page.evaluate = async (fn, args) => {
  if (args?.label === "设施地点" || args?.label === "诉求描述") return [0];
  if (String(fn).includes(".uni-forms-item__content")) return { ...formValues };
  return evaluateRoute(fn, args);
};
page.fill = async (selector, value) => {
  if (selector === "css=input.uni-input-input >> nth=0") formValues.room = value;
  else if (selector === "css=textarea.uni-textarea-textarea >> nth=0") formValues.description = value;
  else throw new Error("unexpected input");
};
`,
	}))
	if outcome.Result["state"] != "prepared" || outcome.Result["submitted"] != false ||
		!slices.Equal(outcome.Clicks, repairFormClicks) {
		t.Fatal(outcome)
	}
	fields := outcome.Result["fields"].(map[string]any)
	if fields["room"] != "101" || fields["description"] != "测试描述" {
		t.Fatal(fields)
	}
}

// 新建空间的初始标签是 chrome://newtab/ 而不是 about:blank，必须照样能打开表单。
func TestRepairOpensFormFromFreshSpace(t *testing.T) {
	outcome := repairScript(t, repairPlan(nil))
	if outcome.Result["state"] != "form_ready" || outcome.Result["space"] != float64(9) {
		t.Fatalf("fresh space must reach the form: %+v", outcome.Result)
	}
	if !slices.Equal(outcome.Clicks, repairFormClicks) || len(outcome.Visited) != 1 || outcome.HandedOff != 0 {
		t.Fatalf("unexpected steps: %+v", outcome)
	}
	if !slices.Equal(outcome.Created, []string{"东南大学报修"}) {
		t.Fatalf("a fresh space must be created by name: %+v", outcome.Created)
	}
	if outcome.Progress["new_space"] != true || outcome.Progress["space"] != float64(9) {
		t.Fatalf("a new space must be announced for cleanup: %+v", outcome.Progress)
	}
}

// 统一认证会话有效时，首次访问自己走完跳转，不能误报需要登录。
func TestRepairWaitsOutSignOnPassthrough(t *testing.T) {
	for name, state := range map[string]string{"auth host": authPassing, "ids host": idsPassing} {
		t.Run(name, func(t *testing.T) {
			outcome := repairScript(t, repairPlan(map[string]string{
				"goto":  state,
				"queue": "[" + repairTicket + ", " + repairHome + "]",
			}))
			if outcome.Result["state"] != "form_ready" || outcome.HandedOff != 0 {
				t.Fatalf("passthrough must not be reported as a login: %+v", outcome)
			}
			if !slices.Equal(outcome.Clicks, repairFormClicks) {
				t.Fatalf("unexpected steps: %+v", outcome.Clicks)
			}
		})
	}
}

// 停在登录页才交给用户；三个认证域名一视同仁。
func TestRepairHandsOffOnlyOnARealLoginPage(t *testing.T) {
	for name, state := range map[string]string{"auth host": authForm, "ids host": idsForm} {
		t.Run(name, func(t *testing.T) {
			outcome := repairScript(t, repairPlan(map[string]string{"goto": state}))
			if outcome.Result["state"] != "login_required" || outcome.HandedOff != 1 {
				t.Fatalf("a login form must be handed to the user: %+v", outcome)
			}
			if len(outcome.Clicks) != 0 {
				t.Fatalf("nothing may be clicked on a login page: %+v", outcome.Clicks)
			}
		})
	}
}

// 复用已有空间的服务标签页：不再跳转，也不新建空间。
func TestRepairReusesServiceTab(t *testing.T) {
	outcome := repairScript(t, repairPlan(map[string]string{
		"spaces": repairExistingSpace,
		"tabs":   `[{ url: "https://jsjb.seu.edu.cn/h5/", label: "t1" }]`,
		"goto":   "null",
	}))
	if outcome.Result["state"] != "form_ready" || outcome.Result["space"] != float64(5) {
		t.Fatalf("existing service tab must reach the form: %+v", outcome.Result)
	}
	if len(outcome.Visited) != 0 || outcome.Progress["new_space"] != false ||
		!slices.Equal(outcome.Created, []string{"5"}) {
		t.Fatalf("an existing space must not be navigated or recreated: %+v", outcome)
	}
}

func TestRepairTabAndSpaceGuards(t *testing.T) {
	for _, test := range []struct {
		name  string
		plan  map[string]string
		state string
	}{
		{"two service tabs", map[string]string{
			"spaces": repairExistingSpace,
			"tabs":   `[{ url: "https://jsjb.seu.edu.cn/h5/", label: "a" }, { url: "https://auth.seu.edu.cn/dist/", label: "b" }]`,
		}, "portal_tab_ambiguous"},
		{"unrelated tab in an existing space", map[string]string{
			"spaces": repairExistingSpace,
			"tabs":   `[{ url: "https://www.seu.edu.cn/", label: "a" }]`,
		}, "portal_tab_ambiguous"},
		{"two pages in a new space", map[string]string{
			"pages": `[{ label: "p1" }, { label: "p2" }]`,
		}, "portal_tab_ambiguous"},
		{"user owned space", map[string]string{
			"spaces": `[{ id: 5, name: "东南大学报修", ownership: "user" }]`,
		}, "resume_required"},
		{"handed off space", map[string]string{
			"spaces": `[{ id: 5, name: "东南大学报修", ownership: "agentDelegatedToUser" }]`,
		}, "login_pending"},
		{"another space name", map[string]string{
			"spaces": `[{ id: 5, name: "别的空间", ownership: "agent" }]`,
			"space":  "5",
		}, "wrong_space"},
		{"missing space", map[string]string{"space": "5"}, "space_missing"},
		{"rate limited", map[string]string{
			"spaces":  repairExistingSpace,
			"tabs":    `[{ url: "https://jsjb.seu.edu.cn/h5/", label: "t1" }]`,
			"initial": repairLimited,
			"goto":    "null",
		}, "rate_limited"},
	} {
		t.Run(test.name, func(t *testing.T) {
			outcome := repairScript(t, repairPlan(test.plan))
			if outcome.Result["state"] != test.state {
				t.Fatalf("want %q, got %+v", test.state, outcome.Result)
			}
			if outcome.HandedOff != 0 && test.state != "login_required" {
				t.Fatalf("only a login page may be handed off: %+v", outcome)
			}
		})
	}
}
