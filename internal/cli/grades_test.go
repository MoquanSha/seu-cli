package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 全部为合成测试数据，不来自任何真实账户页面。
func stubGradesBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installBrowserHook(t, stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Rules: []stubRule{
			{ContainsLine: `"resume"`, Reply: reply},
		},
		Default: stubRule{Reply: `{"state":"finished"}`},
	})
	t.Setenv("PATH", bin)
	return calls
}

// gradesReplyJSON 拼一条脚本会回传的成功回执；mutate 用来把它改坏。
func gradesReplyJSON(t *testing.T, mutate func(reply map[string]any)) string {
	t.Helper()
	group := func(key string, rows [][]string) map[string]any {
		return map[string]any{"columns": gradesColumns[key], "rows": rows}
	}
	reply := map[string]any{
		"state": "ok", "entry": gradesEntry, "space": 8, "new_space": true,
		"groups": map[string]any{
			"degree_courses": group("degree_courses", [][]string{
				{"合成课程甲", "2", "示例成绩甲", "示例规格化甲", "2026-2027学年 秋季", "必修"},
			}),
			"non_degree_courses": group("non_degree_courses", [][]string{
				{"合成课程乙", "1", "示例成绩乙", "示例规格化乙", "2026-2027学年 春季", "选修"},
			}),
			"compulsory":    group("compulsory", [][]string{{"合成环节", "1", "通过"}}),
			"undergraduate": group("undergraduate", [][]string{}),
		},
		"summary": map[string]string{
			"normalized_average": "80", "degree_credits": "8", "elective_credits": "5",
		},
		"notes": []string{},
	}
	if mutate != nil {
		mutate(reply)
	}
	encoded, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestGradesSchema(t *testing.T) {
	schema := readResult(t, 0, "schema", "grades")
	if schema["authentication"] != "browser_session" || schema["effect"] != "read" {
		t.Fatal(schema)
	}
	flags := map[string]object{}
	for _, parameter := range schema["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	if len(flags) != 5 || flags["space"]["default"] != nil || flags["resume"]["type"] != "boolean" || flags["refresh"]["type"] != "boolean" || flags["level"]["default"] != "auto" || flags["term"]["default"] != "" {
		t.Fatal(flags)
	}
}

func TestGradesReadsTables(t *testing.T) {
	calls := stubGradesBrowser(t, gradesReplyJSON(t, nil))
	body := readResult(t, 0, "grades")
	if body["state"] != "ok" || body["service"] != gradesService || body["scope"] != gradesScope ||
		body["entry"] != gradesEntry || body["space"] != nil {
		t.Fatal(body)
	}
	summary := object(body["summary"].(map[string]any))
	if summary["normalized_average"] != "80" || summary["degree_credits"] != "8" ||
		summary["elective_credits"] != "5" || len(summary) != 3 {
		t.Fatal(summary)
	}
	if len(body["notes"].([]any)) != 0 {
		t.Fatal(body["notes"])
	}
	for key, rows := range map[string]int{
		"degree_courses": 1, "non_degree_courses": 1, "compulsory": 1, "undergraduate": 0,
	} {
		group := object(body[key].(map[string]any))
		if len(group) != 2 || len(group["rows"].([]any)) != rows {
			t.Fatalf("%s: %v", key, group)
		}
		columns := group["columns"].([]any)
		if len(columns) != len(gradesColumns[key]) {
			t.Fatalf("%s columns: %v", key, columns)
		}
		for index, want := range gradesColumns[key] {
			if columns[index] != want {
				t.Fatalf("%s column %d = %v, want %q", key, index, columns[index], want)
			}
		}
	}
	row := object(body["degree_courses"].(map[string]any))["rows"].([]any)[0].([]any)
	if len(row) != 6 || row[0] != "合成课程甲" || row[5] != "必修" {
		t.Fatal(row)
	}
	// 本次新建的空间必须收掉：回执里不留 space，且确实调用了收尾。
	wire, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `const input = {"space":8};`) {
		t.Fatalf("space was not finished: %s", wire)
	}
}

