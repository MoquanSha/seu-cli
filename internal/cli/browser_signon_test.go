package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// Synthetic pages only: each step is what one look at the page finds.
const signOnFixture = `
const input = { space: null, resume: false, ...SIGNON_OVERRIDE };
let location = null;
let document = null;
const auth = { host: "auth.seu.edu.cn", path: "/dist/" };
const form = { host: "auth.seu.edu.cn", path: "/dist/", inputs: ["text", "password"] };
// 统一认证的三个域名都要认：任何一个上停住都是登录页，任何一个上的路过都不算。
const newIds = { host: "newids.seu.edu.cn", path: "/cas/login" };
const newIdsForm = { host: "newids.seu.edu.cn", path: "/cas/login", inputs: ["text", "password"] };
const ids = { host: "ids.seu.edu.cn", path: "/authserver/login" };
const idsForm = { host: "ids.seu.edu.cn", path: "/authserver/login", inputs: ["text"] };
const idsHidden = { host: "ids.seu.edu.cn", path: "/authserver/login", inputs: [{ type: "hidden" }] };
// 隐藏域：认证页上很常见（CSRF 之类），不能算作需要用户输入的登录表单。
const hiddenField = { host: "auth.seu.edu.cn", path: "/dist/", inputs: [{ type: "hidden" }] };
// 存在但没有渲染出来的输入框，同样不算登录表单。
const unrendered = { host: "auth.seu.edu.cn", path: "/dist/", inputs: [{ type: "text", hidden: true }] };
// 文档还没加载完的认证页：还在准备跳转，不能当作停住。
const loading = { host: "auth.seu.edu.cn", path: "/dist/", readyState: "loading" };
const landing = { host: "todo.seu.edu.cn", path: "/h5/pages/login/LoginSso", search: "?ticket=ST-test" };
const target = { host: "todo.seu.edu.cn", path: "/h5/pages/my/TodoList" };
const unreadable = null;
function inputsOf(specs) {
  return (specs ?? []).map(item => {
    const spec = typeof item === "string" ? { type: item } : item;
    return { type: spec.type, getClientRects: () => (spec.type === "hidden" || spec.hidden ? [] : [1]) };
  });
}
// 一个合成文档：顶层输入框加内嵌 iframe。iframe 可以是同源（读得到）、
// 跨源（contentDocument 为 null）或一读就抛错，三种都不能让判定崩掉。
function docOf(step) {
  const inputs = inputsOf(step.inputs);
  const frames = (step.frames ?? []).map(frame => {
    if (frame.throws) return { get contentDocument() { throw new Error("blocked a frame from a different origin"); } };
    if (frame.crossOrigin) return { contentDocument: null };
    return { contentDocument: docOf(frame) };
  });
  return {
    readyState: step.readyState ?? "complete",
    querySelectorAll: selector => selector === 'input:not([type="hidden"])'
      ? inputs.filter(input => input.type !== "hidden")
      : selector === "iframe" ? frames : [],
  };
}
function pageOf(steps) {
  const page = {
    looks: 0,
    visited: [],
    async goto(url) { this.visited.push(url); },
    async evaluate(fn, arg) {
      const step = steps[Math.min(this.looks, steps.length - 1)];
      this.looks++;
      if (!step) throw new Error("document replaced");
      const path = step.path ?? "/";
      const search = step.search ?? "";
      const hash = step.hash ?? "";
      location = {
        hostname: step.host, pathname: path, search, hash,
        get href() { return "https://" + step.host + path + search + hash; },
      };
      document = docOf(step);
      return fn(arg);
    },
  };
  return page;
}
`

func signOnScript(t *testing.T, scenario string) object {
	t.Helper()
	return signOnScriptWith(t, "{}", scenario)
}

