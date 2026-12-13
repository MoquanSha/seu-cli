package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/xiaoan17/seu-cli/internal/networkportal"
)

func TestNetworkCommandSchema(t *testing.T) {
	for _, command := range [][]string{{"login"}, {"logout"}, {"status"}, {"doctor"}, {"service", "start"}, {"service", "stop"}, {"service", "status"}, {"config", "auto-login"}} {
		args := append([]string{"schema", "network"}, command...)
		var stdout, stderr bytes.Buffer
		if code := Run(context.Background(), args, &stdout, &stderr); code != 0 {
			t.Fatalf("schema %v failed (%d): %s", command, code, stderr.String())
		}
		var reply map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &reply); err != nil {
			t.Fatalf("schema %v returned invalid JSON: %v", command, err)
		}
		if reply["state"] != "ok" {
			t.Fatalf("schema %v: %v", command, reply)
		}
	}
}

func TestNetworkCredentialStorage(t *testing.T) {
	config := t.TempDir()
	t.Setenv("HOME", config)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	want := networkCredentials{Username: "account", Password: "secret"}
	if err := saveNetworkCredentials(want); err != nil {
		t.Fatal(err)
	}
	got, err := loadNetworkCredentials()
	if err != nil || got != want {
		t.Fatalf("load credentials = %#v, %v", got, err)
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(configDir, "seu-cli", "network-credentials.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("credential permissions = %o", info.Mode().Perm())
	}
}

type testNetworkLoginClient struct {
	loginErr error
	gateway  bool
	internet bool
}

func (c testNetworkLoginClient) Login(context.Context, string, string) error { return c.loginErr }
func (c testNetworkLoginClient) CampusOnline(context.Context) (bool, error)  { return c.gateway, nil }
func (c testNetworkLoginClient) Online(context.Context) bool                 { return c.internet }

func TestNetworkLoginSavesOnlyVerifiedCredentials(t *testing.T) {
	config := t.TempDir()
	t.Setenv("HOME", config)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	existing := networkCredentials{Username: "old-account", Password: "old-synthetic-password"}
	replacement := networkCredentials{Username: "new-account", Password: "new-synthetic-password"}
	for _, test := range []struct {
		name      string
		client    testNetworkLoginClient
		consent   bool
		wantError bool
		wantSaved bool
	}{
		{name: "rejected", client: testNetworkLoginClient{loginErr: errors.New("login rejected")}, consent: true, wantError: true},
		{name: "gateway offline", client: testNetworkLoginClient{}, consent: true, wantError: true},
		{name: "internet unavailable", client: testNetworkLoginClient{gateway: true}, consent: true, wantError: true},
		{name: "existing session", client: testNetworkLoginClient{loginErr: networkportal.ErrAlreadyOnline, gateway: true, internet: true}, consent: true},
		{name: "no consent", client: testNetworkLoginClient{gateway: true, internet: true}},
		{name: "verified replacement", client: testNetworkLoginClient{gateway: true, internet: true}, consent: true, wantSaved: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := saveNetworkCredentials(existing); err != nil {
				t.Fatal(err)
			}
			saved, err := loginToNetwork(context.Background(), test.client, replacement, test.consent)
			if saved != test.wantSaved || (err != nil) != test.wantError {
				t.Fatalf("saved = %t, error = %v", saved, err)
			}
			want := existing
			if test.wantSaved {
				want = replacement
			}
			got, err := loadNetworkCredentials()
			if err != nil || got != want {
				t.Fatal("saved credentials do not match the expected fixture")
			}
		})
	}
}
