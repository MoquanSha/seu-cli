package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type stubSpec struct {
	Kind        string `json:"kind"` // "browser", "campus", "security", "exit"
	RecordFile  string `json:"record_file,omitempty"`
	Append      bool   `json:"append,omitempty"`
	ProgressEnv string `json:"progress_env,omitempty"`
	// 非空时假 ego-browser 启动后派生一个长期存活的子进程，并把子进程 PID 写进该文件。
	ChildPidFile string     `json:"child_pid_file,omitempty"`
	Rules        []stubRule `json:"rules,omitempty"`
	Default      stubRule   `json:"default"`
}

type stubRule struct {
	MatchLine    string `json:"match_line,omitempty"`
	ContainsLine string `json:"contains_line,omitempty"`
	ContainsBody string `json:"contains_body,omitempty"`
	Reply        string `json:"reply,omitempty"`
	RawLine      string `json:"raw_line,omitempty"`
	RawLineEnv   string `json:"raw_line_env,omitempty"`
	Stderr       string `json:"stderr,omitempty"`
	TouchFile    string `json:"touch_file,omitempty"`
	SleepMs      int    `json:"sleep_ms,omitempty"`
	ExitCode     int    `json:"exit_code,omitempty"`
}

func TestMain(m *testing.M) {
	if pidFile := os.Getenv(stubChildEnv); pidFile != "" {
		os.Exit(runStubChild(pidFile))
	}
	if specPath := stubSpecPath(); specPath != "" {
		os.Exit(runStub(specPath))
	}
	code := m.Run()
	closeJSWorkers()
	os.Exit(code)
}

// stubChildEnv 让同一个测试二进制扮演假 ego-browser 的子进程：
// 记下自己的 PID 后一直存活，用来验证超时会把整棵进程树结束掉。
const stubChildEnv = "SEU_CLI_TEST_STUB_CHILD"

func runStubChild(pidFile string) int {
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600)
	time.Sleep(time.Minute)
	return 0
}

