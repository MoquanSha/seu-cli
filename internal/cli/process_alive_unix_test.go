//go:build !windows

package cli

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// processAlive 判断 PID 是否仍在运行。已被结束但尚未被回收的僵尸进程不算存活：
// 没有 init 回收的环境里 kill(pid, 0) 对僵尸仍然成功，所以再问一次 ps。
func processAlive(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	output, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	state := strings.TrimSpace(string(output))
	return state != "" && !strings.HasPrefix(state, "Z")
}

// killProcess 在断言失败后收掉残留的子进程，免得它一直挂到测试结束。
func killProcess(pid int) {
	_ = syscall.Kill(pid, syscall.SIGKILL)
}
