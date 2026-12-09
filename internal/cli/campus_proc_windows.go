//go:build windows

package cli

import (
	"strings"
	"syscall"
	"unsafe"
)

func campusClientRunning() bool {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return true // An inconclusive fast check must fall through to the UIA probe.
	}
	defer syscall.CloseHandle(snapshot)
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		name := strings.ToLower(syscall.UTF16ToString(entry.ExeFile[:]))
		if strings.Contains(name, "uniwecom") || strings.Contains(name, "comseucampus") || strings.Contains(name, "数智东南") {
			return true
		}
	}
	return err != syscall.ERROR_NO_MORE_FILES
}
