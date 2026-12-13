//go:build windows

package networkportal

import (
	"encoding/binary"
	"net"
	"syscall"
	"unsafe"
)

func controlIPv4Interface(conn syscall.RawConn, iface *net.Interface) error {
	var bindErr error
	if err := conn.Control(func(fd uintptr) {
		var index [4]byte
		binary.BigEndian.PutUint32(index[:], uint32(iface.Index))
		library := syscall.NewLazyDLL("Ws2_32.dll")
		procedure := library.NewProc("setsockopt")
		result, _, callErr := procedure.Call(fd, syscall.IPPROTO_IP, 31, uintptr(unsafe.Pointer(&index[0])), 4)
		if result != 0 {
			bindErr = callErr
		}
	}); err != nil {
		return err
	}
	return bindErr
}
