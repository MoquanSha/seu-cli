package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 守卫：充值脚本只探测、只预填，绝不创建订单或扣款，也不碰会话票据。
// ---------------------------------------------------------------------------

func rechargeScriptSource(t *testing.T) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("browser", "recharge.js"))
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

func TestRechargeScriptNeverCreatesAnOrderOrPays(t *testing.T) {
	source := rechargeScriptSource(t)
	// 提交按钮与建行侧的下单、圈存、订阅、自动充值接口，一个都不许出现。
	for _, forbidden := range []string{
		"卡片充值", "quancun", "subscribe",
		"DZ0316", "DZ0504", "DZ0338", "DZ0339",
		"YXNT01", "YXNT11", "YXNT12", "YXNT13",
	} {
		if strings.Contains(source, forbidden) {
			t.Errorf("recharge.js 出现了 %q：充值脚本不创建订单、不扣款", forbidden)
		}
	}
}

func TestRechargeScriptNeverTouchesTicketsOrPaymentLinks(t *testing.T) {
	source := rechargeScriptSource(t)
	// 跳转链上的票据、支付 scheme 与会话存储一律不读、不回传。
	for _, forbidden := range []string{
		"synjones-auth", "ccbParam", "ENCRYPTEDSTR", "weixin://", "alipays://",
		"sessionStorage", "localStorage", "document.cookie",
	} {
		if strings.Contains(source, forbidden) {
			t.Errorf("recharge.js 出现了 %q：票据与会话参数不进脚本，也不进结果", forbidden)
		}
	}
	// 结果里必须如实写明「没有创建订单」。
	if !strings.Contains(source, "order_created: false") {
		t.Error("recharge.js 的结果必须写明 order_created: false")
	}
}

func TestRechargeGuardRejectsTicketLeak(t *testing.T) {
	for _, marker := range rechargeForbiddenMarkers {
		reply := browserReply{
			"state": json.RawMessage(`"ok"`),
			"url":   json.RawMessage(`"` + marker + `"`),
		}
		guarded := rechargeGuard(reply)
		if guarded.state() != "recharge_unverified" {
			t.Fatalf("%q 必须让回执整体作废：%v", marker, guarded)
		}
		if strings.Contains(string(mustJSON(t, guarded)), marker) {
			t.Fatalf("%q 仍然出现在结果里：%v", marker, guarded)
		}
	}
	clean := browserReply{"state": json.RawMessage(`"ok"`), "card_balance": json.RawMessage(`{"amount":"12.34"}`)}
	if rechargeGuard(clean).state() != "ok" {
		t.Fatal("干净的结果不该被误判")
	}
}

// ---------------------------------------------------------------------------
// schema 与参数校验。
// ---------------------------------------------------------------------------

func TestRechargeSchema(t *testing.T) {
	group := readResult(t, 0, "schema", "recharge")
	paths := []string{}
	for _, entry := range group["commands"].([]any) {
		spec := object(entry.(map[string]any))
		path := spec["command"].([]any)
		if len(path) != 2 || path[0] != "recharge" {
			t.Fatalf("unexpected schema entry: %v", spec)
		}
		wantAuth := "browser_session"
		if path[1] == "guide" {
			wantAuth = "none"
			if spec["effect"] != "read" {
				t.Fatalf("unexpected guide effect: %v", spec)
			}
		}
		if spec["authentication"] != wantAuth {
			t.Fatalf("unexpected authentication: %v", spec)
		}
		paths = append(paths, path[1].(string))
	}
	if len(paths) != 4 || paths[0] != "status" || paths[1] != "open" || paths[2] != "alert" || paths[3] != "guide" {
		t.Fatalf("unexpected commands: %v", paths)
	}
	if effect := readResult(t, 0, "schema", "recharge", "status")["effect"]; effect != "read" {
		t.Fatalf("status must stay read-only: %v", effect)
	}
	if effect := readResult(t, 0, "schema", "recharge", "alert")["effect"]; effect != "read" {
		t.Fatalf("alert must stay read-only: %v", effect)
	}
	open := readResult(t, 0, "schema", "recharge", "open")
	if open["effect"] != "open_form" || !strings.Contains(open["usage"].(string), "recharge open") {
		t.Fatalf("unexpected open schema: %v", open)
	}
	flags := map[string]object{}
	for _, parameter := range open["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	// 微信优先：缺省方式就是微信。
	if flags["method"]["default"] != "wechat" || flags["amount"]["default"] != "" ||
		flags["space"]["default"] != nil || flags["resume"]["type"] != "boolean" {
		t.Fatalf("unexpected open flags: %v", flags)
	}
	alert := readResult(t, 0, "schema", "recharge", "alert")
	alertFlags := map[string]object{}
	for _, parameter := range alert["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		alertFlags[flag["name"].(string)] = flag
	}
	if alertFlags["threshold"]["required"] != true {
		t.Fatalf("threshold must be required: %v", alertFlags)
	}
	if code, _, _ := invoke("recharge"); code != 2 {
		t.Fatal("bare recharge group must be a usage error")
	}
}

func TestRechargeOpenRejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{
		{"recharge", "open", "--method", "cash"},
		{"recharge", "open", "--amount", "0"},
		{"recharge", "open", "--amount", "-5"},
		{"recharge", "open", "--amount", "2000.01"},
		{"recharge", "open", "--amount", "1.234"},
		{"recharge", "open", "--amount", "abc"},
		{"recharge", "alert"},
		{"recharge", "alert", "--threshold", "0"},
		{"recharge", "alert", "--threshold", "1.234"},
	} {
		if code, output, _ := invoke(args...); code != 2 || output != "" {
			t.Fatalf("%v: want usage error, got status %d and stdout %q", args, code, output)
		}
	}
}

