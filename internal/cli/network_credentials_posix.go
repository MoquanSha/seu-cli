//go:build !windows

package cli

import (
	"errors"
	"io"
	"os"
	"syscall"
)

func protectNetworkCredentials(data []byte) ([]byte, error)   { return data, nil }
func unprotectNetworkCredentials(data []byte) ([]byte, error) { return data, nil }
func ensureNetworkCredentialDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return errors.New("network credential directory must be a real directory")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		return errors.New("network credential directory must belong to the current user")
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o700); err != nil {
			return errors.New("could not restrict network credential directory permissions")
		}
	}
	return nil
}
func readNetworkCredentialFile(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || int(stat.Uid) != os.Geteuid() || stat.Mode&0o077 != 0 {
		return nil, errors.New("saved network credentials must be a private regular file owned by the current user")
	}
	return io.ReadAll(io.LimitReader(file, networkCredentialFileLimit+1))
}
