package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 守卫：脚本里只允许出现只读白名单接口。
// ---------------------------------------------------------------------------

// 有副作用或会改数据的接口，一个都不许出现在 finance.js 里。
var financeForbiddenPaths = []string{
	"/pay/submitBill", "/pay/toPay", "/pay/checkBill", "/pay/userConfirmBill",
	"/query/autoKp", "/createTicket", "/query/refund", "/query/refundFee", "/query/updateInfo",
	"/pay/newSendMsg", "/sendMsg", "/register", "/resetPwd", "/logOut",
	"/doubleLoginVerify", "/changeContact", "/contactMatch", "/queryContactReq",
	"/sendNewMobileCode", "/sendOldCode", "/submitContactReq", "/uploadIdDoc",
	"/verifyOldCode", "/getOpenId", "/queryBillByPayCode", "/query/queryBill",
}

// 探针实测可用的只读接口；脚本里出现的接口路径必须是它们的子集。
var financeAllowedPaths = []string{
	"/query/getUser", "/query/sysId", "/query/userfee",
	"/query/billFeeList", "/query/billList", "/query/ticket",
}

var financePathLiteral = regexp.MustCompile(`"/(?:query|pay|createTicket|sendMsg|register|resetPwd|logOut|changeContact|contactMatch|submitContactReq|uploadIdDoc|verifyOldCode|getOpenId|doubleLoginVerify)/[A-Za-z0-9_]*"`)

func financeScriptSource(t *testing.T) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("browser", "finance.js"))
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

func TestFinanceScriptOnlyCallsReadOnlyEndpoints(t *testing.T) {
	source := financeScriptSource(t)
	for _, forbidden := range financeForbiddenPaths {
		if strings.Contains(source, forbidden) {
			t.Errorf("finance.js 出现了被禁用的接口 %q", forbidden)
		}
	}
	// /pay/ 下的路径一律是提交类接口；/payment 不算（它是 baseURL）。
	if strings.Contains(source, "/pay/") {
		t.Error("finance.js 出现了 /pay/ 下的路径")
	}
	found := map[string]bool{}
	for _, literal := range financePathLiteral.FindAllString(source, -1) {
		path := strings.Trim(literal, `"`)
		found[path] = true
		if !slices.Contains(financeAllowedPaths, path) {
			t.Errorf("finance.js 出现了白名单之外的接口 %q", path)
		}
	}
	for _, allowed := range financeAllowedPaths {
		if !found[allowed] {
			t.Errorf("finance.js 缺少白名单接口 %q", allowed)
		}
	}
}

// 票据只输出状态与链接：脚本里不许出现下载或落盘动作。
func TestFinanceScriptNeverDownloadsInvoices(t *testing.T) {
	source := financeScriptSource(t)
	for _, forbidden := range []string{
		"blob", "createObjectURL", "download", "writeFile", "saveAs", "arrayBuffer", "X-Crypto-Version",
	} {
		if strings.Contains(source, forbidden) {
			t.Errorf("finance.js 出现了 %q：票据只输出链接，不下载、不落盘", forbidden)
		}
	}
	// getUser 的返回值含身份证、护照、手机、邮箱：脚本里不许回传这些字段名。
	for _, forbidden := range []string{"idcrad", "passport", "cercode", "phone", "email", "card1", "collegename"} {
		if strings.Contains(source, forbidden) {
			t.Errorf("finance.js 提到了 %q：getUser 的字段值一律不进结果", forbidden)
		}
	}
}

// ---------------------------------------------------------------------------
// node 合成台：脚本按真实逻辑跑，页面 API 用假的。
// ---------------------------------------------------------------------------

const financeFixture = `
const emitted = [];
const emit = value => emitted.push(value);
let input = {
  command: "bills", page: 1, page_size: 5, search: "", from: null, to: null,
  today: "2026-12-10", due_detail: false, space: null, resume: false,
};
let location = {
  origin: "https://caiwuchu.seu.edu.cn", pathname: "/payment/", href: "https://caiwuchu.seu.edu.cn/payment/#/notice",
};
const store = new Map();
const localStorage = { getItem: key => (store.has(key) ? store.get(key) : null) };
const fetchCalls = [];
const routes = {};
async function fetch(url, options) {
  let body = null;
  try { body = JSON.parse(options.body); } catch { body = options.body; }
  fetchCalls.push({ url, options, body });
  const route = routes[url];
  if (!route) return { status: 404, async text() { return "404 Not Found"; } };
  const reply = typeof route === "function" ? route(body, options) : route;
  return { status: reply.status ?? 200, async text() { return reply.text ?? ""; } };
}
let document = { body: { innerText: "" } };
const opened = [];
async function open(_page, url) { opened.push(url); return atLoginReply; }
let atLoginReply = false;
async function atLogin() { return atLoginReply; }
let lookupReply = null;
async function lookupTask() { return lookupReply; }
let handedOff = 0;
const authHosts = ["auth.seu.edu.cn", "newids.seu.edu.cn", "ids.seu.edu.cn"];
const page = { async evaluate(fn, args) { return await fn(args); } };
const task = {
  spaceId: 7,
  async tabs() { return [{ url: "about:blank", label: null, page: "p0" }]; },
  async pages() { return [page]; },
  async adopt() { return page; },
  page() { return page; },
  async handOff() { handedOff++; },
};
const setStore = value => store.set("user-store", typeof value === "string" ? value : JSON.stringify(value));
const list = (rows, extra) => JSON.stringify({ code: 200, msg: "查询成功", rows, total: rows.length, count: rows.length, ...extra });
const objectReply = data => JSON.stringify({ code: 200, msg: "操作成功(Successfully completed.)", data });
const replyOf = value => (typeof value === "string" ? { text: value } : value);
`

func financeScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, financeFixture+readFinance+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

func TestFinanceTokenView(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		want     object
	}{
		{"token", `setStore({ token: "TOKEN-208", openuuid: "u", userInfo: {} });
console.log(JSON.stringify(financeTokenView({ origin: "https://caiwuchu.seu.edu.cn", storeKey: "user-store", tokenField: "token" })));`,
			object{"store": "ok", "token": true, "origin_ok": true}},
		{"store missing", `console.log(JSON.stringify(financeTokenView({ origin: "https://caiwuchu.seu.edu.cn", storeKey: "user-store", tokenField: "token" })));`,
			object{"store": "missing", "origin_ok": true}},
		{"store unparsable", `setStore("not json");
console.log(JSON.stringify(financeTokenView({ origin: "https://caiwuchu.seu.edu.cn", storeKey: "user-store", tokenField: "token" })));`,
			object{"store": "unparsable", "origin_ok": true}},
		{"token field missing", `setStore({ openuuid: "u" });
console.log(JSON.stringify(financeTokenView({ origin: "https://caiwuchu.seu.edu.cn", storeKey: "user-store", tokenField: "token" })));`,
			object{"store": "ok", "token": false, "origin_ok": true}},
		{"foreign origin", `location = { origin: "https://auth.seu.edu.cn", pathname: "/dist/", href: "https://auth.seu.edu.cn/dist/" };
console.log(JSON.stringify(financeTokenView({ origin: "https://caiwuchu.seu.edu.cn", storeKey: "user-store", tokenField: "token" })));`,
			object{"origin_ok": false}},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := financeScript(t, test.scenario)
			for key, want := range test.want {
				if reply[key] != want {
					t.Fatalf("%s = %v, want %v (%v)", key, reply[key], want, reply)
				}
			}
			// token 的值绝不能出现在结果里。
			if strings.Contains(mustJSON(t, reply), "GSAIN") {
				t.Fatalf("token value leaked: %v", reply)
			}
		})
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestFinanceCallUsesPageTokenAndPlainJSON(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "TOKEN-208", openuuid: "u" });
routes["/payment/query/sysId"] = { text: list([{ sysId: "S1", sysName: "测试部门", count: 1, payamt: "12.34" }]) };
const call = await financeCall({
  origin: "https://caiwuchu.seu.edu.cn", basePath: "/payment", path: "/query/sysId",
  allowed: ["/query/sysId"], body: { pageNum: 1, pageSize: 5, search: "" },
  storeKey: "user-store", tokenField: "token",
});
console.log(JSON.stringify({ call, sent: fetchCalls }));
`)
	call := object(reply["call"].(map[string]any))
	if call["state"] != "replied" {
		t.Fatalf("call was refused: %v", reply)
	}
	sent := object(reply["sent"].([]any)[0].(map[string]any))
	options := object(sent["options"].(map[string]any))
	headers := object(options["headers"].(map[string]any))
	if sent["url"] != "/payment/query/sysId" || options["method"] != "POST" ||
		options["credentials"] != "include" || headers["Content-Type"] != "application/json" ||
		headers["Authorization"] != "Bearer TOKEN-208" {
		t.Fatalf("unexpected request: %v", sent)
	}
	if object(sent["body"].(map[string]any))["pageSize"] != float64(5) {
		t.Fatalf("body was not sent as JSON: %v", sent)
	}
	// 明文请求：没有国密头。
	if _, present := headers["X-Crypto-Version"]; present {
		t.Fatalf("must not send the crypto header: %v", headers)
	}
}

func TestFinanceCallRefusesPathsOutsideTheAllowlist(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
const call = await financeCall({
  origin: "https://caiwuchu.seu.edu.cn", basePath: "/payment", path: "/query/refund",
  allowed: ["/query/sysId"], body: {}, storeKey: "user-store", tokenField: "token",
});
console.log(JSON.stringify({ call, calls: fetchCalls.length }));
`)
	call := object(reply["call"].(map[string]any))
	if call["state"] != "endpoint_not_allowed" || reply["calls"] != float64(0) {
		t.Fatalf("a path outside the allowlist reached the network: %v", reply)
	}
}

