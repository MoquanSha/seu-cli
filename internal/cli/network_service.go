package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/xiaoan17/seu-cli/internal/networkportal"
)

type networkBackgroundService interface {
	start(context.Context, string) error
	stop(context.Context) error
	status(context.Context) (string, error)
}

func addNetworkService(group *cobra.Command, commands *registry) {
	service := &cobra.Command{Use: "service", Short: "管理校园网后台自动重连服务", Args: cobra.NoArgs, RunE: requireCommand}
	group.AddCommand(service)
	for _, operation := range []string{"start", "stop", "status"} {
		name := operation
		cmd := &cobra.Command{Use: name, Short: "校园网后台服务" + name, Args: cobra.NoArgs}
		effect := "write"
		if name == "status" {
			effect = "read"
		}
		commands.add(service, cmd, "none", effect, func(cmd *cobra.Command, _ []string) (result, error) {
			backend, err := newNetworkBackgroundService()
			if err != nil {
				return result{}, err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			switch name {
			case "start":
				if _, err := loadNetworkCredentials(); err != nil {
					return result{}, errors.New("save campus network credentials with 'seu-cli network login' before starting auto-reconnect")
				}
				executable, err := os.Executable()
				if err != nil {
					return result{}, errors.New("could not locate seu-cli executable")
				}
				writeNetworkWorkerStatus("")
				if err := backend.start(ctx, executable); err != nil {
					return result{}, err
				}
				return result{body: object{"state": "ok", "service": "started"}}, nil
			case "stop":
				if err := backend.stop(ctx); err != nil {
					return result{}, err
				}
				return result{body: object{"state": "ok", "service": "stopped"}}, nil
			default:
				state, err := backend.status(ctx)
				if err != nil {
					return result{}, err
				}
				if workerStatus := readNetworkWorkerStatus(); workerStatus != "" {
					state += ", " + workerStatus
				}
				return result{body: object{"state": "ok", "service": state}}, nil
			}
		})
	}

	config := &cobra.Command{Use: "config", Short: "配置校园网连接行为", Args: cobra.NoArgs, RunE: requireCommand}
	group.AddCommand(config)
	auto := &cobra.Command{Use: "auto-login [on|off]", Short: "读取或修改后台自动重连偏好", Args: cobra.MaximumNArgs(1)}
	commands.add(config, auto, "none", "write", func(cmd *cobra.Command, args []string) (result, error) {
		path, err := networkPreferencePath()
		if err != nil {
			return result{}, err
		}
		enabled := true
		if len(args) == 1 {
			if args[0] != "on" && args[0] != "off" {
				return result{}, errors.New("usage: seu-cli network config auto-login [on|off]")
			}
			enabled = args[0] == "on"
			data, _ := json.Marshal(map[string]bool{"auto_login": enabled})
			if err := writeNetworkConfig(path, append(data, '\n')); err != nil {
				return result{}, err
			}
		} else {
			data, err := os.ReadFile(path)
			if err == nil {
				var value struct {
					AutoLogin *bool `json:"auto_login"`
				}
				if json.Unmarshal(data, &value) != nil || value.AutoLogin == nil {
					return result{}, errors.New("saved auto-login preference is invalid")
				}
				enabled = *value.AutoLogin
			} else if !errors.Is(err, os.ErrNotExist) {
				return result{}, errors.New("could not read auto-login preference")
			}
		}
		return result{body: object{"state": "ok", "auto_login": enabled}}, nil
	})
}

func networkPreferencePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", errors.New("could not resolve user configuration directory")
	}
	return filepath.Join(dir, "seu-cli", "network-settings.json"), nil
}
func writeNetworkConfig(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("could not create network configuration directory")
	}
	tmp, err := os.CreateTemp(dir, "settings-*.tmp")
	if err != nil {
		return errors.New("could not create network configuration")
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.New("could not update network configuration")
	}
	return nil
}
func restoreNetworkConfigState(path string, previous []byte, existed bool) error {
	if !existed {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeNetworkConfig(path, previous)
}

func networkWorkerStatusPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", errors.New("could not resolve user configuration directory")
	}
	return filepath.Join(dir, "seu-cli", "network-worker-status"), nil
}

func writeNetworkWorkerStatus(status string) {
	path, err := networkWorkerStatusPath()
	if err == nil {
		_ = writeNetworkConfig(path, []byte(status+"\n"))
	}
}

func readNetworkWorkerStatus() string {
	path, err := networkWorkerStatusPath()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	switch strings.TrimSpace(string(data)) {
	case "authentication_required":
		return "authentication required; update campus network credentials"
	default:
		return ""
	}
}

