package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestICSParseWeeks(t *testing.T) {
	for _, test := range []struct {
		input string
		want  []int
	}{
		{"1-16周", []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}},
		{"1-15周(单)", []int{1, 3, 5, 7, 9, 11, 13, 15}},
		{"2-16周(双)", []int{2, 4, 6, 8, 10, 12, 14, 16}},
		{"1-8周,10-16周", []int{1, 2, 3, 4, 5, 6, 7, 8, 10, 11, 12, 13, 14, 15, 16}},
		{"第5周", []int{5}}, {"1,3,5周", []int{1, 3, 5}},
	} {
		got, err := parseWeeks(test.input)
		if err != nil {
			t.Fatalf("%s: %v", test.input, err)
		}
		if len(got) != len(test.want) {
			t.Fatalf("%s: got %v want %v", test.input, got, test.want)
		}
		for i := range got {
			if got[i] != test.want[i] {
				t.Fatalf("%s: got %v want %v", test.input, got, test.want)
			}
		}
	}
}

func TestICSEventsAndSectionBoundaries(t *testing.T) {
	courses := []icsCourse{{name: "示例课程", teacher: "测试老师", location: "九龙湖", weekday: 1, start: 1, end: 1, weeks: "1周"}, {name: "晚间课程", weekday: 1, start: 13, end: 13, weeks: "1周"}}
	date, _ := termStartDate("2026-09-07")
	events, err := buildICSEvents(courses, date)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Start != "20260907T080000" || events[0].End != "20260907T084500" || events[1].Start != "20260907T201000" || events[1].End != "20260907T205500" {
		t.Fatalf("unexpected events %#v", events)
	}
	ics := renderICS(events)
	for _, token := range []string{"BEGIN:VCALENDAR", "BEGIN:VTIMEZONE", "TZID:Asia/Shanghai", "BEGIN:VEVENT", "UID:", "DTSTART;TZID=Asia/Shanghai:", "DTEND;TZID=Asia/Shanghai:", "END:VCALENDAR"} {
		if !strings.Contains(ics, token) {
			t.Fatalf("missing %q", token)
		}
	}
	if strings.Contains(strings.ReplaceAll(ics, "\r\n", ""), "\n") {
		t.Fatal("calendar must use CRLF")
	}
}

func TestICSAllSectionTimes(t *testing.T) {
	want := [13][2]string{
		{"08:00", "08:45"}, {"08:50", "09:35"}, {"09:50", "10:35"}, {"10:40", "11:25"}, {"11:30", "12:15"},
		{"14:00", "14:45"}, {"14:50", "15:35"}, {"15:50", "16:35"}, {"16:40", "17:25"}, {"17:30", "18:15"},
		{"18:30", "19:15"}, {"19:20", "20:05"}, {"20:10", "20:55"},
	}
	if sectionTimes != want {
		t.Fatalf("section times differ\ngot  %v\nwant %v", sectionTimes, want)
	}
}

func TestICSEscaping(t *testing.T) {
	got := icsEscape("课程, A; B\\C\nD")
	if got != "课程\\, A\\; B\\\\C\\nD" {
		t.Fatalf("got %q", got)
	}
}

func TestICSLineFolding(t *testing.T) {
	ics := renderICS([]icsEvent{{UID: "test@seu-cli", Start: "20260907T080000", End: "20260907T084500", Summary: strings.Repeat("示例课程", 30)}})
	for _, line := range strings.Split(strings.TrimSuffix(ics, "\r\n"), "\r\n") {
		if len([]byte(line)) > 75 {
			t.Fatalf("line has %d octets", len([]byte(line)))
		}
	}
	if !strings.Contains(ics, "\r\n ") {
		t.Fatal("long content line was not folded")
	}
}

func TestICSCommandOffline(t *testing.T) {
	schema := readResult(t, 0, "schema", "academic", "timetable-ics")
	if schema["authentication"] != "none" || schema["effect"] != "export_ics" {
		t.Fatalf("unexpected command schema: %v", schema)
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "timetable.json")
	output := filepath.Join(dir, "timetable.ics")
	data := `{"state":"ok","level":"undergrad","courses":[{"course_name":"示例课程","teacher":"测试老师","location":"九龙湖","weekday":1,"start_section":1,"end_section":2,"weeks_text":"1-2周"}]}`
	if err := os.WriteFile(input, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	result := readResult(t, 0, "academic", "timetable-ics", "--input", input, "--output", output, "--term-start", "2026-09-07")
	if result["state"] != "ok" || result["ics_events"] != float64(2) {
		t.Fatalf("%v", result)
	}
	ics, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ics), "SUMMARY:示例课程") {
		t.Fatal(string(ics))
	}
	var stderr strings.Builder
	code := Run(context.Background(), []string{"academic", "timetable-ics", "--input", input, "--term-start", "2026-02-30"}, &strings.Builder{}, &stderr)
	if code != 2 {
		t.Fatalf("invalid date exit=%d stderr=%s", code, stderr.String())
	}
}

func TestICSGraduateOfflineShape(t *testing.T) {
	data := []byte(`{"courses":[{"course_name":"示例课程","teacher":"测试老师","schedule":"1-16周 周一 第1-2节","location":"四牌楼"}]}`)
	courses, err := timetableCourses(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(courses) != 1 {
		t.Fatalf("courses=%v", courses)
	}
	date, _ := time.Parse("2006-01-02", "2026-09-07")
	ics, events, err := timetableICSString(json.RawMessage(data), date)
	if err != nil {
		t.Fatal(err)
	}
	if events != 16 || !strings.Contains(ics, "LOCATION:四牌楼") {
		t.Fatalf("events=%d", events)
	}
}
