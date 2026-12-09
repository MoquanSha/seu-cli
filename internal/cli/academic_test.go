package cli

import (
	"encoding/json"
	"testing"
)

// Use the existing synthetic browser bootstrap for business-page parsing tests.
func surveyBrowserScript(t *testing.T, module, scenario string) object {
	t.Helper()
	out := runNodeScript(t, portalTasksFixture+module+"\n"+scenario, nil)
	var data object
	if err := json.Unmarshal(out, &data); err != nil {
		t.Fatalf("%v decoding %q", err, out)
	}
	return data
}

func TestAcademicExamMarkers(t *testing.T) {
	result := surveyBrowserScript(t, readAcademicScript, `
const path = academicEntries.exams;
location = { origin: academicOrigin, pathname: path };
const term = node("2026-2027学年 秋季");
const tip = node("暂无考试信息");
const cells = [node("测试课程"), node("4号楼 302"), node("模拟教师")];
const row = node("", {}, { ":scope > td": cells });
const table = node("", {}, { "tbody > tr": [row] });
const grid = { ...node("", {}, {
  "table.jqx-grid-table": [table],
  ".jqx-grid-column-header": [node("课程名称"), node("考试地点"), node("监考教师")],
}), id: "ksxxck-ks-table" };
const options = {
  origin: academicOrigin, path, listPath: examsListPath, emptyText: examsEmptyText,
  termSelector: "#ksxxckXnXqSpan", tipSelector: "#noneTip h3", containerSelector: "#ksxxck-ks-table",
};
const setView = (empty, filled) => {
  document = node("", {}, { "#ksxxckXnXqSpan": [term], "#noneTip h3": empty ? [tip] : [],
    "#ksxxck-ks-table": filled ? [grid] : [] });
};
setView(true, false);
const unloaded = examsView(options).state;
resources = [request(academicOrigin + examsListPath)];
const empty = examsView(options).state;
setView(true, true);
const ambiguous = examsView(options).state;
setView(false, true);
const filled = examsView(options);
console.log(JSON.stringify({unloaded, empty, ambiguous, filled}));
`)
	if result["unloaded"] == "ok" || result["empty"] != "ok" || result["ambiguous"] == "ok" {
		t.Fatal(result)
	}
	filled := result["filled"].(map[string]any)
	rows := filled["exams"].([]any)
	entry := rows[0].(map[string]any)
	if filled["state"] != "ok" || filled["empty"] != false || len(rows) != 1 ||
		entry["location"] != "4号楼 302" || len(entry) != 3 {
		t.Fatal(result)
	}
}

func TestAcademicTimetableUsesCourseRows(t *testing.T) {
	headers, err := json.Marshal(academicTimetableHeaders)
	if err != nil {
		t.Fatal(err)
	}
	stubRepairHistoryBrowser(t, `{"state":"ok","scope":"course_table_headers","entry":"`+academicTimetableEntry+
		`","headers":`+string(headers)+`,"empty":false,"courses":[{"course_name":"测试课程","schedule":"周五 1-2 节"}]}`)
	data := readResult(t, 0, "academic", "timetable")
	if data["count"] != float64(1) || data["empty"] != false {
		t.Fatal(data)
	}
	course := data["courses"].([]any)[0].(map[string]any)
	if course["schedule"] != "周五 1-2 节" {
		t.Fatal(course)
	}
}
