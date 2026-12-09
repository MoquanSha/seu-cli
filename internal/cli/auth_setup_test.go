package cli

import (
	"os"
	"strings"
	"testing"
)

func TestAuthSetupSchemaAndGuide(t *testing.T) {
	schema := readResult(t, 0, "schema", "auth", "setup")
	if schema["state"] != "ok" || schema["authentication"] != "none" || schema["effect"] != "configure_credentials" {
		t.Fatalf("unexpected auth setup schema: %v", schema)
	}
	guide := readResult(t, 0, "auth", "setup")
	if guide["state"] != "setup_guide" || guide["guide"] == "" {
		t.Fatalf("unexpected auth setup guide: %v", guide)
	}
	if code, _, _ := invoke("auth", "setup", "--service", "bad space"); code != 2 {
		t.Fatalf("expected exit 2 on blank/spaced service, got %d", code)
	}
	// Check mode never prints any password
	code, out, _ := invoke("auth", "setup", "--check", "--service", "seu-cli-nonexistent-test-entry-9999")
	if code != 1 || !strings.Contains(out, "credential_missing") {
		t.Fatalf("expected credential_missing, got code=%d out=%q", code, out)
	}
}

func TestAuthSetupNeverPassesPasswordInArgv(t *testing.T) {
	raw, err := os.ReadFile("auth_setup.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, forbidden := range []string{"/pass:", `"-w", password`} {
		if strings.Contains(src, forbidden) {
			t.Fatalf("auth_setup.go must never pass password in argv (%s)", forbidden)
		}
	}
}
