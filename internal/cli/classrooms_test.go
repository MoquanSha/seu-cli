package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 全部为合成测试数据，不来自任何真实账户页面。
// classroomsScript 用合成页面跑内嵌脚本，解出场景打印的那一行 JSON。
func classroomsScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, classroomsFixture+readClassrooms+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

// 合成台：脚本只用到 open / lookupTask / task.pages / page.evaluate，
// 页面里的 fetch 与 location 由场景自己摆。
const classroomsFixture = `
const emitted = [];
const emit = value => emitted.push(value);
const input = { campus: null, building: null, date: "2026-12-08", seats: null, space: null, resume: false };
const opened = [];
let loginReply = false;
async function open(_page, url) { opened.push(url); return loginReply; }
let lookupReply = null;
const task = { spaceId: 7, pages: async () => [page], tabs: async () => [{ page: 1 }] };
async function lookupTask() { return lookupReply ?? { task, newSpace: true }; }
const evaluate = (fn, arg) => fn(arg);
const page = { evaluate };
let location = { origin: "https://its.seu.edu.cn", pathname: "/its/crb/front/" };
let replies = {};
let bodies = [];
const fetch = async (path, init) => {
  bodies.push({ path, body: JSON.parse(init.body) });
  const reply = replies[path];
  if (!reply) throw new Error("unexpected path " + path);
  if (typeof reply.raw === "string") return { status: reply.status, text: async () => reply.raw };
  return { status: 200, text: async () => JSON.stringify(reply) };
};
const envelope = data => ({ code: 200, data, info: "success", success: true });
const tree = () => envelope([
  { label: "测试校区甲", value: "C1", children: [
    { label: "测试楼一", value: "B1", children: null },
    { label: "测试楼二", value: "B2", children: null },
  ] },
  { label: "测试校区乙", value: "C2", children: [] },
]);
const order = (over = {}) => ({
  occupancyDate: "2026-12-08", startTime: "08:00", endTime: "09:40",
  occupancyType: "1", occupancyTypeName: "上课占用", occupancyReason: "不该出现",
  processId: "P-1", classroomUser: "某人", phoneNum: "000", ...over,
});
const classroom = (over = {}) => ({
  classroomCode: "R101", classroomName: "测试楼一-101", campusCode: "C1", campusName: "测试校区甲",
  teachingBuildingCode: "B1", teachingBuildingName: "测试楼一", floor: "1",
  classSeatingCapacity: "60", examSeatingCapacity: "40", classroomTypeCode: "01",
  classroomTypeCodeName: "多媒体", allowClassBooking: "1", allowSelfStudy: "0", outletCount: 4,
  operatorName: "不该出现", operatorSeuCardId: "不该出现",
  usageConfig: { usageStatus: "1", usableRange: "[]", operatorName: "不该出现" },
  bookingOrderList: [order()], ...over,
});
`

func TestClassroomsScriptTree(t *testing.T) {
	reply := classroomsScript(t, `
replies["/its/crb/back/api/building/booking/tree"] = tree();
const outcome = await readClassrooms(page, { campus: null, building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));
`)
	if reply["state"] != "ok" || reply["scope"] != "campus_tree" || reply["count"] != float64(2) {
		t.Fatal(reply)
	}
	campuses := reply["campuses"].([]any)
	first := object(campuses[0].(map[string]any))
	if first["name"] != "测试校区甲" || first["code"] != "C1" || len(first["buildings"].([]any)) != 2 {
		t.Fatal(first)
	}
	if second := object(campuses[1].(map[string]any)); len(second["buildings"].([]any)) != 0 {
		t.Fatal(second)
	}
}

