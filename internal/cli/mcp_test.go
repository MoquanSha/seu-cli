package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestMCPProtocolAndTools(t *testing.T) {
	commands := testMCPRegistry()
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"seu_schema","arguments":{"command":["repair","prepare"]}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"seu_unknown","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"bad"}`,
		`{bad`,
	}, "\n")
	var output strings.Builder
	if err := serveMCP(context.Background(), strings.NewReader(input), &output, commands); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 7 {
		t.Fatalf("response count %d", len(lines))
	}
	var init map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &init)
	ir := init["result"].(map[string]any)
	if ir["protocolVersion"] != "2024-11-05" || ir["instructions"] == nil {
		t.Fatal(ir)
	}
	var list map[string]any
	_ = json.Unmarshal([]byte(lines[2]), &list)
	ts := list["result"].(map[string]any)["tools"].([]any)
	if len(ts) == 0 || ts[0].(map[string]any)["name"] != "seu_list" {
		t.Fatal(ts)
	}
	for _, line := range lines[4:] {
		var reply map[string]any
		_ = json.Unmarshal([]byte(line), &reply)
		if reply["error"] == nil {
			t.Fatal(reply)
		}
	}
}

func TestMCPNotificationAndEOF(t *testing.T) {
	var output strings.Builder
	err := serveMCP(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), &output, testMCPRegistry())
	if err != nil || output.Len() != 0 {
		t.Fatalf("err=%v output=%q", err, output.String())
	}
}

func testMCPRegistry() registry {
	root := &cobra.Command{Use: "seu-cli"}
	var commands registry
	commands.add(root, &cobra.Command{Use: "list", Short: "List records"}, "none", "read", func(*cobra.Command, []string) (result, error) { return result{body: object{"state": "ok"}}, nil })
	commands.add(root, &cobra.Command{Use: "schema", Short: "Inspect schema"}, "none", "read", func(*cobra.Command, []string) (result, error) { return result{body: object{"state": "ok"}}, nil }, positional("command", "Command path", "*", []string{}))
	return commands
}

func TestMCPRunNoTrailingStdoutOnEOF(t *testing.T) {
	cmd := newRoot()
	var stdout, stderr strings.Builder
	cmd.SetArgs([]string{"mcp"})
	cmd.SetIn(strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute mcp: %v (stderr=%q)", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly 1 JSON-RPC line on EOF, got %d: %q", len(lines), stdout.String())
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil || resp["id"] != float64(1) {
		t.Fatalf("unexpected mcp stdout line: %q (%v)", lines[0], err)
	}
}

