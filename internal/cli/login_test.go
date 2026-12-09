package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------------------------
// 假驱动：记录每次调用喂给 ego-browser 的输入，并回放指定的 SEU_CLI_RESULT。
// ---------------------------------------------------------------------------------------------

func stubLoginBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installStub(t, bin, "ego-browser", stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Default:    stubRule{RawLineEnv: "SEU_CLI_TEST_BROWSER_REPLY"},
	})
	t.Setenv("SEU_CLI_TEST_BROWSER_REPLY", reply)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(keychainServiceEnvVar, "")
	return calls
}

func readBrowserInputs(t *testing.T, calls string) []object {
	t.Helper()
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("browser was never called: %v", err)
	}
	inputs := []object{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		encoded, ok := strings.CutPrefix(line, "const input = ")
		if !ok {
			t.Fatalf("unexpected browser input line %q", line)
		}
		encoded = strings.TrimSuffix(encoded, ";")
		var input object
		if err := json.Unmarshal([]byte(encoded), &input); err != nil {
			t.Fatalf("decode browser input %q: %v", line, err)
		}
		inputs = append(inputs, input)
	}
	return inputs
}

// 口令绝不进命令行参数：输入里只允许出现条目名，不允许出现任何凭据字段。
func assertNoCredentialInInput(t *testing.T, raw string) {
	t.Helper()
	for _, forbidden := range []string{"password", "passwd", "secret", "credential", "口令", "密码"} {
		if strings.Contains(strings.ToLower(raw), forbidden) {
			t.Fatalf("browser input leaks %q: %s", forbidden, raw)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// schema 与用法
// ---------------------------------------------------------------------------------------------

func TestLoginSchema(t *testing.T) {
	for _, command := range []struct {
		path           string
		authentication string
		effect         string
		flags          map[string]string
	}{
		{path: "login", authentication: "none", effect: "start_browser_session",
			flags: map[string]string{"auto": "boolean", "service": "string", "space": "integer", "resume": "boolean", "wait": "boolean"}},
		{path: "session", authentication: "none", effect: "read",
			flags: map[string]string{"space": "integer"}},
		{path: "logout", authentication: "none", effect: "end_browser_session",
			flags: map[string]string{"space": "integer", "force": "boolean"}},
	} {
		t.Run(command.path, func(t *testing.T) {
			schema := readResult(t, 0, "schema", command.path)
			if schema["state"] != "ok" || schema["authentication"] != command.authentication ||
				schema["effect"] != command.effect || schema["effect"] == "read" && command.path != "session" {
				t.Fatalf("unexpected schema: %#v", schema)
			}
			flags := map[string]object{}
			for _, parameter := range schema["parameters"].([]any) {
				flag := object(parameter.(map[string]any))
				flags[flag["name"].(string)] = flag
			}
			if len(flags) != len(command.flags) {
				t.Fatalf("unexpected flags: %#v", flags)
			}
			for name, kind := range command.flags {
				if flags[name] == nil || flags[name]["type"] != kind {
					t.Fatalf("flag %s: %#v", name, flags)
				}
			}
			if flags["space"]["default"] != nil {
				t.Fatalf("--space must default to nil: %#v", flags["space"])
			}
		})
	}

	listed := map[string]bool{}
	for _, entry := range readResult(t, 0, "schema")["commands"].([]any) {
		listed[object(entry.(map[string]any))["command"].([]any)[0].(string)] = true
	}
	for _, name := range []string{"login", "session", "logout", "doctor"} {
		if !listed[name] {
			t.Fatalf("%s missing from the root schema: %v", name, listed)
		}
	}
}

func TestLoginUsageErrors(t *testing.T) {
	for _, test := range []struct {
		name        string
		args        []string
		diagnostics []string
	}{
		{"login resume without space", []string{"login", "--resume"}, []string{"--resume", "--space"}},
		{"login zero space", []string{"login", "--space", "0"}, []string{"--space", "正整数"}},
		{"login negative space", []string{"login", "--space=-1"}, []string{"--space", "正整数"}},
		{"login blank service", []string{"login", "--auto", "--service", "   "}, []string{"--service"}},
		{"login service with space", []string{"login", "--auto", "--service", "a b"}, []string{"--service"}},
		{"session zero space", []string{"session", "--space", "0"}, []string{"--space", "正整数"}},
		{"session negative space", []string{"session", "--space=-2"}, []string{"--space", "正整数"}},
		{"logout zero space", []string{"logout", "--space", "0"}, []string{"--space", "正整数"}},
		{"logout negative space", []string{"logout", "--space=-3"}, []string{"--space", "正整数"}},
		{"login extra argument", []string{"login", "extra"}, []string{"unknown command"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubLoginBrowser(t, "")
			code, output, stderr := invoke(test.args...)
			if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected no browser call, stat %q returned %v", calls, err)
			}
			if code != 2 || output != "" {
				t.Fatalf("expected usage error, got status %d, stdout %q, stderr %q", code, output, stderr)
			}
			for _, diagnostic := range test.diagnostics {
				if !strings.Contains(stderr, diagnostic) {
					t.Fatalf("expected stderr to mention %q, got %q", diagnostic, stderr)
				}
			}
		})
	}
}

func TestLoginBrowserInput(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want object
	}{
		{"login", []string{"login"}, object{
			"action": "login", "name": loginSpaceName, "resume": false, "space": nil}},
		{"login resume", []string{"login", "--space", "8", "--resume"}, object{
			"action": "login", "name": loginSpaceName, "resume": true, "space": float64(8)}},
		{"auto", []string{"login", "--auto"}, object{
			"action": "auto", "name": loginSpaceName, "resume": false, "space": nil, "service": "seu-sso"}},
		{"auto with entry", []string{"login", "--auto", "--service", "campus-entry"}, object{
			"action": "auto", "name": loginSpaceName, "resume": false, "space": nil, "service": "campus-entry"}},
		{"session", []string{"session"}, object{
			"action": "session", "name": loginSpaceName, "space": nil}},
		{"session with space", []string{"session", "--space", "8"}, object{
			"action": "session", "name": loginSpaceName, "space": float64(8)}},
		{"logout", []string{"logout"}, object{
			"action": "logout", "force": false, "name": loginSpaceName, "space": nil}},
		{"logout with space and force", []string{"logout", "--space", "8", "--force"}, object{
			"action": "logout", "force": true, "name": loginSpaceName, "space": float64(8)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubLoginBrowser(t, `SEU_CLI_RESULT {"state":"ok"}`)
			if reply := readResult(t, 0, test.args...); reply["state"] != "ok" {
				t.Fatal(reply)
			}
			raw, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			assertNoCredentialInInput(t, string(raw))
			inputs := readBrowserInputs(t, calls)
			if len(inputs) != 1 {
				t.Fatalf("expected exactly one browser call, got %d", len(inputs))
			}
			if !reflect.DeepEqual(inputs[0], test.want) {
				t.Fatalf("browser input = %#v, want %#v", inputs[0], test.want)
			}
		})
	}
}

func TestLoginKeychainServiceFromEnvironment(t *testing.T) {
	calls := stubLoginBrowser(t, `SEU_CLI_RESULT {"state":"ok"}`)
	t.Setenv(keychainServiceEnvVar, "  env-entry  ")
	readResult(t, 0, "login", "--auto")
	inputs := readBrowserInputs(t, calls)
	if len(inputs) != 1 || inputs[0]["service"] != "env-entry" {
		t.Fatalf("environment default ignored: %#v", inputs)
	}
}

// 只有 ok 才算成功：任何一个失败状态都要如实回放，并且退出码非 0。
func TestLoginStatesAreExplicit(t *testing.T) {
	states := []string{
		"ok", "login_pending", "resume_required", "space_unavailable", "no_page",
		"credential_missing", "credential_unreadable", "captcha_required", "bad_credentials",
		"login_failed", "login_error", "session_error", "logout_error", "no_space",
		"space_user_owned", "browser_timeout", "browser_error",
	}
	// 每个状态都跑一遍 login；其余命令各取几个有代表性的状态，省掉无意义的进程开销。
	for _, state := range states {
		t.Run("login/"+state, func(t *testing.T) {
			assertStatePassThrough(t, []string{"login"}, state)
		})
	}
	for _, command := range [][]string{{"login", "--auto"}, {"session"}, {"logout"}} {
		for _, state := range []string{"ok", "login_pending", "space_unavailable", "browser_timeout"} {
			t.Run(strings.Join(command, " ")+"/"+state, func(t *testing.T) {
				assertStatePassThrough(t, command, state)
			})
		}
	}

	t.Run("driver without a result", func(t *testing.T) {
		installBrowserHook(t, stubSpec{})
		if reply := readResult(t, 1, "login"); reply["state"] != "browser_error" {
			t.Fatal(reply)
		}
	})
}

func assertStatePassThrough(t *testing.T, command []string, state string) {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "browser-input")
	installBrowserHook(t, stubSpec{RecordFile: calls, Append: true, Default: stubRule{Reply: `{"state":"` + state + `","space":8}`}})
	want := 1
	if state == "ok" {
		want = 0
	}
	reply := readResult(t, want, command...)
	if reply["state"] != state {
		t.Fatalf("state = %v, want %s", reply["state"], state)
	}
	// 登录成功的空间要留给后续命令：绝不额外发一次收尾调用。
	if inputs := readBrowserInputs(t, calls); len(inputs) != 1 {
		t.Fatalf("expected exactly one browser call, got %d", len(inputs))
	}
}

