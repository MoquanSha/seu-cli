package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTimetableAutoCacheDayFilterAndTodayLoop(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "timetable-cache.json")
	t.Setenv("SEU_CLI_TIMETABLE_CACHE", cachePath)
	t.Setenv("SEU_CLI_CONFIG", filepath.Join(t.TempDir(), "config.json"))

	stubGradesBrowser(t, `{"state":"ok","level":"undergrad","term":"2025-2026-3","current_week":6,"query_week":6,"courses":[{"course_name":"高等数学","course_code":"M101","teacher":"王老师","location":"教一-101","weekday":1,"start_section":1,"end_section":2,"weeks_text":"1-16周","class_id":"C1"},{"course_name":"数据结构","course_code":"CS201","teacher":"李老师","location":"教二-201","weekday":3,"start_section":3,"end_section":4,"weeks_text":"1-16周","class_id":"C2"}]}`)

	// --day 3 filters output to Wednesday, while full week is still cached!
	tt := readResult(t, 0, "academic", "timetable", "--level", "undergrad", "--day", "3")
	if tt["count"] != float64(1) || tt["day_filter"] != "周三" {
		t.Fatalf("expected 1 wednesday course, got %v", tt)
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("expected timetable cache written to %s: %v", cachePath, err)
	}
	// Invalid --day returns exit 2
	if code, _, _ := invoke("academic", "timetable", "--day", "invalid"); code != 2 {
		t.Fatalf("expected exit 2 for invalid --day, got %d", code)
	}

	// today --offline on a Monday (2026-12-07) picks up Monday course from auto-written cache!
	todayRes := readResult(t, 0, "today", "--offline", "--date", "2026-12-07")
	secs := todayRes["sections"].(map[string]any)
	ttSec := secs["timetable"].(map[string]any)
	if ttSec["status"] != "ok" || len(ttSec["courses"].([]any)) != 1 {
		t.Fatalf("today failed to read auto-cached Monday course: %v", ttSec)
	}
}

func TestTodayMessagesReportsClientNotRunning(t *testing.T) {
	sec := summarizeTodayMessagesReport(object{"state": "client_not_running", "error": "not running"})
	if sec["status"] != "client_not_running" {
		t.Fatalf("expected client_not_running status, got %v", sec)
	}
	okSec := summarizeTodayMessagesReport(object{"state": "ok", "conversations": []any{}})
	if okSec["status"] != "ok" {
		t.Fatalf("expected ok status, got %v", okSec)
	}
}

func TestUndergradGradesWeightedAvgAndByTerm(t *testing.T) {
	stubGradesBrowser(t, `{"state":"ok","level":"undergrad","term":"","courses":[{"term":"2025-2026-2","course_name":"高等数学","course_code":"M1","credits":4,"score":90,"grade_level":"A","course_nature":"必修","course_category":"基础","study_mode":"初修","passed":true},{"term":"2025-2026-2","course_name":"体育","course_code":"PE1","credits":1,"score":"良","grade_level":"良","course_nature":"必修","course_category":"通识","study_mode":"初修","passed":true},{"term":"2025-2026-3","course_name":"大学物理","course_code":"P1","credits":2,"score":75,"grade_level":"C","course_nature":"必修","course_category":"基础","study_mode":"初修","passed":true},{"term":"2025-2026-3","course_name":"选修课","course_code":"E1","credits":2,"score":50,"grade_level":"F","course_nature":"选修","course_category":"通识","study_mode":"初修","passed":false}]}`)
	gr := readResult(t, 0, "grades", "--level", "undergrad")
	sum := gr["credit_summary"].(map[string]any)
	// Weighted numeric avg: (90*4 + 75*2 + 50*2) / (4+2+2) = 610 / 8 = 76.25
	if sum["weighted_avg_score"] != float64(76.25) || sum["failed_count"] != float64(1) {
		t.Fatalf("unexpected weighted summary: %v", sum)
	}
	byTerm := sum["by_term"].([]any)
	if len(byTerm) != 2 {
		t.Fatalf("expected 2 terms in by_term, got %v", byTerm)
	}
	var buf bytes.Buffer
	if err := writeHuman(&buf, gr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "76.25") || !strings.Contains(out, "最终绩点以教务处官方成绩单为准") || !strings.Contains(out, "2025-2026-3") {
		t.Fatalf("missing weighted summary or disclaimer in human output:\n%s", out)
	}
}

