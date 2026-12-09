package cli

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed browser/chrome_runner.mjs
var chromeRunner string

func requestedBrowserBackend() string {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("SEU_CLI_BROWSER_BACKEND")))
	if v == "" {
		return "auto"
	}
	return v
}

func resolveBrowserBackend() (string, error) {
	want := requestedBrowserBackend()
	switch want {
	case "ego":
		_, err := browserExecutable()
		return "ego", err
	case "chrome":
		if _, err := chromeExecutable(); err != nil {
			return "", err
		}
		if _, err := exec.LookPath("node"); err != nil {
			return "", errors.New("node executable not found")
		}
		return "chrome", nil
	case "auto":
		// A legacy explicit driver path opts into the original execution contract.
		if strings.TrimSpace(os.Getenv("SEU_CLI_BROWSER")) != "" {
			_, err := browserExecutable()
			return "ego", err
		}
		if _, err := browserExecutable(); err == nil {
			return "ego", nil
		}
		if _, err := chromeExecutable(); err == nil {
			if _, e := exec.LookPath("node"); e == nil {
				return "chrome", nil
			}
		}
		return "", errors.New("no usable browser backend found")
	default:
		return "", errors.New("SEU_CLI_BROWSER_BACKEND must be auto, ego, or chrome")
	}
}

func chromeExecutable() (string, error) {
	if p := strings.TrimSpace(os.Getenv("SEU_CLI_CHROME_PATH")); p != "" {
		if isExecutableFile(p) {
			return p, nil
		}
		return "", errors.New("SEU_CLI_CHROME_PATH is not executable")
	}
	names := []string{"chrome", "google-chrome", "chromium", "microsoft-edge", "msedge"}
	if runtime.GOOS == "windows" {
		names = []string{"chrome.exe", "msedge.exe"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("PROGRAMFILES"), os.Getenv("PROGRAMFILES(X86)"), os.Getenv("LOCALAPPDATA")} {
			if root == "" {
				continue
			}
			for _, rel := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`, `Programs\Google\Chrome\Application\chrome.exe`, `Programs\Microsoft\Edge\Application\msedge.exe`} {
				p := filepath.Join(root, rel)
				if isExecutableFile(p) {
					return p, nil
				}
			}
		}
	}
	if runtime.GOOS == "darwin" {
		for _, p := range darwinChromeCandidates() {
			if isExecutableFile(p) {
				return p, nil
			}
		}
	}
	return "", errors.New("Chrome or Edge not found")
}

func darwinChromeCandidates() []string {
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	}
	if h, err := currentHomeDir(); err == nil && h != "" {
		candidates = append(candidates,
			filepath.Join(h, "Applications/Google Chrome.app/Contents/MacOS/Google Chrome"),
			filepath.Join(h, "Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"),
		)
	}
	return candidates
}

func chromeProfileDir() (string, error) {
	if p := strings.TrimSpace(os.Getenv("SEU_CLI_PROFILE_DIR")); p != "" {
		return p, nil
	}
	h, err := currentHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".seu-cli", "chrome-profile"), nil
}

func callChromeBrowser(ctx context.Context, script string, input object, timeout time.Duration) (browserReply, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, err
	}
	chrome, err := chromeExecutable()
	if err != nil {
		return nil, err
	}
	profile, err := chromeProfileDir()
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(profile, 0700); err != nil {
		return nil, err
	}
	credential, _ := ctx.Value(privateCredentialContextKey{}).(privateCredential)
	payload, err := json.Marshal(map[string]any{"script": script, "input": input, "privateCredential": credential, "chrome": chrome, "profile": profile})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", chromeRunner)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return timeoutReply(timeout, stdout.Bytes(), stderr.Bytes()), nil
	}
	for _, out := range [][]byte{stdout.Bytes(), stderr.Bytes()} {
		if r := lastBrowserResult(out); r != nil {
			return r, nil
		}
	}
	var exit *exec.ExitError
	code := 0
	if errors.As(runErr, &exit) {
		code = exit.ExitCode()
	} else if runErr != nil {
		return nil, runErr
	}
	return browserReply{"state": json.RawMessage(`"browser_error"`), "driver_exit": json.RawMessage(strconv.Itoa(code))}, nil
}

func browserBackendReport() object {
	requested := requestedBrowserBackend()
	active := "none"
	if b, err := resolveBrowserBackend(); err == nil {
		active = b
	}
	chrome := "not_found"
	browser := ""
	if p, err := chromeExecutable(); err == nil {
		chrome = "discoverable"
		browser = filepath.Base(p)
	}
	node := "not_found"
	if _, err := exec.LookPath("node"); err == nil {
		node = "discoverable"
	}
	return object{"requested": requested, "active": active, "chrome": object{"state": chrome, "browser": browser}, "node": object{"state": node}}
}
