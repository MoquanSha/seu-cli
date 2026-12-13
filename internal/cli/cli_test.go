package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func invoke(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func readResult(t *testing.T, status int, args ...string) object {
	t.Helper()
	code, output, diagnostics := invoke(args...)
	if code != status || diagnostics != "" {
		t.Fatalf("%v: status %d, stderr %q", args, code, diagnostics)
	}
	var body object
	if err := json.Unmarshal([]byte(output), &body); err != nil {
		t.Fatalf("%v: decode %q: %v", args, output, err)
	}
	return body
}

func TestCommandSchema(t *testing.T) {
	code, output, diagnostics := invoke("--version")
	if code != 0 || output != "seu-cli "+Version+"\n" || diagnostics != "" {
		t.Fatalf("unexpected version output: %d, %q, %q", code, output, diagnostics)
	}

	spending := readResult(t, 0, "schema", "spending")
	if spending["authentication"] != "browser_session" || spending["effect"] != "read" {
		t.Fatal(spending)
	}
	flags := map[string]object{}
	for _, parameter := range spending["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	if len(flags) != 5 || flags["days"]["default"] != float64(7) ||
		flags["days"]["type"] != "integer" || flags["space"]["default"] != nil ||
		flags["resume"]["type"] != "boolean" {
		t.Fatal(flags)
	}
	for _, name := range []string{"from", "to"} {
		flag := flags[name]
		if flag["type"] != "string" || flag["default"] != "" || flag["required"] != false {
			t.Fatal(flags)
		}
	}

	group := readResult(t, 0, "schema", "repair")
	if len(group["commands"].([]any)) != 6 {
		t.Fatal(group)
	}
	prepare := readResult(t, 0, "schema", "repair", "prepare")
	if prepare["effect"] != "prepare_draft" || !strings.Contains(prepare["usage"].(string), "repair prepare") {
		t.Fatal(prepare)
	}
}

func TestRepairDraftAndExitCodes(t *testing.T) {
	base := []string{"repair", "draft", "--campus", " 测试校区 ", "--building", "测试楼", "--room", "测试地点"}
	draft := readResult(t, 0, append(slices.Clone(base), "--description", "测试故障")...)
	fields := draft["fields"].(map[string]any)
	if fields["campus"] != "测试校区" || fields["category"] != nil || len(draft["missing"].([]any)) != 2 {
		t.Fatal(draft)
	}
	description := strings.Repeat("🧰", 251)
	if state := readResult(t, 1, append(slices.Clone(base), "--description", description)...)["state"]; state != "error" {
		t.Fatal(state)
	}
	code, out, stderr := invoke("spending", "--days", "invalid")
	if code != 2 || out != "" || !strings.Contains(stderr, "--days") {
		t.Fatalf("unexpected error output: %d, %q, %q", code, out, stderr)
	}
	if readResult(t, 1, "schema", "repair", "unknown")["state"] != "command_not_found" {
		t.Fatal("invalid schema lookup succeeded")
	}
}

func TestListAlias(t *testing.T) {
	for _, args := range [][]string{nil, {"报修咨询服务"}, {"未知服务"}} {
		wantCode, wantOutput, wantDiagnostics := invoke(append([]string{"services"}, args...)...)
		code, output, diagnostics := invoke(append([]string{"list"}, args...)...)
		if code != wantCode || output != wantOutput || diagnostics != wantDiagnostics {
			t.Fatalf("list %v: got status %d, output %q and stderr %q", args, code, output, diagnostics)
		}
	}

	schema := readResult(t, 0, "schema", "list")
	if path := schema["command"].([]any); len(path) != 1 || path[0] != "services" {
		t.Fatal(schema)
	}
}

func TestSpendingTotals(t *testing.T) {
	rows := []transaction{
		{Date: "2026-01-13", Time: "11:00:00", Description: "测试餐厅-电子账户消费", Payment: "电子账户消费", Amount: "−10.31"},
		{Date: "2026-01-12", Time: "20:00:00", Description: "测试控水", Amount: "-0.89"},
		{Date: "2026-01-12", Time: "19:00:00", Description: "未识别商户", Amount: "-2.78"},
		{Date: "2026-01-12", Time: "18:00:00", Description: "测试餐厅", Amount: "-¥10.32"},
		{Date: "2026-01-12", Time: "17:00:00", Description: "退款", Amount: "+0.1"},
	}
	report, err := summarizeSpending(rows)
	if err != nil {
		t.Fatal(err)
	}
	summary := report["summary"].(object)
	dining := summary["recognized_dining"].(object)
	if summary["spent"] != "24.30" || summary["income"] != "0.10" || summary["water_spent"] != "0.89" ||
		summary["unclassified_spent"] != "2.78" || dining["spent"] != "20.63" || dining["average"] != "10.32" {
		t.Fatal(summary)
	}
	if report["by_day"].([]object)[0]["date"] != "2026-01-12" ||
		report["by_merchant"].([]object)[0]["merchant"] != "测试餐厅" {
		t.Fatal(report)
	}
	if _, err := parseCents("1.003"); err == nil {
		t.Fatal("accepted an amount with fractional cents")
	}
}

func TestBrowserHandoff(t *testing.T) {
	bin := t.TempDir()
	installStub(t, bin, "ego-browser", stubSpec{
		Kind: "browser",
		Rules: []stubRule{
			{
				MatchLine: `const input = {"account":"card","resume":true,"space":8};`,
				Stderr:    "driver diagnostic\nSEU_CLI_RESULT {\"state\":\"login_required\",\"space\":8}\n",
			},
		},
		Default: stubRule{ExitCode: 3},
	})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	reply := readResult(t, 1, "balance", "card", "--space", "08", "--resume")
	if reply["state"] != "login_required" || reply["space"] != float64(8) {
		t.Fatal(reply)
	}
}

func TestRepairPhotoExpandsHomeWithEitherSeparator(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	photo := filepath.Join(home, "photo.jpg")
	if err := os.WriteFile(photo, []byte("jpg"), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(photo)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"~/photo.jpg", `~\photo.jpg`} {
		got, err := repairPhoto(raw)
		if err != nil {
			t.Fatalf("repairPhoto(%q) failed: %v", raw, err)
		}
		if got != want {
			t.Fatalf("repairPhoto(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestBrowserExecutableHonorsOverride(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "custom-ego")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEU_CLI_BROWSER", fake)
	got, err := browserExecutable()
	if err != nil || got != fake {
		t.Fatalf("browserExecutable() = (%q, %v), want (%q, nil)", got, err, fake)
	}
	t.Setenv("SEU_CLI_BROWSER", filepath.Join(dir, "missing"))
	if _, err := browserExecutable(); err == nil {
		t.Fatal("missing SEU_CLI_BROWSER override must fail instead of falling back")
	}
}

// Ego Lite 用 ~/.local/share/ego/active_version_dir 指向当前版本（Windows 上是目录联接）。
// PATH 里没带上它时，探测也要能找到里面的 ego-browser。
func TestBrowserExecutableFindsEgoActiveVersionDir(t *testing.T) {
	home := t.TempDir()
	active := filepath.Join(home, ".local", "share", "ego", "active_version_dir")
	if err := os.MkdirAll(active, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "ego-browser"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	want := filepath.Join(active, name)
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEU_CLI_BROWSER", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	got, err := browserExecutable()
	if err != nil || got != want {
		t.Fatalf("browserExecutable() = (%q, %v), want (%q, nil)", got, err, want)
	}
}
