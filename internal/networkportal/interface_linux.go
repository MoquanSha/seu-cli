//go:build linux

package networkportal

import (
	"net"
	"syscall"
	"unsafe"
)

func controlIPv4Interface(conn syscall.RawConn, iface *net.Interface) error {
	var bindErr error
	if err := conn.Control(func(fd uintptr) {
		name, e := syscall.BytePtrFromString(iface.Name)
		if e != nil {
			bindErr = e
			return
		}
		_, _, errno := syscall.Syscall6(syscall.SYS_SETSOCKOPT, fd, syscall.SOL_SOCKET, 25, uintptr(unsafe.Pointer(name)), uintptr(len(iface.Name)+1), 0)
		if errno != 0 {
			bindErr = errno
		}
	}); err != nil {
		return err
	}
	return bindErr
}