func TestGradesNoRecords(t *testing.T) {
	stubGradesBrowser(t, gradesReplyJSON(t, func(reply map[string]any) {
		groups := reply["groups"].(map[string]any)
		for key := range groups {
			groups[key].(map[string]any)["rows"] = [][]string{}
		}
	}))
	body := readResult(t, 1, "grades")
	if body["state"] != "no_records" || body["space"] != nil {
		t.Fatal(body)
	}
	for _, key := range gradesGroupOrder {
		if len(object(body[key].(map[string]any))["rows"].([]any)) != 0 {
			t.Fatalf("%s: %v", key, body[key])
		}
	}
}

func TestGradesUnverified(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(reply map[string]any)
	}{
		{"unknown field", func(reply map[string]any) { reply["student_name"] = "某同学" }},
		{"wrong entry", func(reply map[string]any) { reply["entry"] = "https://ehall.seu.edu.cn/other" }},
		{"groups missing", func(reply map[string]any) { delete(reply, "groups") }},
		{"group missing", func(reply map[string]any) {
			delete(reply["groups"].(map[string]any), "compulsory")
		}},
		{"extra group", func(reply map[string]any) {
			reply["groups"].(map[string]any)["extra"] = map[string]any{"columns": []string{}, "rows": [][]string{}}
		}},
		{"columns differ", func(reply map[string]any) {
			reply["groups"].(map[string]any)["compulsory"].(map[string]any)["columns"] = []string{"必修环节", "学分", "备注"}
		}},
		{"rows null", func(reply map[string]any) {
			reply["groups"].(map[string]any)["compulsory"].(map[string]any)["rows"] = nil
		}},
		{"row too short", func(reply map[string]any) {
			reply["groups"].(map[string]any)["compulsory"].(map[string]any)["rows"] = [][]string{{"合成环节", "1"}}
		}},
		{"notes null", func(reply map[string]any) { reply["notes"] = nil }},
		{"summary null", func(reply map[string]any) { reply["summary"] = nil }},
		{"summary not numeric", func(reply map[string]any) {
			reply["summary"] = map[string]string{"normalized_average": "示例"}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubGradesBrowser(t, gradesReplyJSON(t, test.mutate))
			body := readResult(t, 1, "grades")
			if body["state"] != "unverified" || body["service"] != gradesService ||
				body["scope"] != gradesScope || body["reason"] != "研究生成绩结果无法核验。" {
				t.Fatal(body)
			}
		})
	}
}

func TestGradesBrowserStates(t *testing.T) {
	for _, state := range []string{
		"login_required", "grades_space_missing", "grades_tab_ambiguous", "table_not_found",
		"columns_unverified", "structure_unverified", "unverified", "browser_error", "browser_timeout",
	} {
		t.Run(state, func(t *testing.T) {
			calls := stubGradesBrowser(t, `{"state":"`+state+`","space":8}`)
			body := readResult(t, 1, "grades")
			if body["state"] != state || body["space"] != float64(8) {
				t.Fatal(body)
			}
			// 待登录或未完成的空间必须留给用户：不能调用收尾。
			wire, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(wire), `{"space":8}`) {
				t.Fatalf("%s finished the space: %s", state, wire)
			}
		})
	}
}

// 脚本必须是纯只读：不点、不填、不提交、不发请求、不改 DOM。
func TestGradesScriptIsReadOnly(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("browser", "grades.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, forbidden := range []string{
		".click(", ".submit(", "fetch(", "XMLHttpRequest", ".value =", "innerHTML",
		"setAttribute", ".fill(", ".press(", ".type(", ".selectOption(", ".check(", ".hover(",
		"localStorage", "sessionStorage", "document.cookie",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("grades.js must stay read-only, found %q", forbidden)
		}
	}
	// 登录与空间判定必须复用 campus.js 的共享实现，不能自己另起一份。
	for _, shared := range []string{"lookupTask(", "atLogin(", "open("} {
		if !strings.Contains(text, shared) {
			t.Fatalf("grades.js should reuse %q from campus.js", shared)
		}
	}
}