func TestSportsResourceFiltersStateLabelAndCheckLiveRemaining(t *testing.T) {
	stubSportsBrowser(t, `{"state":"ok","scope":"resources","service":"体育场馆预约","count":3,"empty":false,"resources":[{"id":"R1","name":" 九龙湖游泳馆","type":"游泳馆","campus":"九龙湖","capacity":"50","available_number":5},{"id":"R2","name":"批量修改1(测试)","type":"测试","campus":"九龙湖","capacity":"1","available_number":1},{"id":"R3","name":"四牌楼网球场","type":"网球场","campus":"四牌楼","capacity":"4","available_number":2}],"notes":["说明"]}`)
	// Default filters out dirty test entry and trims leading space
	all := readResult(t, 0, "sports", "--resources")
	if all["count"] != float64(2) {
		t.Fatalf("expected 2 non-test resources, got %v", all)
	}
	first := all["resources"].([]any)[0].(map[string]any)
	if first["name"] != "九龙湖游泳馆" {
		t.Fatalf("expected trimmed name, got %q", first["name"])
	}
	// --include-test restores dirty test entry
	withTest := readResult(t, 0, "sports", "--resources", "--include-test")
	if withTest["count"] != float64(3) {
		t.Fatalf("expected 3 resources with --include-test, got %v", withTest)
	}
	// --campus jlh --keyword 游泳
	filtered := readResult(t, 0, "sports", "--resources", "--campus", "jlh", "--keyword", "游泳")
	if filtered["count"] != float64(1) || filtered["campus_filter"] != "九龙湖" {
		t.Fatalf("unexpected filtered resources: %v", filtered)
	}

	// Appointment state label
	stubSportsBrowser(t, `{"state":"ok","scope":"my_appointments","service":"体育场馆预约","limit":10,"offset":0,"total_count":1,"count":1,"empty":false,"appointments":[{"id":"A1","resource":"九龙湖乒乓球馆","appointment_date":1765411200000,"appointment_date_text":"2026-12-11","start":"14:00","end":"15:00","state":0,"appointment_state":1}]}`)
	appts := readResult(t, 0, "sports")
	rec := appts["appointments"].([]any)[0].(map[string]any)
	if rec["appointment_state_label"] != "已预约" {
		t.Fatalf("expected appointment_state_label=已预约, got %v", rec)
	}

	// sports book --check-live attaches live_remaining & live_remaining_desc
	stubSportsBrowser(t, `{"state":"ok","scope":"resource_slots","service":"体育场馆预约","resource":"九龙湖乒乓球馆","resource_query":"九龙湖乒乓球馆","date":"2026-12-11","count":1,"empty":false,"slots":[{"start":"14:00","end":"15:00","can_appointment_number":6,"can_appointment_number_desc":"剩余6个"}]}`)
	preview := readResult(t, 0, "sports", "book", "--resource", "九龙湖乒乓球馆", "--date", "2026-12-11", "--start", "14:00", "--end", "15:00", "--check-live")
	if preview["live_remaining"] != float64(6) || preview["live_remaining_desc"] != "剩余6个" {
		t.Fatalf("expected live_remaining on --check-live preview, got %v", preview)
	}
}

func TestMCPErrorHintsSchemaStringAndUnknownParamWarning(t *testing.T) {
	cmd := newRoot()
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"seu_discover","arguments":{"action":"bad_act"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"seu_discover","arguments":{"action":"schema","command":"academic timetable"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"seu_campus","arguments":{"action":"guide","keyword":"网信","unknown_foo":"bar"}}}`,
	}, "\n") + "\n"
	var stdout, stderr strings.Builder
	cmd.SetArgs([]string{"mcp"})
	cmd.SetIn(strings.NewReader(reqs))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("mcp execute: %v (%s)", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d: %s", len(lines), stdout.String())
	}
	if !strings.Contains(lines[0], "valid actions:") || !strings.Contains(lines[0], "schema") {
		t.Fatalf("expected valid actions list in error: %s", lines[0])
	}
	if !strings.Contains(lines[1], "timetable") || strings.Contains(lines[1], `"error"`) {
		t.Fatalf("expected string command on seu_schema to succeed: %s", lines[1])
	}
	if !strings.Contains(lines[2], "warnings") || !strings.Contains(lines[2], "unknown_foo") {
		t.Fatalf("expected unknown param warning: %s", lines[2])
	}

	// Verify services includes today/notices/evaluation/finance/config/auth
	svcs := readResult(t, 0, "services")
	raw, _ := json.Marshal(svcs)
	text := string(raw)
	for _, want := range []string{"seu-cli today", "seu-cli notices", "seu-cli evaluation", "seu-cli finance bills", "seu-cli config init", "seu-cli auth setup"} {
		if !strings.Contains(text, want) {
			t.Errorf("services missing %q", want)
		}
	}
}