func runNetworkWorker(ctx context.Context) error {
	writeNetworkWorkerStatus("")
	for ctx.Err() == nil {
		if enabled, err := networkAutoLoginEnabled(); err != nil {
			return err
		} else if !enabled {
			if err := waitNetwork(ctx, time.Minute); err != nil {
				return err
			}
			continue
		}
		route, routeErr := networkportalCurrent(ctx)
		if routeErr == nil {
			if route.Online(ctx) {
				if waitNetwork(ctx, time.Minute) != nil {
					return ctx.Err()
				}
				continue
			}
			online, onlineErr := route.CampusOnline(ctx)
			if onlineErr != nil {
				if waitNetwork(ctx, 2*time.Minute) != nil {
					return ctx.Err()
				}
				continue
			} else if online {
				if waitNetwork(ctx, acceptedNetworkRetry) != nil {
					return ctx.Err()
				}
				continue
			}
			credentials, err := loadNetworkCredentials()
			if err != nil {
				return stopNetworkWorkerForAuthentication()
			}
			loginErr := route.Login(ctx, credentials.Username, credentials.Password)
			if loginErr != nil && !errors.Is(loginErr, networkportal.ErrAlreadyOnline) && !isTemporaryNetworkError(loginErr) {
				return stopNetworkWorkerForAuthentication()
			}
		} else {
			if waitNetwork(ctx, 2*time.Minute) != nil {
				return ctx.Err()
			}
			continue
		}
		if err := waitNetwork(ctx, 2*time.Minute); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func isTemporaryNetworkError(err error) bool {
	var temporary networkportal.TemporaryError
	return errors.As(err, &temporary)
}

func stopNetworkWorkerForAuthentication() error {
	writeNetworkWorkerStatus("authentication_required")
	return nil
}
func networkAutoLoginEnabled() (bool, error) {
	path, err := networkPreferencePath()
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var value struct {
		AutoLogin *bool `json:"auto_login"`
	}
	if json.Unmarshal(data, &value) != nil || value.AutoLogin == nil {
		return false, errors.New("saved auto-login preference is invalid")
	}
	return *value.AutoLogin, nil
}
func networkportalCurrent(ctx context.Context) (networkGatewayClient, error) {
	route, err := networkportalRoute(ctx)
	if err != nil {
		return networkGatewayClient{}, err
	}
	return networkGatewayClient{route: route}, nil
}
func waitNetwork(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Small wrappers keep the worker entrypoint isolated from user-facing command setup.
type networkGatewayClient struct{ route networkRoute }

func (c networkGatewayClient) Online(ctx context.Context) bool { return c.route.client.Online(ctx) }
func (c networkGatewayClient) Login(ctx context.Context, u, p string) error {
	return c.route.client.Login(ctx, u, p)
}
func (c networkGatewayClient) CampusOnline(ctx context.Context) (bool, error) {
	return c.route.client.CampusOnline(ctx)
}

const acceptedNetworkRetry = 15 * time.Minute

type networkRoute struct{ client networkportal.Client }

func networkportalRoute(ctx context.Context) (networkRoute, error) {
	route, err := networkportal.CurrentCampusRoute(ctx)
	if err != nil {
		return networkRoute{}, err
	}
	client, _, err := networkportal.NewForInterface(ctx, route.Interface)
	return networkRoute{client}, err
}

func networkServiceCommand(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, program, args...).CombinedOutput()
	clean := strings.TrimSpace(string(output))
	if err != nil {
		return clean, fmt.Errorf("service manager command failed: %w", err)
	}
	return clean, nil
}

func launchctlServicePath(output string) string {
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(key) == "path" {
			return strings.Trim(strings.TrimSpace(value), `"`)
		}
	}
	return ""
}

func launchctlWorkerState(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "state = ") {
			return "registered, " + strings.TrimPrefix(line, "state = ")
		}
	}
	return "registered, worker state unavailable"
}

func taskSchedulerState(output string) string {
	lowerOutput := strings.ToLower(output)
	if strings.Contains(lowerOutput, "registered, running") {
		return "running"
	}
	if strings.Contains(lowerOutput, "registered, not running") {
		return "not running"
	}
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		if !ok || (!strings.EqualFold(key, "Status") && key != "状态") {
			continue
		}
		value = strings.ToLower(strings.TrimSpace(value))
		switch {
		case strings.Contains(value, "running"), strings.Contains(value, "正在运行"), strings.Contains(value, "运行中"):
			return "running"
		case strings.Contains(value, "ready"), strings.Contains(value, "could not start"), strings.Contains(value, "disabled"), strings.Contains(value, "已就绪"), strings.Contains(value, "已禁用"):
			return "not running"
		default:
			return value
		}
	}
	return ""
}
