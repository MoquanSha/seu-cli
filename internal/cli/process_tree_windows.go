//go:build windows

package cli

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// processTree 把 ego-browser 及其派生的子进程收进一个作业对象：
// 超时时整棵树一起结束；seu-cli 自己被强杀时，作业句柄关闭也会带走它们。
// 作业对象创建或指派失败时退化为只结束主进程（与修复前一致）。
type processTree struct {
	mu  sync.Mutex
	job windows.Handle
}

func newProcessTree(cmd *exec.Cmd) *processTree {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &processTree{}
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return &processTree{}
	}
	return &processTree{job: job}
}

// assign 在进程启动后立刻调用：之后它派生的子进程都会自动归入同一个作业。
func (t *processTree) assign(cmd *exec.Cmd) {
	if t.job == 0 || cmd.Process == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	handle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(handle)
	_ = windows.AssignProcessToJobObject(t.job, handle)
}

func (t *processTree) kill(cmd *exec.Cmd) error {
	if t.job == 0 || cmd.Process == nil {
		return cmd.Process.Kill()
	}
	// 超时可能在 assign 之前就到：先补一次指派，保证子树也落在作业里。
	t.assign(cmd)
	if err := windows.TerminateJobObject(t.job, 1); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

func (t *processTree) release() {
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)
	}
}
