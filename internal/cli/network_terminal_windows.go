//go:build windows

package cli

import (
	"os"
	"syscall"
	"unsafe"
)

var networkKernel = syscall.NewLazyDLL("kernel32.dll")

func networkConsoleMode() (uint32, error) {
	get := networkKernel.NewProc("GetConsoleMode")
	var mode uint32
	ok, _, err := get.Call(os.Stdin.Fd(), uintptr(unsafe.Pointer(&mode)))
	if ok == 0 {
		return 0, err
	}
	return mode, nil
}
func networkStdinIsTerminal() bool { _, err := networkConsoleMode(); return err == nil }
func readNetworkPassword() ([]byte, error) {
	mode, err := networkConsoleMode()
	if err != nil {
		return nil, err
	}
	set := networkKernel.NewProc("SetConsoleMode")
	ok, _, callErr := set.Call(os.Stdin.Fd(), uintptr(mode&^uint32(0x0004)))
	if ok == 0 {
		return nil, callErr
	}
	defer set.Call(os.Stdin.Fd(), uintptr(mode))
	data := make([]byte, 0, 128)
	one := make([]byte, 1)
	for len(data) < 4096 {
		n, err := os.Stdin.Read(one)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			continue
		}
		if one[0] == '\n' || one[0] == '\r' {
			break
		}
		data = append(data, one[0])
	}
	return data, nil
}