func TestDoctorCampusSession(t *testing.T) {
	const sessionOK = `SEU_CLI_RESULT {"state":"ok","space":8,"where":{"host":"i.seu.edu.cn","url":"https://i.seu.edu.cn/"}}`
	for _, test := range []struct {
		name      string
		noBrowser bool
		reply     string
		want      object
	}{
		{name: "usable", reply: sessionOK, want: object{
			"state": "ok", "space": float64(8),
			"where": map[string]any{"host": "i.seu.edu.cn", "url": "https://i.seu.edu.cn/"}}},
		{name: "login required", reply: `SEU_CLI_RESULT {"state":"login_required","space":8}`, want: object{
			"state": "login_required", "space": float64(8)}},
		{name: "no space", reply: `SEU_CLI_RESULT {"state":"no_space"}`, want: object{"state": "no_space"}},
		{name: "no browser", noBrowser: true, want: object{
			"state": "skipped", "reason": "ego_browser_not_found"}},
		{name: "driver without a result", reply: "driver diagnostic", want: object{"state": "browser_error"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			bin := t.TempDir()
			calls := filepath.Join(bin, "browser-input")
			t.Setenv("SEU_CLI_TEST_BROWSER_INPUT", calls)
			t.Setenv("SEU_CLI_TEST_BROWSER_REPLY", test.reply)
			t.Setenv("PATH", bin)
			findBrowser := func() (string, error) { return "", errors.New("没有找到 ego-browser。") }
			if !test.noBrowser {
				installStub(t, bin, "ego-browser", stubSpec{
					Kind:       "browser",
					RecordFile: calls,
					Append:     true,
					Default:    stubRule{RawLineEnv: "SEU_CLI_TEST_BROWSER_REPLY"},
				})
				findBrowser = func() (string, error) { return exec.LookPath("ego-browser") }
			}
			report := doctor(context.Background(), findBrowser,
				func() (string, error) { return "", errors.New("没有找到 seu-campus。") }, campusSession)
			if report.code != 0 {
				t.Fatalf("a missing campus session must not fail the diagnosis: %#v", report.body)
			}
			body := report.body.(object)
			if body["state"] != "ok" || body["ego_browser"] == nil || body["seu_campus"] == nil {
				t.Fatalf("original doctor fields changed: %#v", body)
			}
			// 报告里带的是浏览器回包的原始 JSON，比之前先规范化再比。
			encoded, err := json.Marshal(body["campus_session"])
			if err != nil {
				t.Fatal(err)
			}
			var got object
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("campus_session = %#v, want %#v", got, test.want)
			}
			if test.noBrowser {
				if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("doctor must not call the browser when it is missing: %v", err)
				}
				return
			}
			raw, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			assertNoCredentialInInput(t, string(raw))
			inputs := readBrowserInputs(t, calls)
			// 只读探针：不新建空间、不指定空间、不带任何登录动作。
			if len(inputs) != 1 || inputs[0]["action"] != "session" || inputs[0]["space"] != nil {
				t.Fatalf("doctor session probe input = %#v", inputs)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// 内嵌脚本：用 node 跑，任务空间、页面和钥匙串全部换成假的。
// ---------------------------------------------------------------------------------------------

const loginFixturePrelude = `
const input = INPUT_JSON;
const trace = [];
const record = (event, detail) => trace.push({ event, ...(detail ?? {}) });
const scenario = JSON.parse(process.env.SEU_CLI_TEST_SCENARIO);
const spaces = scenario.spaces ?? [];
let view = scenario.initial ?? { host: "", path: "/", inputs: [] };

function makeDocument(current) {
  const inputs = (current.inputs ?? []).map(spec => ({
    type: spec.type ?? "text",
    placeholder: spec.placeholder ?? "",
    value: "",
    getClientRects: () => (spec.hidden ? [] : [1]),
  }));
  const buttons = (current.buttons ?? []).map(label => ({
    innerText: label,
    click: () => record("dom-click", { label }),
  }));
  // 内嵌 iframe：同源（读得到 contentDocument）或跨源（读不到）。
  const frames = (current.frames ?? []).map(frame => ({
    contentDocument: frame.crossOrigin ? null : makeDocument(frame),
  }));
  return {
    readyState: current.readyState ?? "complete",
    body: { innerText: current.text ?? "" },
    querySelectorAll(selector) {
      if (selector === 'input:not([type="hidden"])') return inputs.filter(field => field.type !== "hidden");
      if (selector === "button") return buttons;
      if (selector === "iframe") return frames;
      return [];
    },
    querySelector(selector) {
      const placeholder = /\[placeholder="([^"]+)"\]/.exec(selector)?.[1];
      if (placeholder) return inputs.find(field => field.placeholder === placeholder) ?? null;
      const type = /\[type="([^"]+)"\]/.exec(selector)?.[1];
      if (type) return inputs.find(field => field.type === type) ?? null;
      return null;
    },
  };
}

function useView(current) {
  globalThis.document = makeDocument(current);
  globalThis.location = {
    hostname: current.host ?? "",
    pathname: current.path ?? "/",
    search: current.search ?? "",
    hash: current.hash ?? "",
    href: "https://" + (current.host ?? "") + (current.path ?? "/") + (current.search ?? "") + (current.hash ?? ""),
  };
}

function makePage() {
  return {
    async goto(url) {
      record("goto", { url });
      const key = url.includes("auth.seu.edu.cn") ? "login" : "probe";
      if (scenario[key]) view = scenario[key];
      return null;
    },
    async evaluate(fn, arg) { record("evaluate", { fn: fn.name }); useView(view); return fn(arg); },
    async waitForSelector(selector) {
      useView(view);
      const found = globalThis.document.querySelector(selector);
      if (!found) throw new Error("selector timeout " + selector);
      return found;
    },
    async waitForFunction(fn, arg) {
      if (scenario.submit) view = scenario.submit;
      useView(view);
      if (!fn(arg)) throw new Error("function timeout");
      return true;
    },
    async fill(selector, value) {
      record("fill", { selector, value });
      if (scenario.fillError && selector.includes(scenario.fillError)) {
        throw new Error(scenario.errorMessage ?? ("fill failed for " + value));
      }
      useView(view);
      const field = globalThis.document.querySelector(selector);
      if (field) field.value = value;
    },
    async click(selector) {
      record("click", { selector });
      if (scenario.clickFails) throw new Error("click timeout");
      if (scenario.submit) view = scenario.submit;
    },
  };
}

function makeTask(space) {
  return {
    spaceId: space.id,
    name: space.name,
    async tabs() { record("tabs", { space: space.id }); return scenario.tabs ?? [{ label: "tab-0", url: "about:blank" }]; },
    page(label) { record("page", { label }); return makePage(); },
    async adopt(handle) { record("adopt", { handle }); return makePage(); },
    async pages() { return [makePage()]; },
    async handOff() { record("handOff", { space: space.id }); },
    async finish(options) {
      record("finish", { space: space.id, keep: options?.keep ?? null });
      if (scenario.finishFails) throw new Error("finish failed");
      return { closedSpace: !scenario.protectedTabs };
    },
  };
}

globalThis.listTaskSpaces = async () => { record("listTaskSpaces", {}); return spaces; };
globalThis.taskSpace = async arg => {
  record("taskSpace", { arg });
  if (typeof arg === "number") return makeTask(spaces.find(space => space.id === arg) ?? { id: arg, name: "" });
  return makeTask({ id: scenario.newSpaceId ?? 99, name: arg });
};
globalThis.takeOverTaskSpace = async id => { record("takeOverTaskSpace", { id }); return makeTask({ id }); };
globalThis.claimTaskSpace = async id => { record("claimTaskSpace", { id }); return makeTask({ id }); };
`

const loginFixtureEpilogue = `
console.log("SEU_CLI_TEST_TRACE " + JSON.stringify({ trace }));
`

type scriptRun struct {
	reply      object
	trace      []object
	progress   []object
	production string
}

func (run scriptRun) events() []string {
	names := []string{}
	for _, event := range run.trace {
		names = append(names, event["event"].(string))
	}
	return names
}

func (run scriptRun) count(event string) int {
	total := 0
	for _, name := range run.events() {
		if name == event {
			total++
		}
	}
	return total
}

// 页面被 signOnView 看了几眼：一眼就下结论的是「判得准」的页面，多看几眼的是
// 「判不准、要等地址停住」的盲区页面。
func (run scriptRun) signOnLooks() int {
	total := 0
	for _, event := range run.trace {
		if event["event"] == "evaluate" && event["fn"] == "signOnView" {
			total++
		}
	}
	return total
}

func (run scriptRun) fills(selector string) []string {
	values := []string{}
	for _, event := range run.trace {
		if event["event"] == "fill" && strings.Contains(event["selector"].(string), selector) {
			values = append(values, event["value"].(string))
		}
	}
	return values
}

func (run scriptRun) lastProgress(t *testing.T) object {
	t.Helper()
	if len(run.progress) == 0 {
		t.Fatal("the script never announced its task space")
	}
	return run.progress[len(run.progress)-1]
}

type scriptEnv struct {
	dir    string
	marker string
	env    map[string]string
}

func newScriptEnv(t *testing.T) scriptEnv {
	t.Helper()
	dir := t.TempDir()
	return scriptEnv{dir: dir, marker: filepath.Join(dir, "security-calls"), env: map[string]string{}}
}

// 假 security：只在测试目录里，永远不碰真实钥匙串。
func (env scriptEnv) withSecurity(t *testing.T) scriptEnv {
	t.Helper()
	installStub(t, env.dir, "security", stubSpec{Kind: "security"})
	return env
}

func (env scriptEnv) keychainCalls(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(env.marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func runLoginScript(t *testing.T, env scriptEnv, input, scenario object) scriptRun {
	t.Helper()
	encodedInput, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	encodedScenario, err := json.Marshal(scenario)
	if err != nil {
		t.Fatal(err)
	}
	source := strings.Replace(loginFixturePrelude, "INPUT_JSON", string(encodedInput), 1) +
		campusBrowser + loginBrowser + loginFixtureEpilogue
	envVars := map[string]string{
		"PATH":                         env.dir,
		"SEU_CLI_TEST_SCENARIO":        string(encodedScenario),
		"SEU_CLI_TEST_SECURITY_MARKER": env.marker,
		"SEU_CLI_TEST_ACCOUNT":         env.env["account"],
		"SEU_CLI_TEST_PASSWORD":        env.env["password"],
		"SEU_CLI_TEST_PASSWORD_FAIL":   env.env["password_fail"],
		"SEU_CLI_TEST_ENTRY_FAIL":      env.env["entry_fail"],
	}
	for _, key := range []string{"SystemRoot", "PATHEXT"} {
		if val := os.Getenv(key); val != "" {
			envVars[key] = val
		}
	}
	output := runNodeScript(t, source, envVars)
	run := scriptRun{}
	production := []string{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		switch {
		case strings.HasPrefix(line, "SEU_CLI_RESULT "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "SEU_CLI_RESULT ")), &run.reply); err != nil {
				t.Fatalf("decode result %q: %v", line, err)
			}
			production = append(production, line)
		case strings.HasPrefix(line, "SEU_CLI_PROGRESS "):
			var progress object
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "SEU_CLI_PROGRESS ")), &progress); err != nil {
				t.Fatalf("decode progress %q: %v", line, err)
			}
			run.progress = append(run.progress, progress)
			production = append(production, line)
		case strings.HasPrefix(line, "SEU_CLI_TEST_TRACE "):
			var payload struct {
				Trace []object `json:"trace"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "SEU_CLI_TEST_TRACE ")), &payload); err != nil {
				t.Fatalf("decode trace %q: %v", line, err)
			}
			run.trace = payload.Trace
		default:
			production = append(production, line)
		}
	}
	if run.reply == nil {
		t.Fatalf("the script never emitted a result:\n%s", string(output))
	}
	run.production = strings.Join(production, "\n")
	return run
}

// 视图：页面在某个时刻被看到的样子。
func authFormView() object {
	return object{
		"host": "auth.seu.edu.cn", "path": "/dist/",
		"inputs": []object{
			{"type": "text", "placeholder": "一卡通号/唯一ID"},
			{"type": "password", "placeholder": "请输入密码"},
		},
		"buttons": []string{"登 录"},
	}
}

func captchaFormView() object {
	view := authFormView()
	view["inputs"] = append(view["inputs"].([]object), object{"type": "text", "placeholder": "请输入验证码"})
	return view
}

func loggedInView() object {
	return object{"host": "i.seu.edu.cn", "path": "/", "inputs": []object{}}
}

func blankView() object {
	return object{"host": "", "path": "/", "inputs": []object{}}
}

func loginSpace(id int, ownership string) object {
	return object{"id": id, "name": loginSpaceName, "ownership": ownership}
}

func campusTabs() []object {
	return []object{{"label": "tab-0", "url": "https://i.seu.edu.cn/"}}
}

func blankTabs() []object {
	return []object{{"label": "tab-0", "url": "about:blank"}}
}

func baseInput(action string) object {
	return object{"action": action, "name": loginSpaceName, "resume": false, "space": nil}
}

// ---------------------------------------------------------------------------------------------
// session：只读
// ---------------------------------------------------------------------------------------------

func TestSessionScriptIsReadOnly(t *testing.T) {
	for _, test := range []struct {
		name     string
		input    object
		scenario object
		state    string
		reason   string
	}{
		{
			name:  "usable session",
			input: baseInput("session"),
			scenario: object{
				"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
				"initial": loggedInView(), "probe": loggedInView(),
			},
			state: "ok",
		},
		{
			name:  "stopped on the login page",
			input: baseInput("session"),
			scenario: object{
				"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
				"initial": loggedInView(), "probe": authFormView(),
			},
			state: "login_required",
		},
		{
			name:     "no space at all",
			input:    baseInput("session"),
			scenario: object{"spaces": []object{}},
			state:    "no_space",
		},
		{
			name:     "space already handed to the user",
			input:    baseInput("session"),
			scenario: object{"spaces": []object{loginSpace(8, "agentDelegatedToUser")}},
			state:    "login_pending", reason: "space_delegated",
		},
		{
			name:     "space owned by the user",
			input:    baseInput("session"),
			scenario: object{"spaces": []object{loginSpace(8, "user")}},
			state:    "space_user_owned",
		},
		{
			name:     "requested space is missing",
			input:    object{"action": "session", "name": loginSpaceName, "space": 9},
			scenario: object{"spaces": []object{loginSpace(8, "agent")}},
			state:    "space_unavailable", reason: "space_missing",
		},
		{
			name:  "space without a usable tab",
			input: baseInput("session"),
			scenario: object{
				"spaces": []object{loginSpace(8, "agent")},
				"tabs":   []object{{"label": "a", "url": "https://i.seu.edu.cn/"}, {"label": "b", "url": "https://ehall.seu.edu.cn/"}},
			},
			state: "no_page", reason: "no_usable_tab",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := runLoginScript(t, newScriptEnv(t), test.input, test.scenario)
			if run.reply["state"] != test.state || (test.reason != "" && run.reply["reason"] != test.reason) {
				t.Fatalf("reply = %#v", run.reply)
			}
			// 只读：不新建空间、不接管、不交回、不收尾。
			for _, forbidden := range []string{"takeOverTaskSpace", "claimTaskSpace", "handOff", "finish"} {
				if run.count(forbidden) != 0 {
					t.Fatalf("session must not call %s: %v", forbidden, run.events())
				}
			}
			for _, event := range run.trace {
				if arg, ok := event["arg"].(string); event["event"] == "taskSpace" && ok && arg != "" {
					t.Fatalf("session must not create a space: %v", run.events())
				}
			}
			if len(run.progress) > 0 && run.lastProgress(t)["new_space"] != false {
				t.Fatalf("session must never claim a new space: %#v", run.progress)
			}
		})
	}
}

func TestSessionScriptReportsWhereItLooked(t *testing.T) {
	run := runLoginScript(t, newScriptEnv(t), baseInput("session"), object{
		"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
		"initial": loggedInView(), "probe": loggedInView(),
	})
	where, ok := run.reply["where"].(map[string]any)
	if !ok || where["host"] != "i.seu.edu.cn" || where["url"] != "https://i.seu.edu.cn/" {
		t.Fatalf("session must give verifiable evidence: %#v", run.reply)
	}
	if run.reply["space"] != float64(8) || run.count("goto") != 1 {
		t.Fatalf("unexpected reply or trace: %#v %v", run.reply, run.events())
	}
}

// login.js 不再自带登录判定：session 读到的是 campus.js 的 signOnView / atLogin，
// 所以盲区修复（读同源 iframe、认证域上只有非密码输入框时先等地址停住）在这里同样生效。
// signon 把时限压到很小，测试不必真的等三秒。
func TestSessionScriptInheritsTheSharedSignOnJudgement(t *testing.T) {
	fastSignOn := object{"timeout": 400, "settle": 0, "poll": 10}
	for _, test := range []struct {
		name     string
		probe    object
		state    string
		minLooks int
	}{
		{
			name: "password box inside a same-origin iframe",
			probe: object{
				"host": "i.seu.edu.cn", "path": "/", "inputs": []object{},
				"frames": []object{object{"inputs": []object{object{"type": "password"}}}},
			},
			state: "login_required", minLooks: 2,
		},
		{
			name: "sign-on host with only a search box",
			probe: object{
				"host": "auth.seu.edu.cn", "path": "/dist/",
				"inputs": []object{object{"type": "text", "placeholder": "搜索"}},
			},
			state: "login_required", minLooks: 2,
		},
		{
			name:     "ordinary campus page",
			probe:    loggedInView(),
			state:    "ok",
			minLooks: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := baseInput("session")
			input["signon"] = fastSignOn
			run := runLoginScript(t, newScriptEnv(t), input, object{
				"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
				"initial": loggedInView(), "probe": test.probe,
			})
			if run.reply["state"] != test.state {
				t.Fatalf("reply = %#v", run.reply)
			}
			if looks := run.signOnLooks(); looks < test.minLooks {
				t.Fatalf("the shared judgement must look at least %d times, got %d", test.minLooks, looks)
			}
			// 仍然是只读：不接管、不交回、不新建。
			for _, forbidden := range []string{"takeOverTaskSpace", "claimTaskSpace", "handOff", "finish"} {
				if run.count(forbidden) != 0 {
					t.Fatalf("session must not call %s: %v", forbidden, run.events())
				}
			}
		})
	}
}

// 守卫：login.js 不许再复制一份登录判定或任务空间状态机，login.go 必须按业务脚本的方式拼接。
func TestLoginScriptReusesTheSharedJudgements(t *testing.T) {
	for _, declaration := range []string{
		"function signOnView", "function atLogin", "function signOnTiming", "const authHosts",
		"const signOnTimeout", "const signOnSettle", "const signOnPoll",
		"function decideSpace", "function findSpace", "function lookupTask",
		"const emit", "function announce",
	} {
		if strings.Contains(loginBrowser, declaration) {
			t.Errorf("login.js 复制了一份 %s；登录判定与空间状态机只能住在 campus.js 里", declaration)
		}
	}
	composed := campusBrowser + loginBrowser
	for _, declaration := range []string{
		"function signOnView", "function atLogin", "function signOnTiming", "const authHosts",
		"function decideSpace", "function findSpace",
	} {
		if count := strings.Count(composed, declaration); count != 1 {
			t.Errorf("拼接后的脚本里 %s 出现了 %d 次，应只有 campus.js 的那一份", declaration, count)
		}
	}
	for _, use := range []string{"atLogin(", "findSpace(", "decideSpace(", "announce(", "emit("} {
		if !strings.Contains(loginBrowser, use) {
			t.Errorf("login.js 没有复用共享的 %s", use)
		}
	}
	if !strings.HasPrefix(loginScript, campusBrowser) || !strings.HasSuffix(loginScript, loginBrowser) {
		t.Error("login.go 必须按业务脚本的方式拼接：campusBrowser + loginBrowser")
	}
}

// ---------------------------------------------------------------------------------------------
// login：交给用户
// ---------------------------------------------------------------------------------------------

func TestLoginScriptHandsThePageToTheUser(t *testing.T) {
	run := runLoginScript(t, newScriptEnv(t), baseInput("login"), object{
		"spaces": []object{}, "tabs": blankTabs(), "newSpaceId": 12,
		"initial": blankView(), "login": authFormView(),
	})
	if run.reply["state"] != "login_pending" || run.reply["reason"] != "login_page" || run.reply["space"] != float64(12) {
		t.Fatalf("reply = %#v", run.reply)
	}
	if run.count("handOff") != 1 {
		t.Fatalf("the space must be handed back: %v", run.events())
	}
	// 绝不替用户填表或提交。
	if run.count("fill") != 0 || run.count("click") != 0 || run.count("dom-click") != 0 {
		t.Fatalf("login must not touch the form: %v", run.trace)
	}
	// 新建的空间先报 new_space，超时会被收掉；交回用户之后再报一次 false，交给用户的空间不会被误收。
	if run.progress[0]["new_space"] != true || run.lastProgress(t)["new_space"] != false {
		t.Fatalf("unexpected progress: %#v", run.progress)
	}
	if !strings.Contains(run.reply["hint"].(string), "--space 12 --resume") {
		t.Fatalf("hint must say how to continue: %#v", run.reply)
	}
}

func TestLoginScriptReusesALiveSession(t *testing.T) {
	run := runLoginScript(t, newScriptEnv(t), baseInput("login"), object{
		"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
		"initial": blankView(), "login": loggedInView(),
	})
	if run.reply["state"] != "ok" || run.reply["space"] != float64(8) {
		t.Fatalf("reply = %#v", run.reply)
	}
	if run.count("handOff") != 0 || run.count("fill") != 0 || run.count("click") != 0 {
		t.Fatalf("a live session needs no user action: %v", run.events())
	}
}

func TestLoginScriptRefusesSpacesItDoesNotOwn(t *testing.T) {
	for _, test := range []struct {
		name     string
		input    object
		scenario object
		state    string
		reason   string
	}{
		{
			name:     "missing space",
			input:    object{"action": "login", "name": loginSpaceName, "resume": true, "space": 9},
			scenario: object{"spaces": []object{loginSpace(8, "agent")}},
			state:    "space_unavailable", reason: "space_missing",
		},
		{
			name:     "space of another command",
			input:    object{"action": "login", "name": loginSpaceName, "resume": true, "space": 8},
			scenario: object{"spaces": []object{{"id": 8, "name": "东南大学余额查询", "ownership": "agent"}}},
			state:    "space_unavailable", reason: "wrong_space",
		},
		{
			name:     "handed off space without resume",
			input:    baseInput("login"),
			scenario: object{"spaces": []object{loginSpace(8, "agentDelegatedToUser")}},
			state:    "login_pending",
		},
		{
			name:     "user owned space without resume",
			input:    baseInput("login"),
			scenario: object{"spaces": []object{loginSpace(8, "user")}},
			state:    "resume_required",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := runLoginScript(t, newScriptEnv(t), test.input, test.scenario)
			if run.reply["state"] != test.state || (test.reason != "" && run.reply["reason"] != test.reason) {
				t.Fatalf("reply = %#v", run.reply)
			}
			// 不接管、不新建、不导航、不交回：用户的空间原样留着。
			for _, forbidden := range []string{"taskSpace", "takeOverTaskSpace", "claimTaskSpace", "goto", "handOff", "page"} {
				if run.count(forbidden) != 0 {
					t.Fatalf("must not call %s: %v", forbidden, run.events())
				}
			}
		})
	}
}

func TestLoginScriptResumesOnRequest(t *testing.T) {
	for _, test := range []struct {
		name      string
		ownership string
		want      string
	}{
		{name: "handed off", ownership: "agentDelegatedToUser", want: "takeOverTaskSpace"},
		{name: "user owned", ownership: "user", want: "claimTaskSpace"},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := runLoginScript(t, newScriptEnv(t),
				object{"action": "login", "name": loginSpaceName, "resume": true, "space": 8},
				object{
					"spaces": []object{loginSpace(8, test.ownership)}, "tabs": campusTabs(),
					"initial": blankView(), "login": authFormView(),
				})
			if run.reply["state"] != "login_pending" || run.count(test.want) != 1 {
				t.Fatalf("reply = %#v, events = %v", run.reply, run.events())
			}
			if run.count("fill") != 0 || run.count("click") != 0 {
				t.Fatalf("resume must still leave the form to the user: %v", run.events())
			}
		})
	}
}

func TestLoginScriptWithoutAUsableTab(t *testing.T) {
	run := runLoginScript(t, newScriptEnv(t), baseInput("login"), object{
		"spaces": []object{loginSpace(8, "agent")}, "tabs": []object{},
		"initial": blankView(), "login": authFormView(),
	})
	if run.reply["state"] != "no_page" || run.reply["reason"] != "no_usable_tab" || run.count("handOff") != 1 {
		t.Fatalf("reply = %#v, events = %v", run.reply, run.events())
	}
}

// ---------------------------------------------------------------------------------------------
// login --auto：钥匙串凭据
// ---------------------------------------------------------------------------------------------

const testPassword = "synthetic-pass-9137"

func autoInput(security string) object {
	input := baseInput("auto")
	input["service"] = "seu-sso"
	if security != "" {
		input["security"] = security
	}
	return input
}

func autoScenario(login, submit object) object {
	return object{
		"spaces": []object{}, "tabs": blankTabs(), "newSpaceId": 12,
		"initial": blankView(), "login": login, "submit": submit,
	}
}

func TestAutoLoginScriptSubmitsOnce(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")),
		autoScenario(authFormView(), loggedInView()))

	if run.reply["state"] != "ok" || run.reply["space"] != float64(12) {
		t.Fatalf("reply = %#v", run.reply)
	}
	if !reflect.DeepEqual(run.fills("一卡通号"), []string{"213000000"}) ||
		!reflect.DeepEqual(run.fills("请输入密码"), []string{testPassword}) {
		t.Fatalf("credentials were not filled as expected: %v", run.trace)
	}
	// 风控保护：只提交一次，成功后不交回空间。
	if run.count("click") != 1 || run.count("dom-click") != 0 || run.count("handOff") != 0 {
		t.Fatalf("unexpected events: %v", run.events())
	}
	assertNoPasswordLeak(t, run)
	if calls := env.keychainCalls(t); len(calls) != 2 {
		t.Fatalf("expected exactly two keychain reads, got %v", calls)
	}
}

func TestAutoLoginScriptNeverReadsTheKeychainWhenNotNeeded(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")), object{
		"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
		"initial": loggedInView(), "login": authFormView(),
	})
	if run.reply["state"] != "ok" || run.reply["reused"] != true {
		t.Fatalf("reply = %#v", run.reply)
	}
	if calls := env.keychainCalls(t); len(calls) != 0 {
		t.Fatalf("a live session must not touch the keychain: %v", calls)
	}
	if run.count("fill") != 0 || run.count("click") != 0 {
		t.Fatalf("a live session must not submit anything: %v", run.events())
	}
	assertNoPasswordLeak(t, run)
}

func TestAutoLoginScriptCredentialStates(t *testing.T) {
	for _, test := range []struct {
		name        string
		security    bool
		account     string
		password    string
		entryErr    bool
		passwordErr bool
		state       string
		reason      string
	}{
		{name: "entry missing", security: true, account: "213000000", password: testPassword,
			entryErr: true, state: "credential_missing"},
		{name: "password unreadable", security: true, account: "213000000", password: testPassword,
			passwordErr: true, state: "credential_unreadable", reason: "password_unreadable"},
		{name: "account missing", security: true, account: "", password: testPassword,
			state: "credential_unreadable", reason: "account_missing"},
		{name: "password empty", security: true, account: "213000000", password: "",
			state: "credential_unreadable", reason: "password_empty"},
		{name: "keychain tool missing", security: false, state: "credential_unreadable", reason: "keychain_tool_missing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := newScriptEnv(t)
			security := ""
			if test.security {
				env = env.withSecurity(t)
				security = filepath.Join(env.dir, "security")
			}
			env.env["account"], env.env["password"] = test.account, test.password
			if test.entryErr {
				env.env["entry_fail"] = "1"
			}
			if test.passwordErr {
				env.env["password_fail"] = "1"
			}
			run := runLoginScript(t, env, autoInput(security), autoScenario(authFormView(), loggedInView()))
			if run.reply["state"] != test.state || (test.reason != "" && run.reply["reason"] != test.reason) {
				t.Fatalf("reply = %#v", run.reply)
			}
			// 读不到凭据就不填表、不提交，并且把空间交回用户。
			if run.count("fill") != 0 || run.count("click") != 0 || run.count("handOff") != 1 {
				t.Fatalf("unexpected events: %v", run.events())
			}
			if run.reply["hint"] == nil || run.reply["hint"] == "" {
				t.Fatalf("a credential failure must say how to fix it: %#v", run.reply)
			}
			assertNoPasswordLeak(t, run)
		})
	}
}

func TestAutoLoginScriptStopsOnCaptcha(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")),
		autoScenario(captchaFormView(), loggedInView()))

	if run.reply["state"] != "captcha_required" || run.reply["space"] != float64(12) {
		t.Fatalf("reply = %#v", run.reply)
	}
	// 验证码出现时连凭据都不读，更不提交。
	if calls := env.keychainCalls(t); len(calls) != 0 {
		t.Fatalf("captcha must stop before the keychain is read: %v", calls)
	}
	if run.count("fill") != 0 || run.count("click") != 0 || run.count("handOff") != 1 {
		t.Fatalf("unexpected events: %v", run.events())
	}
	if run.lastProgress(t)["new_space"] != false {
		t.Fatalf("the handed back space must survive a timeout: %#v", run.progress)
	}
}

func TestAutoLoginScriptDoesNotRetryBadCredentials(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	failed := authFormView()
	failed["text"] = "用户名或密码错误，请重新输入"
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")),
		autoScenario(authFormView(), failed))

	if run.reply["state"] != "bad_credentials" {
		t.Fatalf("reply = %#v", run.reply)
	}
	if run.count("click") != 1 {
		t.Fatalf("bad credentials must not be retried: %v", run.events())
	}
	// 交回用户之前把口令从页面上抹掉。
	if fills := run.fills("请输入密码"); len(fills) != 2 || fills[1] != "" {
		t.Fatalf("the password must be cleared before handing the page back: %v", fills)
	}
	if run.count("handOff") != 1 || !strings.Contains(run.reply["hint"].(string), "security add-generic-password") {
		t.Fatalf("reply = %#v, events = %v", run.reply, run.events())
	}
	assertNoPasswordLeak(t, run)
}

func TestAutoLoginScriptReportsPlainFailures(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")),
		autoScenario(authFormView(), authFormView()))
	if run.reply["state"] != "login_failed" || run.count("click") != 1 || run.count("handOff") != 1 {
		t.Fatalf("reply = %#v, events = %v", run.reply, run.events())
	}
	assertNoPasswordLeak(t, run)
}

func TestAutoLoginScriptFallsBackWhenTheButtonIsNotClickable(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	scenario := autoScenario(authFormView(), loggedInView())
	scenario["clickFails"] = true
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")), scenario)
	if run.reply["state"] != "ok" || run.count("click") != 1 || run.count("dom-click") != 1 {
		t.Fatalf("reply = %#v, events = %v", run.reply, run.events())
	}
}

func TestAutoLoginScriptRedactsThePasswordFromErrors(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	scenario := autoScenario(authFormView(), loggedInView())
	scenario["fillError"] = "请输入密码"
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")), scenario)
	if run.reply["state"] != "login_error" || !strings.Contains(run.reply["message"].(string), "[redacted]") {
		t.Fatalf("reply = %#v", run.reply)
	}
	assertNoPasswordLeak(t, run)
}

// 错误文本里的地址不带查询串和 hash：ticket、网关令牌这类一次性凭据不进结果。
func TestAutoLoginScriptDropsCredentialsFromErrorMessages(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	scenario := autoScenario(authFormView(), loggedInView())
	scenario["fillError"] = "请输入密码"
	scenario["errorMessage"] = `page.fill: navigating to "https://i.seu.edu.cn/home?ticket=ST-SECRET#/x" timed out`
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")), scenario)
	message, _ := run.reply["message"].(string)
	if run.reply["state"] != "login_error" || !strings.Contains(message, "https://i.seu.edu.cn/home") ||
		strings.Contains(message, "ST-SECRET") || strings.Contains(message, "ticket") {
		t.Fatalf("reply = %#v", run.reply)
	}
	assertNoPasswordLeak(t, run)
}

// pickTab 与 loggedIn 同一口径：只是结尾相同的域名（notseu.edu.cn）不算本校标签。
func TestSessionScriptIgnoresLookalikeTabs(t *testing.T) {
	input := baseInput("session")
	input["signon"] = object{"timeout": 200, "settle": 0, "poll": 10}
	run := runLoginScript(t, newScriptEnv(t), input, object{
		"spaces": []object{loginSpace(8, "agent")},
		"tabs": []object{
			{"label": "lookalike", "url": "https://notseu.edu.cn/"},
			{"label": "blank", "url": "about:blank"},
		},
		"initial": loggedInView(), "probe": loggedInView(),
	})
	if run.reply["state"] != "ok" {
		t.Fatalf("reply = %#v", run.reply)
	}
	picked := []string{}
	for _, event := range run.trace {
		if event["event"] == "page" {
			picked = append(picked, event["label"].(string))
		}
	}
	if len(picked) != 1 || picked[0] != "blank" {
		t.Fatalf("picked tabs = %v", picked)
	}
}

func TestAutoLoginScriptReportsAMissingForm(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	run := runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")),
		autoScenario(loggedInView(), loggedInView()))
	// 跳过去之后已经是登录态：不必读钥匙串，也算成功。
	if run.reply["state"] != "ok" || len(env.keychainCalls(t)) != 0 {
		t.Fatalf("reply = %#v, keychain = %v", run.reply, env.keychainCalls(t))
	}

	blank := autoScenario(blankView(), blankView())
	run = runLoginScript(t, env, autoInput(filepath.Join(env.dir, "security")), blank)
	if run.reply["state"] != "login_failed" || run.reply["reason"] != "form_unavailable" ||
		run.count("fill") != 0 || run.count("click") != 0 || run.count("handOff") != 1 {
		t.Fatalf("reply = %#v, events = %v", run.reply, run.events())
	}
}

func assertNoPasswordLeak(t *testing.T, run scriptRun) {
	t.Helper()
	if strings.Contains(run.production, testPassword) {
		t.Fatalf("the password reached the script output:\n%s", run.production)
	}
	for key := range run.reply {
		if strings.Contains(strings.ToLower(key), "password") || strings.Contains(strings.ToLower(key), "secret") {
			t.Fatalf("reply carries a credential field %q: %#v", key, run.reply)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// logout：收掉空间
// ---------------------------------------------------------------------------------------------

func TestLogoutScript(t *testing.T) {
	for _, test := range []struct {
		name     string
		input    object
		scenario object
		state    string
		finished []any
		events   []string
		absent   []string
	}{
		{
			name:  "named space",
			input: object{"action": "logout", "name": loginSpaceName, "force": false, "space": 8},
			scenario: object{"spaces": []object{
				loginSpace(8, "agent"), {"id": 9, "name": loginSpaceName, "ownership": "agent"}}},
			state: "ok", finished: []any{float64(8)},
			events: []string{"taskSpace", "finish"}, absent: []string{"takeOverTaskSpace", "claimTaskSpace"},
		},
		{
			name:  "sweep only touches its own spaces",
			input: object{"action": "logout", "name": loginSpaceName, "force": false, "space": nil},
			scenario: object{"spaces": []object{
				loginSpace(8, "agent"),
				{"id": 9, "name": "东南大学余额查询", "ownership": "agent"},
				{"id": 10, "name": "别人的空间", "ownership": "agent"},
				loginSpace(11, "user"),
			}},
			state: "ok", finished: []any{float64(8), float64(9)},
			events: []string{"finish", "finish"}, absent: []string{"claimTaskSpace"},
		},
		{
			name:     "user owned space needs force",
			input:    object{"action": "logout", "name": loginSpaceName, "force": false, "space": 8},
			scenario: object{"spaces": []object{loginSpace(8, "user")}},
			state:    "space_user_owned",
			events:   []string{},
			absent:   []string{"claimTaskSpace", "taskSpace", "finish"},
		},
		{
			name:     "user owned space with force",
			input:    object{"action": "logout", "name": loginSpaceName, "force": true, "space": 8},
			scenario: object{"spaces": []object{loginSpace(8, "user")}},
			state:    "ok", finished: []any{float64(8)},
			events: []string{"claimTaskSpace", "finish"},
		},
		{
			name:     "handed off space",
			input:    object{"action": "logout", "name": loginSpaceName, "force": false, "space": 8},
			scenario: object{"spaces": []object{loginSpace(8, "agentDelegatedToUser")}},
			state:    "ok", finished: []any{float64(8)},
			events: []string{"takeOverTaskSpace", "finish"},
		},
		{
			name:     "missing space",
			input:    object{"action": "logout", "name": loginSpaceName, "force": false, "space": 9},
			scenario: object{"spaces": []object{loginSpace(8, "agent")}},
			state:    "space_unavailable", events: []string{}, absent: []string{"taskSpace", "finish"},
		},
		{
			name:  "foreign space",
			input: object{"action": "logout", "name": loginSpaceName, "force": true, "space": 8},
			scenario: object{"spaces": []object{
				{"id": 8, "name": "别人的空间", "ownership": "agent"}}},
			state: "space_unavailable", events: []string{}, absent: []string{"taskSpace", "finish", "claimTaskSpace"},
		},
		{
			name:     "nothing to close",
			input:    object{"action": "logout", "name": loginSpaceName, "force": false, "space": nil},
			scenario: object{"spaces": []object{}},
			state:    "no_space", events: []string{}, absent: []string{"taskSpace", "finish"},
		},
		{
			name:     "finish preserves protected tabs",
			input:    object{"action": "logout", "name": loginSpaceName, "force": false, "space": 8},
			scenario: object{"spaces": []object{loginSpace(8, "agent")}, "protectedTabs": true},
			state:    "logout_error", finished: []any{}, events: []string{"taskSpace", "finish"},
		},
		{
			name:     "finish fails",
			input:    object{"action": "logout", "name": loginSpaceName, "force": false, "space": 8},
			scenario: object{"spaces": []object{loginSpace(8, "agent")}, "finishFails": true},
			state:    "logout_error", events: []string{"taskSpace", "finish"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := runLoginScript(t, newScriptEnv(t), test.input, test.scenario)
			if run.reply["state"] != test.state {
				t.Fatalf("reply = %#v", run.reply)
			}
			if test.finished != nil && !reflect.DeepEqual(run.reply["finished"], test.finished) {
				t.Fatalf("finished = %#v, want %#v", run.reply["finished"], test.finished)
			}
			for _, event := range test.events {
				if run.count(event) == 0 {
					t.Fatalf("expected %s in %v", event, run.events())
				}
			}
			for _, event := range test.absent {
				if run.count(event) != 0 {
					t.Fatalf("must not call %s: %v", event, run.events())
				}
			}
			if test.state == "logout_error" && len(run.reply["failed"].([]any)) != 1 {
				t.Fatalf("a failed finish must be reported: %#v", run.reply)
			}
		})
	}
}

func TestLogoutScriptNeverTouchesTheKeychain(t *testing.T) {
	env := newScriptEnv(t).withSecurity(t)
	env.env["account"], env.env["password"] = "213000000", testPassword
	run := runLoginScript(t, env, object{"action": "logout", "name": loginSpaceName, "force": false, "space": nil},
		object{"spaces": []object{loginSpace(8, "agent")}})
	if run.reply["state"] != "ok" || len(env.keychainCalls(t)) != 0 {
		t.Fatalf("logout must not read credentials: %#v %v", run.reply, env.keychainCalls(t))
	}
}
