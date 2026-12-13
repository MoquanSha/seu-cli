//go:build linux

package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type linuxNetworkService struct{ path string }

func newNetworkBackgroundService() (networkBackgroundService, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, errors.New("could not resolve user configuration directory")
	}
	return linuxNetworkService{filepath.Join(dir, "systemd", "user", "seu-cli-network.service")}, nil
}
func (s linuxNetworkService) command(ctx context.Context, args ...string) (string, error) {
	return networkServiceCommand(ctx, "systemctl", append([]string{"--user"}, args...)...)
}
func (s linuxNetworkService) start(ctx context.Context, executable string) error {
	previousState, stateErr := s.snapshot(ctx)
	if stateErr != nil {
		return stateErr
	}
	previous, readErr := os.ReadFile(s.path)
	previousExists := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return errors.New("could not read existing user service definition")
	}
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "%", "%%").Replace(executable)
	data := []byte("[Unit]\nDescription=SEU CLI campus network auto-reconnect\n\n[Service]\nType=simple\nExecStart=\":" + escaped + "\" network _service-run\nRestart=on-failure\n\n[Install]\nWantedBy=default.target\n")
	if err := writeNetworkConfig(s.path, data); err != nil {
		return err
	}
	_, startErr := s.command(ctx, "daemon-reload")
	if startErr == nil {
		_, startErr = s.command(ctx, "enable", "seu-cli-network.service")
	}
	if startErr == nil {
		_, startErr = s.command(ctx, "restart", "seu-cli-network.service")
	}
	if startErr == nil {
		var state string
		state, startErr = s.status(ctx)
		if startErr == nil && !strings.Contains(state, "ActiveState=active") {
			startErr = errors.New("systemd did not report the reconnect service active")
		}
	}
	if startErr == nil {
		return nil
	}
	rollbackCtx := context.WithoutCancel(ctx)
	rollbackErr := restoreNetworkConfigState(s.path, previous, previousExists)
	_, reloadErr := s.command(rollbackCtx, "daemon-reload")
	_, enableErr := s.command(rollbackCtx, "disable", "seu-cli-network.service")
	if previousState.enabled {
		_, enableErr = s.command(rollbackCtx, "enable", "seu-cli-network.service")
	}
	var runErr error
	if previousState.active {
		_, runErr = s.command(rollbackCtx, "start", "seu-cli-network.service")
	} else {
		_, runErr = s.command(rollbackCtx, "stop", "seu-cli-network.service")
	}
	return errors.Join(startErr, rollbackErr, reloadErr, enableErr, runErr)
}

type linuxNetworkServiceSnapshot struct{ exists, active, enabled bool }

func (s linuxNetworkService) snapshot(ctx context.Context) (linuxNetworkServiceSnapshot, error) {
	output, err := s.command(ctx, "show", "--property=LoadState,ActiveState,UnitFileState,FragmentPath", "seu-cli-network.service")
	if strings.Contains(output, "LoadState=not-found") {
		return linuxNetworkServiceSnapshot{}, nil
	}
	if err != nil {
		return linuxNetworkServiceSnapshot{}, err
	}
	fragmentPath := systemdProperty(output, "FragmentPath")
	expectedPath, absErr := filepath.Abs(s.path)
	if absErr != nil || fragmentPath == "" || filepath.Clean(fragmentPath) != filepath.Clean(expectedPath) {
		return linuxNetworkServiceSnapshot{}, errors.New("a different systemd unit already owns seu-cli-network.service")
	}
	state := linuxNetworkServiceSnapshot{exists: true}
	for _, line := range strings.Split(output, "\n") {
		key, value, _ := strings.Cut(line, "=")
		if key == "ActiveState" {
			state.active = value == "active" || value == "activating" || value == "reloading"
		}
		if key == "UnitFileState" {
			state.enabled = value == "enabled" || value == "enabled-runtime"
		}
	}
	return state, nil
}

func systemdProperty(output, name string) string {
	for _, line := range strings.Split(output, "\n") {
		key, value, _ := strings.Cut(line, "=")
		if key == name {
			return value
		}
	}
	return ""
}
func (s linuxNetworkService) stop(ctx context.Context) error {
	state, err := s.status(ctx)
	if err != nil {
		return err
	}
	if state != "not registered" {
		if _, err := s.command(ctx, "disable", "--now", "seu-cli-network.service"); err != nil {
			return err
		}
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not remove user service definition")
	}
	_, err = s.command(ctx, "daemon-reload")
	return err
}
func (s linuxNetworkService) status(ctx context.Context) (string, error) {
	output, err := s.command(ctx, "show", "--property=LoadState,ActiveState,FragmentPath", "seu-cli-network.service")
	if err != nil {
		if strings.Contains(output, "LoadState=not-found") {
			return "not registered", nil
		}
		return "", err
	}
	if strings.Contains(output, "LoadState=not-found") {
		return "not registered", nil
	}
	fragmentPath := systemdProperty(output, "FragmentPath")
	expectedPath, absErr := filepath.Abs(s.path)
	if absErr != nil || fragmentPath == "" || filepath.Clean(fragmentPath) != filepath.Clean(expectedPath) {
		return "", errors.New("a different systemd unit already owns seu-cli-network.service")
	}
	return strings.TrimSpace(strings.ReplaceAll(output, "\n", ", ")), nil
}