func TestFinanceCallReportsMissingToken(t *testing.T) {
	for _, test := range []struct {
		name     string
		scenario string
		state    string
		reason   string
	}{
		{"no store", ``, "login_required", "store_missing"},
		{"unparsable store", `setStore("{");`, "token_unverified", "store_unparsable"},
		{"no token field", `setStore({ openuuid: "u" });`, "token_unverified", "token_field_missing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := financeScript(t, test.scenario+`
const call = await financeCall({
  origin: "https://caiwuchu.seu.edu.cn", basePath: "/payment", path: "/query/sysId",
  allowed: ["/query/sysId"], body: {}, storeKey: "user-store", tokenField: "token",
});
console.log(JSON.stringify({ call, calls: fetchCalls.length }));
`)
			call := object(reply["call"].(map[string]any))
			if call["state"] != test.state || call["reason"] != test.reason || reply["calls"] != float64(0) {
				t.Fatalf("want %s/%s without a request, got %v", test.state, test.reason, reply)
			}
		})
	}
}

func TestFinanceInterpretStates(t *testing.T) {
	for _, test := range []struct {
		name  string
		call  string
		state string
	}{
		{"http 401", `{ state: "replied", status: 401, text: "" }`, "login_required"},
		{"http 404", `{ state: "replied", status: 404, text: "not found" }`, "endpoint_missing"},
		{"http 500", `{ state: "replied", status: 500, text: "" }`, "request_failed"},
		{"body code 401", `{ state: "replied", status: 200, text: '{"code":401,"msg":"未授权(Unauthorized)"}' }`, "login_required"},
		{"body code 404", `{ state: "replied", status: 200, text: '{"code":404,"msg":"not found"}' }`, "endpoint_missing"},
		{"body code 500", `{ state: "replied", status: 200, text: '{"code":500,"msg":"boom"}' }`, "request_rejected"},
		{"not json", `{ state: "replied", status: 200, text: "<html>login</html>" }`, "response_unverified"},
		{"json array", `{ state: "replied", status: 200, text: "[]" }`, "response_unverified"},
		{"no code", `{ state: "replied", status: 200, text: '{"rows":[]}' }`, "request_rejected"},
		{"unknown envelope", `{ state: "replied", status: 200, text: '{"code":200,"msg":"ok","result":[]}' }`, "structure_unverified"},
		{"empty without counters", `{ state: "replied", status: 200, text: '{"code":200,"msg":"查询成功","rows":[]}' }`, "structure_unverified"},
		{"suspended marker", `{ state: "replied", status: 200, text: '{"code":200,"msg":"PAY_STOP_SIGN"}' }`, "service_suspended"},
		{"list", `{ state: "replied", status: 200, text: '{"code":200,"msg":"查询成功","rows":[{"a":1}],"count":1,"total":1}' }`, "ok"},
		{"empty with zero counters", `{ state: "replied", status: 200, text: '{"code":200,"msg":"查询成功","rows":[],"count":0,"total":0}' }`, "ok"},
		{"object", `{ state: "replied", status: 200, text: '{"code":200,"msg":"操作成功(Successfully completed.)","data":{"a":1}}' }`, "ok"},
		{"no reply", `null`, "request_failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := financeScript(t, `
const reply = financeInterpret(`+test.call+`, "/query/sysId");
console.log(JSON.stringify(reply));
`)
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
			if _, leaked := reply["raw_rows"]; leaked && test.state != "ok" {
				t.Fatalf("a failed state must not carry rows: %v", reply)
			}
		})
	}
}

func TestFinanceShapeRowsKeepsRawAmountsAndWithholdsUnknownFields(t *testing.T) {
	reply := financeScript(t, `
const shaped = financeShapeRows([{
  tno: "T1", typeName: "电子票据", taxTicketType: "X", tkTitle: "测试抬头", ticketAmt: "1234",
  billno: "B1", feeitemName: "测试项目", tkDate: "2026-01-01", pdfUrl: "https://example.invalid/a.pdf",
  used: "1", key: "SECRET", fid: "F1", surprise: "extra",
}], "ticket");
console.log(JSON.stringify(shaped));
`)
	if reply["state"] != "ok" {
		t.Fatalf("unexpected state: %v", reply)
	}
	row := object(reply["rows"].([]any)[0].(map[string]any))
	// 金额保持原值，不换算。
	if row["ticketAmt"] != "1234" {
		t.Fatalf("amount must stay verbatim: %v", row)
	}
	if _, present := row["key"]; present {
		t.Fatalf("key must not be output: %v", row)
	}
	if _, present := row["fid"]; present {
		t.Fatalf("fid must not be output: %v", row)
	}
	if extra, _ := row["extra_fields"].([]any); len(extra) != 1 || extra[0] != "surprise" {
		t.Fatalf("unexpected extra fields: %v", row)
	}
	if withheld, _ := reply["withheld_fields"].([]any); len(withheld) != 2 {
		t.Fatalf("withheld field names must be listed: %v", reply)
	}
}

// 实测接口的字段整体缺失就是结构变了，必须报出来而不是给一份缺字段的结果。
func TestFinanceShapeRowsRejectsMissingMeasuredFields(t *testing.T) {
	reply := financeScript(t, `
console.log(JSON.stringify(financeShapeRows([{ sysId: "S1" }], "sysId")));
`)
	if reply["state"] != "fields_unverified" {
		t.Fatalf("missing measured fields must be reported: %v", reply)
	}
	// 未实测的接口缺字段不算错误。
	unmeasured := financeScript(t, `
console.log(JSON.stringify(financeShapeRows([{ billNo: "B1" }], "billList")));
`)
	if unmeasured["state"] != "ok" || unmeasured["fields_source"] != "page_visible_unverified" {
		t.Fatalf("unmeasured endpoint must stay readable: %v", unmeasured)
	}
}

// billList 在 {pageNum,pageSize,search} 下实测 0 行：必须带 feeord/feeitemdeford 重试，
// 仍为空就如实报 no_paid_records 并带上全部尝试参数。
func TestFinanceBillsRetriesBillListAndReportsNoPaidRecords(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
lookupReply = { task, newSpace: true };
routes["/payment/query/getUser"] = { text: objectReply({ userid: "U-PII", username: "测试姓名", phone: "13900000000", email: "pii@example.invalid", idcrad: "320102199001011234" }) };
routes["/payment/query/sysId"] = { text: list([{ sysId: "S1", sysName: "测试部门", count: 1, payamt: "100" }]) };
routes["/payment/query/billFeeList"] = { text: list([
  { feeamt: "100", paidamt: "0", jamt: "0", tamt: "0", tkamt: "0", feeitemname: "测试项目",
    feeord: "O1", feeitemdeford: "D1", selfhelp_apply_tk: "N" },
  { feeamt: "50", paidamt: "50", jamt: "0", tamt: "0", tkamt: "0", feeitemname: "测试项目二",
    feeord: "O2", feeitemdeford: "D2", selfhelp_apply_tk: "N" },
]) };
routes["/payment/query/billList"] = { text: list([]) };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), calls: fetchCalls.map(call => call.body), handedOff }));
`)
	if reply["handedOff"] != float64(0) {
		t.Fatalf("a read-only command must never hand off: %v", reply)
	}
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "no_paid_records" {
		t.Fatalf("empty paid records must be reported explicitly: %v", body)
	}
	paid := object(body["paid"].(map[string]any))
	records := paid["records"].([]any)
	if len(records) != 2 {
		t.Fatalf("one record per billFeeList row is expected: %v", paid)
	}
	first := object(records[0].(map[string]any))
	attempts := first["attempts"].([]any)
	if len(attempts) != 2 {
		t.Fatalf("both parameter sets must be tried: %v", first)
	}
	bare := object(attempts[0].(map[string]any))
	dated := object(attempts[1].(map[string]any))
	params := object(dated["params"].(map[string]any))
	if bare["rows"] != float64(0) || params["feeord"] != "O1" || params["feeitemdeford"] != "D1" ||
		params["startdate"] != "2000-01-01" || params["enddate"] != "2026-12-10" {
		t.Fatalf("attempt parameters must be recorded: %v", attempts)
	}
	// 金额单位未实测：原值输出。
	departments := object(object(body["due"].(map[string]any))["departments"].(map[string]any))
	row := object(departments["rows"].([]any)[0].(map[string]any))
	if row["payamt"] != "100" || body["amount_unit"] != "unverified" {
		t.Fatalf("amounts must stay verbatim: %v", body)
	}
	// getUser 的字段值一律不进结果。
	login := object(body["login_check"].(map[string]any))
	for key := range login {
		if !slices.Contains(financeLoginCheckKeys, key) {
			t.Fatalf("login check carries an unexpected key %q: %v", key, login)
		}
	}
	if login["state"] != "ok" || login["endpoint"] != "/query/getUser" || login["code"] != float64(200) {
		t.Fatalf("unexpected login check: %v", login)
	}
	encoded := mustJSON(t, reply)
	for _, secret := range []string{"U-PII", "测试姓名", "13900000000", "pii@example.invalid", "320102199001011234"} {
		if strings.Contains(encoded, secret) {
			t.Fatalf("getUser value %q leaked into the result: %v", secret, encoded)
		}
	}
	// 没有带日期的请求落到 sysId / billFeeList 上。
	for _, call := range reply["calls"].([]any) {
		body := object(call.(map[string]any))
		if body["startdate"] != nil && body["feeord"] == nil {
			t.Fatalf("dates must only be used for billList: %v", body)
		}
	}
}

func TestFinanceBillsReportsPaidRecords(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
lookupReply = { task, newSpace: true };
routes["/payment/query/getUser"] = { text: objectReply({ userid: "U" }) };
routes["/payment/query/sysId"] = { text: list([]) };
routes["/payment/query/billFeeList"] = { text: list([
  { feeamt: "50", paidamt: "50", jamt: "0", tamt: "0", tkamt: "0", feeitemname: "测试项目",
    feeord: "O1", feeitemdeford: "D1", selfhelp_apply_tk: "N" },
]) };
routes["/payment/query/billList"] = body => body.startdate
  ? { text: list([{ billNo: "B1", billOrd: "1", paidAmt: "50", payStyle: "微信", bankName: "",
      payDate: "2026-01-02", kpstatus: "1", operation: "电子票据" }]) }
  : { text: list([]) };
await run();
console.log(JSON.stringify(emitted.at(-1)));
`)
	if reply["state"] != "ok" {
		t.Fatalf("paid records found on the second attempt: %v", reply)
	}
	paid := object(reply["paid"].(map[string]any))
	record := object(paid["records"].([]any)[0].(map[string]any))
	row := object(record["rows"].([]any)[0].(map[string]any))
	// kpstatus 枚举未实测：原值输出。
	if row["kpstatus"] != "1" || row["operation"] != "电子票据" || row["paidAmt"] != "50" {
		t.Fatalf("paid record fields must stay verbatim: %v", row)
	}
	if record["fields_source"] != "page_visible_unverified" {
		t.Fatalf("billList fields are not measured: %v", record)
	}
}

// billFeeList 为空时没有 feeord 可用：必须按实测的裸参数问一次 billList，
// 不能什么都不问就报成功。
func TestFinanceBillsFallsBackWhenThereAreNoFeeItems(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
lookupReply = { task, newSpace: true };
routes["/payment/query/getUser"] = { text: objectReply({ userid: "U" }) };
routes["/payment/query/sysId"] = { text: list([]) };
routes["/payment/query/billFeeList"] = { text: list([]) };
routes["/payment/query/billList"] = { text: list([]) };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), calls: fetchCalls.map(call => call.url) }));
`)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "no_paid_records" {
		t.Fatalf("an unqueried billList must not look like a plain success: %v", body)
	}
	paid := object(body["paid"].(map[string]any))
	fallback := object(paid["fallback"].(map[string]any))
	attempts := fallback["attempts"].([]any)
	if fallback["state"] != "ok" || fallback["empty"] != true || len(attempts) != 1 {
		t.Fatalf("the fallback attempt must be recorded: %v", fallback)
	}
	params := object(object(attempts[0].(map[string]any))["params"].(map[string]any))
	if params["feeord"] != nil || params["feeitemdeford"] != nil || params["startdate"] != nil {
		t.Fatalf("the fallback must use the measured bare parameters: %v", params)
	}
	urls := reply["calls"].([]any)
	if len(urls) != 4 || urls[3] != "/payment/query/billList" {
		t.Fatalf("billList must still be queried: %v", urls)
	}
}

