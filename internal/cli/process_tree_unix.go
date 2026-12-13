//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

// processTree 让 ego-browser 独占一个进程组：超时时连同它派生的子进程一起结束，
// 不留残余的浏览器进程。终端的 Ctrl-C 不再直接到达子进程，改由调用方的
// context 取消后经 kill 整组结束（见 cmd/seu-cli/main.go 的 signal.NotifyContext）。
type processTree struct{}

func newProcessTree(cmd *exec.Cmd) *processTree {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &processTree{}
}

// assign 在进程启动后调用；Unix 上进程组已由 SysProcAttr 决定，无需额外处理。
func (t *processTree) assign(cmd *exec.Cmd) {}

func (t *processTree) kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

func (t *processTree) release() {}
