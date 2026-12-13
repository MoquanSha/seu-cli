package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 超时必须给出 JSON，而不是一行纯文本错误：调用方和 Agent 都要能按 state 判断。
// 只有本次新建的任务空间才会被收掉，用户自己的空间保持原样。
func TestBrowserTimeoutReportsJSON(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(bin, "finished")
	// 进度行必须在读 stdin 之前就打印：机器繁忙时 fork/exec 加读管道可能超过超时预算，
	// 那样超时收尾就拿不到进度，测试会假失败。
	installStub(t, bin, "ego-browser", stubSpec{
		Kind:        "browser",
		ProgressEnv: "SEU_CLI_TEST_PROGRESS",
		Rules: []stubRule{
			{ContainsBody: "task.finish", Reply: `{"state":"finished"}`, TouchFile: marker},
		},
		Default: stubRule{SleepMs: 5000},
	})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, test := range []struct {
		name       string
		progress   string
		wantSpace  bool
		wantFinish bool
	}{
		{"no progress line", "", false, false},
		{"a new space is cleaned up", `{"space":11,"new_space":true}`, false, true},
		{"an existing space is kept", `{"space":11,"new_space":false}`, true, false},
		{"a space without an id", `{"space":null,"new_space":true}`, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_ = os.Remove(marker)
			t.Setenv("SEU_CLI_TEST_PROGRESS", test.progress)
			reply, err := callBrowser(context.Background(), "console.log('never')", object{"space": nil}, time.Second)
			if err != nil {
				t.Fatalf("timeout must not surface as an error: %v", err)
			}
			if reply.state() != "browser_timeout" {
				t.Fatalf("want browser_timeout, got %v", reply)
			}
			if _, present := reply["timeout_ms"]; !present {
				t.Fatalf("timeout must report how long it waited: %v", reply)
			}
			if _, hasSpace := reply["space"]; hasSpace != test.wantSpace {
				t.Fatalf("space presence = %v, want %v: %v", hasSpace, test.wantSpace, reply)
			}
			if _, finished := os.Stat(marker); (finished == nil) != test.wantFinish {
				t.Fatalf("cleanup ran = %v, want %v", finished == nil, test.wantFinish)
			}
		})
	}
}

// 超时不能只结束 ego-browser 主进程：它派生的子进程（真实场景里是 Chromium）必须一起结束，
// 否则每次超时都会在用户机器上留下残余的浏览器进程。
func TestBrowserTimeoutKillsChildProcesses(t *testing.T) {
	bin := t.TempDir()
	pidFile := filepath.Join(bin, "child.pid")
	installStub(t, bin, "ego-browser", stubSpec{
		Kind:         "browser",
		ChildPidFile: pidFile,
		Default:      stubRule{SleepMs: 5000},
	})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	reply, err := callBrowser(context.Background(), "console.log('never')", object{"space": nil}, time.Second)
	if err != nil {
		t.Fatalf("timeout must not surface as an error: %v", err)
	}
	if reply.state() != "browser_timeout" {
		t.Fatalf("want browser_timeout, got %v", reply)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the stub must have started a child process: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("child pid file %q is not a pid: %v", raw, err)
	}
	// 进程被结束后要等系统回收，短暂轮询而不是立刻断言。
	deadline := time.Now().Add(5 * time.Second)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if processAlive(pid) {
		killProcess(pid)
		t.Fatalf("child process %d survived the timeout", pid)
	}
}
