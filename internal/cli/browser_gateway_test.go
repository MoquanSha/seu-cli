package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// 跑一段拼在 campus.js 后面的脚本，逐行返回标准输出。
func signOnOutput(t *testing.T, signOn string, scenario string) []string {
	t.Helper()
	output := runNodeScript(t, strings.Replace(signOnFixture, "SIGNON_OVERRIDE", signOn, 1)+campusBrowser+"\n"+scenario, nil)
	return strings.Split(strings.TrimSpace(string(output)), "\n")
}

func decodeObject(t *testing.T, raw string) object {
	t.Helper()
	var value object
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return value
}

// 校外网络访问门户时，学校会先把请求引到 VPN 网关（vpn.seu.edu.cn）。
// 它是本校域名、页面上也不一定有密码框，但停在那里同样要用户本人操作。
const gatewayStep = `{ host: "vpn.seu.edu.cn", path: "/portal/shortcut.html", search: "?t=TOKEN", hash: "#!/login" }`

func TestSignOnViewTreatsTheGatewayAsAStopThatMaySettle(t *testing.T) {
	for _, step := range []string{
		gatewayStep,
		`{ host: "vpn.seu.edu.cn", path: "/controller/v1/public/verify", search: "?t=TOKEN" }`,
		`{ host: "vpn.seu.edu.cn", path: "/portal/", inputs: ["text", "password"] }`,
	} {
		reply := signOnViewOf(t, step)
		if reply["login"] != true || reply["passing"] != true || reply["gateway"] != true {
			t.Fatalf("the gateway needs the user once the address settles: %s -> %v", step, reply)
		}
	}
	// 名字相近的别的站点不是网关；本校的其它子域现在也不算（只认 vpn.seu.edu.cn 这一个主机名）。
	for _, step := range []string{
		`{ host: "webvpn.example.com", path: "/portal/" }`,
		`{ host: "webvpn.seu.edu.cn", path: "/portal/" }`,
	} {
		other := signOnViewOf(t, step)
		if other["login"] != false || other["passing"] != false || other["gateway"] != false {
			t.Fatalf("only the campus gateway host counts: %s -> %v", step, other)
		}
	}
}

// 停在网关：结论是需要用户操作，并且「需要登录」的结果带上原因和提示。
// 已通过 VPN 认证时网关会自己跳回目标页：那只是路过，结果里不能多出原因。
func TestGatewayStopExplainsLoginRequired(t *testing.T) {
	const probe = `
const page = pageOf(STEPS);
const login = await atLogin(page, 2000);
emit({ state: STATE, space: 7 EXTRA });
console.log(JSON.stringify({ login }));
`
	fast := `{"signon":{"timeout":2000,"settle":0,"poll":5}}`
	for _, test := range []struct {
		name   string
		steps  string
		state  string
		extra  string
		login  bool
		reason any
		hint   bool
	}{
		{"stopped at the gateway", `[` + gatewayStep + `]`, "login_required", "", true, "vpn_gateway", true},
		{"handed back at the gateway", `[` + gatewayStep + `]`, "login_pending", "", true, "vpn_gateway", true},
		// 脚本自己的具体原因与网关无关：原样保留，也不补 hint（reason 说东、hint 说西没法处理）。
		{"the script's own reason wins", `[` + gatewayStep + `]`, "login_required", `, reason: "sign_on_incomplete"`, true, "sign_on_incomplete", false},
		// 来自 atLogin 的结论（财务、报销的 signon_page）在网关上以网关为准。
		{"an atLogin reason becomes the gateway", `[` + gatewayStep + `]`, "login_required", `, reason: "signon_page"`, true, "vpn_gateway", true},
		{"passing through the gateway onto a login form", `[` + gatewayStep + `, form]`, "login_required", "", true, nil, false},
		{"other states are left alone", `[` + gatewayStep + `]`, "route_unverified", "", true, nil, false},
		{"passing through the gateway", `[` + gatewayStep + `, target]`, "login_required", "", false, nil, false},
		{"an ordinary login page", `[form]`, "login_required", "", true, nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.NewReplacer("STEPS", test.steps, "STATE", `"`+test.state+`"`, "EXTRA", test.extra).Replace(probe)
			output := signOnOutput(t, fast, scenario)
			var result object
			for _, line := range output {
				if raw, ok := strings.CutPrefix(line, "SEU_CLI_RESULT "); ok {
					result = decodeObject(t, raw)
				}
			}
			verdict := decodeObject(t, output[len(output)-1])
			if verdict["login"] != test.login {
				t.Fatalf("login = %v, want %v", verdict["login"], test.login)
			}
			if result["state"] != test.state || result["space"] != float64(7) || result["reason"] != test.reason {
				t.Fatalf("result = %v", result)
			}
			hint, _ := result["hint"].(string)
			if test.hint != strings.Contains(hint, "vpn.seu.edu.cn") {
				t.Fatalf("hint = %q", hint)
			}
			// 网关地址里的令牌不能被带进结果。
			if strings.Contains(strings.Join(output, "\n"), "TOKEN") {
				t.Fatalf("the gateway token leaked: %v", output)
			}
		})
	}
}