// 合成页面：只提供脚本读到的结构，不含任何真实成绩值。
const gradesViewScenario = `
const cellNode = (text, tag, extra = {}) => ({
  tagName: tag ?? "TD",
  textContent: text,
  children: extra.children ?? [],
  nextElementSibling: extra.next ?? null,
  getClientRects: () => (extra.hidden ? [] : [{ width: 1, height: 1 }]),
  hasAttribute: name => (extra.attributes ?? []).includes(name),
});
const rowNode = cells => ({
  tagName: "TR", children: cells, textContent: "",
  getClientRects: () => [{ width: 1, height: 1 }],
});
const tableNode = (rows, extra = {}) => ({
  tagName: "TABLE", children: rows, textContent: "",
  querySelectorAll: selector => (selector === "tr" ? rows : []),
  getClientRects: () => (extra.hidden ? [] : [{ width: 1, height: 1 }]),
});
const headerRow = headers => rowNode(headers.map(text => cellNode(text, "TH")));
const dataRow = cells => rowNode(cells.map(text => cellNode(text, "TD")));
const summaryPair = (label, value) => {
  const valueCell = cellNode(value, "TD");
  return [cellNode(label, "TD", { next: valueCell }), valueCell];
};
const gradesDocument = (tables, labels) => ({
  querySelectorAll: selector => {
    if (selector === "*") return labels;
    const id = selector.startsWith("table#") ? selector.slice(6) : null;
    return id && tables[id] ? [tables[id]] : [];
  },
});
const options = {
  origin: gradesOrigin, path: gradesEntry,
  groups: gradesGroups, summaryLabels: gradesSummaryLabels,
};
const courseRow = ["合成课程甲", "2", "示例成绩甲", "示例规格化甲", "2026-2027学年 秋季", "必修"];
const tables = () => ({
  xwkTable: tableNode([headerRow(gradesGroups[0].headers), dataRow(courseRow)]),
  xxkTable: tableNode([headerRow(gradesGroups[1].headers), dataRow(courseRow)]),
  bxkTable: tableNode([headerRow(gradesGroups[2].headers), dataRow(["合成环节", "1", "通过"])]),
  bkcjTable: tableNode([headerRow(gradesGroups[3].headers)]),
});
const labels = () => [
  ...summaryPair("规格化平均成绩", "80"),
  ...summaryPair("学位学分", "8"),
  ...summaryPair("选修学分", "5"),
];
const view = (over = {}, pairs = labels(), route = {}) => {
  location = { origin: route.origin ?? gradesOrigin, pathname: route.path ?? gradesEntry };
  document = gradesDocument({ ...tables(), ...over }, pairs);
  return gradesView(options);
};
console.log(JSON.stringify({
  ok: view(),
  allEmpty: view({
    xwkTable: tableNode([headerRow(gradesGroups[0].headers)]),
    xxkTable: tableNode([headerRow(gradesGroups[1].headers)]),
    bxkTable: tableNode([headerRow(gradesGroups[2].headers)]),
  }),
  missingTable: view({ bkcjTable: null }),
  hiddenTable: view({ xwkTable: tableNode([headerRow(gradesGroups[0].headers)], { hidden: true }) }),
  headerMismatch: view({
    xwkTable: tableNode([headerRow(["课程名称", "课程学分", "成绩", "规格化成绩", "选修学期", "成绩属性"])]),
  }),
  noHeaderRow: view({ bxkTable: tableNode([dataRow(["合成环节", "1", "通过"])]) }),
  twoHeaderRows: view({
    bxkTable: tableNode([headerRow(gradesGroups[2].headers), headerRow(gradesGroups[2].headers)]),
  }),
  cellCount: view({
    xxkTable: tableNode([headerRow(gradesGroups[1].headers), dataRow(["合成课程乙", "1", "示例成绩乙", "示例规格化乙", "2026-2027学年 春季"])]),
  }),
  spanned: view({
    bxkTable: tableNode([headerRow(gradesGroups[2].headers), rowNode([
      cellNode("合成环节", "TD", { attributes: ["colspan"] }), cellNode("1"), cellNode("通过"),
    ])]),
  }),
  noSummary: view({}, []),
  ambiguousSummary: view({}, [
    ...summaryPair("规格化平均成绩", "80"), ...summaryPair("规格化平均成绩", "81"),
    ...summaryPair("学位学分", "8"), ...summaryPair("选修学分", "5"),
  ]),
  badSummaryValue: view({}, [
    cellNode("规格化平均成绩", "TD", { next: cellNode("示例", "TD") }),
    ...summaryPair("学位学分", "8"), ...summaryPair("选修学分", "5"),
  ]),
  badOrigin: view({}, labels(), { origin: "https://example.com" }),
  badPath: view({}, labels(), { path: "/gsapp/sys/other/index.do" }),
}));
`

