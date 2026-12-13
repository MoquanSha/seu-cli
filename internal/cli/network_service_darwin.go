//go:build darwin

package cli

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const networkLaunchLabel = "org.xiaoan17.seu-cli.network"

type darwinNetworkService struct{ path, domain string }

func newNetworkBackgroundService() (networkBackgroundService, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return darwinNetworkService{filepath.Join(home, "Library", "LaunchAgents", networkLaunchLabel+".plist"), "gui/" + strconv.Itoa(os.Getuid())}, nil
}
func (s darwinNetworkService) start(ctx context.Context, executable string) error {
	if _, err := s.status(ctx); err != nil {
		return err
	}
	var out strings.Builder
	out.WriteString(xml.Header + `<plist version="1.0"><dict><key>Label</key><string>` + networkLaunchLabel + `</string><key>ProgramArguments</key><array><string>`)
	_ = xml.EscapeText(&out, []byte(executable))
	out.WriteString(`</string><string>network</string><string>_service-run</string></array><key>RunAtLoad</key><true/></dict></plist>`)
	previous, readErr := os.ReadFile(s.path)
	previousExists := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return errors.New("could not read existing macOS service definition")
	}
	if err := writeNetworkConfig(s.path, []byte(out.String())); err != nil {
		return err
	}
	if _, err := networkServiceCommand(ctx, "launchctl", "bootstrap", s.domain, s.path); err != nil {
		rollbackErr := restoreNetworkConfigState(s.path, previous, previousExists)
		return errors.Join(fmt.Errorf("could not load macOS network service: %w", err), rollbackErr)
	}
	return nil
}
func (s darwinNetworkService) stop(ctx context.Context) error {
	state, err := s.status(ctx)
	if err != nil {
		return err
	}
	if state != "not registered" {
		if _, err := networkServiceCommand(ctx, "launchctl", "bootout", s.domain+"/"+networkLaunchLabel); err != nil {
			return err
		}
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not remove macOS service definition")
	}
	return nil
}
func (s darwinNetworkService) status(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "launchctl", "print", s.domain+"/"+networkLaunchLabel)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "Could not find service") {
			return "not registered", nil
		}
		return "", errors.New("could not inspect macOS network service")
	}
	loadedPath := launchctlServicePath(string(out))
	expectedPath, pathErr := filepath.Abs(s.path)
	if pathErr != nil || loadedPath == "" || filepath.Clean(loadedPath) != filepath.Clean(expectedPath) {
		return "", errors.New("a different LaunchAgent already owns the SEU CLI network service label")
	}
	return launchctlWorkerState(string(out)), nil
}