func TestFinanceBillsFailureStates(t *testing.T) {
	for _, test := range []struct {
		name      string
		scenario  string
		state     string
		handedOff bool
	}{
		{"unauthorized body", `routes["/payment/query/getUser"] = { text: '{"code":401,"msg":"未授权(Unauthorized)"}' };`,
			"login_required", true},
		{"http 401", `routes["/payment/query/getUser"] = { status: 401, text: "" };`, "login_required", true},
		{"endpoint missing", `routes["/payment/query/getUser"] = { status: 404, text: "404" };`, "endpoint_missing", false},
		{"not json", `routes["/payment/query/getUser"] = { text: "<html>" };`, "response_unverified", false},
		{"rejected", `routes["/payment/query/getUser"] = { text: '{"code":500,"msg":"boom"}' };`, "request_rejected", false},
		{"sysId structure", `routes["/payment/query/getUser"] = { text: objectReply({}) };
routes["/payment/query/sysId"] = { text: '{"code":200,"msg":"查询成功","rows":[]}' };
routes["/payment/query/billFeeList"] = { text: list([]) };
routes["/payment/query/billList"] = { text: list([]) };`, "structure_unverified", false},
		{"billFeeList fields", `routes["/payment/query/getUser"] = { text: objectReply({}) };
routes["/payment/query/sysId"] = { text: list([]) };
routes["/payment/query/billFeeList"] = { text: list([{ feeamt: "1" }]) };
routes["/payment/query/billList"] = { text: list([]) };`, "fields_unverified", false},
		{"suspended", `routes["/payment/query/getUser"] = { text: '{"code":200,"msg":"PAY_STOP_SIGN"}' };`,
			"service_suspended", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := financeScript(t, `
setStore({ token: "T" });
lookupReply = { task, newSpace: true };
`+test.scenario+`
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), handedOff }));
`)
			body := object(reply["reply"].(map[string]any))
			if body["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, body)
			}
			if (reply["handedOff"] == float64(1)) != test.handedOff {
				t.Fatalf("hand-off mismatch for %q: %v", test.state, reply)
			}
		})
	}
}