// session 是只读探针：门户被引到网关时不能报「会话可用」，落点里也不能带网关令牌。
// 一次运行里可能先后看几个页面：只有最后一次 atLogin 的结论算数。
// 先停在网关、之后停在普通登录页或正常页面时，后面无关的 login_required 不能被染上网关的原因。
func TestGatewayStopDoesNotLeakIntoLaterCalls(t *testing.T) {
	const probe = `
const first = await atLogin(pageOf([` + gatewayStep + `]), 2000);
const second = await atLogin(pageOf([SECOND]), 2000);
emit({ state: "login_required", space: 7 });
console.log(JSON.stringify({ first, second }));
`
	fast := `{"signon":{"timeout":2000,"settle":0,"poll":5}}`
	for _, test := range []struct {
		name   string
		second string
		login  bool
	}{
		{"a real login form afterwards", "form", true},
		{"an ordinary campus page afterwards", "target", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.Replace(probe, "SECOND", test.second, 1)
			output := signOnOutput(t, fast, scenario)
			var result object
			for _, line := range output {
				if raw, ok := strings.CutPrefix(line, "SEU_CLI_RESULT "); ok {
					result = decodeObject(t, raw)
				}
			}
			verdict := decodeObject(t, output[len(output)-1])
			if verdict["first"] != true || verdict["second"] != test.login {
				t.Fatalf("verdict = %v", verdict)
			}
			if result["reason"] != nil || result["hint"] != nil {
				t.Fatalf("the earlier gateway stop must not explain a later stop: %v", result)
			}
		})
	}
}

func TestSessionScriptDoesNotTrustTheGateway(t *testing.T) {
	gateway := object{
		"host": "vpn.seu.edu.cn", "path": "/portal/shortcut.html",
		"search": "?dest=x&t=TOKEN", "hash": "#!/login", "inputs": []object{},
	}
	input := baseInput("session")
	input["signon"] = object{"timeout": 400, "settle": 0, "poll": 10}
	run := runLoginScript(t, newScriptEnv(t), input, object{
		"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
		"initial": loggedInView(), "probe": gateway,
	})
	if run.reply["state"] != "login_required" || run.reply["reason"] != "vpn_gateway" {
		t.Fatalf("reply = %#v", run.reply)
	}
	where, _ := run.reply["where"].(map[string]any)
	if where["host"] != "vpn.seu.edu.cn" || where["url"] != "https://vpn.seu.edu.cn/portal/shortcut.html" {
		t.Fatalf("where = %#v", where)
	}
	if strings.Contains(run.production, "TOKEN") {
		t.Fatalf("the gateway token leaked:\n%s", run.production)
	}
	for _, forbidden := range []string{"takeOverTaskSpace", "claimTaskSpace", "handOff", "finish"} {
		if run.count(forbidden) != 0 {
			t.Fatalf("session must not call %s: %v", forbidden, run.events())
		}
	}
}

// 自动登录先看有没有现成会话：网关页不是会话，不能当成「已登录」直接返回。
func TestAutoLoginDoesNotReuseTheGateway(t *testing.T) {
	gateway := object{"host": "vpn.seu.edu.cn", "path": "/portal/shortcut.html", "inputs": []object{}}
	env := newScriptEnv(t).withSecurity(t)
	run := runLoginScript(t, env, autoInput(""), object{
		"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
		"initial": gateway, "login": captchaFormView(),
	})
	if run.reply["state"] != "captcha_required" || run.reply["reused"] != nil {
		t.Fatalf("reply = %#v", run.reply)
	}
}

// 落点证据不带查询串和 hash：ticket 之类的一次性凭据不进结果。
func TestSessionWhereDropsQueryAndHash(t *testing.T) {
	landed := object{"host": "i.seu.edu.cn", "path": "/home", "search": "?ticket=ST-SECRET", "hash": "#/x", "inputs": []object{}}
	input := baseInput("session")
	input["signon"] = object{"timeout": 200, "settle": 0, "poll": 10}
	run := runLoginScript(t, newScriptEnv(t), input, object{
		"spaces": []object{loginSpace(8, "agent")}, "tabs": campusTabs(),
		"initial": loggedInView(), "probe": landed,
	})
	where, _ := run.reply["where"].(map[string]any)
	if where["url"] != "https://i.seu.edu.cn/home" || strings.Contains(run.production, "ST-SECRET") {
		t.Fatalf("where = %#v\n%s", where, run.production)
	}
}
