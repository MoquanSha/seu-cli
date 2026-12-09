package cli

import (
	"context"
	"encoding/json"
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
