package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 全部为合成测试数据，不来自任何真实账户页面。
// sportsScript 用合成页面跑内嵌脚本，解出场景打印的那一行 JSON。
func sportsScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, sportsFixture+readSports+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

// 合成台：页面里的 localStorage、fetch 与 location 都由场景自己摆。
const sportsFixture = `
const emitted = [];
const emit = value => emitted.push(value);
const input = { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0, space: null, resume: false };
const opened = [];
let loginReply = false;
async function open(_page, url) { opened.push(url); return loginReply; }
const evaluate = (fn, arg) => fn(arg);
const page = { evaluate };
const task = { spaceId: 7, pages: async () => [page], tabs: async () => [{ page: 1 }] };
async function lookupTask() { return { task, newSpace: true }; }
let location = { origin: "https://dndxyyg.seu.edu.cn", pathname: "/yy-sys/pc/home" };
let storage = {
  "oidc.user:https://dndxyyg.seu.edu.cn/sso/oauth2:TESTCLIENT": JSON.stringify({
    access_token: "TESTTOKEN", token_type: "Bearer", expires_at: 1,
    profile: { account: "TESTACCOUNT", loginName: "TESTACCOUNT", name: "测试人" },
  }),
};
// 页面里的 localStorage 只需要「枚举键名 + getItem」两件事。
const localStorage = new Proxy({}, {
  ownKeys: () => Object.keys(storage),
  getOwnPropertyDescriptor: (target, key) => ({ enumerable: true, configurable: true, value: storage[key] }),
  get: (target, key) => (key === "getItem" ? (name => (name in storage ? storage[name] : null)) : storage[key]),
});
const requests = [];
let replies = {};
const fetch = async (path, init) => {
  const payload = JSON.parse(init.body);
  requests.push({ path, headers: init.headers, payload });
  const reply = replies[payload.operationName];
  if (!reply) throw new Error("unexpected operation " + payload.operationName);
  return { status: 200, text: async () => JSON.stringify(reply) };
};
const slot = (over = {}) => ({
  id: "S1", resources_id: "RES1", kssj: "08:00", jssj: "09:00", order: null, del: "0",
  create_time: 1, canAppointmentNumberDesc: "余1", canAppointmentNumberDesc_en: "1 remaining",
  canAppointmentNumber: 1, ...over,
});
const resource = (over = {}) => ({
  id: "RES1", resources_name: "测试场馆一号", resources_type_name: "羽毛球场", resources_number: "N1",
  state: 0, del: "0", capacity: "4", capacity_string: null, capacity_field_type: "1",
  campus_name: "测试校区", building_name: "测试馆", floor_name: "1", admin_dept_name: "测试部门",
  can_location: "1", available_number: 2, appointment_date_rule: "1", time_slot_rule: "1",
  reservable_status: "1", created_user: "不该出现", created_user_name: "不该出现", ...over,
});
const appointment = (over = {}) => ({
  id: "A1", resources_id: "RES1", resources_name: "测试场馆一号", resources_type_name: "羽毛球场",
  appointment_date: 1796659200000, start_time: "08:00", end_time: "09:00", state: 0,
  appointment_state: 0, audit_status: "0", need_sign_in: "0", sign_in_time: 1796670000000,
  person_times: 1, appointment_category: "0", theme: "测试主题",
  appointment_user_name: "不该出现", phone: "不该出现", email: "不该出现", flow_no: "不该出现",
  remark: "不该出现", ...over,
});
const page1 = (edges, total = edges.length) => ({
  data: { findAppointmentInformationAllForMobile: {
    edges: edges.map(node => ({ node, cursor: "c" })),
    pageInfo: { endCursor: null, startCursor: null }, totalCount: total,
  } },
});
const resourcesReply = rows => ({ data: { findResourcesAllByAccount: rows } });
const slotsReply = rows => ({ data: { findResourcesTimeSlotByResourcesIdAndDate: rows } });
`

