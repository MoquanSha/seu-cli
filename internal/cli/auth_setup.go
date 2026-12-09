package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

func addAuth(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use:   "auth",
		Short: "管理本机统一认证凭据配置（钥匙串 / Windows 凭据管理器 / secret-tool）",
		Args:  cobra.NoArgs,
		RunE:  requireCommand,
	}
	root.AddCommand(group)

	var service, account string
	var checkOnly bool
	setup := &cobra.Command{
		Use:   "setup",
		Short: "向导配置或检测本机自动登录凭据（绝不输出密码）",
		Args:  cobra.NoArgs,
	}
	setup.Flags().StringVar(&service, "service", keychainService(), "凭据条目名（默认 seu-sso）")
	setup.Flags().StringVar(&account, "account", "", "一卡通号 / 统一认证账号（写入时必填）")
	setup.Flags().BoolVar(&checkOnly, "check", false, "仅只读检测凭据是否已配置，不修改任何条目")
	setup.PreRunE = func(cmd *cobra.Command, _ []string) error {
		trimmed := strings.TrimSpace(service)
		if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
			return errors.New("--service 必须是单个条目名，不能为空或包含空白。")
		}
		if !checkOnly && cmd.Flags().Changed("account") && strings.TrimSpace(account) == "" {
			return errors.New("--account 不能为空。")
		}
		return nil
	}
	commands.add(group, setup, "none", "configure_credentials", func(cmd *cobra.Command, _ []string) (result, error) {
		svc := strings.TrimSpace(service)
		if checkOnly {
			return checkLocalCredential(svc), nil
		}
		acct := strings.TrimSpace(account)
		if acct == "" {
			return result{body: object{
				"state":   "setup_guide",
				"service": svc,
				"os":      runtime.GOOS,
				"guide":   credentialSetupCommandHint(svc),
				"message": "请提供 --account <一卡通号> 并通过标准输入提供密码，或直接执行下方系统命令配置本机凭据。",
			}}, nil
		}
		reader := bufio.NewReader(cmd.InOrStdin())
		rawPass, _ := reader.ReadString('\n')
		pass := strings.TrimRight(rawPass, "\r\n")
		if pass == "" {
			return result{code: 1, body: object{
				"state":   "password_required",
				"service": svc,
				"guide":   credentialSetupCommandHint(svc),
				"message": "请通过标准输入提供密码（密码绝不经命令行参数或日志传递）。",
			}}, nil
		}
		if err := storeLocalCredential(svc, acct, pass); err != nil {
			return result{code: 1, body: object{
				"state":   "credential_store_failed",
				"service": svc,
				"message": err.Error(),
			}}, nil
		}
		return result{body: object{
			"state":   "ok",
			"service": svc,
			"account": acct,
			"os":      runtime.GOOS,
			"message": "已写入本机凭据存储，可使用 seu-cli login --auto 登录。",
		}}, nil
	})
}

func credentialSetupCommandHint(service string) string {
	switch runtime.GOOS {
	case "windows":
		return fmt.Sprintf("cmdkey /generic:%s /user:<一卡通号> /pass", service)
	case "darwin":
		return fmt.Sprintf("security add-generic-password -U -s %s -a <一卡通号> -w", service)
	default:
		return fmt.Sprintf("secret-tool store --label=\"SEU SSO\" service %s username <一卡通号>", service)
	}
}

func checkLocalCredential(service string) result {
	switch runtime.GOOS {
	case "windows":
		acct, pass, err := readWindowsCredential(service)
		if err == nil && acct != "" && pass != "" {
			return result{body: object{"state": "ok", "configured": true, "service": service, "os": "windows"}}
		}
		return result{code: 1, body: object{"state": "credential_missing", "configured": false, "service": service, "os": "windows", "guide": credentialSetupCommandHint(service)}}
	case "darwin":
		if _, err := exec.LookPath("security"); err != nil {
			return result{code: 1, body: object{"state": "credential_unreadable", "configured": false, "reason": "keychain_tool_missing", "service": service}}
		}
		err := exec.Command("security", "find-generic-password", "-s", service).Run()
		if err != nil {
			return result{code: 1, body: object{"state": "credential_missing", "configured": false, "service": service, "os": "darwin", "guide": credentialSetupCommandHint(service)}}
		}
		return result{body: object{"state": "ok", "configured": true, "service": service, "os": "darwin"}}
	default:
		if _, err := exec.LookPath("secret-tool"); err != nil {
			return result{code: 1, body: object{"state": "credential_unreadable", "configured": false, "reason": "keychain_tool_missing", "service": service}}
		}
		err := exec.Command("secret-tool", "lookup", "service", service).Run()
		if err != nil {
			return result{code: 1, body: object{"state": "credential_missing", "configured": false, "service": service, "os": runtime.GOOS, "guide": credentialSetupCommandHint(service)}}
		}
		return result{body: object{"state": "ok", "configured": true, "service": service, "os": runtime.GOOS}}
	}
}

func quoteSecurityArg(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func storeLocalCredential(service, account, password string) error {
	switch runtime.GOOS {
	case "darwin":
		// Pass credentials via security -i stdin so password never appears in process argv.
		cmd := exec.Command("security", "-i")
		cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n", quoteSecurityArg(service), quoteSecurityArg(account), quoteSecurityArg(password)))
		if err := cmd.Run(); err != nil {
			return errors.New("写入 macOS 钥匙串失败")
		}
		return nil
	case "windows":
		// Native Win32 Advapi32.dll!CredWriteW: zero subprocesses, zero argv exposure.
		if err := writeWindowsCredential(service, account, password); err != nil {
			return errors.New("写入 Windows 凭据管理器失败")
		}
		return nil
	default:
		cmd := exec.Command("secret-tool", "store", "--label=SEU SSO", "service", service, "username", account)
		cmd.Stdin = strings.NewReader(password)
		if err := cmd.Run(); err != nil {
			return errors.New("写入 secret-tool 失败")
		}
		return nil
	}
}
