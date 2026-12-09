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
func stubRepairHistoryBrowser(t *testing.T, reply string) string {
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

func TestRepairHistorySchema(t *testing.T) {
	schema := readResult(t, 0, "schema", "repair", "history")
	if schema["authentication"] != "browser_session" || schema["effect"] != "read" {
		t.Fatal(schema)
	}
	flags := map[string]object{}
	for _, parameter := range schema["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	if len(flags) != 4 || flags["status"]["default"] != "待受理" || flags["status"]["type"] != "string" ||
		flags["status"]["required"] != false || flags["space"]["default"] != nil ||
		flags["resume"]["type"] != "boolean" || flags["page"]["type"] != "integer" ||
		flags["page"]["default"] != float64(1) || flags["page"]["required"] != false {
		t.Fatal(flags)
	}
	detail := readResult(t, 0, "schema", "repair", "detail")
	if detail["authentication"] != "browser_session" || detail["effect"] != "read" {
		t.Fatal(detail)
	}
	detailFlags := map[string]object{}
	parameters := detail["parameters"].([]any)
	for _, parameter := range parameters {
		flag := object(parameter.(map[string]any))
		detailFlags[flag["name"].(string)] = flag
	}
	if len(parameters) != 5 || detailFlags["code"]["nargs"] != "1" || detailFlags["page"]["default"] != float64(1) {
		t.Fatal(detailFlags)
	}
	group := readResult(t, 0, "schema", "repair")
	var paths []string
	for _, command := range group["commands"].([]any) {
		var parts []string
		for _, part := range object(command.(map[string]any))["command"].([]any) {
			parts = append(parts, part.(string))
		}
		paths = append(paths, strings.Join(parts, " "))
	}
	if !slices.Contains(paths, "repair history") || !slices.Contains(paths, "repair detail") || len(paths) != 6 {
		t.Fatal(paths)
	}
}

func TestRepairHistoryStatusFlag(t *testing.T) {
	for _, test := range []struct {
		name         string
		flags        []string
		status, wire string
	}{
		{"default", nil, "待受理", `{"resume":false,"space":null,"status":"待受理","url":"https://jsjb.seu.edu.cn/h5/"}`},
		{"explicit", []string{"--status", "已取消"}, "已取消", `{"resume":false,"space":null,"status":"已取消","url":"https://jsjb.seu.edu.cn/h5/"}`},
		{"resume", []string{"--status=待评价", "--resume", "--space", "08"}, "待评价", `{"resume":true,"space":8,"status":"待评价","url":"https://jsjb.seu.edu.cn/h5/"}`},
		// 省略 --page 时 driver 输入回执必须与 0.4.0 逐字节一致。
		{"page one", []string{"--status=已评价", "--page", "1"}, "已评价", `{"page":1,"resume":false,"space":null,"status":"已评价","url":"https://jsjb.seu.edu.cn/h5/"}`},
		{"page two", []string{"--status", "已评价", "--page", "2"}, "已评价", `{"page":2,"resume":false,"space":null,"status":"已评价","url":"https://jsjb.seu.edu.cn/h5/"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubRepairHistoryBrowser(t, `{"state":"empty","status":"`+test.status+`","records":[]}`)
			reply := readResult(t, 0, append([]string{"repair", "history"}, test.flags...)...)
			if reply["state"] != "empty" || reply["status"] != test.status || reply["count"] != float64(0) ||
				reply["scope"] != "visible_batch" || len(reply["records"].([]any)) != 0 {
				t.Fatal(reply)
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

// 省略 --page 时输出也不能多出 page 键，保持 0.4.0 的回执形状。
func TestRepairHistoryPageOutput(t *testing.T) {
	stubRepairHistoryBrowser(t, `{"state":"empty","status":"已评价","records":[]}`)
	if body := readResult(t, 0, "repair", "history", "--status", "已评价"); body["page"] != nil {
		t.Fatalf("default output gained a page key: %v", body)
	}
	stubRepairHistoryBrowser(t, `{"state":"empty","status":"已评价","records":[]}`)
	if body := readResult(t, 0, "repair", "history", "--status", "已评价", "--page", "2"); body["page"] != float64(2) {
		t.Fatalf("page output: %v", body)
	}
}

func TestRepairHistoryStatusUsage(t *testing.T) {
	calls := stubRepairHistoryBrowser(t, `{"state":"empty","records":[]}`)
	for _, test := range []struct {
		name, flag, diagnostic string
	}{
		{"unknown", "--status=已归档", "--status"},
		{"empty", "--status=", "--status"},
		{"wrong case", "--status=待受理。", "--status"},
		{"resume without space", "--resume", "--space"},
		{"zero space", "--space=0", "正整数"},
		{"page zero", "--page=0", "--page"},
		{"page negative", "--page=-1", "--page"},
		{"page not a number", "--page=第二页", "--page"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, output, stderr := invoke("repair", "history", test.flag)
			if code != 2 || output != "" || !strings.Contains(stderr, test.diagnostic) {
				t.Fatalf("status %d, stdout %q, stderr %q", code, output, stderr)
			}
			if _, err := os.Stat(calls); !os.IsNotExist(err) {
				t.Fatalf("browser was called for a usage error: %v", err)
			}
		})
	}
	if _, err := repairHistoryStatus(" 办理中 "); err != nil {
		t.Fatal(err)
	}
	if _, err := repairHistoryPage(1); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []int{0, -1} {
		if _, err := repairHistoryPage(bad); err == nil {
			t.Fatalf("accepted page %d", bad)
		}
	}
}

func TestRepairHistoryRecords(t *testing.T) {
	const firstJSON = `{"code":"JY000000000001","code_text":"诉求编号：JY000000000001","fields":{"反馈日期":"2026/01/01 08:09:10","服务组":"测试服务组","服务分类":"测试分类","诉求内容：":"测试内容","设施地点":"测试地点"}}`
	const secondJSON = `{"code":"BX000000000002","code_text":"诉求编号：BX000000000002","fields":{"反馈日期":"2026/01/02 23:59:59","服务组":"","服务分类":"  "}}`
	stubRepairHistoryBrowser(t, `{"state":"ok","status":"办理中","space":8,"records":[`+firstJSON+`,`+secondJSON+`]}`)
	body := readResult(t, 0, "repair", "history", "--status", "办理中")
	if body["state"] != "ok" || body["count"] != float64(2) || body["scope"] != "visible_batch" ||
		body["service"] != repairService || body["space"] != float64(8) {
		t.Fatal(body)
	}
	records := body["records"].([]any)
	first := object(records[0].(map[string]any))
	if len(first) != 5 || first["code"] != "JY000000000001" || first["status"] != "办理中" ||
		first["date"] != "2026/01/01 08:09:10" || first["service_group"] != "测试服务组" || first["category"] != "测试分类" {
		t.Fatal(first)
	}
	second := object(records[1].(map[string]any))
	if len(second) != 3 || second["code"] != "BX000000000002" || second["date"] != "2026/01/02 23:59:59" {
		t.Fatal(second)
	}
}

func TestRepairHistoryUnverified(t *testing.T) {
	const record = `{"code":"JY000000000001","code_text":"诉求编号：JY000000000001","fields":{"反馈日期":"2026/01/01 08:09:10"}}`
	for _, test := range []struct{ name, fields, reason string }{
		{"duplicate code", `"state":"ok","records":[` + record + `,` + record + `]`, "诉求编号重复"},
		{"code mismatch", `"state":"ok","records":[{"code":"BX1","code_text":"诉求编号：BX2","fields":{"反馈日期":"2026/01/01 08:09:10"}}]`, "诉求编号无法核验"},
		{"missing code", `"state":"ok","records":[{"code":"","code_text":"诉求编号：","fields":{"反馈日期":"2026/01/01 08:09:10"}}]`, "诉求编号无法核验"},
		{"unlabeled code", `"state":"ok","records":[{"code":"BX1","code_text":"编号 BX1","fields":{"反馈日期":"2026/01/01 08:09:10"}}]`, "诉求编号无法核验"},
		{"date only", `"state":"ok","records":[{"code":"BX1","code_text":"诉求编号：BX1","fields":{"反馈日期":"2026-01-01"}}]`, "反馈日期无法核验"},
		{"invalid date", `"state":"ok","records":[{"code":"BX1","code_text":"诉求编号：BX1","fields":{"反馈日期":"2026/13/45 08:09:10"}}]`, "反馈日期无法核验"},
		{"unpadded date", `"state":"ok","records":[{"code":"BX1","code_text":"诉求编号：BX1","fields":{"反馈日期":"2026/1/2 3:04:05"}}]`, "反馈日期无法核验"},
		{"missing date", `"state":"ok","records":[{"code":"BX1","code_text":"诉求编号：BX1","fields":{"服务组":"测试服务组"}}]`, "反馈日期无法核验"},
		{"no records with ok", `"state":"ok","records":[]`, "记录数量不一致"},
		{"records with empty", `"state":"empty","records":[` + record + `]`, "记录数量不一致"},
		{"records missing", `"state":"empty"`, "记录结构无法核验"},
		{"records null", `"state":"empty","records":null`, "记录结构无法核验"},
		{"records not a list", `"state":"ok","records":{"code":"BX1"}`, "记录结构无法核验"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubRepairHistoryBrowser(t, `{"status":"待受理",`+test.fields+`}`)
			body := readResult(t, 1, "repair", "history")
			if body["state"] != "records_unverified" || body["status"] != "待受理" || !strings.Contains(body["reason"].(string), test.reason) {
				t.Fatal(body)
			}
		})
	}
}

func TestRepairHistoryRejectsWrongSelectedStatus(t *testing.T) {
	stubRepairHistoryBrowser(t, `{"state":"empty","status":"已取消","records":[]}`)
	body := readResult(t, 1, "repair", "history", "--status", "办理中")
	if body["state"] != "records_unverified" || body["reason"] != "页面状态与查询条件不一致。" {
		t.Fatal(body)
	}
}

func TestRepairHistoryBrowserStates(t *testing.T) {
	for _, state := range []string{
		"login_required", "login_pending", "resume_required", "history_space_missing",
		"origin_unverified", "route_unverified", "status_unverified", "stale_unverified",
		"list_ambiguous", "history_tab_ambiguous", "browser_error",
		"page_empty", "page_batch_unverified",
	} {
		t.Run(state, func(t *testing.T) {
			stubRepairHistoryBrowser(t, `{"state":"`+state+`","space":8}`)
			body := readResult(t, 1, "repair", "history", "--page", "2")
			if body["state"] != state || body["space"] != float64(8) {
				t.Fatal(body)
			}
		})
	}
}

// 详情回执：只保留六个已验字段和进度的动作/时间，其余一律不进回执。
func TestRepairDetailRecords(t *testing.T) {
	stubRepairHistoryBrowser(t, `{"state":"ok","status":"已评价","space":8,"code":"JY000000000001",`+
		`"fields":{"诉求编号":"JY000000000001","状态":"已评价","反馈日期":"2026/01/01 08:09:10",`+
		`"诉求类型":"测试类型","服务组":"测试服务组","服务分类":"测试分类","诉求内容":"不该出现","联系电话":"00000000000"},`+
		`"progress":[{"action":"受理","time":"2026/01/01 09:00:00"},{"action":"办结","time":"2026/01/02 10:00:00"}]}`)
	body := readResult(t, 0, "repair", "detail", "JY000000000001", "--status", "已评价", "--page", "2")
	if body["state"] != "ok" || body["service"] != repairService || body["status"] != "已评价" ||
		body["code"] != "JY000000000001" || body["page"] != float64(2) || body["space"] != float64(8) {
		t.Fatal(body)
	}
	fields := object(body["fields"].(map[string]any))
	if len(fields) != 6 || fields["code"] != "JY000000000001" || fields["status"] != "已评价" ||
		fields["date"] != "2026/01/01 08:09:10" || fields["type"] != "测试类型" ||
		fields["service_group"] != "测试服务组" || fields["category"] != "测试分类" {
		t.Fatal(fields)
	}
	progress := body["progress"].([]any)
	if len(progress) != 2 {
		t.Fatal(progress)
	}
	first := object(progress[0].(map[string]any))
	if len(first) != 2 || first["action"] != "受理" || first["time"] != "2026/01/01 09:00:00" {
		t.Fatal(first)
	}
}

// 真实空进度是允许的，不能当成无法核验。
func TestRepairDetailAllowsEmptyProgress(t *testing.T) {
	stubRepairHistoryBrowser(t, `{"state":"ok","status":"待受理","code":"BX1",`+
		`"fields":{"诉求编号":"BX1","状态":"待受理","反馈日期":"2026/01/01 08:09:10"},"progress":[]}`)
	body := readResult(t, 0, "repair", "detail", "BX1")
	if body["state"] != "ok" || len(body["progress"].([]any)) != 0 {
		t.Fatal(body)
	}
	if body["page"] != nil {
		t.Fatalf("default detail output gained a page key: %v", body)
	}
}

func TestRepairDetailInput(t *testing.T) {
	calls := stubRepairHistoryBrowser(t, `{"state":"ok","status":"已评价","code":"JY000000000001",`+
		`"fields":{"诉求编号":"JY000000000001","状态":"已评价","反馈日期":"2026/01/01 08:09:10"},"progress":[]}`)
	readResult(t, 0, "repair", "detail", " JY000000000001 ", "--status", "已评价", "--page", "2")
	wire, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	want := "const input = " +
		`{"code":"JY000000000001","page":2,"resume":false,"space":null,"status":"已评价","url":"https://jsjb.seu.edu.cn/h5/"}` +
		";\n"
	if string(wire) != want {
		t.Fatalf("browser input = %q, want %q", wire, want)
	}
}

func TestRepairDetailUsage(t *testing.T) {
	calls := stubRepairHistoryBrowser(t, `{"state":"ok"}`)
	for _, test := range []struct {
		name       string
		args       []string
		diagnostic string
	}{
		{"no code", []string{"repair", "detail"}, "arg"},
		{"two codes", []string{"repair", "detail", "BX1", "BX2"}, "arg"},
		{"empty code", []string{"repair", "detail", ""}, "诉求编号"},
		{"code with space", []string{"repair", "detail", "BX 1"}, "诉求编号"},
		{"bad status", []string{"repair", "detail", "BX1", "--status=已归档"}, "--status"},
		{"bad page", []string{"repair", "detail", "BX1", "--page=0"}, "--page"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, output, stderr := invoke(test.args...)
			if code != 2 || output != "" || !strings.Contains(stderr, test.diagnostic) {
				t.Fatalf("status %d, stdout %q, stderr %q", code, output, stderr)
			}
			if _, err := os.Stat(calls); !os.IsNotExist(err) {
				t.Fatalf("browser was called for a usage error: %v", err)
			}
		})
	}
	if _, err := repairHistoryCode(" JY000000000001 "); err != nil {
		t.Fatal(err)
	}
}

func TestRepairDetailUnverified(t *testing.T) {
	const fields = `"fields":{"诉求编号":"BX1","状态":"待受理","反馈日期":"2026/01/01 08:09:10"}`
	for _, test := range []struct{ name, reply, reason string }{
		{"echoed code differs", `{"state":"ok","status":"待受理","code":"BX2",` + fields + `,"progress":[]}`, "详情编号与查询编号不一致"},
		{"displayed code differs", `{"state":"ok","status":"待受理","code":"BX1","fields":{"诉求编号":"BX2","状态":"待受理","反馈日期":"2026/01/01 08:09:10"},"progress":[]}`, "详情回显的诉求编号无法核验"},
		{"missing status", `{"state":"ok","status":"待受理","code":"BX1","fields":{"诉求编号":"BX1","反馈日期":"2026/01/01 08:09:10"},"progress":[]}`, "详情状态无法核验"},
		{"bad date", `{"state":"ok","status":"待受理","code":"BX1","fields":{"诉求编号":"BX1","状态":"待受理","反馈日期":"2026-01-01"},"progress":[]}`, "反馈日期无法核验"},
		{"fields missing", `{"state":"ok","status":"待受理","code":"BX1","progress":[]}`, "详情结构无法核验"},
		{"fields null", `{"state":"ok","status":"待受理","code":"BX1","fields":null,"progress":[]}`, "详情结构无法核验"},
		{"progress missing", `{"state":"ok","status":"待受理","code":"BX1",` + fields + `}`, "进度结构无法核验"},
		{"progress null", `{"state":"ok","status":"待受理","code":"BX1",` + fields + `,"progress":null}`, "进度结构无法核验"},
		{"progress without action", `{"state":"ok","status":"待受理","code":"BX1",` + fields + `,"progress":[{"action":"","time":"2026/01/01 09:00:00"}]}`, "进度条目无法核验"},
		{"progress without time", `{"state":"ok","status":"待受理","code":"BX1",` + fields + `,"progress":[{"action":"受理","time":""}]}`, "进度条目无法核验"},
		{"wrong status", `{"state":"ok","status":"已取消","code":"BX1",` + fields + `,"progress":[]}`, "页面状态与查询条件不一致"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubRepairHistoryBrowser(t, test.reply)
			body := readResult(t, 1, "repair", "detail", "BX1")
			if body["state"] != "detail_unverified" || body["status"] != "待受理" || body["code"] != "BX1" ||
				!strings.Contains(body["reason"].(string), test.reason) {
				t.Fatal(body)
			}
		})
	}
}

func TestRepairDetailBrowserStates(t *testing.T) {
	for _, state := range []string{
		"login_required", "login_pending", "resume_required", "history_space_missing",
		"origin_unverified", "route_unverified", "status_unverified", "stale_unverified",
		"list_ambiguous", "history_tab_ambiguous", "browser_error",
		"page_empty", "page_batch_unverified", "progress_unverified",
		"detail_not_found", "detail_target_ambiguous", "detail_code_unverified",
	} {
		t.Run(state, func(t *testing.T) {
			stubRepairHistoryBrowser(t, `{"state":"`+state+`","space":8}`)
			body := readResult(t, 1, "repair", "detail", "BX1")
			if body["state"] != state || body["space"] != float64(8) {
				t.Fatal(body)
			}
		})
	}
}

func TestRepairHistorySummarizeRejectsDuplicates(t *testing.T) {
	if _, err := summarizeRepairHistory("待受理", []repairHistoryRecord{
		{Code: "BX1", CodeText: "诉求编号：BX1", Fields: map[string]string{"反馈日期": "2026/01/01 08:09:10"}},
		{Code: "BX1", CodeText: "诉求编号：BX1", Fields: map[string]string{"反馈日期": "2026/01/02 08:09:10"}},
	}); err == nil {
		t.Fatal("accepted duplicate codes")
	}
	report, err := summarizeRepairHistory("待评价", nil)
	if err != nil || report["count"] != 0 || report["records"].([]object) == nil {
		t.Fatalf("%v %v", report, err)
	}
	var decoded []repairHistoryRecord
	if err := json.Unmarshal([]byte(`[{"code":"BX1","code_text":"诉求编号：BX1","fields":{}}]`), &decoded); err != nil {
		t.Fatal(err)
	}
	if _, err := summarizeRepairHistory("待评价", decoded); err == nil {
		t.Fatal("accepted a record without a date")
	}
}

// 现场「反馈日期」真实格式为 YYYY/MM/DD HH:mm:ss，必须原样保留时分秒。
// 编号与日期均为合成值，不对应任何真实记录。
func TestRepairHistoryDateFormat(t *testing.T) {
	for _, accepted := range []string{
		"2026/01/01 00:00:00", "2026/12/31 23:59:59", "2024/02/29 12:34:56",
	} {
		report, err := summarizeRepairHistory("办理中", []repairHistoryRecord{
			{Code: "BX1", CodeText: "诉求编号：BX1", Fields: map[string]string{"反馈日期": accepted}},
		})
		if err != nil {
			t.Fatalf("rejected real-shaped date %q: %v", accepted, err)
		}
		row := report["records"].([]object)[0]
		if row["date"] != accepted {
			t.Fatalf("date %q was not preserved verbatim: %v", accepted, row["date"])
		}
	}
	for _, rejected := range []string{
		"2026-01-01",             // 旧 DateOnly 格式
		"2026/01/01",             // 缺时分秒
		"2026/1/2 3:04:05",       // 未零填充
		"2026/01/01 08:09:10.00", // 多小数秒
		"2026/02/30 08:09:10",    // 不存在的日期
		"2026/01/01 25:00:00",    // 非法时刻
		"",                       // 空
	} {
		if _, err := summarizeRepairHistory("办理中", []repairHistoryRecord{
			{Code: "BX1", CodeText: "诉求编号：BX1", Fields: map[string]string{"反馈日期": rejected}},
		}); err == nil {
			t.Fatalf("accepted invalid date %q", rejected)
		}
	}
}

// 页面结构来自公开 H5 静态模板，记录内容全部为合成数据。
func clickedBox(clicks []string) bool {
	return slices.ContainsFunc(clicks, func(click string) bool {
		return strings.Contains(click, ".codeBox")
	})
}

func TestRepairHistoryBrowserScript(t *testing.T) {
	const fixture = `
const input = { url: "https://jsjb.seu.edu.cn/h5/", status: "办理中" };
const tabLabels = ["待受理", "办理中", "待评价", "已评价", "已取消"];
const myPath = "/h5/pages/my/My";
const recordPath = "/h5/pages/repair/repairRecord/RepairRecord";
const detailPath = "/h5/pages/repair/repairDetail/RepairDetail";
const listResourcePath = "/api/v1/workorder/woInfo/woInfos/my/page";
const fixtureFilters = [["1", "0"], ["2", "0"], ["3", "0"], ["3", "1"], ["4", "0"]];
const state = {};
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
function listResource(label, startTime, responseEnd, pageNum = "1") {
  const [status, evaluateStatus] = fixtureFilters[tabLabels.indexOf(label)];
  return {
    name: "https://jsjb.seu.edu.cn" + listResourcePath + "?pageNum=" + pageNum
      + "&pageSize=10&status=" + status + "&evaluateStatus=" + evaluateStatus,
    initiatorType: "xmlhttprequest", responseStatus: 200, startTime, responseEnd,
  };
}
const codeBoxNode = () => ({ textContent: "", getClientRects: () => [1], closest: () => null });
const reset = patch => {
  Object.assign(state, {
    origin: "https://jsjb.seu.edu.cn", path: recordPath, selected: "待受理",
    clock: 100, timeOrigin: 1, entries: [], pending: [], loading: false, empty: true,
    records: [], nextRecords: [], initialRecords: [], mismatch: false, initialLoadedBeforeSwitch: false,
    page: 1, pages: {}, lastPage: 0, scrolls: [], detailFields: [], detailProgress: [],
    nextDetailFields: [], nextDetailProgress: [], progressPending: false,
  }, patch);
  if (state.path === recordPath) state.entries.push(listResource(state.selected, 1, 35));
};
const recordBox = (codeText, rows, boxes = [codeBoxNode()]) => {
  const labels = rows.map(([label, value]) => {
    const valueNode = { textContent: value };
    return { textContent: label, parentElement: { querySelector: sel => sel === ".value" ? valueNode : null } };
  });
  return {
    querySelector: sel => sel === ".code" ? { textContent: codeText } : null,
    querySelectorAll: sel => {
      if (sel === ".content .min-label") return labels;
      if (sel === ".codeBox") return boxes;
      return [];
    },
  };
};
const detailLabel = (label, value) => ({
  textContent: label,
  closest: sel => sel === ".u-flex"
    ? { querySelector: inner => inner === ".value" ? { textContent: value } : null }
    : null,
});
const progressItem = (action, time) => ({
  getClientRects: () => [1],
  querySelector: sel => sel === ".operationItem .name" ? { textContent: action }
    : sel === ".operationContent .operateName .time" ? { textContent: time }
    : null,
});
const visible = { getClientRects: () => [1] };
const define = (name, get) => Object.defineProperty(globalThis, name, { configurable: true, get });
define("location", () => ({
  origin: state.origin,
  hostname: new URL(state.origin).hostname,
  pathname: state.path,
}));
define("performance", () => ({
  timeOrigin: state.timeOrigin,
  now: () => state.clock,
  getEntriesByType: () => state.entries.slice(),
}));
define("getComputedStyle", () => node => ({ fontWeight: node.weight }));
define("window", () => ({
  scrollTo: (x, y) => {
    state.scrolls.push(y);
    if (state.path !== recordPath) return;
    const index = state.page + 1;
    const started = state.clock + 1;
    defer(100, () => state.entries.push(listResource(state.selected, started, state.clock, String(index))));
    defer(600, () => {
      state.records = state.records.concat(state.pages[index] || []);
      state.empty = state.records.length === 0;
      state.page = index;
    });
  },
}));
define("document", () => ({
  scrollingElement: { scrollHeight: 1000 },
  querySelector: sel => {
    if (sel === ".empty .no-data-text" && state.empty) return { ...visible, textContent: "暂无数据" };
    if (sel === ".bottom-line" && state.page === state.lastPage) return { ...visible, textContent: "- 已经到底了 -" };
    return null;
  },
  querySelectorAll: sel => {
    if (sel === ".u-tab-item") {
      return tabLabels.map(text => ({ textContent: text, weight: text === state.selected ? "700" : "400" }));
    }
    if (sel === '[class*="loading"]') return state.loading ? [visible] : [];
    if (sel === ".recordBox .recordList") return state.records;
    if (sel === ".min-label") return state.detailFields;
    if (sel === ".lineList") return state.detailProgress;
    return [];
  },
}));
// 进度请求带一段 query，用来证明脚本只比 pathname、绝不回传它。
const progressResource = () => ({
  name: "https://jsjb.seu.edu.cn/api/v1/workorder/woReply/woReplys/woInfo/9001?token=fixtureSecret",
  initiatorType: "xmlhttprequest", responseStatus: 200, startTime: state.clock - 1, responseEnd: state.clock,
});
const clicks = [];
const page = {
  async goto() {
    // 真实 goto 会换文档：时间原点、已发请求和 DOM 都从头开始。
    state.origin = "https://jsjb.seu.edu.cn";
    state.path = "/h5/";
    state.timeOrigin += 1;
    state.entries = [];
    state.pending = [];
    state.records = [];
    state.empty = true;
    state.page = 1;
  },
  async click(selector) {
    clicks.push(selector);
    if (selector.startsWith("css=.recordBox .recordList .codeBox")) {
      state.path = detailPath;
      defer(200, () => { if (!state.progressPending) state.entries.push(progressResource()); });
      defer(300, () => {
        state.detailFields = state.nextDetailFields;
        state.detailProgress = state.nextDetailProgress;
      });
    } else if (selector.startsWith("css=.u-tab-item")) {
      const previous = state.selected;
      const wanted = tabLabels[Number(selector.split("nth=")[1])];
      const started = state.clock + 1;
      state.initialLoadedBeforeSwitch = state.entries.some(entry => entry.name.includes(listResourcePath));
      state.selected = wanted;
      state.records = [];
      state.empty = true;
      state.page = 1;
      // An earlier filter or another page resource can finish after the click.
      defer(50, () => state.entries.push(listResource(previous, started, state.clock)));
      defer(100, () => state.entries.push({
        ...listResource(wanted, started, state.clock), name: "https://jsjb.seu.edu.cn/api/notification",
      }));
      if (!state.mismatch) defer(700, () => {
        state.entries.push(listResource(wanted, started, state.clock));
        state.records = state.nextRecords;
        state.empty = state.records.length === 0;
      });
    } else if (selector.includes("我的诉求")) {
      state.path = recordPath;
      state.page = 1;
      const started = state.clock + 1;
      const initial = state.selected;
      defer(1000, () => {
        state.entries.push(listResource(initial, started, state.clock));
        state.records = state.initialRecords;
        state.empty = state.records.length === 0;
      });
    } else if (selector.includes("我的")) {
      state.path = myPath;
    }
  },
  async waitForFunction(fn, arg) { return fn(arg); },
  async evaluate(fn, arg) { return fn(arg); },
};
async function lookupTask() { return null; }
async function atLogin() { return false; }
async function open(target, url) { await target.goto(url); }
const oneRecord = () => [recordBox("诉求编号：JY000000000001", [
  ["反馈日期", "2026/01/01 08:09:10"], ["服务组", "测试服务组"], ["诉求内容：", "测试内容"],
])];
const pageRecords = (prefix, count) => Array.from({ length: count }, (unused, index) =>
  recordBox("诉求编号：" + prefix + String(index + 1).padStart(2, "0"), [["反馈日期", "2026/01/01 08:09:10"]]));
const detailFieldsFor = code => [
  detailLabel("诉求编号：", code),
  detailLabel("状态", "已评价"),
  detailLabel("反馈日期", "2026/01/01 08:09:10"),
  detailLabel("诉求类型", "测试类型"),
  detailLabel("服务组", "测试服务组"),
  detailLabel("服务分类", "测试分类"),
  detailLabel("诉求内容", "不该进回执"),
];
async function scenarios() {
  const scenario = async (name, patch, wanted) => {
    reset(patch);
    clicks.length = 0;
    const outcome = await readHistory(page, wanted, 1500);
    return { name, wanted, clicks: clicks.slice(), initialLoadedBeforeSwitch: state.initialLoadedBeforeSwitch, ...outcome };
  };
  // 翻页与详情都走 fresh：会先回到首页再进我的报修，首屏由 initialRecords 重新装载。
  const pageScenario = async (name, patch, wanted, pageNum) => {
    reset(patch);
    clicks.length = 0;
    const outcome = await readHistoryPage(page, wanted, pageNum, 4000);
    return { name, wanted, clicks: clicks.slice(), scrolls: state.scrolls.length, ...outcome };
  };
  const detailScenario = async (name, patch, wanted, code, pageNum) => {
    reset(patch);
    clicks.length = 0;
    const outcome = await readDetail(page, wanted, code, pageNum, 4000);
    return { name, wanted, clicks: clicks.slice(), ...outcome };
  };
  // 同一个 space 连续两次翻同一页：第二次必须重新加载出干净首屏。
  const repeatScenario = async (name, patch, wanted, pageNum) => {
    reset(patch);
    clicks.length = 0;
    const first = await readHistoryPage(page, wanted, pageNum, 4000);
    const afterFirst = state.scrolls.length;
    const second = await readHistoryPage(page, wanted, pageNum, 4000);
    return {
      name, wanted, clicks: clicks.slice(), scrolls: state.scrolls.length - afterFirst,
      firstState: first.state, ...second,
    };
  };
  const ten = () => pageRecords("P1", 10);
  return [
    await scenario("records", { path: "/h5/", nextRecords: oneRecord() }, "办理中"),
    await scenario("cold default", { path: "/h5/", initialRecords: oneRecord() }, "待受理"),
    await scenario("empty", { selected: "已评价", empty: true }, "待评价"),
    await scenario("stale", { mismatch: true, records: oneRecord(), empty: false }, "办理中"),
    await scenario("wrong evaluation status", { mismatch: true, selected: "已评价" }, "待评价"),
    await scenario("loading", { loading: true }, "办理中"),
    await scenario("origin", { origin: "https://jsjb.example.com" }, "办理中"),
    await scenario("route", { path: "/login" }, "办理中"),
    await scenario("tab", {}, "已归档"),
    await pageScenario("first page", { selected: "已评价", initialRecords: ten() }, "已评价", 1),
    await pageScenario("second page", {
      selected: "已评价", initialRecords: ten(), pages: { 2: pageRecords("P2", 1) },
    }, "已评价", 2),
    await pageScenario("second page empty", {
      selected: "已评价", initialRecords: ten(), pages: { 2: [] },
    }, "已评价", 2),
    await pageScenario("second page oversize", {
      selected: "已评价", initialRecords: ten(), pages: { 2: pageRecords("P2", 11) },
    }, "已评价", 2),
    await pageScenario("third page", {
      selected: "已评价", initialRecords: ten(),
      pages: { 2: pageRecords("P2", 2), 3: pageRecords("P3", 3) },
    }, "已评价", 3),
    await pageScenario("past last page", {
      selected: "已评价", initialRecords: ten(), pages: { 2: pageRecords("P2", 1) }, lastPage: 2,
    }, "已评价", 3),
    await pageScenario("empty first page", { selected: "已评价", initialRecords: [] }, "已评价", 2),
    await repeatScenario("repeat second page", {
      selected: "已评价", initialRecords: ten(), pages: { 2: pageRecords("P2", 1) },
    }, "已评价", 2),
    await detailScenario("detail", {
      selected: "已评价", initialRecords: ten(),
      nextDetailFields: detailFieldsFor("P103"), nextDetailProgress: [progressItem("受理", "2026/01/01 09:00:00")],
    }, "已评价", "P103", 1),
    await detailScenario("detail empty progress", {
      selected: "已评价", initialRecords: ten(),
      nextDetailFields: detailFieldsFor("P103"), nextDetailProgress: [],
    }, "已评价", "P103", 1),
    await detailScenario("detail code mismatch", {
      selected: "已评价", initialRecords: ten(),
      nextDetailFields: detailFieldsFor("P199"), nextDetailProgress: [],
    }, "已评价", "P103", 1),
    await detailScenario("detail not found", {
      selected: "已评价", initialRecords: ten(),
      nextDetailFields: detailFieldsFor("P103"), nextDetailProgress: [],
    }, "已评价", "ZZ999", 1),
    await detailScenario("detail second page", {
      selected: "已评价", initialRecords: ten(), pages: { 2: pageRecords("P2", 1) },
      nextDetailFields: detailFieldsFor("P201"), nextDetailProgress: [],
    }, "已评价", "P201", 2),
    // 工单在第一页却按第二页查：不能靠整页 DOM 点进去。
    await detailScenario("detail cross page", {
      selected: "已评价", initialRecords: ten(), pages: { 2: pageRecords("P2", 1) },
      nextDetailFields: detailFieldsFor("P101"), nextDetailProgress: [],
    }, "已评价", "P101", 2),
    await detailScenario("detail incomplete progress", {
      selected: "已评价", initialRecords: ten(),
      nextDetailFields: detailFieldsFor("P103"), nextDetailProgress: [progressItem("受理", "")],
    }, "已评价", "P103", 1),
    // 进度请求还没成功结束，不能把空进度当真。
    await detailScenario("detail progress pending", {
      selected: "已评价", initialRecords: ten(), progressPending: true,
      nextDetailFields: detailFieldsFor("P103"), nextDetailProgress: [],
    }, "已评价", "P103", 1),
  ];
}
`
	output := runNodeScript(t, fixture+readRepairHistory+"\nconsole.log(JSON.stringify(await scenarios()));\n", nil)
	// 进度请求的 query 绝不能出现在任何回执里。
	if strings.Contains(string(output), "fixtureSecret") {
		t.Fatalf("browser script leaked a request query: %s", output)
	}
	var outcomes []struct {
		Name, State, Status, Path, Code, FirstState string
		Clicks                                      []string
		Records                                     []repairHistoryRecord
		Fields                                      map[string]string
		Progress                                    []repairDetailStep
		InitialLoadedBeforeSwitch                   bool
		Scrolls                                     int
		Page                                        int
	}
	if err := json.Unmarshal(output, &outcomes); err != nil || len(outcomes) != 25 {
		t.Fatalf("browser script returned %q: %v", output, err)
	}
	byName := map[string]int{}
	for index, outcome := range outcomes {
		byName[outcome.Name] = index
	}
	records := outcomes[byName["records"]]
	if records.State != "ok" || records.Status != "办理中" || !records.InitialLoadedBeforeSwitch || len(records.Records) != 1 ||
		records.Records[0].Code != "JY000000000001" || records.Records[0].Fields["反馈日期"] != "2026/01/01 08:09:10" ||
		records.Records[0].Fields["服务组"] != "测试服务组" || len(records.Records[0].Fields) != 2 {
		t.Fatalf("records scenario: %+v", records)
	}
	if _, leaked := records.Records[0].Fields["诉求内容"]; leaked {
		t.Fatalf("records scenario leaked non-minimal field: %+v", records.Records[0].Fields)
	}
	for _, want := range []string{`text="我的"`, `text="我的诉求"`, "css=.u-tab-item >> nth=1"} {
		if !slices.Contains(records.Clicks, want) {
			t.Fatalf("records scenario clicks %v missing %q", records.Clicks, want)
		}
	}
	if got := outcomes[byName["cold default"]]; got.State != "ok" || len(got.Records) != 1 {
		t.Fatalf("fresh default list: %+v", got)
	}
	for name, state := range map[string]string{
		"empty": "empty", "stale": "stale_unverified", "loading": "stale_unverified",
		"wrong evaluation status": "stale_unverified",
		"origin":                  "origin_unverified", "route": "route_unverified", "tab": "status_unverified",
	} {
		if got := outcomes[byName[name]]; got.State != state || (name == "empty" && len(got.Records) != 0) {
			t.Fatalf("%s scenario: %+v", name, got)
		}
	}

	// 首屏不滚动；翻页必须由页面自己的请求带出该页，不能直接打接口。
	first := outcomes[byName["first page"]]
	if first.State != "ok" || first.Page != 1 || len(first.Records) != 10 || first.Scrolls != 0 {
		t.Fatalf("first page scenario: %+v", first)
	}
	second := outcomes[byName["second page"]]
	if second.State != "ok" || second.Page != 2 || second.Scrolls != 1 || len(second.Records) != 1 ||
		second.Records[0].Code != "P201" {
		t.Fatalf("second page scenario: %+v", second)
	}
	if got := outcomes[byName["second page empty"]]; got.State != "page_empty" || got.Page != 2 || len(got.Records) != 0 {
		t.Fatalf("empty page scenario: %+v", got)
	}
	if got := outcomes[byName["second page oversize"]]; got.State != "page_batch_unverified" {
		t.Fatalf("oversize page scenario: %+v", got)
	}
	third := outcomes[byName["third page"]]
	if third.State != "ok" || third.Page != 3 || third.Scrolls != 2 || len(third.Records) != 3 ||
		third.Records[0].Code != "P301" || third.Records[2].Code != "P303" {
		t.Fatalf("third page scenario: %+v", third)
	}
	if got := outcomes[byName["past last page"]]; got.State != "page_empty" || got.Page != 3 || got.Scrolls != 1 {
		t.Fatalf("past last page scenario: %+v", got)
	}
	if got := outcomes[byName["empty first page"]]; got.State != "page_empty" || len(got.Records) != 0 {
		t.Fatalf("empty first page scenario: %+v", got)
	}

	// 同一个 space 连续翻同一页：第二次必须重新加载出干净首屏，
	// 批次仍然只有第二页那一条，而不是把已加载的 11 条当首屏。
	repeat := outcomes[byName["repeat second page"]]
	if repeat.FirstState != "ok" || repeat.State != "ok" || repeat.Page != 2 || repeat.Scrolls != 1 ||
		len(repeat.Records) != 1 || repeat.Records[0].Code != "P201" {
		t.Fatalf("repeat second page scenario: %+v", repeat)
	}

	// 详情只点精确匹配那一行内部的 .codeBox，不点 .btn。
	detail := outcomes[byName["detail"]]
	if detail.State != "ok" || detail.Code != "P103" || detail.Status != "已评价" || len(detail.Progress) != 1 ||
		detail.Progress[0].Action != "受理" || detail.Progress[0].Time != "2026/01/01 09:00:00" {
		t.Fatalf("detail scenario: %+v", detail)
	}
	if len(detail.Fields) != 6 || detail.Fields["诉求编号"] != "P103" || detail.Fields["状态"] != "已评价" ||
		detail.Fields["服务分类"] != "测试分类" {
		t.Fatalf("detail fields: %+v", detail.Fields)
	}
	if _, leaked := detail.Fields["诉求内容"]; leaked {
		t.Fatalf("detail leaked a free-text field: %+v", detail.Fields)
	}
	if last := detail.Clicks[len(detail.Clicks)-1]; last != "css=.recordBox .recordList .codeBox >> nth=2" {
		t.Fatalf("detail clicks: %v", detail.Clicks)
	}
	for _, outcome := range outcomes {
		for _, click := range outcome.Clicks {
			if strings.Contains(click, ".btn") {
				t.Fatalf("%s clicked a session/write control: %q", outcome.Name, click)
			}
		}
	}
	if got := outcomes[byName["detail empty progress"]]; got.State != "ok" || len(got.Progress) != 0 {
		t.Fatalf("detail empty progress scenario: %+v", got)
	}
	if got := outcomes[byName["detail code mismatch"]]; got.State != "detail_code_unverified" {
		t.Fatalf("detail code mismatch scenario: %+v", got)
	}
	if got := outcomes[byName["detail not found"]]; got.State != "detail_not_found" || clickedBox(got.Clicks) {
		t.Fatalf("detail not found scenario: %+v", got)
	}
	paged := outcomes[byName["detail second page"]]
	if paged.State != "ok" || paged.Page != 2 || paged.Code != "P201" ||
		paged.Clicks[len(paged.Clicks)-1] != "css=.recordBox .recordList .codeBox >> nth=10" {
		t.Fatalf("detail second page scenario: %+v", paged)
	}
	// 跨页工单：请求第二页却给第一页的编号，绝不能点进去。
	if got := outcomes[byName["detail cross page"]]; got.State != "detail_not_found" || clickedBox(got.Clicks) {
		t.Fatalf("detail cross page scenario: %+v", got)
	}
	if got := outcomes[byName["detail incomplete progress"]]; got.State != "progress_unverified" {
		t.Fatalf("detail incomplete progress scenario: %+v", got)
	}
	// 进度请求没成功结束前不能判空。
	if got := outcomes[byName["detail progress pending"]]; got.State != "stale_unverified" || len(got.Progress) != 0 {
		t.Fatalf("detail progress pending scenario: %+v", got)
	}
}
