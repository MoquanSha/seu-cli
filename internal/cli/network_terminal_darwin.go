//go:build darwin

package cli

import (
	"os"
	"syscall"
	"unsafe"
)

func networkStdinIsTerminal() bool {
	var state syscall.Termios
	_, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, os.Stdin.Fd(), uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&state)), 0, 0, 0)
	return errno == 0
}
func readNetworkPassword() ([]byte, error) {
	var original syscall.Termios
	fd := os.Stdin.Fd()
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&original)), 0, 0, 0); errno != 0 {
		return nil, errno
	}
	hidden := original
	hidden.Lflag &^= syscall.ECHO
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCSETA), uintptr(unsafe.Pointer(&hidden)), 0, 0, 0); errno != 0 {
		return nil, errno
	}
	defer syscall.Syscall6(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCSETA), uintptr(unsafe.Pointer(&original)), 0, 0, 0)
	data := make([]byte, 0, 128)
	one := make([]byte, 1)
	for len(data) < 4096 {
		n, err := os.Stdin.Read(one)
		if err != nil {
			return nil, err
		}
		if n > 0 && (one[0] == '\n' || one[0] == '\r') {
			break
		}
		if n > 0 {
			data = append(data, one[0])
		}
	}
	return data, nil
}
