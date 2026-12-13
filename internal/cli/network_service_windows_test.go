package cli

import (
	"context"
	"path/filepath"
	"testing"
)

func TestQueryMissingWindowsNetworkTask(t *testing.T) {
	taskName := "seu-cli-test-" + filepath.Base(filepath.Dir(t.TempDir()))
	for _, flags := range [][]string{{"/XML"}, {"/FO", "LIST", "/V"}} {
		_, exists, err := queryWindowsNetworkTask(context.Background(), taskName, flags...)
		if err != nil || exists {
			t.Fatalf("missing task query %v: exists = %t, error = %v", flags, exists, err)
		}
	}
}
