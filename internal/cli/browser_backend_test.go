package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrowserBackendRouting(t *testing.T) {
	dir := t.TempDir()
	ego := filepath.Join(dir, "ego-browser")
	node := filepath.Join(dir, "node")
	if os.PathSeparator == '\\' {
		ego += ".exe"
		node += ".exe"
	}
	chrome := filepath.Join(dir, "chrome")
	for _, p := range []string{ego, node, chrome} {
		if err := os.WriteFile(p, []byte("stub"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("SEU_CLI_BROWSER", "")
	t.Setenv("SEU_CLI_CHROME_PATH", chrome)
	t.Setenv("SEU_CLI_PROFILE_DIR", filepath.Join(dir, "profile"))
	for _, tc := range []struct {
		backend, want string
		bad           bool
	}{{"auto", "ego", false}, {"ego", "ego", false}, {"chrome", "chrome", false}, {"wat", "", true}} {
		t.Run(tc.backend, func(t *testing.T) {
			t.Setenv("SEU_CLI_BROWSER_BACKEND", tc.backend)
			got, err := resolveBrowserBackend()
			if (err != nil) != tc.bad || got != tc.want {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
	t.Setenv("SEU_CLI_BROWSER_BACKEND", "auto")
	t.Setenv("SEU_CLI_BROWSER", filepath.Join(dir, "absent"))
	if _, err := resolveBrowserBackend(); err == nil {
		t.Fatal("invalid explicit ego path should preserve legacy error")
	}
	t.Setenv("SEU_CLI_BROWSER", ego)
	if got, err := resolveBrowserBackend(); err != nil || got != "ego" {
		t.Fatalf("explicit ego path got %q, %v", got, err)
	}
	t.Setenv("SEU_CLI_BROWSER_BACKEND", "chrome")
	t.Setenv("SEU_CLI_CHROME_PATH", filepath.Join(dir, "missing"))
	if _, err := resolveBrowserBackend(); err == nil {
		t.Fatal("expected invalid Chrome override")
	}
}

func TestDoctorReportsBrowserBackend(t *testing.T) {
	t.Setenv("SEU_CLI_BROWSER_BACKEND", "chrome")
	r := doctorWithBackend(context.Background(), func() (string, error) { return "", os.ErrNotExist }, func() (string, error) { return "", os.ErrNotExist }, nil)
	body, ok := r.body.(object)
	if !ok {
		t.Fatalf("doctor body type: %T", r.body)
	}
	backend, ok := body["browser_backend"].(object)
	if !ok {
		t.Fatalf("backend report missing: %#v", r.body)
	}
	for _, key := range []string{"requested", "active", "chrome", "node"} {
		if _, ok := backend[key]; !ok {
			t.Errorf("missing %s", key)
		}
	}
	if body["state"] != "ok" || body["ego_browser"] == nil || body["seu_campus"] == nil {
		t.Fatal(body)
	}
}

func TestChromeRunnerStaticGuard(t *testing.T) {
	for _, api := range []string{"globalThis.taskSpace", "globalThis.listSpaces", "finish:async", "handOver:async", "waitForFunction", "SEU_CLI_PROGRESS", "SEU_CLI_RESULT", "DevToolsActivePort", "/json/version", "remote-debugging-port=0", "user-data-dir"} {
		if !strings.Contains(chromeRunner, api) {
			t.Errorf("runner missing %q", api)
		}
	}
	for _, secret := range []string{"password=", "api_key", "Bearer ", "sk-"} {
		if strings.Contains(strings.ToLower(chromeRunner), strings.ToLower(secret)) {
			t.Errorf("sensitive hardcode %q", secret)
		}
	}
}

func TestDarwinChromeCandidates(t *testing.T) {
	candidates := darwinChromeCandidates()
	joined := strings.Join(candidates, "\n")
	for _, want := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing macOS candidate %q in %v", want, candidates)
		}
	}
}

func TestStudentLevelProfileCache(t *testing.T) {
	p := filepath.Join(t.TempDir(), "profile.json")
	t.Setenv("SEU_CLI_PROFILE_FILE", p)
	if got := readCachedStudentLevel(); got != "" {
		t.Fatalf("expected empty before write, got %q", got)
	}
	writeCachedStudentLevel("undergrad")
	if got := readCachedStudentLevel(); got != "undergrad" {
		t.Fatalf("expected undergrad, got %q", got)
	}
	raw, err := os.ReadFile(p)
	if err != nil || strings.Contains(string(raw), "cookie") || strings.Contains(string(raw), "password") {
		t.Fatalf("unexpected profile file: %q, %v", raw, err)
	}
}

func TestChromeRunnerIsNodeHostedAndBlocksAssets(t *testing.T) {
	for _, want := range []string{"AsyncFunction", "Page.navigate", "Page.loadEventFired", "Network.setBlockedURLs", "detached: true", "child.unref()"} {
		if !strings.Contains(chromeRunner, want) {
			t.Errorf("chrome_runner.mjs missing host-CDP capability %q", want)
		}
	}
}

func TestPrivateCredentialMarshalsAndForwards(t *testing.T) {
	c := privateCredential{Account: "synthetic-user", Password: "synthetic-password-123"}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, `"account":"synthetic-user"`) || !strings.Contains(s, `"password":"synthetic-password-123"`) {
		t.Fatalf("privateCredential failed to marshal exported fields: %s", s)
	}
	if !strings.Contains(chromeRunner, "privateCredential") {
		t.Fatal("chrome_runner.mjs missing privateCredential forwarding")
	}
}