func TestSportsWaitsForOIDCCallback(t *testing.T) {
	reply := sportsScript(t, `
replies["findAppointmentInformationAllForMobile"] = page1([appointment()]);
location.pathname = "/yy-sys/oidc-callback";
requests.length = 0;
page.waitForFunction = async (ready, args) => {
  if (ready(args)) throw new Error("OAuth callback matched business route");
  location.pathname = "/yy-sys/pc/home";
  if (!ready(args)) throw new Error("Business route did not match");
};
const outcome = await readSports(page, input);
console.log(JSON.stringify({ state: outcome.state, request_count: requests.length }));
`)
	if reply["state"] != "ok" || reply["request_count"] != float64(1) {
		t.Fatal(reply)
	}
}

func TestSportsScriptAppointments(t *testing.T) {
	reply := sportsScript(t, `
replies["findAppointmentInformationAllForMobile"] = page1([appointment()], 39);
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify({ outcome, payload: requests[requests.length - 1].payload, headers: requests[requests.length - 1].headers }));
`)
	outcome := object(reply["outcome"].(map[string]any))
	if outcome["state"] != "ok" || outcome["scope"] != "my_appointments" || outcome["count"] != float64(1) ||
		outcome["total_count"] != float64(39) || outcome["limit"] != float64(10) || outcome["offset"] != float64(0) {
		t.Fatal(outcome)
	}
	record := object(outcome["appointments"].([]any)[0].(map[string]any))
	if record["id"] != "A1" || record["resource"] != "测试场馆一号" || record["start"] != "08:00" ||
		record["end"] != "09:00" || record["appointment_date_text"] != "2026-12-08" ||
		record["appointment_date"] != float64(1796659200000) {
		t.Fatal(record)
	}
	raw, err := json.Marshal(outcome["appointments"])
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"不该出现", "phone", "email", "flow_no", "appointment_user_name", "remark"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("leaked %q: %s", leaked, raw)
		}
	}
	// 请求形状必须照抄页面自己发的：Bearer 头、已预约页签的 audit_status、分页与账号注入。
	headers := object(reply["headers"].(map[string]any))
	if headers["Authorization"] != "Bearer TESTTOKEN" || headers["Content-Type"] != "application/json" {
		t.Fatal(headers)
	}
	payload := object(reply["payload"].(map[string]any))
	if payload["operationName"] != "findAppointmentInformationAllForMobile" {
		t.Fatal(payload)
	}
	variables := object(payload["variables"].(map[string]any))
	if variables["first"] != float64(10) || variables["offset"] != float64(0) ||
		variables["updateAppointmentState"] != "0" {
		t.Fatal(variables)
	}
	filter := object(variables["filter"].(map[string]any))
	if filter["appointment_state"] != nil || filter["state"] != nil {
		t.Fatal(filter)
	}
	if object(filter["appointment_user"].(map[string]any))["eq"] != "TESTACCOUNT" {
		t.Fatal(filter)
	}
	if object(filter["resources_name"].(map[string]any))["like"] != "" {
		t.Fatal(filter)
	}
	statuses := filter["audit_status"].(map[string]any)["in"].([]any)
	if len(statuses) != 7 || statuses[0] != "-1" || statuses[6] != "9" {
		t.Fatal(statuses)
	}
	// 选择集里不得出现人名、手机号、邮箱与流水号字段。
	query := payload["query"].(string)
	for _, forbidden := range []string{"appointment_user_name", "phone", "email", "flow_no", "remark", "dept_name"} {
		if strings.Contains(query, forbidden) {
			t.Fatalf("query selected %q", forbidden)
		}
	}
	if strings.Contains(query, "mutation") {
		t.Fatal("query must not be a mutation")
	}
}

