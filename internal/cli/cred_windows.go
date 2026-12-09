//go:build windows

package cli

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

const errorNotFound = syscall.Errno(1168)

type winCredential struct {
	flags, kind     uint32
	target, comment *uint16
	lastWritten     syscall.Filetime
	blobSize        uint32
	blob            *byte
	persist, count  uint32
	attributes      uintptr
	alias, account  *uint16
}

var (
	credentialDLL  = syscall.NewLazyDLL("Advapi32.dll")
	credentialRead = credentialDLL.NewProc("CredReadW")
	credentialFree  = credentialDLL.NewProc("CredFree")
	credentialWrite = credentialDLL.NewProc("CredWriteW")
)

func readWindowsCredential(target string) (string, string, error) {
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return "", "", err
	}
	var entry *winCredential
	const generic = 1
	ok, _, callErr := credentialRead.Call(uintptr(unsafe.Pointer(targetPtr)), generic, 0, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		return "", "", callErr
	}
	defer credentialFree.Call(uintptr(unsafe.Pointer(entry)))
	if entry.account == nil || *entry.account == 0 {
		return "", "", errors.New("account_missing")
	}
	if entry.blob == nil || entry.blobSize == 0 {
		return "", "", errors.New("password_empty")
	}
	// CREDENTIALW.UserName is a null-terminated UTF-16 string.
	n := 0
	for p := unsafe.Pointer(entry.account); *(*uint16)(p) != 0; p = unsafe.Add(p, 2) {
		n++
	}
	account := string(utf16.Decode(unsafe.Slice(entry.account, n)))
	password := decodeCredentialPassword(unsafe.Slice(entry.blob, entry.blobSize))
	if password == "" {
		return "", "", errors.New("password_empty")
	}
	return account, password, nil
}

func credentialFailureState(err error) string {
	if errors.Is(err, errorNotFound) {
		return "credential_missing"
	}
	return "credential_unreadable"
}

// Generic credentials carry opaque bytes. Honor an explicit BOM first.
// Without one, accept valid NUL-free UTF-8 text, then try native UTF-16LE.
func decodeCredentialPassword(blob []byte) string {
	if bytes.HasPrefix(blob, []byte{0xef, 0xbb, 0xbf}) {
		return strings.TrimRight(string(blob[3:]), "\x00")
	}
	if bytes.HasPrefix(blob, []byte{0xff, 0xfe}) {
		blob = blob[2:]
	} else if text := bytes.TrimSuffix(blob, []byte{0}); bytes.IndexByte(text, 0) < 0 && utf8.Valid(text) {
		return string(text)
	}
	if len(blob)%2 != 0 {
		return ""
	}
	units := make([]uint16, len(blob)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(blob[i*2:])
	}
	return strings.TrimRight(string(utf16.Decode(units)), "\x00")
}

func writeWindowsCredential(target, account, password string) error {
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	accountPtr, err := syscall.UTF16PtrFromString(account)
	if err != nil {
		return err
	}
	units := utf16.Encode([]rune(password))
	blob := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(blob[i*2:], u)
	}
	var blobPtr *byte
	if len(blob) > 0 {
		blobPtr = &blob[0]
	}
	const (
		credTypeGeneric         = 1
		credPersistLocalMachine = 2
	)
	entry := winCredential{
		kind:     credTypeGeneric,
		target:   targetPtr,
		blobSize: uint32(len(blob)),
		blob:     blobPtr,
		persist:  credPersistLocalMachine,
		account:  accountPtr,
	}
	ok, _, callErr := credentialWrite.Call(uintptr(unsafe.Pointer(&entry)), 0)
	if ok == 0 {
		return callErr
	}
	return nil
}