func TestRechargeGuideShowsSafeStaticEntry(t *testing.T) {
	body := readResult(t, 0, "recharge", "guide", "--amount", "1.13")
	if body["recharge_entry"] != rechargeEntry || body["amount_yuan"] != "1.13" || !strings.Contains(body["ascii_card"].(string), rechargeEntry) {
		t.Fatalf("unexpected mobile guide: %v", body)
	}
	for _, marker := range rechargeForbiddenMarkers {
		if strings.Contains(strings.ToLower(string(mustJSON(t, body))), strings.ToLower(marker)) {
			t.Fatalf("guide contains forbidden marker %q", marker)
		}
	}
	if _, present := readResult(t, 0, "recharge", "guide")["amount_yuan"]; present {
		t.Fatal("guide without amount must omit amount_yuan")
	}
	if code, _, _ := invoke("recharge", "guide", "--amount", "1.234"); code != 2 {
		t.Fatalf("invalid amount returned status %d", code)
	}
}

// ---------------------------------------------------------------------------
// Go 侧：浏览器输入、状态与核验（用假的 ego-browser）。
// ---------------------------------------------------------------------------

func stubRechargeBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installStub(t, bin, "ego-browser", stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Rules: []stubRule{
			{ContainsLine: `"command"`, Reply: reply},
		},
		Default: stubRule{Reply: `{"state":"finished"}`},
	})
	t.Setenv("PATH", bin)
	return calls
}

