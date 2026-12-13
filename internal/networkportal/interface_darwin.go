//go:build darwin

package networkportal

import (
	"net"
	"syscall"
	"unsafe"
)

func controlIPv4Interface(conn syscall.RawConn, iface *net.Interface) error {
	var bindErr error
	if err := conn.Control(func(fd uintptr) {
		index := int32(iface.Index)
		_, _, errno := syscall.Syscall6(syscall.SYS_SETSOCKOPT, fd, syscall.IPPROTO_IP, 25, uintptr(unsafe.Pointer(&index)), unsafe.Sizeof(index), 0)
		if errno != 0 {
			bindErr = errno
		}
	}); err != nil {
		return err
	}
	return bindErr
}
