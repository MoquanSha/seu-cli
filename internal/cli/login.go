package cli

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/login.js
var loginBrowser string

// 登录/会话/收尾脚本跟其它业务脚本一样拼在 campus.js 后面：登录判定（signOnView / atLogin）、
// 单点登录时限、认证域名和任务空间状态机只有 campus.js 一份。
var loginScript = campusBrowser + loginBrowser

const (
	loginSpaceName        = "东南大学统一认证登录"
	sharedSessionSpaceName = "东南大学校园会话"
	defaultKeychainEntry  = "seu-sso"
	keychainServiceEnvVar = "SEU_KEYCHAIN_SERVICE"
	loginTimeout          = 90 * time.Second
	autoLoginTimeout      = 150 * time.Second
	sessionTimeout        = 60 * time.Second
	logoutTimeout         = 60 * time.Second
	doctorSessionTimeout  = 45 * time.Second
)

// 钥匙串条目名不是机密：口令只由内嵌脚本在本机读取，从不经过命令行参数、标准输出或日志。
func keychainService() string {
	if service := strings.TrimSpace(os.Getenv(keychainServiceEnvVar)); service != "" {
		return service
	}
	return defaultKeychainEntry
}

// --space 只收正整数；没有 --resume 语义的地方不共用 sessionFlags。
func bindSpaceFlag(cmd *cobra.Command, target *int, label string) {
	cmd.Flags().Var(decimalInt{target}, "space", "已有"+label+"任务空间的编号")
	preRun := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("space") && *target <= 0 {
			return errors.New("--space 必须是正整数。")
		}
		if preRun != nil {
			return preRun(cmd, args)
		}
		return nil
	}
}

func spaceInput(cmd *cobra.Command, space int) object {
	var value any
	if cmd.Flags().Changed("space") {
		value = space
	}
	return object{"space": value}
}

func addLogin(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "login",
		Short: "打开统一认证登录页，由用户自己完成登录",
		Long:  `Manual login opens the campus sign-in page. With --auto, credentials are read from macOS Keychain, Windows Credential Manager, or Linux secret-tool. On Windows, use cmdkey /generic:seu-sso /user:<campus-id> /pass to store a credential. Passwords are only entered into the page and never written to stdout, process arguments, or logs.`,
		Args:  cobra.NoArgs,
	}
	var session sessionFlags
	session.bind(cmd, "统一认证登录")
	var auto bool
	var service string
	var waitLogin bool
	cmd.Flags().BoolVar(&auto, "auto", false, "Automatically sign in using local credentials")
	cmd.Flags().BoolVar(&waitLogin, "wait", false, "交互终端下等待用户完成登录提示")
	cmd.Flags().StringVar(&service, "service", keychainService(), "钥匙串条目名，仅 --auto 使用")
	preRun := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("service") {
			if trimmed := strings.TrimSpace(service); trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
				return errors.New("--service 必须是单个钥匙串条目名，不能为空或包含空白。")
			}
		}
		if preRun != nil {
			return preRun(cmd, args)
		}
		return nil
	}
	commands.add(root, cmd, "none", "start_browser_session", func(cmd *cobra.Command, _ []string) (result, error) {
		input := session.input(cmd)
		input["name"] = loginSpaceName
		timeout := loginTimeout
		if auto {
			input["action"] = "auto"
			input["service"] = strings.TrimSpace(service)
			var private privateCredential
			if runtime.GOOS == "windows" && input["service"] != "" && callBrowserHook == nil && strings.TrimSpace(os.Getenv("SEU_CLI_BROWSER")) == "" {
				account, password, credentialErr := readWindowsCredential(input["service"].(string))
				if credentialErr != nil {
					private.State = "credential_unreadable"
					if errors.Is(credentialErr, errorNotFound) {
						private.State = "credential_missing"
					}
				} else {
					private.Account, private.Password = account, password
				}
				cmd.SetContext(context.WithValue(cmd.Context(), privateCredentialContextKey{}, private))
			}
			timeout = autoLoginTimeout
		} else {
			input["action"] = "login"
		}
		if waitLogin {
			emitTTYProgress(cmd.ErrOrStderr(), "正在打开校园统一认证页面，请在浏览器完成登录...")
		}
		reply, err := callBrowser(cmd.Context(), loginScript, input, timeout)
		if err != nil {
			return result{}, err
		}
		// 登录成功的空间要留给后续命令复用，这里绝不收掉它。
		return reply.result("ok"), nil
	})
}

func addSession(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "session",
		Short: "只读检查当前校园统一认证会话是否可用",
		Long: `只读检查当前校园统一认证会话是否可用。
不新建任务空间、不接管空间、不提交表单：只在已有的本命令空间里读一次会话，并给出落点作为证据。
state 为 ok 表示会话可用；login_required 表示停在登录页；no_space 表示没有可复用的空间；
space_unavailable 表示指定的空间不存在；login_pending / space_user_owned 表示空间已交给用户，只读检查不接管。
只有 ok 的退出码是 0。`,
		Args: cobra.NoArgs,
	}
	var space int
	bindSpaceFlag(cmd, &space, "统一认证登录")
	commands.add(root, cmd, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		input := spaceInput(cmd, space)
		input["action"] = "session"
		input["name"] = loginSpaceName
		reply, err := callBrowser(cmd.Context(), loginScript, input, sessionTimeout)
		if err != nil {
			return result{}, err
		}
		return reply.result("ok"), nil
	})
}

func addLogout(root *cobra.Command, commands *registry) {
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "收掉统一认证登录的任务空间",
		Long: `收掉统一认证登录的任务空间。
带 --space 时只收那一个空间，且必须是 seu-cli 自己的校园空间；不带 --space 时只收本命令自己拥有的空间。
归用户所有的空间不会被收掉，除非加 --force。
state 为 ok 表示已收掉；no_space 表示没有可收的空间；space_unavailable 表示指定的空间不存在或不是本工具的空间；
space_user_owned 表示空间归用户所有且没有加 --force；logout_error 表示有空间收不掉。只有 ok 的退出码是 0。`,
		Args: cobra.NoArgs,
	}
	var space int
	bindSpaceFlag(cmd, &space, "统一认证登录")
	var force bool
	cmd.Flags().BoolVar(&force, "force", false, "连归用户所有的空间一起收掉")
	commands.add(root, cmd, "none", "end_browser_session", func(cmd *cobra.Command, _ []string) (result, error) {
		input := spaceInput(cmd, space)
		input["action"] = "logout"
		input["force"] = force
		input["name"] = loginSpaceName
		reply, err := callBrowser(cmd.Context(), loginScript, input, logoutTimeout)
		if err != nil {
			return result{}, err
		}
		return reply.result("ok"), nil
	})
}

// doctor 里的校园会话一栏：只读，不新建空间、不登录；结论缺失时如实给出状态，不影响诊断是否完成。
func campusSession(ctx context.Context) object {
	reply, err := callBrowser(ctx, loginScript, object{
		"action": "session", "name": loginSpaceName, "space": nil,
	}, doctorSessionTimeout)
	if err != nil {
		return object{"state": "probe_failed", "message": err.Error()}
	}
	state := reply.state()
	if state == "" {
		return object{"state": "invalid_reply"}
	}
	report := object{"state": state}
	for _, key := range []string{"space", "where", "reason", "hint"} {
		if raw, present := reply[key]; present && len(raw) > 0 && string(raw) != "null" {
			report[key] = raw
		}
	}
	return report
}
