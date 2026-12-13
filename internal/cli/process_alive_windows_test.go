//go:build windows

package cli

import "syscall"

const stillActive = 259

// processAlive 判断 PID 是否仍在运行：进程不存在时 OpenProcess 直接失败，
// 已结束但句柄未关闭的进程退出码不再是 STILL_ACTIVE。
func processAlive(pid int) bool {
	handle, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActive
}

// killProcess 在断言失败后收掉残留的子进程，免得它一直挂到测试结束。
func killProcess(pid int) {
	handle, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(handle)
	_ = syscall.TerminateProcess(handle, 1)
}
