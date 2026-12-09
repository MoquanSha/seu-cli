//go:build windows

package cli

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"syscall"
	"testing"
	"unicode/utf16"
)

func TestWindowsCredentialMissing(t *testing.T) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	_, _, err := readWindowsCredential("seu-cli-test-missing-" + hex.EncodeToString(id[:]))
	// Some service sessions cannot access a credential store at all. Such an
	// error must stay distinct from a store that specifically reports no entry.
	if err == nil {
		t.Fatal("unexpected matching credential")
	}
	if credentialFailureState(syscall.Errno(1168)) != "credential_missing" {
		t.Fatal("ERROR_NOT_FOUND mapping failed")
	}
	if credentialFailureState(syscall.Errno(5)) != "credential_unreadable" {
		t.Fatal("unexpected Win32 errors must remain unreadable")
	}
}

func TestWindowsCredentialDecode(t *testing.T) {
	encodeWide := func(text string) []byte {
		var body []byte
		for _, unit := range utf16.Encode([]rune(text)) {
			body = binary.LittleEndian.AppendUint16(body, unit)
		}
		return body
	}
	for _, test := range []struct {
		name string
		blob []byte
		want string
	}{
		{"UTF-16LE", encodeWide("示例-🚀"), "示例-🚀"},
		{"UTF-16LE terminated", encodeWide("ASCII\x00"), "ASCII"},
		{"UTF-16LE BOM", append([]byte{0xff, 0xfe}, encodeWide("密码")...), "密码"},
		{"even-length UTF-8", []byte("demo"), "demo"},
		{"UTF-8 terminated", []byte("密碼🚀\x00"), "密碼🚀"},
		{"empty", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := decodeCredentialPassword(test.blob); got != test.want {
				t.Fatal("incorrect credential decoding")
			}
		})
	}
}