// 页面上的暂停服务标记同样要能识别。
func TestFinanceBillsDetectsSuspendedPage(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
lookupReply = { task, newSpace: true };
document.body.innerText = "系统暂停服务 PAY_STOP_SIGN";
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), calls: fetchCalls.length }));
`)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "service_suspended" || body["basis"] != "page_marker" {
		t.Fatalf("a suspended page must be reported: %v", body)
	}
	if reply["calls"] != float64(0) {
		t.Fatalf("nothing may be requested on a suspended page: %v", reply)
	}
}

func TestFinanceBillsDueDetailIsOptIn(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
input.due_detail = true;
lookupReply = { task, newSpace: true };
routes["/payment/query/getUser"] = { text: objectReply({ userid: "U" }) };
routes["/payment/query/sysId"] = { text: list([{ sysId: "S1", sysName: "测试部门", count: 1, payamt: "100" }]) };
routes["/payment/query/userfee"] = { text: objectReply({ feeamt: "100", paidamt: "0", feeord: "O1", feeitemdeford: "D1",
  isconstant: "N", single: "1", maxcnt: "1", count: "1", payamt: "100", jamt: "0", tamt: "0" }) };
routes["/payment/query/billFeeList"] = { text: list([]) };
await run();
console.log(JSON.stringify(emitted.at(-1)));
`)
	due := object(reply["due"].(map[string]any))
	details := due["details"].([]any)
	if len(details) != 1 {
		t.Fatalf("one userfee detail per sysId is expected: %v", due)
	}
	detail := object(details[0].(map[string]any))
	if detail["state"] != "ok" || detail["fields_source"] != "page_visible_unverified" || detail["sysId"] != "S1" {
		t.Fatalf("unexpected detail: %v", detail)
	}
}