func TestSportsScriptResources(t *testing.T) {
	reply := sportsScript(t, `
replies["findResourcesAllByAccount"] = resourcesReply([
  resource(),
  resource({ id: "RES2", resources_name: "测试场馆二号", resources_type_name: "游泳馆", capacity: null }),
]);
const outcome = await readSports(page, { scope: "resources", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify({ outcome, payload: requests[requests.length - 1].payload }));
`)
	outcome := object(reply["outcome"].(map[string]any))
	if outcome["state"] != "ok" || outcome["scope"] != "resources" || outcome["count"] != float64(2) {
		t.Fatal(outcome)
	}
	first := object(outcome["resources"].([]any)[0].(map[string]any))
	if first["id"] != "RES1" || first["name"] != "测试场馆一号" || first["type"] != "羽毛球场" ||
		first["capacity"] != "4" || first["campus"] != "测试校区" || first["available_number"] != float64(2) {
		t.Fatal(first)
	}
	if second := object(outcome["resources"].([]any)[1].(map[string]any)); second["name"] != "测试场馆二号" {
		t.Fatal(second)
	}
	raw, err := json.Marshal(outcome["resources"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "不该出现") || strings.Contains(string(raw), "created_user") {
		t.Fatalf("leaked an operator field: %s", raw)
	}
	payload := object(reply["payload"].(map[string]any))
	if payload["operationName"] != "findResourcesAllByAccount" {
		t.Fatal(payload)
	}
	variables := object(payload["variables"].(map[string]any))
	if variables["typeId"] != "" || len(variables["item_name"].([]any)) != 0 {
		t.Fatal(variables)
	}
	filter := object(variables["filter"].(map[string]any))
	for _, key := range []string{"building_code", "campus_code", "floor_code"} {
		if object(filter[key].(map[string]any))["eq"] != "" {
			t.Fatal(filter)
		}
	}
}

func TestSportsScriptSlots(t *testing.T) {
	reply := sportsScript(t, `
replies["findResourcesAllByAccount"] = resourcesReply([resource()]);
replies["findResourcesTimeSlotByResourcesIdAndDate"] = slotsReply([
  slot(), slot({ id: "S2", kssj: "09:00", jssj: "10:00", canAppointmentNumber: 0, canAppointmentNumberDesc: "余0" }),
]);
const outcome = await readSports(page, { scope: "slots", resource: "测试场馆一号", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify({ outcome, payload: requests[requests.length - 1].payload }));
`)
	outcome := object(reply["outcome"].(map[string]any))
	if outcome["state"] != "ok" || outcome["scope"] != "resource_slots" || outcome["resource"] != "测试场馆一号" ||
		outcome["resource_query"] != "测试场馆一号" ||
		outcome["resource_type"] != "羽毛球场" || outcome["date"] != "2026-12-08" || outcome["count"] != float64(2) {
		t.Fatal(outcome)
	}
	first := object(outcome["slots"].([]any)[0].(map[string]any))
	if first["start"] != "08:00" || first["end"] != "09:00" || first["can_appointment_number"] != float64(1) ||
		first["can_appointment_number_desc"] != "余1" || first["can_appointment_number_desc_en"] != "1 remaining" {
		t.Fatal(first)
	}
	payload := object(reply["payload"].(map[string]any))
	if payload["operationName"] != "findResourcesTimeSlotByResourcesIdAndDate" {
		t.Fatal(payload)
	}
	variables := object(payload["variables"].(map[string]any))
	if variables["resourcesId"] != "RES1" {
		t.Fatal(variables)
	}
	// 所查日期的 UTC+8 正午：UTC 与 UTC+8 两种取日期口径都落在同一天。
	if variables["date"] != float64(1796702400000) {
		t.Fatalf("date = %v", variables["date"])
	}
}

func TestSportsScriptNoonEpochIsSameDayInBothZones(t *testing.T) {
	reply := sportsScript(t, `
const rows = ["2026-01-01", "2026-12-08", "2026-12-31"].map(date => {
  const epoch = sportsNoonEpoch(date);
  return { date, epoch, utc: new Date(epoch).toISOString().slice(0, 10), local: sportsDateText(epoch) };
});
console.log(JSON.stringify({ rows }));
`)
	rows, ok := reply["rows"].([]any)
	if !ok {
		t.Fatalf("rows = %v", reply["rows"])
	}
	for _, entry := range rows {
		row := object(entry.(map[string]any))
		if row["utc"] != row["date"] || row["local"] != row["date"] {
			t.Fatal(row)
		}
	}
}

// 场馆名称可以重名（编码不同）：列表照常输出，只有 --resource 挑名字时才会报歧义。
func TestSportsScriptAllowsDuplicateResourceNames(t *testing.T) {
	reply := sportsScript(t, `
replies["findResourcesAllByAccount"] = resourcesReply([
  resource(), resource({ id: "RES2", resources_type_name: "游泳馆" }),
]);
const listing = await readSports(page, { scope: "resources", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
const picked = await readSports(page, { scope: "slots", resource: "测试场馆一号", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify({ listing, picked }));
`)
	listing := object(reply["listing"].(map[string]any))
	if listing["state"] != "ok" || listing["count"] != float64(2) {
		t.Fatal(listing)
	}
	picked := object(reply["picked"].(map[string]any))
	if picked["state"] != "resource_ambiguous" || picked["matches"] != float64(2) || len(picked["candidates"].([]any)) != 2 {
		t.Fatal(picked)
	}
}

// 服务端资源名可能带前导空格：裁剪过的输入必须能匹配上，回执里 resource 给服务端原名。
func TestSportsScriptMatchesTrimmedResourceName(t *testing.T) {
	reply := sportsScript(t, `
replies["findResourcesAllByAccount"] = resourcesReply([
  resource({ resources_name: "  测试场馆一号" }),
  resource({ id: "RES2", resources_name: "测试  场馆二号", resources_type_name: "游泳馆" }),
]);
replies["findResourcesTimeSlotByResourcesIdAndDate"] = slotsReply([slot()]);
const trimmed = await readSports(page, { scope: "slots", resource: "测试场馆一号", date: "2026-12-08", limit: 10, offset: 0 });
const spaced = await readSports(page, { scope: "slots", resource: "测试 场馆二号", date: "2026-12-08", limit: 10, offset: 0 });
const byId = await readSports(page, { scope: "slots", resource: " RES1 ", date: "2026-12-08", limit: 10, offset: 0 });
const missing = await readSports(page, { scope: "slots", resource: "没有这个场馆", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify({ trimmed, spaced, byId, missing }));
`)
	trimmed := object(reply["trimmed"].(map[string]any))
	if trimmed["state"] != "ok" || trimmed["scope"] != "resource_slots" ||
		trimmed["resource"] != "  测试场馆一号" || trimmed["resource_query"] != "测试场馆一号" {
		t.Fatal(trimmed)
	}
	// 服务端名字内部的连续空白折叠成一个空格后也能命中，resource_query 仍是调用方的输入。
	spaced := object(reply["spaced"].(map[string]any))
	if spaced["state"] != "ok" || spaced["resource"] != "测试  场馆二号" ||
		spaced["resource_query"] != "测试 场馆二号" {
		t.Fatal(spaced)
	}
	if byID := object(reply["byId"].(map[string]any)); byID["state"] != "ok" || byID["resource"] != "  测试场馆一号" {
		t.Fatal(byID)
	}
	// 找不到时把候选名称（去空格后的）列出来，错误自解释。
	missing := object(reply["missing"].(map[string]any))
	if missing["state"] != "resource_not_found" || missing["wanted"] != "没有这个场馆" ||
		missing["candidate_count"] != float64(2) {
		t.Fatal(missing)
	}
	candidates := missing["candidates"].([]any)
	if len(candidates) != 2 {
		t.Fatal(missing)
	}
	if candidate := object(candidates[0].(map[string]any)); candidate["name"] != "测试场馆一号" || candidate["id"] != "RES1" {
		t.Fatal(candidate)
	}
}

func TestSportsScriptStates(t *testing.T) {
	for _, test := range []struct {
		name, scenario, state string
	}{
		{"empty appointments", `
replies["findAppointmentInformationAllForMobile"] = page1([], 0);
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "ok"},
		{"appointments envelope broken", `
replies["findAppointmentInformationAllForMobile"] = { data: { findAppointmentInformationAllForMobile: { edges: [], totalCount: "39" } } };
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "appointments_unverified"},
		{"appointment date broken", `
replies["findAppointmentInformationAllForMobile"] = page1([appointment({ appointment_date: "2026-12-08" })]);
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "appointments_unverified"},
		{"appointment time broken", `
replies["findAppointmentInformationAllForMobile"] = page1([appointment({ start_time: "x" })]);
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "appointments_unverified"},
		{"appointment duplicated", `
replies["findAppointmentInformationAllForMobile"] = page1([appointment(), appointment()]);
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "appointments_unverified"},
		{"graphql errors", `
replies["findAppointmentInformationAllForMobile"] = { errors: [{ message: "boom 123" }] };
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "query_rejected"},
		{"data missing", `
replies["findAppointmentInformationAllForMobile"] = { extensions: {} };
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "response_unverified"},
		{"no session", `
storage = {};
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "session_unverified"},
		{"resources not a list", `
replies["findResourcesAllByAccount"] = { data: { findResourcesAllByAccount: { rows: 1 } } };
const outcome = await readSports(page, { scope: "resources", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "resources_unverified"},
		{"resource identity missing", `
replies["findResourcesAllByAccount"] = resourcesReply([resource({ resources_name: "" })]);
const outcome = await readSports(page, { scope: "resources", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "resources_unverified"},
		{"resource not found", `
replies["findResourcesAllByAccount"] = resourcesReply([resource()]);
const outcome = await readSports(page, { scope: "slots", resource: "没有这个场馆", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "resource_not_found"},
		{"resource ambiguous", `
replies["findResourcesAllByAccount"] = resourcesReply([resource(), resource({ id: "RES2" })]);
const outcome = await readSports(page, { scope: "slots", resource: "测试场馆一号", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "resource_ambiguous"},
		{"slots not a list", `
replies["findResourcesAllByAccount"] = resourcesReply([resource()]);
replies["findResourcesTimeSlotByResourcesIdAndDate"] = { data: { findResourcesTimeSlotByResourcesIdAndDate: null } };
const outcome = await readSports(page, { scope: "slots", resource: "测试场馆一号", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "slots_unverified"},
		{"slot availability missing", `
replies["findResourcesAllByAccount"] = resourcesReply([resource()]);
replies["findResourcesTimeSlotByResourcesIdAndDate"] = slotsReply([slot({ canAppointmentNumber: null })]);
const outcome = await readSports(page, { scope: "slots", resource: "测试场馆一号", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "slots_unverified"},
		{"slot time broken", `
replies["findResourcesAllByAccount"] = resourcesReply([resource()]);
replies["findResourcesTimeSlotByResourcesIdAndDate"] = slotsReply([slot({ kssj: "10:00", jssj: "09:00" })]);
const outcome = await readSports(page, { scope: "slots", resource: "测试场馆一号", date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "slots_unverified"},
		{"origin changed", `
location = { origin: "https://dndxyyg.example.com", pathname: "/yy-sys/pc/home" };
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "origin_unverified"},
		{"route changed", `
location = { origin: "https://dndxyyg.seu.edu.cn", pathname: "/login" };
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "route_unverified"},
		{"login required", `
loginReply = true;
const outcome = await readSports(page, { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 });
console.log(JSON.stringify(outcome));`, "login_required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := sportsScript(t, test.scenario)
			if reply["state"] != test.state {
				t.Fatalf("state = %v, want %v: %v", reply["state"], test.state, reply)
			}
			if test.name == "empty appointments" && (reply["count"] != float64(0) || reply["empty"] != true) {
				t.Fatal(reply)
			}
			if test.name == "graphql errors" {
				errors := reply["errors"].([]any)
				if len(errors) != 1 || errors[0] != "boom 000" {
					t.Fatalf("errors must be digit-masked: %v", errors)
				}
			}
		})
	}
}

// 脚本只读：不得出现写操作调用、写操作按钮字样与 mutation。
func TestSportsScriptIsReadOnly(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("browser", "sports.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, forbidden := range []string{
		".click(", ".submit(", "setAttribute", "innerHTML", ".value =", "document.write",
		"提交预约", "取消预约", "批量取消", "立即预约", "确认预约", "借用教室", "申请借用",
		"mutation ", "saveAppointmentInformation", "deleteAppointmentInformation",
		"updateAppointmentInformation", "batchDelete",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("sports.js must stay read-only, found %q", forbidden)
		}
	}
}

// 离线合成 driver：把脚本回执原样吐回来，并记录 Go 侧拼给浏览器的输入。
func stubSportsBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installBrowserHook(t, stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Default:    stubRule{Reply: reply},
	})
	t.Setenv("PATH", bin)
	return calls
}

func TestSportsSchema(t *testing.T) {
	schema := readResult(t, 0, "schema", "sports")
	if schema["authentication"] != "browser_session" || schema["effect"] != "read" {
		t.Fatal(schema)
	}
	flags := map[string]object{}
	for _, parameter := range schema["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	if len(flags) != 11 || flags["resources"]["type"] != "boolean" || flags["refresh"]["type"] != "boolean" || flags["resource"]["default"] != "" || flags["campus"] == nil || flags["keyword"] == nil || flags["include-test"] == nil ||
		flags["limit"]["type"] != "integer" || flags["limit"]["default"] != float64(0) ||
		flags["offset"]["type"] != "integer" || flags["space"]["default"] != nil ||
		flags["resume"]["type"] != "boolean" {
		t.Fatal(flags)
	}
}

func TestSportsAppointmentsCommand(t *testing.T) {
	calls := stubSportsBrowser(t, `{"state":"ok","scope":"my_appointments","service":"体育场馆预约","limit":10,"offset":0,`+
		`"total_count":39,"count":1,"empty":false,"appointments":[{"id":"A1","resource":"测试场馆一号",`+
		`"appointment_date":1796659200000,"appointment_date_text":"2026-12-08","start":"08:00","end":"09:00",`+
		`"state":0,"audit_status":"0","person_times":1}],"notes":["说明"],"space":9,"new_space":true}`)
	body := readResult(t, 0, "sports")
	if body["state"] != "ok" || body["scope"] != "my_appointments" || body["service"] != sportsService ||
		body["limit"] != float64(10) || body["offset"] != float64(0) || body["total_count"] != float64(39) ||
		body["count"] != float64(1) || body["empty"] != false {
		t.Fatal(body)
	}
	record := object(body["appointments"].([]any)[0].(map[string]any))
	if record["id"] != "A1" || record["resource"] != "测试场馆一号" || record["state"] != float64(0) ||
		record["person_times"] != float64(1) {
		t.Fatal(record)
	}
	if len(body["notes"].([]any)) != 1 || body["space"] != float64(9) {
		t.Fatal(body)
	}
	wire, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"scope":"appointments"`) || !strings.Contains(string(wire), `"limit":10`) ||
		!strings.Contains(string(wire), `"offset":0`) {
		t.Fatalf("browser input = %q", wire)
	}
}

func TestSportsResourcesAndSlotsCommand(t *testing.T) {
	stubSportsBrowser(t, `{"state":"ok","scope":"resources","service":"体育场馆预约","count":1,"empty":false,`+
		`"resources":[{"id":"RES1","name":"测试场馆一号","type":"羽毛球场","capacity":"4","available_number":2}],"notes":["说明"]}`)
	body := readResult(t, 0, "sports", "--resources")
	if body["state"] != "ok" || body["scope"] != "resources" || body["count"] != float64(1) {
		t.Fatal(body)
	}
	stubSportsBrowser(t, `{"state":"ok","scope":"resource_slots","service":"体育场馆预约","resource":"测试场馆一号",`+
		`"resource_query":"测试场馆一号","resource_type":"羽毛球场","date":"2026-12-08","count":1,"empty":false,`+
		`"slots":[{"start":"08:00","end":"09:00","can_appointment_number":1,"can_appointment_number_desc":"余1"}],`+
		`"notes":["说明"]}`)
	slots := readResult(t, 0, "sports", "--resource", " 测试场馆一号 ", "--date", "2026-12-08")
	if slots["state"] != "ok" || slots["scope"] != "resource_slots" || slots["resource"] != "测试场馆一号" ||
		slots["resource_type"] != "羽毛球场" || slots["date"] != "2026-12-08" {
		t.Fatal(slots)
	}
	slot := object(slots["slots"].([]any)[0].(map[string]any))
	if slot["start"] != "08:00" || slot["can_appointment_number"] != float64(1) {
		t.Fatal(slot)
	}
}

func TestSportsRejectsMismatchAndBrokenReplies(t *testing.T) {
	for _, test := range []struct {
		name, reply string
		args        []string
		reason      string
	}{
		{"scope differs", `{"state":"ok","scope":"resources","resources":[],"notes":["说明"]}`,
			[]string{"sports"}, "回执范围无法核验"},
		{"limit differs", `{"state":"ok","scope":"my_appointments","limit":20,"offset":0,"total_count":0,"appointments":[]}`,
			[]string{"sports"}, "分页大小与查询条件不一致"},
		{"offset differs", `{"state":"ok","scope":"my_appointments","limit":10,"offset":10,"total_count":0,"appointments":[]}`,
			[]string{"sports"}, "分页偏移与查询条件不一致"},
		{"total broken", `{"state":"ok","scope":"my_appointments","limit":10,"offset":0,"total_count":"39","appointments":[]}`,
			[]string{"sports"}, "总数无法核验"},
		{"appointments missing", `{"state":"ok","scope":"my_appointments","limit":10,"offset":0,"total_count":0}`,
			[]string{"sports"}, "预约列表无法核验"},
		{"appointment without id", `{"state":"ok","scope":"my_appointments","limit":10,"offset":0,"total_count":1,` +
			`"appointments":[{"id":"","resource":"x","start":"08:00","end":"09:00","appointment_date_text":"2026-12-08"}]}`,
			[]string{"sports"}, "预约记录无法核验"},
		{"appointment duplicated", `{"state":"ok","scope":"my_appointments","limit":10,"offset":0,"total_count":2,` +
			`"appointments":[{"id":"A1","resource":"x","start":"08:00","end":"09:00","appointment_date_text":"2026-12-08"},` +
			`{"id":"A1","resource":"y","start":"08:00","end":"09:00","appointment_date_text":"2026-12-08"}]}`,
			[]string{"sports"}, "预约编号重复"},
		{"appointment time broken", `{"state":"ok","scope":"my_appointments","limit":10,"offset":0,"total_count":1,` +
			`"appointments":[{"id":"A1","resource":"x","start":"09:00","end":"08:00","appointment_date_text":"2026-12-08"}]}`,
			[]string{"sports"}, "预约时段无法核验"},
		{"appointment date text missing", `{"state":"ok","scope":"my_appointments","limit":10,"offset":0,"total_count":1,` +
			`"appointments":[{"id":"A1","resource":"x","start":"08:00","end":"09:00"}]}`,
			[]string{"sports"}, "预约日期无法核验"},
		{"resources missing", `{"state":"ok","scope":"resources"}`, []string{"sports", "--resources"}, "资源列表无法核验"},
		{"resource without name", `{"state":"ok","scope":"resources","resources":[{"id":"RES1","name":""}]}`,
			[]string{"sports", "--resources"}, "资源名称无法核验"},
		{"resource without id", `{"state":"ok","scope":"resources","resources":[{"id":"","name":"x"}]}`,
			[]string{"sports", "--resources"}, "资源名称无法核验"},
		{"resource duplicated", `{"state":"ok","scope":"resources","resources":[{"id":"RES1","name":"x"},{"id":"RES1","name":"y"}]}`,
			[]string{"sports", "--resources"}, "资源编码重复"},
		{"slot resource missing", `{"state":"ok","scope":"resource_slots","resource":"","resource_query":"测试场馆一号","date":"2026-12-08","slots":[]}`,
			[]string{"sports", "--resource", "测试场馆一号", "--date", "2026-12-08"}, "页面资源无法核验"},
		{"slot query differs", `{"state":"ok","scope":"resource_slots","resource":"测试场馆一号","resource_query":"别的","date":"2026-12-08","slots":[]}`,
			[]string{"sports", "--resource", "测试场馆一号", "--date", "2026-12-08"}, "页面资源与查询条件不一致"},
		{"slot date differs", `{"state":"ok","scope":"resource_slots","resource":"测试场馆一号","resource_query":"测试场馆一号","date":"2026-12-09","slots":[]}`,
			[]string{"sports", "--resource", "测试场馆一号", "--date", "2026-12-08"}, "页面日期与查询条件不一致"},
		{"slots missing", `{"state":"ok","scope":"resource_slots","resource":"测试场馆一号","resource_query":"测试场馆一号","date":"2026-12-08"}`,
			[]string{"sports", "--resource", "测试场馆一号", "--date", "2026-12-08"}, "时段列表无法核验"},
		{"slot time broken", `{"state":"ok","scope":"resource_slots","resource":"测试场馆一号","resource_query":"测试场馆一号","date":"2026-12-08",` +
			`"slots":[{"start":"09:00","end":"08:00","can_appointment_number":1}]}`,
			[]string{"sports", "--resource", "测试场馆一号", "--date", "2026-12-08"}, "时段无法核验"},
		{"notes broken", `{"state":"ok","scope":"resources","resources":[],"notes":[]}`,
			[]string{"sports", "--resources"}, "说明无法核验"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubSportsBrowser(t, test.reply)
			body := readResult(t, 1, test.args...)
			if body["state"] != "sports_unverified" || !strings.Contains(body["reason"].(string), test.reason) {
				t.Fatal(body)
			}
		})
	}
}

func TestSportsPassesBrowserStates(t *testing.T) {
	for _, state := range []string{
		"login_required", "login_pending", "resume_required", "sports_space_missing",
		"origin_unverified", "route_unverified", "session_unverified", "request_unverified",
		"query_rejected", "request_failed", "response_unverified", "resources_unverified",
		"resource_not_found", "resource_ambiguous", "slots_unverified", "appointments_unverified",
		"browser_error", "browser_timeout",
	} {
		t.Run(state, func(t *testing.T) {
			stubSportsBrowser(t, `{"state":"`+state+`","space":8,"new_space":true}`)
			body := readResult(t, 1, "sports")
			if body["state"] != state || body["space"] != float64(8) {
				t.Fatal(body)
			}
		})
	}
}

func TestSportsUsage(t *testing.T) {
	calls := stubSportsBrowser(t, `{"state":"ok","scope":"resources","resources":[],"notes":["说明"]}`)
	for _, test := range []struct {
		name, flags, diagnostic string
	}{
		{"resources with resource", "--resources --resource=测试场馆一号", "--resources"},
		{"date without resource", "--date=2026-12-08", "--resource"},
		{"bad date", "--resource=测试场馆一号 --date=2026-13-01", "--date"},
		{"date not a date", "--resource=测试场馆一号 --date=明天", "--date"},
		{"zero limit", "--limit=0", "--limit"},
		{"huge limit", "--limit=101", "--limit"},
		{"limit not a number", "--limit=很多", "--limit"},
		{"negative offset", "--offset=-1", "--offset"},
		{"offset not a number", "--offset=第二页", "--offset"},
		{"resume without space", "--resume", "--space"},
		{"zero space", "--space=0", "正整数"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, output, stderr := invoke(append([]string{"sports"}, strings.Fields(test.flags)...)...)
			if code != 2 || output != "" || !strings.Contains(stderr, test.diagnostic) {
				t.Fatalf("status %d, stdout %q, stderr %q", code, output, stderr)
			}
		})
	}
	if _, err := sportsDate(" 2026-12-08 "); err != nil {
		t.Fatal(err)
	}
	if _, err := sportsLimit(10); err != nil {
		t.Fatal(err)
	}
	if _, err := sportsOffset(0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("browser was called for a usage error: %v", err)
	}
}

// 新空间第一次进站：页面已在业务路径，但会话还没写进 localStorage。等它写好再问一次；
// 一直等不到才照原样报 store_missing。
func TestSportsScriptWaitsForTheSessionStore(t *testing.T) {
	reply := sportsScript(t, `
const saved = storage;
replies["findAppointmentInformationAllForMobile"] = page1([appointment()]);
const request = { scope: "appointments", resource: null, date: "2026-12-08", limit: 10, offset: 0 };
let waits = 0;
storage = {};
page.waitForFunction = async (ready, arg) => {
  waits += 1;
  if (ready(arg)) throw new Error("store should not be ready yet");
  storage = saved;
  if (!ready(arg)) throw new Error("store should be ready now");
};
const late = await readSports(page, request);
const lateWaits = waits;
storage = {};
page.waitForFunction = async () => { waits += 1; throw new Error("timeout"); };
const never = await readSports(page, request);
console.log(JSON.stringify({ late, lateWaits, never, waits }));
`)
	if late := object(reply["late"].(map[string]any)); late["state"] != "ok" || late["count"] != float64(1) {
		t.Fatal(late)
	}
	never := object(reply["never"].(map[string]any))
	if never["state"] != "session_unverified" || never["reason"] != "store_missing" {
		t.Fatal(never)
	}
	if reply["lateWaits"] != float64(1) || reply["waits"] != float64(2) {
		t.Fatal(reply["lateWaits"], reply["waits"])
	}
}