func TestClassroomsScriptOccupancy(t *testing.T) {
	reply := classroomsScript(t, `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([
  classroom(),
  classroom({ classroomCode: "R102", classroomName: "测试楼一-102", bookingOrderList: [] }),
]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: "测试楼一", date: "2026-12-08", seats: 50 });
console.log(JSON.stringify({ outcome, body: bodies[bodies.length - 1].body }));
`)
	if outcome := object(reply["outcome"].(map[string]any)); outcome["state"] != "ok" ||
		outcome["scope"] != "classroom_occupancy" || outcome["count"] != float64(2) {
		t.Fatal(reply)
	}
	outcome := object(reply["outcome"].(map[string]any))
	if outcome["campus"] != "测试校区甲" || outcome["building"] != "测试楼一" || outcome["date"] != "2026-12-08" {
		t.Fatal(outcome)
	}
	if outcome["empty"] != false {
		t.Fatal(outcome)
	}
	rows := outcome["classrooms"].([]any)
	first := object(rows[0].(map[string]any))
	if first["classroom_code"] != "R101" || first["occupied"] != true || first["seats"] != "60" ||
		first["usage_status"] != "1" || first["outlets"] != float64(4) {
		t.Fatal(first)
	}
	occupancy := first["occupancy"].([]any)
	segment := object(occupancy[0].(map[string]any))
	if segment["start"] != "08:00" || segment["end"] != "09:40" || segment["type"] != "上课占用" ||
		segment["type_code"] != "1" || len(segment) != 4 {
		t.Fatal(segment)
	}
	if second := object(rows[1].(map[string]any)); second["occupied"] != false || len(second["occupancy"].([]any)) != 0 {
		t.Fatal(second)
	}
	// 借用事由、流程号、借用人、电话与操作人一律不能进教室回执。
	raw, err := json.Marshal(outcome["classrooms"])
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"不该出现", "P-1", "某人", "occupancyReason", "processId", "phoneNum", "operatorName"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("leaked %q: %s", leaked, raw)
		}
	}
	body := object(reply["body"].(map[string]any))
	if body["campusCode"] != "C1" || body["teachingBuildingCode"] != "B1" ||
		body["classSeatingCapacityNum"] != float64(50) || len(body) != 4 {
		t.Fatal(body)
	}
	if dates := body["bookingDateList"].([]any); len(dates) != 1 || dates[0] != "2026-12-08" {
		t.Fatal(body)
	}
}