func TestFinanceInvoicesOutputsStatusAndLinksOnly(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
input.command = "invoices";
lookupReply = { task, newSpace: true };
routes["/payment/query/getUser"] = { text: objectReply({ userid: "U" }) };
routes["/payment/query/ticket"] = { text: list([
  { tno: "T1", typeName: "电子票据", taxTicketType: "X", tkTitle: "测试抬头", ticketAmt: "1234",
    billno: "B1", feeitemName: "测试项目", tkDate: "2026-01-01", pdfUrl: "https://example.invalid/a.pdf",
    used: "1", key: "SECRET", fid: "F1" },
  { tno: "T2", typeName: "电子票据", taxTicketType: "X", tkTitle: "测试抬头", ticketAmt: "1",
    billno: "B2", feeitemName: "测试项目", tkDate: "2026-01-02", pdfUrl: "", used: "0", key: "K2", fid: "F2" },
]) };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), urls: fetchCalls.map(call => call.url) }));
`)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" {
		t.Fatalf("unexpected state: %v", body)
	}
	tickets := object(body["tickets"].(map[string]any))
	rows := tickets["rows"].([]any)
	first := object(rows[0].(map[string]any))
	second := object(rows[1].(map[string]any))
	if first["pdf_available"] != true || first["invoice_state"] != "pdf_available" ||
		second["pdf_available"] != false || second["invoice_state"] != "pdf_missing" {
		t.Fatalf("invoice status must come from pdfUrl presence: %v", rows)
	}
	if first["pdfUrl"] != "https://example.invalid/a.pdf" || first["ticketAmt"] != "1234" {
		t.Fatalf("link and raw amount must be kept: %v", first)
	}
	if _, present := first["key"]; present {
		t.Fatalf("key must be withheld: %v", first)
	}
	if strings.Contains(mustJSON(t, reply), "SECRET") {
		t.Fatalf("withheld field value leaked: %v", reply)
	}
	// 只请求了 getUser 与 ticket。
	urls := reply["urls"].([]any)
	if len(urls) != 2 || urls[0] != "/payment/query/getUser" || urls[1] != "/payment/query/ticket" {
		t.Fatalf("unexpected requests: %v", urls)
	}
}

func TestFinanceInvoicesReportsEmptyExplicitly(t *testing.T) {
	reply := financeScript(t, `
setStore({ token: "T" });
input.command = "invoices";
lookupReply = { task, newSpace: true };
routes["/payment/query/getUser"] = { text: objectReply({ userid: "U" }) };
routes["/payment/query/ticket"] = { text: list([]) };
await run();
console.log(JSON.stringify(emitted.at(-1)));
`)
	if reply["state"] != "no_invoices" {
		t.Fatalf("an empty invoice list must not look like a plain success: %v", reply)
	}
}

func TestFinanceReadyWaitsForTokenNotForUrl(t *testing.T) {
	// 落地是 #/notice：地址对了但没有 token，就不能算已登录。
	reply := financeScript(t, `
const outcome = await financeReady(page, 1);
console.log(JSON.stringify(outcome));
`)
	if reply["state"] != "login_required" || reply["reason"] != "store_missing" {
		t.Fatalf("a token-less landing page must not pass: %v", reply)
	}
	// 停在认证页时按 campus.js 的结论处理。
	signon := financeScript(t, `
atLoginReply = true;
const outcome = await financeReady(page, 1);
console.log(JSON.stringify(outcome));
`)
	if signon["state"] != "login_required" || signon["reason"] != "signon_page" {
		t.Fatalf("a sign-on page must be reported by atLogin: %v", signon)
	}
	// token 字段缺失要说清楚缺什么。
	missing := financeScript(t, `
setStore({ openuuid: "u", userInfo: {} });
const outcome = await financeReady(page, 1);
console.log(JSON.stringify(outcome));
`)
	if missing["state"] != "token_unverified" || missing["reason"] != "token_field_missing" {
		t.Fatalf("a store without token must be unverified: %v", missing)
	}
}

func TestFinanceRunUnknownCommand(t *testing.T) {
	reply := financeScript(t, `
