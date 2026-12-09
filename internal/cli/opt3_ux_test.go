package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFormatFlagsAndCompactHumanOutput(t *testing.T) {
	// Invalid format -> exit code 2
	code, _, _ := invoke("--format", "xml", "academic", "pe")
	if code != 2 {
		t.Fatalf("expected exit 2 for invalid format, got %d", code)
	}
	// Compact JSON has single line
	code, out, errOut := invoke("--format", "compact", "academic", "pe")
	if code != 0 || errOut != "" || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("compact output not single-line: code=%d err=%q out=%q", code, errOut, out)
	}
	// Human output renders readable Chinese summary without JSON braces
	code, humanOut, errOut := invoke("--format", "human", "academic", "aid")
	if code != 0 || errOut != "" || !strings.Contains(humanOut, "状态:") || !strings.Contains(humanOut, "奖学金") {
		t.Fatalf("unexpected human output: code=%d err=%q out=%q", code, errOut, humanOut)
	}
}

func TestUserConfigInitGetSetAndSecretGuard(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("SEU_CLI_CONFIG", cfgPath)

	initRes := readResult(t, 0, "config", "init", "--campus", "jlh", "--level", "undergrad", "--dorm", "桃园", "--format", "json")
	if initRes["state"] != "ok" {
		t.Fatal(initRes)
	}
	gotCampus := readResult(t, 0, "config", "get", "campus")
	if gotCampus["value"] != "九龙湖" {
		t.Fatalf("expected normalized 九龙湖, got %v", gotCampus)
	}
	readResult(t, 0, "config", "set", "dorm", "梅园")
	gotDorm := readResult(t, 0, "config", "get", "dorm")
	if gotDorm["value"] != "梅园" {
		t.Fatalf("expected 梅园, got %v", gotDorm)
	}
	// Reject secret keys
	if code, _, _ := invoke("config", "set", "password", "123"); code != 2 {
		t.Fatalf("expected exit 2 for secret key password, got %d", code)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil || strings.Contains(string(raw), "password") {
		t.Fatalf("unexpected config file: %q, %v", raw, err)
	}
}

func TestNormalizeCampusAndRelativeDates(t *testing.T) {
	if normalizeCampusName("九龙湖校区") != "九龙湖" || normalizeCampusName("spl") != "四牌楼" || normalizeCampusName("djq") != "丁家桥" {
		t.Fatal("campus normalization failed")
	}
	ref := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for raw, want := range map[string]string{
		"today":    "2026-12-09",
		"明天":       "2026-12-10",
		"+3d":      "2026-12-12",
		"-1d":      "2026-12-08",
		"2026-12-20": "2026-12-20",
	} {
		got, err := resolveRelativeDate(raw, ref)
		if err != nil || got != want {
			t.Fatalf("%q -> %q (%v), want %q", raw, got, err, want)
		}
	}
}

func TestTodayOfflineBriefing(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("SEU_CLI_CONFIG", cfgPath)
	ttFile := filepath.Join(t.TempDir(), "tt.json")
	if err := os.WriteFile(ttFile, []byte(`{"courses":[{"course_name":"示例数据结构","location":"教二-201","weekday":3,"start_section":1,"end_section":2}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got := readResult(t, 0, "today", "--offline", "--campus", "jlh", "--near", "桃园", "--date", "2026-12-09", "--timetable-file", ttFile)
	if time.Since(start) > 2*time.Second {
		t.Fatalf("today --offline too slow: %v", time.Since(start))
	}
	if got["state"] != "ok" || got["campus"] != "九龙湖" || got["date"] != "2026-12-09" || got["weekday"] != "周三" {
		t.Fatalf("unexpected today result: %v", got)
	}
	secs := got["sections"].(map[string]any)
	tt := secs["timetable"].(map[string]any)
	if tt["status"] != "ok" || len(tt["courses"].([]any)) != 1 {
		t.Fatalf("expected 1 wednesday course: %v", tt)
	}
	if secs["chargers"] == nil {
		t.Fatalf("missing chargers section: %v", secs)
	}
}