func TestClassroomsScriptEmptyAndStates(t *testing.T) {
	for _, test := range []struct {
		name, scenario, state string
	}{
		{"empty", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "ok"},
		{"unknown campus", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
const outcome = await readClassrooms(page, { campus: "不存在", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "campus_not_found"},
		{"ambiguous campus", `
replies["/its/crb/back/api/building/booking/tree"] = envelope([
  { label: "同名", value: "C1", children: [] }, { label: "同名", value: "C2", children: [] },
]);
const outcome = await readClassrooms(page, { campus: "同名", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "campus_ambiguous"},
		{"unknown building", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: "没有这栋楼", date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "building_not_found"},
		{"tree not a list", `
replies["/its/crb/back/api/building/booking/tree"] = envelope({ label: "x" });
const outcome = await readClassrooms(page, { campus: null, building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "tree_unverified"},
		{"tree identity missing", `
replies["/its/crb/back/api/building/booking/tree"] = envelope([{ label: "", value: "C1", children: [] }]);
const outcome = await readClassrooms(page, { campus: null, building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "tree_unverified"},
		{"server rejected", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = { code: 500, data: null, info: "查询失败", success: false };
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "query_rejected"},
		{"envelope changed", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = { rows: [] };
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "response_unverified"},
		{"rows not a list", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope({ rows: 1 });
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "rows_unverified"},
		{"row identity missing", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([classroom({ classroomName: "" })]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "rows_unverified"},
		{"duplicate classroom", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([classroom(), classroom()]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "rows_unverified"},
		{"occupancy not a list", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([classroom({ bookingOrderList: {} })]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "rows_unverified"},
		{"occupancy date mismatch", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([classroom({ bookingOrderList: [order({ occupancyDate: "2026-12-09" })] })]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "occupancy_unverified"},
		{"occupancy time broken", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([classroom({ bookingOrderList: [order({ startTime: "09:40", endTime: "08:00" })] })]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "occupancy_unverified"},
		{"occupancy type missing", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([classroom({ bookingOrderList: [order({ occupancyTypeName: "" })] })]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "occupancy_unverified"},
		{"field type changed", `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([classroom({ outletCount: "4" })]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "rows_unverified"},
		{"origin changed", `
location = { origin: "https://its.example.com", pathname: "/its/crb/front/" };
replies["/its/crb/back/api/building/booking/tree"] = tree();
const outcome = await readClassrooms(page, { campus: null, building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "origin_unverified"},
		{"route changed", `
location = { origin: "https://its.seu.edu.cn", pathname: "/login" };
replies["/its/crb/back/api/building/booking/tree"] = tree();
const outcome = await readClassrooms(page, { campus: null, building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "route_unverified"},
		{"login required", `
loginReply = true;
const outcome = await readClassrooms(page, { campus: null, building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));`, "login_required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := classroomsScript(t, test.scenario)
			if reply["state"] != test.state {
				t.Fatalf("state = %v, want %v: %v", reply["state"], test.state, reply)
			}
			if test.name == "empty" && (reply["count"] != float64(0) || reply["empty"] != true) {
				t.Fatal(reply)
			}
		})
	}
}

// bookingOrderList 为 null 是服务端自己表明「无占用记录」：按空列表处理并报出这样的行数。
// 简称：先精确匹配（名称或编码），无命中再按去掉「校区」等后缀后的相等、前缀或包含匹配；
// 命中多条报歧义并给候选，找不到时附上可选值。
func TestClassroomsScriptShortNames(t *testing.T) {
	reply := classroomsScript(t, `
const shortTree = () => envelope([
  { label: "甲湖校区", value: "C1", children: [
    { label: "教一北楼", value: "B1", children: null },
    { label: "教一南楼", value: "B2", children: null },
  ] },
  { label: "乙桥校区", value: "C2", children: [{ label: "教一", value: "B3", children: null }] },
]);
replies["/its/crb/back/api/building/booking/tree"] = shortTree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([]);
const shortCampus = await readClassrooms(page, { campus: "甲湖", building: null, date: "2026-12-08", seats: null });
const byCode = await readClassrooms(page, { campus: "C2", building: "B3", date: "2026-12-08", seats: null });
const ambiguousBuilding = await readClassrooms(page, { campus: "甲湖校区", building: "教一", date: "2026-12-08", seats: null });
const unknownCampus = await readClassrooms(page, { campus: "丙山", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify({ shortCampus, byCode, ambiguousBuilding, unknownCampus, body: bodies[bodies.length - 1].body }));
`)
	shortCampus := object(reply["shortCampus"].(map[string]any))
	if shortCampus["state"] != "ok" || shortCampus["campus"] != "甲湖校区" || shortCampus["campus_code"] != "C1" ||
		shortCampus["campus_query"] != "甲湖" || shortCampus["campus_match"] != "short" {
		t.Fatal(shortCampus)
	}
	// 编码与全称仍然优先精确命中，行为不变。
	byCode := object(reply["byCode"].(map[string]any))
	if byCode["state"] != "ok" || byCode["campus"] != "乙桥校区" || byCode["campus_match"] != "exact" ||
		byCode["building"] != "教一" || byCode["building_match"] != "exact" {
		t.Fatal(byCode)
	}
	ambiguous := object(reply["ambiguousBuilding"].(map[string]any))
	if ambiguous["state"] != "building_ambiguous" || ambiguous["wanted"] != "教一" || ambiguous["matches"] != float64(2) ||
		len(ambiguous["candidates"].([]any)) != 2 {
		t.Fatal(ambiguous)
	}
	if candidate := object(ambiguous["candidates"].([]any)[0].(map[string]any)); candidate["name"] != "教一北楼" ||
		candidate["code"] != "B1" {
		t.Fatal(candidate)
	}
	unknown := object(reply["unknownCampus"].(map[string]any))
	if unknown["state"] != "campus_not_found" || unknown["wanted"] != "丙山" || len(unknown["available"].([]any)) != 2 {
		t.Fatal(unknown)
	}
	if option := object(unknown["available"].([]any)[0].(map[string]any)); option["name"] != "甲湖校区" || option["code"] != "C1" {
		t.Fatal(option)
	}
}

func TestClassroomsScriptNullOccupancy(t *testing.T) {
	reply := classroomsScript(t, `
replies["/its/crb/back/api/building/booking/tree"] = tree();
replies["/its/crb/back/api/booking/classroom/list"] = envelope([
  classroom({ bookingOrderList: null }), classroom({ classroomCode: "R102", classroomName: "测试楼一-102" }),
]);
const outcome = await readClassrooms(page, { campus: "测试校区甲", building: null, date: "2026-12-08", seats: null });
console.log(JSON.stringify(outcome));
`)
	if reply["state"] != "ok" || reply["count"] != float64(2) || reply["null_occupancy_rows"] != float64(1) {
		t.Fatal(reply)
	}
	first := object(reply["classrooms"].([]any)[0].(map[string]any))
	if first["occupied"] != false || len(first["occupancy"].([]any)) != 0 {
		t.Fatal(first)
	}
}

func TestClassroomsScriptRunReportsSpace(t *testing.T) {
	reply := classroomsScript(t, `
replies["/its/crb/back/api/building/booking/tree"] = tree();
await run();
console.log(JSON.stringify(emitted[emitted.length - 1]));
`)
	if reply["state"] != "ok" || reply["space"] != float64(7) || reply["new_space"] != true {
		t.Fatal(reply)
	}
}

// 脚本只读：不得出现写操作调用与写操作按钮字样。
func TestClassroomsScriptIsReadOnly(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("browser", "classrooms.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, forbidden := range []string{
		".click(", ".submit(", "setAttribute", "innerHTML", ".value =", "document.write",
		"提交预约", "取消预约", "借用教室", "申请借用", "批量取消", "立即预约", "确认预约",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("classrooms.js must stay read-only, found %q", forbidden)
		}
	}
}

// 离线合成 driver：把脚本回执原样吐回来，并记录 Go 侧拼给浏览器的输入。
func stubClassroomsBrowser(t *testing.T, reply string) string {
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

func TestClassroomsSchema(t *testing.T) {
	schema := readResult(t, 0, "schema", "classrooms")
	if schema["authentication"] != "browser_session" || schema["effect"] != "read" {
		t.Fatal(schema)
	}
	flags := map[string]object{}
	for _, parameter := range schema["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	if len(flags) != 6 || flags["campus"]["type"] != "string" || flags["campus"]["default"] != "" ||
		flags["seats"]["type"] != "integer" || flags["seats"]["default"] != float64(0) ||
		flags["space"]["default"] != nil || flags["resume"]["type"] != "boolean" {
		t.Fatal(flags)
	}
}

func TestClassroomsTreeCommand(t *testing.T) {
	calls := stubClassroomsBrowser(t, `{"state":"ok","scope":"campus_tree","service":"教室查借","count":1,"empty":false,`+
		`"campuses":[{"name":"测试校区甲","code":"C1","buildings":[{"name":"测试楼一","code":"B1"}]}],`+
		`"notes":["说明"],"space":9,"new_space":true}`)
	body := readResult(t, 0, "classrooms")
	if body["state"] != "ok" || body["scope"] != "campus_tree" || body["count"] != float64(1) ||
		body["service"] != classroomsService || body["empty"] != false {
		t.Fatal(body)
	}
	if len(body["notes"].([]any)) != 1 || body["space"] != float64(9) {
		t.Fatal(body)
	}
	wire, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"campus":""`) || !strings.Contains(string(wire), `"building":""`) ||
		!strings.Contains(string(wire), `"date":"`) {
		t.Fatalf("browser input = %q", wire)
	}
}

func TestClassroomsOccupancyCommand(t *testing.T) {
	stubClassroomsBrowser(t, `{"state":"ok","scope":"classroom_occupancy","service":"教室查借","campus":"测试校区甲",`+
		`"campus_code":"C1","campus_query":"测试校区甲","campus_match":"exact",`+
		`"building":"测试楼一","building_code":"B1","building_query":"测试楼一","building_match":"exact",`+
		`"date":"2026-12-08","seats":50,"count":1,"empty":false,`+
		`"null_occupancy_rows":0,`+
		`"classrooms":[{"classroom_code":"R101","classroom_name":"测试楼一-101","occupied":true,`+
		`"occupancy":[{"start":"08:00","end":"09:40","type":"上课占用","type_code":"1"}],`+
		`"seats":"60","outlets":4,"usage_status":"1"}],"notes":["说明"]}`)
	body := readResult(t, 0, "classrooms", "--campus", " 测试校区甲 ", "--building", "测试楼一",
		"--date", "2026-12-08", "--seats", "50")
	if body["state"] != "ok" || body["campus"] != "测试校区甲" || body["building"] != "测试楼一" ||
		body["campus_query"] != "测试校区甲" || body["campus_match"] != "exact" ||
		body["building_query"] != "测试楼一" || body["building_match"] != "exact" ||
		body["date"] != "2026-12-08" || body["seats"] != float64(50) || body["count"] != float64(1) {
		t.Fatal(body)
	}
	row := object(body["classrooms"].([]any)[0].(map[string]any))
	if row["classroom_code"] != "R101" || row["occupied"] != true || row["outlets"] != float64(4) ||
		len(row["occupancy"].([]any)) != 1 {
		t.Fatal(row)
	}
}

// 简称命中时回执里的 campus / building 是解析出来的名称，与查询值不同；
// Go 侧按 campus_query / building_query 与匹配方式复核，不要求名称等于查询值。
func TestClassroomsAcceptsShortNameMatch(t *testing.T) {
	stubClassroomsBrowser(t, `{"state":"ok","scope":"classroom_occupancy","service":"教室查借","campus":"甲湖校区",`+
		`"campus_code":"C1","campus_query":"甲湖","campus_match":"short","building":"教一北楼","building_code":"B1",`+
		`"building_query":"教一北","building_match":"short","date":"2026-12-08","count":0,"empty":true,`+
		`"null_occupancy_rows":0,"classrooms":[],"notes":["说明"]}`)
	body := readResult(t, 0, "classrooms", "--campus", "甲湖", "--building", "教一北", "--date", "2026-12-08")
	if body["state"] != "ok" || body["campus"] != "甲湖校区" || body["campus_code"] != "C1" ||
		body["campus_query"] != "甲湖" || body["campus_match"] != "short" ||
		body["building"] != "教一北楼" || body["building_query"] != "教一北" || body["building_match"] != "short" {
		t.Fatal(body)
	}
}

func TestClassroomsRejectsMismatchAndBrokenReplies(t *testing.T) {
	for _, test := range []struct{ name, reply, reason string }{
		{"campus query differs", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"别的查询","campus_match":"exact","date":"2026-12-08","classrooms":[]}`, "页面校区与查询条件不一致"},
		{"campus differs", `{"state":"ok","scope":"classroom_occupancy","campus":"别的校区","campus_code":"C9",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08","classrooms":[]}`, "页面校区与查询条件不一致"},
		{"campus match broken", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"fuzzy","date":"2026-12-08","classrooms":[]}`, "校区匹配方式无法核验"},
		{"campus code missing", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08","classrooms":[]}`, "校区编码无法核验"},
		{"date differs", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-09","classrooms":[]}`, "页面日期与查询条件不一致"},
		{"classrooms missing", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08"}`, "教室列表无法核验"},
		{"classrooms null", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08","classrooms":null}`, "教室列表无法核验"},
		{"classroom without code", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08",` +
			`"classrooms":[{"classroom_code":"","classroom_name":"x","occupancy":[]}]}`, "教室名称无法核验"},
		{"duplicate classroom", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08",` +
			`"classrooms":[{"classroom_code":"R1","classroom_name":"x","occupancy":[]},{"classroom_code":"R1","classroom_name":"y","occupancy":[]}]}`, "教室编码重复"},
		{"occupancy null", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08",` +
			`"classrooms":[{"classroom_code":"R1","classroom_name":"x","occupancy":null}]}`, "占用记录无法核验"},
		{"segment broken", `{"state":"ok","scope":"classroom_occupancy","campus":"测试校区甲","campus_code":"C1",` +
			`"campus_query":"测试校区甲","campus_match":"exact","date":"2026-12-08",` +
			`"classrooms":[{"classroom_code":"R1","classroom_name":"x","occupancy":[{"start":"09:00","end":"08:00","type":"上课占用"}]}]}`, "占用时间段无法核验"},
		{"unknown scope", `{"state":"ok","scope":"something_else"}`, "回执范围无法核验"},
		{"tree missing", `{"state":"ok","scope":"campus_tree"}`, "校区列表无法核验"},
		{"tree building broken", `{"state":"ok","scope":"campus_tree","campuses":[{"name":"甲","code":"C1","buildings":[{"name":"","code":"B1"}]}]}`, "楼宇列表无法核验"},
		{"notes broken", `{"state":"ok","scope":"campus_tree","campuses":[],"notes":[]}`, "说明无法核验"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubClassroomsBrowser(t, test.reply)
			args := []string{"classrooms", "--campus", "测试校区甲", "--date", "2026-12-08"}
			if strings.Contains(test.reply, "campus_tree") {
				args = []string{"classrooms"}
			}
			body := readResult(t, 1, args...)
			if body["state"] != "classrooms_unverified" || !strings.Contains(body["reason"].(string), test.reason) {
				t.Fatal(body)
			}
		})
	}
}

func TestClassroomsPassesBrowserStates(t *testing.T) {
	for _, state := range []string{
		"login_required", "login_pending", "resume_required", "classrooms_space_missing",
		"origin_unverified", "route_unverified", "tree_unverified", "campus_not_found",
		"campus_ambiguous", "building_not_found", "building_ambiguous", "query_rejected",
		"request_failed", "response_unverified", "rows_unverified", "occupancy_unverified",
		"browser_error", "browser_timeout",
	} {
		t.Run(state, func(t *testing.T) {
			stubClassroomsBrowser(t, `{"state":"`+state+`","space":8,"new_space":true}`)
			body := readResult(t, 1, "classrooms", "--campus", "测试校区甲", "--date", "2026-12-08")
			if body["state"] != state || body["space"] != float64(8) {
				t.Fatal(body)
			}
		})
	}
}

func TestClassroomsUsage(t *testing.T) {
	calls := stubClassroomsBrowser(t, `{"state":"ok","scope":"campus_tree","campuses":[],"notes":["说明"]}`)
	for _, test := range []struct {
		name, flag, diagnostic string
	}{
		{"building without campus", "--building=测试楼一", "--campus"},
		{"seats without campus", "--seats=50", "--campus"},
		{"bad date", "--date=2026-13-01", "--date"},
		{"date not a date", "--date=明天", "--date"},
		{"zero seats", "--campus=甲 --seats=0", "--seats"},
		{"negative seats", "--campus=甲 --seats=-1", "--seats"},
		{"seats not a number", "--campus=甲 --seats=很多", "--seats"},
		{"resume without space", "--resume", "--space"},
		{"zero space", "--space=0", "正整数"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, output, stderr := invoke(append([]string{"classrooms"}, strings.Fields(test.flag)...)...)
			if code != 2 || output != "" || !strings.Contains(stderr, test.diagnostic) {
				t.Fatalf("status %d, stdout %q, stderr %q", code, output, stderr)
			}
		})
	}
	if _, err := classroomsDate(" 2026-12-08 "); err != nil {
		t.Fatal(err)
	}
	if _, err := classroomsSeats(1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("browser was called for a usage error: %v", err)
	}
}

// 站点整体不给访问时回的是 HTML 提示页（校外实测 HTTP 421）：报 service_unavailable 并带状态码和标题，
// 不再和「接口结构变了」的 response_unverified 混在一起。2xx 却不是 JSON 仍是 response_unverified。
func TestClassroomsScriptTellsBlockedSiteFromBrokenReply(t *testing.T) {
	reply := classroomsScript(t, `
const ask = () => readClassrooms(page, { campus: null, building: null, date: "2026-12-08", seats: null });
replies["/its/crb/back/api/building/booking/tree"] = { status: 421, raw: "<html><head><title> 升级\n维护中 </title></head><body>x</body></html>" };
const blocked = await ask();
replies["/its/crb/back/api/building/booking/tree"] = { status: 502, raw: "Bad Gateway" };
const untitled = await ask();
replies["/its/crb/back/api/building/booking/tree"] = { status: 200, raw: "<html><title>首页</title></html>" };
const broken = await ask();
console.log(JSON.stringify({ blocked, untitled, broken }));`)
	part := func(key string) object { return object(reply[key].(map[string]any)) }
	if blocked := part("blocked"); blocked["state"] != "service_unavailable" || blocked["status"] != float64(421) ||
		blocked["title"] != "升级 维护中" {
		t.Fatal(blocked)
	}
	if untitled := part("untitled"); untitled["state"] != "service_unavailable" || untitled["status"] != float64(502) {
		t.Fatal(untitled)
	} else if _, present := untitled["title"]; present {
		t.Fatal(untitled)
	}
	if broken := part("broken"); broken["state"] != "response_unverified" || broken["status"] != float64(200) {
		t.Fatal(broken)
	}
}