// signOn 是要写进 input.signon 的覆盖项（JSON 文本），缺省不覆盖。
func signOnScriptWith(t *testing.T, signOn string, scenario string) object {
	t.Helper()
	output := runNodeScript(t, strings.Replace(signOnFixture, "SIGNON_OVERRIDE", signOn, 1)+campusBrowser+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

// With a live campus session a sub-site's first visit passes through the
// sign-on host and a ticket landing page by itself. Only a sign-on page that
// stays put, or one that already shows a rendered form, needs the user.
func TestSignOnPassthroughIsNotLogin(t *testing.T) {
	const probe = `
const page = pageOf(STEPS);
const login = await atLogin(page, TIMEOUT);
console.log(JSON.stringify({ login, looks: page.looks }));
`
	for _, test := range []struct {
		name    string
		steps   string
		timeout string
		login   bool
		looks   float64
	}{
		{"ordinary page", `[target]`, "1000", false, 1},
		{"login form", `[form]`, "1000", true, 1},
		{"newids login form", `[newIdsForm]`, "1000", true, 1},
		// idsForm 只有非密码输入框：验证码、搜索框这类页面可能是中转，
		// 现在先等地址停住再下结论（结论不变，仍是登录页）。
		{"ids login form", `[idsForm]`, "1000", true, 0},
		// 本校页面上的密码框可能是页内二次认证弹窗，SSO 会自己清掉，
		// 现在先等地址停住再下结论（结论不变，仍是登录页）。
		{"password box on a campus page", `[{ host: "ehall.seu.edu.cn", inputs: ["password"] }]`, "1000", true, 0},
		{"password box elsewhere", `[{ host: "example.com", inputs: ["password"] }]`, "1000", false, 1},
		{"passes through by itself", `[auth, auth, landing, target]`, "1000", false, 4},
		{"passes through newids then ids", `[newIds, ids, landing, target]`, "1000", false, 4},
		{"ids hidden field while passing through", `[idsHidden, landing, target]`, "1000", false, 3},
		{"document replaced on the way", `[auth, unreadable, landing, target]`, "1000", false, 4},
		{"form appears after a moment", `[auth, form]`, "1000", true, 2},
		{"unreadable page", `[unreadable]`, "1000", false, 1},
		// 隐藏域和未渲染的输入框都不能被当成登录表单：必须先等跳转。
		{"hidden field while passing through", `[hiddenField, landing, target]`, "1000", false, 3},
		{"unrendered input while passing through", `[unrendered, landing, target]`, "1000", false, 3},
		// 文档还没加载完的认证页还在准备跳转，不能因为地址没变就判成登录页。
		{"still loading while passing through", `[loading, loading, landing, target]`, "1000", false, 4},
		// 跳转慢到超过时限时，按最后看到的状态如实报告。
		{"slow passthrough", `[auth, auth, auth, auth, auth, auth, auth, auth, auth, auth, auth, auth]`, "300", true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.ReplaceAll(probe, "STEPS", test.steps)
			scenario = strings.ReplaceAll(scenario, "TIMEOUT", test.timeout)
			reply := signOnScript(t, scenario)
			if reply["login"] != test.login {
				t.Fatalf("want login %v, got %v", test.login, reply)
			}
			if test.looks > 0 && reply["looks"] != test.looks {
				t.Fatalf("want %v looks, got %v", test.looks, reply)
			}
			if test.looks == 0 && reply["looks"].(float64) < 3 {
				t.Fatalf("want the passthrough to be waited out, got %v", reply)
			}
		})
	}
	// A sign-on page that never moves on is a login page even without a form
	// (a QR code, for example); a ticket that never clears is not. Neither may
	// be decided on the first look. Every sign-on domain must behave the same.
	for name, want := range map[string]bool{
		`[auth]`: true, `[newIds]`: true, `[ids]`: true, `[landing]`: false,
	} {
		reply := signOnScript(t, strings.ReplaceAll(strings.ReplaceAll(probe, "STEPS", name), "TIMEOUT", "400"))
		if reply["login"] != want || reply["looks"].(float64) < 3 {
			t.Fatalf("%s: want login %v after waiting, got %v", name, want, reply)
		}
	}
}

// goto can resolve while the page is still on the sign-on host, so open only
// returns once the passthrough has finished, and says whether it ended on a
// login page.
func TestOpenWaitsForSignOnPassthrough(t *testing.T) {
	reply := signOnScript(t, `
const page = pageOf([auth, landing, target]);
const login = await open(page, "https://todo.seu.edu.cn/h5/pages/my/TodoList");
console.log(JSON.stringify({ login, host: location.hostname, search: location.search, visited: page.visited }));
`)
	visited, _ := reply["visited"].([]any)
	if reply["login"] != false || reply["host"] != "todo.seu.edu.cn" || reply["search"] != "" || len(visited) != 1 {
		t.Fatalf("open returned before the passthrough finished: %v", reply)
	}

	stuck := signOnScript(t, `
const page = pageOf([form]);
const login = await open(page, "https://todo.seu.edu.cn/h5/pages/my/TodoList");
console.log(JSON.stringify({ login }));
`)
	if stuck["login"] != true {
		t.Fatalf("open must report a login page it stopped on: %v", stuck)
	}
}

// 三个时限必须能由 input.signon 覆盖，缺省值保持历史行为；脏值回落到缺省，
// 不能因为一个 null 或负数把等待变成死循环或误判。
func TestSignOnTimingOverrides(t *testing.T) {
	const probe = `console.log(JSON.stringify({ timeout: signOnTimeout, settle: signOnSettle, poll: signOnPoll }));`
	defaults := object{"timeout": float64(15000), "settle": float64(3000), "poll": float64(100)}
	for _, test := range []struct {
		name   string
		signOn string
		want   object
	}{
		{"no override", `{}`, defaults},
		{"one field", `{"signon":{"settle":5000}}`,
			object{"timeout": float64(15000), "settle": float64(5000), "poll": float64(100)}},
		{"every field", `{"signon":{"timeout":20000,"settle":5000,"poll":250}}`,
			object{"timeout": float64(20000), "settle": float64(5000), "poll": float64(250)}},
		{"numeric strings", `{"signon":{"timeout":"2500","settle":"750","poll":"25"}}`,
			object{"timeout": float64(2500), "settle": float64(750), "poll": float64(25)}},
		{"junk falls back", `{"signon":{"timeout":null,"settle":"abc","poll":-5}}`, defaults},
		{"unknown fields are ignored", `{"signon":{"timeout":800,"hosts":["example.com"]}}`,
			object{"timeout": float64(800), "settle": float64(3000), "poll": float64(100)}},
		{"signon is not an object", `{"signon":null}`, defaults},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := signOnScriptWith(t, test.signOn, probe)
			for _, key := range []string{"timeout", "settle", "poll"} {
				if reply[key] != test.want[key] {
					t.Fatalf("%s = %v, want %v", key, reply[key], test.want[key])
				}
			}
		})
	}
}

