//go:build windows

package cli

import (
	"errors"
	"io"
	"os"
	"syscall"
	"unsafe"
)

type networkDataBlob struct {
	Size uint32
	Data *byte
}

func ensureNetworkCredentialDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return errors.New("network credential directory must be a real directory")
	}
	return nil
}
func readNetworkCredentialFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("saved network credentials must be a regular file")
	}
	return io.ReadAll(io.LimitReader(file, networkCredentialFileLimit+1))
}

func protectNetworkCredentials(data []byte) ([]byte, error) {
	return networkCredentialDPAPI(data, true)
}
func unprotectNetworkCredentials(data []byte) ([]byte, error) {
	return networkCredentialDPAPI(data, false)
}
func networkCredentialDPAPI(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty credentials")
	}
	input := networkDataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output networkDataBlob
	library := syscall.NewLazyDLL("Crypt32.dll")
	var procedure *syscall.LazyProc
	if protect {
		procedure = library.NewProc("CryptProtectData")
	} else {
		procedure = library.NewProc("CryptUnprotectData")
	}
	result, _, callErr := procedure.Call(uintptr(unsafe.Pointer(&input)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&output)))
	if result == 0 {
		return nil, callErr
	}
	defer syscall.NewLazyDLL("Kernel32.dll").NewProc("LocalFree").Call(uintptr(unsafe.Pointer(output.Data)))
	view := unsafe.Slice(output.Data, int(output.Size))
	defer clear(view)
	return append([]byte(nil), view...), nil
}