func readBrowserCalls(t *testing.T, calls string) []string {
	t.Helper()
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

const rechargeStatusReply = `{"state":"ok","entry":"https://vcard-app.seu.edu.cn/plat/shouyeUser",` +
	`"payment_host":"app.xiaoyuan.ccb.com","card_balance":{"amount":"12.34","unit":"元"},` +
	`"per_transaction_limit":{"amount":"2000","unit":"元"},` +
	`"methods":[{"key":"wechat","label":"微信支付","selected":true,"recommended":true},` +
	`{"key":"bank","label":"银行卡支付","selected":false,"recommended":false}],` +
	`"recommended_method":"wechat","bank_card_bound":true,"order_created":false,` +
	`"payment_note":"note","space":8,"new_space":true}`

func TestRechargeStatusReadsThePageAndClosesItsOwnSpace(t *testing.T) {
	calls := stubRechargeBrowser(t, rechargeStatusReply)
	body := readResult(t, 0, "recharge", "status")
	if body["state"] != "ok" || body["recommended_method"] != "wechat" || body["order_created"] != false {
		t.Fatalf("unexpected status reply: %v", body)
	}
	if _, present := body["space"]; present {
		t.Fatalf("本次新建的空间必须收掉：%v", body)
	}
	inputs := readBrowserCalls(t, calls)
	if len(inputs) != 2 || !strings.Contains(inputs[0], `"command":"status"`) || !strings.Contains(inputs[1], "space") {
		t.Fatalf("unexpected browser calls: %v", inputs)
	}
}

func TestRechargeOpenKeepsThePageAndNeverFinishesTheSpace(t *testing.T) {
	reply := `{"state":"page_ready","space":8,"new_space":true,"page":"p1","method":"wechat",` +
		`"method_label":"微信支付","amount":"100.00","order_created":false,"payment_note":"note"}`
	calls := stubRechargeBrowser(t, reply)
	body := readResult(t, 0, "recharge", "open", "--amount", "100", "--method", "wechat")
	if body["state"] != "page_ready" || body["space"] != float64(8) || body["order_created"] != false {
		t.Fatalf("unexpected open reply: %v", body)
	}
	inputs := readBrowserCalls(t, calls)
	if len(inputs) != 1 {
		t.Fatalf("打开的页面要留给本人，不能收空间：%v", inputs)
	}
	if !strings.Contains(inputs[0], `"command":"open"`) || !strings.Contains(inputs[0], `"method":"wechat"`) ||
		!strings.Contains(inputs[0], `"amount":"100.00"`) {
		t.Fatalf("unexpected browser input: %v", inputs)
	}
}

func TestRechargeOpenDropsRepliesThatCarryTickets(t *testing.T) {
	stubRechargeBrowser(t, `{"state":"page_ready","space":8,"url":"https://vcard-app.seu.edu.cn/berserker-base/redirect?synjones-auth=eyJ"}`)
	body := readResult(t, 1, "recharge", "open", "--method", "alipay")
	if body["state"] != "recharge_unverified" || strings.Contains(string(mustJSON(t, body)), "synjones-auth") {
		t.Fatalf("带票据的回执必须整体作废：%v", body)
	}
}

func TestRechargeAlertComparesBalanceWithThreshold(t *testing.T) {
	reply := `{"state":"ok","space":8,"new_space":true,"accounts":{"card":{"state":"ok","amount":"12.34",` +
		`"unit":"元","source":"校园卡服务"}}}`
	calls := stubRechargeBrowser(t, reply)
	below := readResult(t, 0, "recharge", "alert", "--threshold", "20")
	if below["state"] != "below_threshold" || below["below_threshold"] != true ||
		below["balance"] != "12.34" || below["threshold"] != "20.00" ||
		below["recommended_method"] != "wechat" {
		t.Fatalf("unexpected alert reply: %v", below)
	}
	if !strings.Contains(below["recharge_command"].(string), "recharge open --method wechat") {
		t.Fatalf("提醒里要给出下一步命令：%v", below)
	}
	inputs := readBrowserCalls(t, calls)
	if len(inputs) != 2 || !strings.Contains(inputs[0], `"account":"card"`) {
		t.Fatalf("unexpected browser calls: %v", inputs)
	}
	// 余额高于阈值：检查通过，同样是成功退出。
	stubRechargeBrowser(t, reply)
	above := readResult(t, 0, "recharge", "alert", "--threshold", "10")
	if above["state"] != "ok" || above["below_threshold"] != false {
		t.Fatalf("unexpected alert reply: %v", above)
	}
}

func TestRechargeAlertReportsUnreadableBalance(t *testing.T) {
	stubRechargeBrowser(t, `{"state":"incomplete","space":8,"new_space":false,"accounts":{"card":{"state":"login_required"}}}`)
	body := readResult(t, 1, "recharge", "alert", "--threshold", "20")
	if body["state"] != "incomplete" {
		t.Fatalf("读不到余额不能当成「余额充足」：%v", body)
	}
}

func TestRechargeAlertKeepsNewSpaceWhenLoginRequired(t *testing.T) {
	calls := stubRechargeBrowser(t, `{"state":"login_required","space":8,"new_space":true,"accounts":{"card":{"state":"login_required"}}}`)
	body := readResult(t, 1, "recharge", "alert", "--threshold", "20")
	if body["state"] != "login_required" || body["space"] != float64(8) {
		t.Fatalf("需要登录时必须保留新建任务空间供用户登录和 --resume：%v", body)
	}
	if _, leaked := body["new_space"]; leaked {
		t.Fatalf("new_space 不应透出：%v", body)
	}
	if inputs := readBrowserCalls(t, calls); len(inputs) != 1 {
		t.Fatalf("需要登录时不能收掉空间：%v", inputs)
	}
}