// 覆盖项要真的改变判定：settle 决定「停住多久才算停」，timeout 决定「最多等多久」。
func TestSignOnTimingDrivesAtLogin(t *testing.T) {
	const probe = `
const page = pageOf(STEPS);
const started = Date.now();
const login = await atLogin(page);
console.log(JSON.stringify({ login, looks: page.looks, waited: Date.now() - started }));
`
	for _, test := range []struct {
		name      string
		signOn    string
		steps     string
		login     bool
		looks     float64
		minLook   float64
		maxWaited float64
	}{
		// settle=0：地址只要有一轮没变就算停住，不必等满缺省的 3 秒。
		{"settle zero stops at once", `{"signon":{"timeout":2000,"settle":0}}`, `[auth]`, true, 2, 0, 0},
		// 缺省 settle：同样的一页永远等不到「停住」，只能等到超时如实报告。
		{"default settle waits out the timeout", `{"signon":{"timeout":300}}`, `[auth]`, true, 0, 3, 0},
		// timeout 覆盖后 atLogin 不带参数也按覆盖值收手，而不是缺省的 15 秒。
		{"timeout override ends the wait", `{"signon":{"timeout":200,"poll":50}}`, `[auth]`, true, 0, 2, 5000},
		// poll 只影响轮询节奏，不改变结论。
		{"poll override keeps the passthrough", `{"signon":{"timeout":2000,"poll":0}}`, `[auth, landing, target]`, false, 3, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.ReplaceAll(probe, "STEPS", test.steps)
			reply := signOnScriptWith(t, test.signOn, scenario)
			looks, _ := reply["looks"].(float64)
			waited, _ := reply["waited"].(float64)
			if reply["login"] != test.login {
				t.Fatalf("want login %v, got %v", test.login, reply)
			}
			if test.looks > 0 && looks != test.looks {
				t.Fatalf("want %v looks, got %v", test.looks, reply)
			}
			if test.minLook > 0 && looks < test.minLook {
				t.Fatalf("want at least %v looks, got %v", test.minLook, reply)
			}
			if test.maxWaited > 0 && waited > test.maxWaited {
				t.Fatalf("waited %vms, want at most %vms: %v", waited, test.maxWaited, reply)
			}
		})
	}
}
