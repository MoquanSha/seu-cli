package cli

import "testing"

func TestSystemdProperty(t *testing.T) {
	const output = "LoadState=loaded\nFragmentPath=/tmp/seu.service\n"
	const want = "/tmp/seu.service"
	if got := systemdProperty(output, "FragmentPath"); got != want {
		t.Fatalf("FragmentPath = %q, want %q", got, want)
	}
}
