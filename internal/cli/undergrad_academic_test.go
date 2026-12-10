package cli

import (
	"strings"
	"testing"
)

func TestUndergradLevelAndTermValidation(t *testing.T) {
	if err := validateTermFlag("2026-2027-1"); err != nil {
		t.Fatal(err)
	}
	if err := validateTermFlag("bad"); err == nil {
		t.Fatal("expected invalid term")
	}
	if err := validateTermFlag(""); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"academic", "timetable", "--level", "phd"},
		{"academic", "timetable", "--term", "2026-1"},
		{"academic", "timetable", "--week", "-1"},
		{"academic", "exams", "--level", "bad"},
		{"grades", "--level", "bad"},
		{"grades", "--term", "invalid"},
	} {
		code, out, errOut := invoke(args...)
		if code != 2 {
			t.Fatalf("%v: exit = %d, want 2 (out=%q err=%q)", args, code, out, errOut)
		}
	}
}

func TestUndergradDecodeTimetableGradesExams(t *testing.T) {
	stubGradesBrowser(t, `{"state":"ok","level":"undergrad","term":"2026-2027-1","current_week":5,"query_week":5,"courses":[{"course_name":"高等数学","course_code":"MATH101","teacher":"模拟教师","location":"教一-101","weekday":1,"start_section":1,"end_section":2,"weeks_text":"1-16周","class_id":"CLS001"}]}`)
	tt := readResult(t, 0, "academic", "timetable", "--level", "undergrad", "--term", "2026-2027-1", "--week", "5")
	if tt["state"] != "ok" || tt["level"] != "undergrad" || tt["term"] != "2026-2027-1" || tt["count"] != float64(1) {
		t.Fatal(tt)
	}

	stubGradesBrowser(t, `{"state":"ok","level":"undergrad","term":"2026-2027-1","courses":[{"term":"2026-2027-1","course_name":"高等数学","course_code":"MATH101","credits":4,"score":92,"grade_level":"A","course_nature":"必修","course_category":"学科基础","study_mode":"初修","passed":true},{"term":"2026-2027-1","course_name":"示例选修","course_code":"ELEC201","credits":2,"score":55,"grade_level":"F","course_nature":"选修","course_category":"通识","study_mode":"初修","passed":false}]}`)
	gr := readResult(t, 0, "grades", "--level", "undergrad", "--term", "2026-2027-1")
	summary := object(gr["credit_summary"].(map[string]any))
	if gr["state"] != "ok" || gr["level"] != "undergrad" || summary["earned_credits"] != float64(4) || summary["total_credits"] != float64(6) || summary["passed_count"] != float64(1) {
		t.Fatal(gr)
	}

	stubGradesBrowser(t, `{"state":"ok","level":"undergrad","term":"2026-2027-1","exams":[{"course_name":"高等数学","course_code":"MATH101","exam_name":"期末考试","date":"2027-01-10","time":"09:00-11:00","location":"教一-101","seat":"12","teacher":"模拟监考","credits":4}]}`)
	ex := readResult(t, 0, "academic", "exams", "--level", "undergrad")
	if ex["state"] != "ok" || ex["level"] != "undergrad" || ex["count"] != float64(1) {
		t.Fatal(ex)
	}
}

func TestUndergradAutoFallbackToGrad(t *testing.T) {
	bin := t.TempDir()
	installBrowserHook(t, stubSpec{
		Kind: "browser",
		Rules: []stubRule{
			{ContainsLine: "\"level\"", Reply: `{"state":"level_mismatch","detected":"grad"}`},
			{ContainsLine: "\"resume\"", Reply: gradesReplyJSON(t, nil)},
		},
		Default: stubRule{Reply: `{"state":"finished"}`},
	})
	t.Setenv("PATH", bin)
	t.Setenv("SEU_CLI_BROWSER", "")
	body := readResult(t, 0, "grades", "--level", "auto")
	if body["state"] != "ok" || body["entry"] != gradesEntry {
		t.Fatal(body)
	}
}

func TestUndergradTicketGuard(t *testing.T) {
	for _, value := range []string{"gid_=x", "sec_version_x", "serviceUrl", "service_url", "grantData", "ticket=x"} {
		if undergradReplySafe(browserReply{"state": []byte(`"ok"`), "data": []byte(`"` + value + `"`)}) {
			t.Fatalf("accepted sensitive field %q", value)
		}
	}
	if !undergradReplySafe(browserReply{"state": []byte(`"ok"`)}) {
		t.Fatal("rejected safe response")
	}
	stubGradesBrowser(t, `{"state":"ok","level":"undergrad","term":"2026-2027-1","courses":[],"leak":"https://i.seu.edu.cn/?ticket=ST-fake"}`)
	blocked := readResult(t, 1, "grades", "--level", "undergrad")
	if blocked["state"] != "grades_unverified" {
		t.Fatal(blocked)
	}
}

func TestUndergradScriptReadOnlySurface(t *testing.T) {
	for _, forbidden := range []string{"visitService", "collectService", "serviceCollect", "checkServiceHealth", "openService"} {
		if strings.Contains(readUndergradAcademicScript, forbidden) {
			t.Fatalf("script contains %s", forbidden)
		}
	}
	if !strings.Contains(readUndergradAcademicScript, `serviceShow({ params: { serviceId: service.wid, isMobile: 0 } })`) {
		t.Fatal("missing read-only portal authorization")
	}
}

func TestUndergradServicesAndSchemas(t *testing.T) {
	for _, path := range [][]string{{"academic", "pe"}, {"academic", "suzhi-lectures"}, {"academic", "aid"}} {
		schema := readResult(t, 0, append([]string{"schema"}, path...)...)
		if schema["state"] != "ok" || schema["authentication"] != "none" || schema["effect"] != "read" {
			t.Fatalf("schema %v: %v", path, schema)
		}
		out := readResult(t, 0, path...)
		if out["state"] != "ok" {
			t.Fatalf("run %v: %v", path, out)
		}
	}
	aid := readResult(t, 0, "academic", "aid")
	modules := aid["modules"].([]any)
	if len(modules) != 7 {
		t.Fatalf("expected 7 aid modules, got %d", len(modules))
	}
}
func TestClassrooms421CampusNetworkHint(t *testing.T) {
	bin := t.TempDir()
	installBrowserHook(t, stubSpec{
		Kind: "browser",
		Default: stubRule{Reply: `{"state":"response_unverified","status":421}`},
	})
	t.Setenv("PATH", bin)
	t.Setenv("SEU_CLI_BROWSER", "")
	body := readResult(t, 0, "classrooms")
	if body["state"] != "response_unverified" || body["status"] != float64(421) || body["reason"] != "campus_network_required" {
		t.Fatalf("unexpected 421 body: %v", body)
	}
	hint, _ := body["hint"].(string)
	if !strings.Contains(hint, "VPN") {
		t.Fatalf("expected VPN hint, got %q", hint)
	}
}

func TestHumanDistanceMRounding(t *testing.T) {
	code, out, errOut := invoke("campus", "chargers", "--near", "桃园", "--limit", "1", "--format", "human")
	if code != 0 {
		t.Fatalf("exit=%d err=%s", code, errOut)
	}
	if strings.Contains(out, ".") {
		t.Fatalf("expected rounded integer distance_m in human table, got:\n%s", out)
	}
}