func TestGradesViewReadsTables(t *testing.T) {
	result := surveyBrowserScript(t, readGradesScript, gradesViewScenario)
	ok := object(result["ok"].(map[string]any))
	if ok["state"] != "ok" || len(ok["notes"].([]any)) != 0 {
		t.Fatal(ok)
	}
	groups := object(ok["groups"].(map[string]any))
	if len(groups) != 4 {
		t.Fatal(groups)
	}
	degree := object(groups["degree_courses"].(map[string]any))
	if len(degree["rows"].([]any)) != 1 || len(object(groups["undergraduate"].(map[string]any))["rows"].([]any)) != 0 {
		t.Fatal(groups)
	}
	columns := degree["columns"].([]any)
	for index, want := range gradesColumns["degree_courses"] {
		if columns[index] != want {
			t.Fatalf("column %d = %v, want %q", index, columns[index], want)
		}
	}
	summary := object(ok["summary"].(map[string]any))
	if summary["normalized_average"] != "80" || summary["degree_credits"] != "8" ||
		summary["elective_credits"] != "5" || len(summary) != 3 {
		t.Fatal(summary)
	}
	// 表头核验通过且一行数据都没有：如实是空表，不是解析失败。
	allEmpty := object(result["allEmpty"].(map[string]any))
	emptyGroups := object(allEmpty["groups"].(map[string]any))
	if allEmpty["state"] != "ok" || len(emptyGroups) != 4 {
		t.Fatal(allEmpty)
	}
	for key, group := range emptyGroups {
		if len(object(group.(map[string]any))["rows"].([]any)) != 0 {
			t.Fatalf("%s should be empty: %v", key, group)
		}
	}
	for name, want := range map[string]struct {
		state, reason, group string
		count                float64
	}{
		"missingTable":   {"table_not_found", "", "undergraduate", 0},
		"hiddenTable":    {"table_not_found", "", "degree_courses", 0},
		"headerMismatch": {"columns_unverified", "header_text_mismatch", "degree_courses", 0},
		"noHeaderRow":    {"columns_unverified", "header_row_unverified", "compulsory", 0},
		"twoHeaderRows":  {"columns_unverified", "header_row_unverified", "compulsory", 0},
		"cellCount":      {"structure_unverified", "cell_count_mismatch", "non_degree_courses", 0},
		"spanned":        {"structure_unverified", "spanned_cell", "compulsory", 0},
	} {
		got := object(result[name].(map[string]any))
		if got["state"] != want.state || got["group"] != want.group {
			t.Fatalf("%s: %v", name, got)
		}
		if want.reason != "" && got["reason"] != want.reason {
			t.Fatalf("%s reason: %v", name, got)
		}
	}
	cellCount := object(result["cellCount"].(map[string]any))
	if cellCount["cells"] != float64(5) || cellCount["expected"] != float64(6) {
		t.Fatal(cellCount)
	}
	noHeaderRow := object(result["noHeaderRow"].(map[string]any))
	if noHeaderRow["header_rows"] != float64(0) {
		t.Fatal(noHeaderRow)
	}
	// 汇总抓不到就缺省并写进 notes，绝不猜。
	noSummary := object(result["noSummary"].(map[string]any))
	if noSummary["state"] != "ok" || len(object(noSummary["summary"].(map[string]any))) != 0 {
		t.Fatal(noSummary)
	}
	notes := noSummary["notes"].([]any)
	if len(notes) != 3 || notes[0] != "normalized_average:label_missing" ||
		notes[1] != "degree_credits:label_missing" || notes[2] != "elective_credits:label_missing" {
		t.Fatal(notes)
	}
	ambiguous := object(result["ambiguousSummary"].(map[string]any))
	if len(object(ambiguous["summary"].(map[string]any))) != 2 ||
		ambiguous["notes"].([]any)[0] != "normalized_average:label_ambiguous" {
		t.Fatal(ambiguous)
	}
	badValue := object(result["badSummaryValue"].(map[string]any))
	if _, present := object(badValue["summary"].(map[string]any))["normalized_average"]; present ||
		badValue["notes"].([]any)[0] != "normalized_average:value_shape_unverified" {
		t.Fatal(badValue)
	}
	for name, reason := range map[string]string{
		"badOrigin": "origin_unverified", "badPath": "route_unverified",
	} {
		got := object(result[name].(map[string]any))
		if got["state"] != "unverified" || got["reason"] != reason {
			t.Fatalf("%s: %v", name, got)
		}
	}
}