input.command = "refund";
await run();
console.log(JSON.stringify(emitted.at(-1)));
`)
	if reply["state"] != "unknown_command" {
		t.Fatalf("only bills and invoices exist: %v", reply)
	}
}

// ---------------------------------------------------------------------------
// Go 侧：schema、输入、状态与核验。
// ---------------------------------------------------------------------------

func stubFinanceBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installBrowserHook(t, stubSpec{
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

const financeBillsReply = `{"state":"ok","command":"bills","entry":"https://caiwuchu.seu.edu.cn/",` +
	`"login_check":{"state":"ok","endpoint":"/query/getUser","code":200},` +
	`"due":{"state":"ok","departments":{"state":"ok","endpoint":"/query/sysId","page_num":1,"page_size":5,` +
	`"count":1,"total":1,"empty":false,"rows":[{"sysId":"S1","sysName":"测试部门","count":1,"payamt":"100"}],` +
	`"missing_fields":[],"withheld_fields":[],"fields_source":"measured"},"details":[]},` +
	`"paid":{"state":"ok","items":{"state":"ok","endpoint":"/query/billFeeList","empty":false,` +
	`"rows":[{"feeamt":"100","paidamt":"0","jamt":"0","tamt":"0","tkamt":"0","feeitemname":"测试项目",` +
	`"feeord":"O1","feeitemdeford":"D1","selfhelp_apply_tk":"N"}],"fields_source":"measured"},` +
	`"records":[{"feeord":"O1","feeitemdeford":"D1","feeitemname":"测试项目","state":"ok",` +
	`"endpoint":"/query/billList","empty":true,"rows":[],"attempts":[{"params":{"feeord":"O1"},"state":"ok","code":200,"rows":0}]}],` +
	`"truncated":false,"unprocessed_items":0},"amount_unit":"unverified","notes":["测试"],"space":8,"new_space":true}`

const financeInvoicesReply = `{"state":"ok","command":"invoices","entry":"https://caiwuchu.seu.edu.cn/",` +
	`"login_check":{"state":"ok","endpoint":"/query/getUser","code":200},` +
	`"tickets":{"state":"ok","endpoint":"/query/ticket","empty":false,"rows":[{"tno":"T1",` +
	`"pdfUrl":"https://example.invalid/a.pdf","pdf_available":true,"invoice_state":"pdf_available"}],` +
	`"withheld_fields":["key","fid"],"fields_source":"measured"},"amount_unit":"unverified","space":8,"new_space":true}`

const financeNoPaidReply = `{"state":"no_paid_records","command":"bills","entry":"https://caiwuchu.seu.edu.cn/",` +
	`"login_check":{"state":"ok","endpoint":"/query/getUser","code":200},` +
	`"due":{"state":"ok","departments":{"state":"ok","endpoint":"/query/sysId","empty":true,"rows":[],"fields_source":"measured"},"details":[]},` +
	`"paid":{"state":"ok","items":{"state":"ok","endpoint":"/query/billFeeList","empty":true,"rows":[],"fields_source":"measured"},` +
	`"records":[],"truncated":false},"amount_unit":"unverified","space":8,"new_space":true}`

const financeNoInvoicesReply = `{"state":"no_invoices","command":"invoices","entry":"https://caiwuchu.seu.edu.cn/",` +
	`"login_check":{"state":"ok","endpoint":"/query/getUser","code":200},` +
	`"tickets":{"state":"ok","endpoint":"/query/ticket","empty":true,"rows":[],"withheld_fields":["key","fid"],` +
	`"fields_source":"measured"},"amount_unit":"unverified","space":8,"new_space":true}`

func TestFinanceSchema(t *testing.T) {
	group := readResult(t, 0, "schema", "finance")
	paths := []string{}
	for _, entry := range group["commands"].([]any) {
		spec := object(entry.(map[string]any))
		path := spec["command"].([]any)
		if len(path) != 2 || path[0] != "finance" ||
			spec["authentication"] != "browser_session" || spec["effect"] != "read" {
			t.Fatalf("unexpected schema entry: %v", spec)
		}
		paths = append(paths, path[1].(string))
	}
	// finance 组现在有五个只读子命令：缴费平台两个 + 综合信息平台三个。
	if len(paths) != 5 || paths[0] != "bills" || paths[1] != "invoices" ||
		paths[2] != "reimbursements" || paths[3] != "remuneration" || paths[4] != "projects" {
		t.Fatalf("unexpected commands: %v", paths)
	}
	for _, command := range []string{"bills", "invoices"} {
		spec := readResult(t, 0, "schema", "finance", command)
		if spec["authentication"] != "browser_session" || spec["effect"] != "read" ||
			!strings.Contains(spec["usage"].(string), "finance "+command) {
			t.Fatalf("unexpected %s schema: %v", command, spec)
		}
		flags := map[string]object{}
		for _, parameter := range spec["parameters"].([]any) {
			flag := object(parameter.(map[string]any))
			flags[flag["name"].(string)] = flag
		}
		if flags["page"]["default"] != float64(1) || flags["page-size"]["default"] != float64(5) ||
			flags["search"]["default"] != "" || flags["from"]["default"] != "" ||
			flags["to"]["default"] != "" || flags["space"]["default"] != nil ||
			flags["resume"]["type"] != "boolean" {
			t.Fatalf("unexpected %s flags: %v", command, flags)
		}
	}
	if due := readResult(t, 0, "schema", "finance", "bills")["parameters"].([]any); len(due) != 8 {
		t.Fatalf("bills must expose due-detail: %v", due)
	}
	code, output, stderr := invoke("finance")
	if code != 2 || output != "" || !strings.Contains(stderr, "子命令") {
		t.Fatalf("bare group: status %d, stdout %q, stderr %q", code, output, stderr)
	}
}

func TestFinanceBrowserInput(t *testing.T) {
	for _, test := range []struct {
		name  string
		args  []string
		input string
	}{
		{"bills default", []string{"finance", "bills"},
			`{"command":"bills","due_detail":false,"from":"","page":1,"page_size":5,"resume":false,"search":"","space":null,"to":"","today":"`},
		{"invoices with dates", []string{"finance", "invoices", "--from", "2026-01-01", "--to", "2026-02-01", "--page-size", "10", "--search", "测试"},
			`{"command":"invoices","due_detail":false,"from":"2026-01-01","page":1,"page_size":10,"resume":false,"search":"测试","space":null,"to":"2026-02-01","today":"`},
		{"bills due detail", []string{"finance", "bills", "--due-detail", "--space", "8", "--resume"},
			`{"command":"bills","due_detail":true,"from":"","page":1,"page_size":5,"resume":true,"search":"","space":8,"to":"","today":"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubFinanceBrowser(t, financeBillsReply)
			if reply := readResult(t, 0, test.args...); reply["state"] != "ok" {
				t.Fatal(reply)
			}
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if want := "const input = " + test.input; !strings.HasPrefix(string(got), want) {
				t.Fatalf("browser input = %q, want prefix %q", got, want)
			}
		})
	}
}

func TestFinanceUsageErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"zero page", []string{"finance", "bills", "--page", "0"}, "--page"},
		{"huge page size", []string{"finance", "bills", "--page-size", "101"}, "--page-size"},
		{"bad date", []string{"finance", "bills", "--from", "2026-13-01", "--to", "2026-13-02"}, "--from"},
		{"reversed dates", []string{"finance", "invoices", "--from", "2026-02-01", "--to", "2026-01-01"}, "--from"},
		{"resume without space", []string{"finance", "bills", "--resume"}, "--space"},
		{"zero space", []string{"finance", "invoices", "--space", "0"}, "--space"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubFinanceBrowser(t, financeBillsReply)
			code, output, stderr := invoke(test.args...)
			if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("expected no browser call, stat %q returned %v", calls, err)
			}
			if code != 2 || output != "" || !strings.Contains(stderr, test.want) {
				t.Fatalf("expected a usage error, got status %d, stdout %q, stderr %q", code, output, stderr)
			}
		})
	}
}

func TestFinanceFailureStatesPassThrough(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
		state string
	}{
		{"login required", `{"state":"login_required","command":"bills","reason":"code_401","space":8,"new_space":true}`, "login_required"},
		{"endpoint missing", `{"state":"endpoint_missing","command":"bills","space":8,"new_space":true}`, "endpoint_missing"},
		{"service suspended", `{"state":"service_suspended","command":"invoices","basis":"page_marker","space":8,"new_space":true}`, "service_suspended"},
		{"token unverified", `{"state":"token_unverified","command":"bills","reason":"token_field_missing","space":8,"new_space":true}`, "token_unverified"},
		{"structure unverified", `{"state":"structure_unverified","command":"bills","space":8,"new_space":true}`, "structure_unverified"},
		{"no paid records", financeNoPaidReply, "no_paid_records"},
		{"no invoices", financeNoInvoicesReply, "no_invoices"},
		{"browser error", `{"state":"browser_error","command":"bills","space":8,"new_space":true}`, "browser_error"},
		{"space missing", `{"state":"finance_space_missing","space":9}`, "finance_space_missing"},
		{"tab ambiguous", `{"state":"finance_tab_ambiguous","command":"bills","tabs":2,"service_tabs":2,"space":8,"new_space":true}`, "finance_tab_ambiguous"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubFinanceBrowser(t, test.reply)
			if reply := readResult(t, 1, "finance", "bills"); reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
		})
	}
}

// 声称成功就必须真的带着核验过的结构；空列表没声明 empty 一律拒收。
func TestFinanceRejectsUnverifiableSuccess(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
	}{
		{"empty rows without the empty flag",
			strings.Replace(financeBillsReply, `"empty":false,"rows":[{"sysId":"S1","sysName":"测试部门","count":1,"payamt":"100"}]`, `"empty":false,"rows":[]`, 1)},
		{"rows missing", strings.Replace(financeBillsReply,
			`"rows":[{"sysId":"S1","sysName":"测试部门","count":1,"payamt":"100"}]`, `"rows":null`, 1)},
		{"paid records not a list", strings.Replace(financeBillsReply, `"records":[`, `"records":"oops","unused":[`, 1)},
		{"no attempts", strings.Replace(financeBillsReply,
			`"attempts":[{"params":{"feeord":"O1"},"state":"ok","code":200,"rows":0}]`, `"attempts":[]`, 1)},
		{"fallback without attempts", strings.Replace(financeBillsReply,
			`"records":[{"feeord":"O1"`, `"fallback":{"state":"ok","empty":true,"rows":[],"attempts":[]},"records":[{"feeord":"O1"`, 1)},
		{"login check carries extra keys", strings.Replace(financeBillsReply,
			`"login_check":{"state":"ok","endpoint":"/query/getUser","code":200}`,
			`"login_check":{"state":"ok","endpoint":"/query/getUser","code":200,"idcrad":"x"}`, 1)},
		{"unknown command", strings.Replace(financeBillsReply, `"command":"bills"`, `"command":"refund"`, 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubFinanceBrowser(t, test.reply)
			reply := readResult(t, 1, "finance", "bills")
			if reply["state"] != "error" || !strings.Contains(reply["message"].(string), "无法核验") {
				t.Fatalf("an unverifiable success must be refused: %v", reply)
			}
		})
	}
}

func TestFinanceInvoicesCommand(t *testing.T) {
	calls := stubFinanceBrowser(t, financeInvoicesReply)
	reply := readResult(t, 0, "finance", "invoices")
	if reply["state"] != "ok" || reply["space"] != nil {
		t.Fatalf("a freshly created space must be cleaned up: %v", reply)
	}
	tickets := object(reply["tickets"].(map[string]any))
	row := object(tickets["rows"].([]any)[0].(map[string]any))
	if row["pdfUrl"] != "https://example.invalid/a.pdf" || row["invoice_state"] != "pdf_available" {
		t.Fatalf("invoice links must be reported: %v", row)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `{"space":8}`) {
		t.Fatalf("the new space must be finished: %q", got)
	}
}

// 复用别人的空间时不能收掉它。
func TestFinanceKeepsReusedSpace(t *testing.T) {
	calls := stubFinanceBrowser(t, strings.ReplaceAll(financeBillsReply, `"new_space":true`, `"new_space":false`))
	reply := readResult(t, 0, "finance", "bills")
	if reply["state"] != "ok" || reply["space"] != float64(8) {
		t.Fatalf("a reused space must be left alone: %v", reply)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), `{"space":8}`) {
		t.Fatalf("a reused space must not be finished: %q", got)
	}
}
