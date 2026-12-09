//go:build !windows

package cli

import "errors"

var errorNotFound = errors.New("credential not found")

func readWindowsCredential(string) (string, string, error) {
	return "", "", errors.New("Windows credentials are unavailable")
}

func credentialFailureState(err error) string {
	if errors.Is(err, errorNotFound) {
		return "credential_missing"
	}
	return "credential_unreadable"
}

func writeWindowsCredential(string, string, string) error {
	return errors.New("Windows credentials are unavailable")
}
