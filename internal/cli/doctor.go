package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/spf13/cobra"
)

func addDoctor(root *cobra.Command, commands *registry) {
	commands.add(root, &cobra.Command{
		Use:   "doctor",
		Short: "检查浏览器后端（Chrome / 可选 ego-browser）、数智东南桌面端和校园统一认证会话",
		Long: `检查浏览器后端（默认优先使用本机 Chrome/Edge，ego-browser 为可选后端）、数智东南桌面端和校园统一认证会话。
browser_backend 报告当前生效后端；若 Chrome 可用，ego_browser 显示 not_found 可安全忽略。
seu_campus 的 workbench_readable 表示读到了当前工作台分类。
在非 macOS 平台上，seu_campus 的 unsupported_platform 表示实时工作台需要 macOS。
campus_session 只读报告校园统一认证会话：ok 表示可用，login_required 表示停在登录页，
no_space 表示没有可复用的任务空间；它不新建空间、不接管空间、不登录，也不影响退出码。
退出码 0 表示诊断已完成，包括已确定依赖缺失的情况。退出码 1 表示诊断未完成。`,
		Args: cobra.NoArgs,
	}, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		return doctorWithBackend(cmd.Context(), browserExecutable, campusExecutable, campusSession), nil
	})
}

// session 是可选的校园会话探针：传 nil 就不查，查不到也不影响诊断是否完成。
func doctor(ctx context.Context, findBrowser, findCampus func() (string, error), session func(context.Context) object) result {
	return doctorReport(ctx, findBrowser, findCampus, session, nil)
}

func doctorWithBackend(ctx context.Context, findBrowser, findCampus func() (string, error), session func(context.Context) object) result {
	return doctorReport(ctx, findBrowser, findCampus, session, browserBackendReport())
}

func doctorReport(ctx context.Context, findBrowser, findCampus func() (string, error), session func(context.Context) object, backend object) result {
	browser := "discoverable"
	if _, err := findBrowser(); err != nil {
		browser = "not_found"
	}
	bin, campusErr := findCampus()
	var sessionReport object
	var wait sync.WaitGroup
	activeBackend, _ := backend["active"].(string)
	hasUsableBrowser := browser == "discoverable" || (backend != nil && (activeBackend == "chrome" || activeBackend == "ego"))
	if session != nil {
		if !hasUsableBrowser {
			sessionReport = object{"state": "skipped", "reason": "ego_browser_not_found"}
		} else if campusErr != nil {
			sessionReport = session(ctx)
		} else {
			wait.Add(1)
			go func() {
				defer wait.Done()
				sessionReport = session(ctx)
			}()
		}
	}
	campus, complete := "not_found", true
	if campusErr == nil {
		campus, complete = diagnoseCampus(ctx, bin)
	} else if errors.Is(campusErr, errCampusUnsupported) {
		campus = "unsupported_platform"
	}
	wait.Wait()
	state, code := "ok", 0
	if !complete {
		state, code = "error", 1
	}
	body := object{
		"state":       state,
		"ego_browser": object{"state": browser},
		"seu_campus":  object{"state": campus},
	}
	if backend != nil {
		body["browser_backend"] = backend
		if runtime.GOOS == "windows" {
			deskState := "client_not_running"
			if campusClientRunning() {
				deskState = "windows_uia_ready"
			}
			body["campus_desktop"] = object{"platform": "windows", "backend": "uia", "state": deskState}
		}
	}
	if session != nil {
		body["campus_session"] = sessionReport
	}
	return result{body: body, code: code}
}

type campusDoctorReport struct {
	Running              *bool    `json:"running"`
	AccessibilityTrusted *bool    `json:"accessibility_trusted"`
	Session              string   `json:"session"`
	Categories           []string `json:"categories"`
	Error                string   `json:"error"`
}

func (report campusDoctorReport) clientState() string {
	if report.Running == nil || report.AccessibilityTrusted == nil {
		return ""
	}
	running, trusted := *report.Running, *report.AccessibilityTrusted
	switch {
	case report.Session == "not_installed" && !running:
		return "client_not_installed"
	case report.Session == "not_running" && !running:
		return "client_not_running"
	case report.Session == "unknown" && running && !trusted:
		return "accessibility_not_granted"
	case report.Session == "unknown" && running:
		return "session_unconfirmed"
	case report.Session == "signed_in" && running && trusted:
		return "signed_in"
	}
	return ""
}

func diagnoseCampus(ctx context.Context, bin string) (state string, complete bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	state, complete = probeCampus(ctx, bin, "status")
	if state == "signed_in" {
		return probeCampus(ctx, bin, "workbench")
	}
	return state, complete
}

func probeCampus(ctx context.Context, bin, action string) (state string, complete bool) {
	cmd := exec.CommandContext(ctx, bin, action)
	cmd.WaitDelay = 2 * time.Second
	output, runErr := cmd.Output()
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return "helper_timeout", false
	case context.Canceled:
		return "interrupted", false
	}
	var exit *exec.ExitError
	if runErr != nil && (!errors.As(runErr, &exit) || exit.ExitCode() != 1) {
		return "helper_failed", false
	}
	var report campusDoctorReport
	if err := json.Unmarshal(output, &report); err != nil {
		return "invalid_helper_output", false
	}
	state = report.clientState()
	// Swift emits an error field when the probe exits with status 1.
	if state == "" || (runErr != nil) != (report.Error != "") {
		return "invalid_helper_output", false
	}
	if action == "status" {
		if runErr != nil && state != "client_not_installed" {
			return "helper_failed", false
		}
		return state, true
	}
	if state != "signed_in" {
		return state, true
	}
	if runErr == nil && len(report.Categories) > 0 && !slices.Contains(report.Categories, "") {
		return "workbench_readable", true
	}
	if runErr != nil && len(report.Categories) == 0 {
		return "workbench_unavailable", true
	}
	return "invalid_helper_output", false
}
