package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/xiaoan17/seu-cli/internal/networkportal"
)

func TestRestoreNetworkConfigByPreviousExistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service")
	if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restoreNetworkConfigState(path, []byte("original"), true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatalf("previous file contents were not restored: %q, %v", data, err)
	}
	if err := restoreNetworkConfigState(path, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new file should be removed during rollback: %v", err)
	}
}

func TestServiceOutputParsers(t *testing.T) {
	t.Run("launchctl path and worker state", func(t *testing.T) {
		output := "path = /tmp/seu.plist\nstate = running\n"
		if got := launchctlServicePath(output); got != "/tmp/seu.plist" {
			t.Fatal(got)
		}
		if got := launchctlWorkerState(output); got != "registered, running" {
			t.Fatal(got)
		}
	})
	t.Run("task scheduler state", func(t *testing.T) {
		for _, test := range []struct{ output, want string }{
			{"Status: Running\n", "running"},
			{"Status: Ready\n", "not running"},
			{"状态: 正在运行\n", "running"},
			{"状态: 已就绪\n", "not running"},
		} {
			if got := taskSchedulerState(test.output); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		}
		if got := taskSchedulerState("registered, not running"); got != "not running" {
			t.Fatalf("returned task state did not parse: %q", got)
		}
	})
}

func TestNetworkWorkerErrorClassification(t *testing.T) {
	if !isTemporaryNetworkError(networkportal.TemporaryError("retry")) {
		t.Fatal("temporary portal errors should be retried")
	}
	if isTemporaryNetworkError(errors.New("credentials rejected")) {
		t.Fatal("permanent authentication errors should stop the worker")
	}
}