func stubSpecPath() string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil && exe != "" {
		candidates = append(candidates, exe+".stub.json")
	}
	if len(os.Args) > 0 && os.Args[0] != "" && strings.ContainsAny(os.Args[0], `/\`) {
		if abs, err := filepath.Abs(os.Args[0]); err == nil {
			candidates = append(candidates, abs+".stub.json")
			if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(abs), ".exe") {
				candidates = append(candidates, abs+".exe.stub.json")
			}
		}
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func runStub(specPath string) int {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 98
	}
	var spec stubSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 98
	}
	switch spec.Kind {
	case "browser":
		return runBrowserStub(spec)
	case "campus":
		return runCampusStub()
	case "security":
		return runSecurityStub()
	case "exit":
		if spec.Default.TouchFile != "" {
			_ = os.WriteFile(spec.Default.TouchFile, []byte("invoked\n"), 0o600)
		}
		return spec.Default.ExitCode
	default:
		fmt.Fprintf(os.Stderr, "unknown stub kind: %s\n", spec.Kind)
		return 98
	}
}

func runBrowserStub(spec stubSpec) int {
	// 进度行必须在读 stdin 之前输出，确保超时场景下调用方已拿到空间信息。
	if spec.ProgressEnv != "" {
		if progress := os.Getenv(spec.ProgressEnv); progress != "" {
			_, _ = fmt.Fprintf(os.Stdout, "SEU_CLI_PROGRESS %s\n", progress)
		}
	}
	if spec.ChildPidFile != "" {
		self, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 97
		}
		child := exec.Command(self)
		child.Env = append(os.Environ(), stubChildEnv+"="+spec.ChildPidFile)
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 97
		}
		// 子进程由调用方负责结束；这里不 Wait，让它继续持有继承来的 stdout 管道。
		go func() { _ = child.Wait() }()
	}
	rawBody, _ := io.ReadAll(os.Stdin)
	body := string(rawBody)
	return replayBrowserStub(spec, body, os.Stdout, os.Stderr)
}

// installBrowserHook uses the same fixture rules and input recording as the executable stub.
func installBrowserHook(t *testing.T, spec stubSpec) {
	t.Helper()
	previous := callBrowserHook
	t.Cleanup(func() { callBrowserHook = previous })
	callBrowserHook = func(ctx context.Context, script string, input object, timeout time.Duration) (browserReply, error) {
		if signOn := signOnOverrides(); signOn != nil {
			input = withSignOn(input, signOn)
		}
		encoded, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		var stdout, stderr bytes.Buffer
		code := replayBrowserStub(spec, "const input = "+string(encoded)+";\n"+script, &stdout, &stderr)
		for _, data := range [][]byte{stderr.Bytes(), stdout.Bytes()} {
			if reply := lastBrowserResult(data); reply != nil {
				return reply, nil
			}
		}
		return browserReply{"state": json.RawMessage(`"browser_error"`), "driver_exit": json.RawMessage(strconv.Itoa(code))}, nil
	}
}

func replayBrowserStub(spec stubSpec, body string, stdout, stderr io.Writer) int {
	firstLine, _, _ := strings.Cut(body, "\n")
	firstLine = strings.TrimSuffix(firstLine, "\r")

	if spec.RecordFile != "" {
		if spec.Append {
			f, err := os.OpenFile(spec.RecordFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err == nil {
				_, _ = f.WriteString(firstLine + "\n")
				_ = f.Close()
			}
		} else {
			_ = os.WriteFile(spec.RecordFile, []byte(firstLine+"\n"), 0o600)
		}
	}

	chosen := spec.Default
	for _, rule := range spec.Rules {
		if ruleMatches(rule, firstLine, body) {
			chosen = rule
			break
		}
	}
	if chosen.Stderr != "" {
		_, _ = fmt.Fprint(stderr, chosen.Stderr)
	}
	if chosen.Reply != "" {
		_, _ = fmt.Fprintf(stdout, "SEU_CLI_RESULT %s\n", chosen.Reply)
	}
	if chosen.RawLine != "" {
		_, _ = fmt.Fprintf(stdout, "%s\n", chosen.RawLine)
	}
	if chosen.RawLineEnv != "" {
		if line := os.Getenv(chosen.RawLineEnv); line != "" {
			_, _ = fmt.Fprintf(stdout, "%s\n", line)
		}
	}
	if chosen.TouchFile != "" {
		_ = os.WriteFile(chosen.TouchFile, nil, 0o600)
	}
	if chosen.SleepMs > 0 {
		time.Sleep(time.Duration(chosen.SleepMs) * time.Millisecond)
	}
	return chosen.ExitCode
}

func ruleMatches(rule stubRule, firstLine, body string) bool {
	if rule.MatchLine != "" && firstLine != rule.MatchLine {
		return false
	}
	if rule.ContainsLine != "" && !strings.Contains(firstLine, rule.ContainsLine) {
		return false
	}
	if rule.ContainsBody != "" && !strings.Contains(body, rule.ContainsBody) {
		return false
	}
	return rule.MatchLine != "" || rule.ContainsLine != "" || rule.ContainsBody != ""
}

func runCampusStub() int {
	fmt.Fprintln(os.Stderr, "/synthetic/private/path")
	if len(os.Args) != 2 {
		return 2
	}
	switch os.Args[1] {
	case "status":
		fmt.Fprintln(os.Stdout, os.Getenv("DOCTOR_TEST_STATUS"))
		code, _ := strconv.Atoi(os.Getenv("DOCTOR_TEST_STATUS_EXIT"))
		return code
	case "workbench":
		value := os.Getenv("DOCTOR_TEST_WORKBENCH")
		if value == "" {
			return 2
		}
		fmt.Fprintln(os.Stdout, value)
		code, _ := strconv.Atoi(os.Getenv("DOCTOR_TEST_WORKBENCH_EXIT"))
		return code
	default:
		return 2
	}
}

func runSecurityStub() int {
	if marker := os.Getenv("SEU_CLI_TEST_SECURITY_MARKER"); marker != "" {
		f, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			_, _ = f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
			_ = f.Close()
		}
	}
	if os.Getenv("SEU_CLI_TEST_ENTRY_FAIL") != "" {
		return 44
	}
	if slices.Contains(os.Args[1:], "-w") {
		if os.Getenv("SEU_CLI_TEST_PASSWORD_FAIL") != "" {
			return 44
		}
		fmt.Fprintln(os.Stdout, os.Getenv("SEU_CLI_TEST_PASSWORD"))
		return 0
	}
	fmt.Fprintln(os.Stdout, `keychain: "/synthetic/login.keychain-db"`)
	fmt.Fprintf(os.Stdout, "\"acct\"<blob>=\"%s\"\n", os.Getenv("SEU_CLI_TEST_ACCOUNT"))
	return 0
}

func installStub(t *testing.T, dir, name string, spec stubSpec) string {
	t.Helper()
	exeName := name
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(exeName), ".exe") {
		exeName += ".exe"
	}
	dst := filepath.Join(dir, exeName)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(self, dst); err != nil {
		if err := copyStubBinary(self, dst); err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst+".stub.json", encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	return dst
}

func copyStubBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