func TestMCPGroupedDefaultModeAndPayloadBudget(t *testing.T) {
	cmd := newRoot()
	req := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"seu_campus","arguments":{"action":"map","params":{"keyword":"桃园"}}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"seu_discover","arguments":{"action":"catalog","keyword":"课表"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"seu_campus","arguments":{"action":"guide","params":{"keyword":"网信"}}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"seu_discover","arguments":{"action":"schema","params":{"command":["nonexistent"]}}}}`,
	}, "\n") + "\n"
	var stdout, stderr strings.Builder
	cmd.SetArgs([]string{"mcp"})
	cmd.SetIn(strings.NewReader(req))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute mcp: %v (stderr=%q)", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 responses, got %d: %q", len(lines), stdout.String())
	}
	if len(lines[0]) > 6500 {
		t.Fatalf("grouped tools/list exceeded 6500 bytes: got %d bytes", len(lines[0]))
	}
	t.Logf("grouped tools/list bytes: %d", len(lines[0]))
	var listResp map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &listResp); err != nil {
		t.Fatal(err)
	}
	tools := listResp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 9 {
		t.Fatalf("expected 9 grouped tools, got %d", len(tools))
	}
	for idx, wantSubstr := range []string{"桃园", "课表", "网信"} {
		var resp map[string]any
		if err := json.Unmarshal([]byte(lines[idx+1]), &resp); err != nil {
			t.Fatal(err)
		}
		if resp["error"] != nil {
			t.Fatalf("line %d rpc error: %v", idx+1, resp["error"])
		}
		text := resp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.Contains(text, wantSubstr) {
			t.Fatalf("line %d missing %q in %s", idx+1, wantSubstr, text)
		}
	}
	var errResp map[string]any
	_ = json.Unmarshal([]byte(lines[4]), &errResp)
	errText := errResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(errText, `"recovery"`) {
		t.Fatalf("expected structured recovery hint on non-ok state: %s", errText)
	}
}

func TestMCPSinglePositionalAndDestructiveHintsFlatMode(t *testing.T) {
	cmd := newRoot()
	req := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"seu_catalog","arguments":{"keyword":"课表"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"seu_campus_map","arguments":{"keyword":"桃园"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"seu_campus_guide","arguments":{"keyword":"网信"}}}`,
	}, "\n") + "\n"
	var stdout, stderr strings.Builder
	cmd.SetArgs([]string{"mcp", "--flat"})
	cmd.SetIn(strings.NewReader(req))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute mcp --flat: %v (stderr=%q)", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %d: %q", len(lines), stdout.String())
	}
	var listResp map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &listResp); err != nil {
		t.Fatal(err)
	}
	tools := listResp["result"].(map[string]any)["tools"].([]any)
	hints := map[string]bool{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		ann := tool["annotations"].(map[string]any)
		hints[tool["name"].(string)] = ann["destructiveHint"].(bool)
		props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if _, hasSpace := props["space"]; hasSpace {
			t.Errorf("tool %s should strip plumbing arg space", tool["name"])
		}
		if _, hasResume := props["resume"]; hasResume {
			t.Errorf("tool %s should strip plumbing arg resume", tool["name"])
		}
		if tool["name"] == "seu_notices_fetch" {
			src := props["source"].(map[string]any)
			if src["type"] != "array" {
				t.Errorf("seu_notices_fetch source should be array, got %v", src)
			}
		}
	}
	for _, wantTrue := range []string{"seu_library_book", "seu_library_cancel", "seu_sports_book", "seu_sports_cancel", "seu_logout"} {
		if !hints[wantTrue] {
			t.Errorf("expected destructiveHint=true for %s", wantTrue)
		}
	}
	for _, wantFalse := range []string{"seu_catalog", "seu_campus_map", "seu_campus_guide"} {
		if hints[wantFalse] {
			t.Errorf("expected destructiveHint=false for %s", wantFalse)
		}
	}
	for idx, wantSubstr := range []string{"课表", "桃园", "网信"} {
		var resp map[string]any
		if err := json.Unmarshal([]byte(lines[idx+1]), &resp); err != nil {
			t.Fatalf("line %d decode: %v", idx+1, err)
		}
		if resp["error"] != nil {
			t.Fatalf("line %d unexpected rpc error: %v", idx+1, resp["error"])
		}
		text := resp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.Contains(text, wantSubstr) {
			t.Fatalf("line %d expected %q in result text: %s", idx+1, wantSubstr, text)
		}
	}
}

func TestMCPBriefingTodayOffline(t *testing.T) {
	t.Setenv("SEU_CLI_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	cmd := newRoot()
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"seu_briefing","arguments":{"action":"today","params":{"offline":true,"campus":"jlh","near":"桃园"}}}}` + "\n"
	var stdout, stderr strings.Builder
	cmd.SetArgs([]string{"mcp"})
	cmd.SetIn(strings.NewReader(req))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute mcp: %v (stderr=%q)", err, stderr.String())
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["error"] != nil {
		t.Fatalf("unexpected rpc error: %v", resp["error"])
	}
	txt := resp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(txt, "九龙湖") || !strings.Contains(txt, "chargers") {
		t.Fatalf("unexpected today briefing output: %s", txt)
	}
}

func TestMCPStripsUTF8BOM(t *testing.T) {
	var output strings.Builder
	bomInput := string([]byte{0xEF, 0xBB, 0xBF}) + `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"
	if err := serveMCP(context.Background(), strings.NewReader(bomInput), &output, testMCPRegistry()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"id":1`) || strings.Contains(output.String(), "-32700") {
		t.Fatalf("BOM line failed to parse: %q", output.String())
	}
}
