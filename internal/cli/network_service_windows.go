//go:build windows

package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type windowsNetworkService struct{}

const windowsNetworkTask = "SEU-CLI-Network"

func newNetworkBackgroundService() (networkBackgroundService, error) {
	return windowsNetworkService{}, nil
}

func queryWindowsNetworkTask(ctx context.Context, taskName string, flags ...string) (string, bool, error) {
	args := append([]string{"/Query", "/TN", taskName, "/HRESULT"}, flags...)
	output, err := networkServiceCommand(ctx, "schtasks.exe", args...)
	var exit *exec.ExitError
	const taskNotFound = 0x80070002
	if errors.As(err, &exit) && uint32(exit.ExitCode()) == taskNotFound {
		return "", false, nil
	}
	return output, err == nil, err
}

func (s windowsNetworkService) start(ctx context.Context, executable string) error {
	previous, existed, err := queryWindowsNetworkTask(ctx, windowsNetworkTask, "/XML")
	if err != nil {
		return err
	}
	create := []string{"/Create", "/SC", "ONLOGON", "/TN", windowsNetworkTask, "/TR", `"` + executable + `" network _service-run`}
	if existed {
		create = append(create, "/F")
	}
	if _, err := networkServiceCommand(ctx, "schtasks.exe", create...); err != nil {
		return err
	}
	_, err = networkServiceCommand(ctx, "schtasks.exe", "/Run", "/TN", windowsNetworkTask)
	if err == nil {
		err = s.waitForStart(ctx)
	}
	if err == nil {
		return nil
	}
	rollbackErr := restoreWindowsNetworkTask(ctx, previous, existed)
	return errors.Join(err, rollbackErr)
}

func (s windowsNetworkService) waitForStart(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		status, err := s.status(ctx)
		if err != nil {
			return err
		}
		if taskSchedulerState(status) == "running" {
			return nil
		}
		if err := waitNetwork(ctx, 250*time.Millisecond); err != nil {
			return errors.New("Task Scheduler did not start the network worker")
		}
	}
}

func restoreWindowsNetworkTask(ctx context.Context, previous string, existed bool) error {
	if !existed {
		_, err := networkServiceCommand(context.WithoutCancel(ctx), "schtasks.exe", "/Delete", "/F", "/TN", windowsNetworkTask)
		return err
	}
	file, err := os.CreateTemp("", "seu-cli-network-*.xml")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if _, err := file.WriteString(previous); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	_, err = networkServiceCommand(context.WithoutCancel(ctx), "schtasks.exe", "/Create", "/F", "/TN", windowsNetworkTask, "/XML", filepath.Clean(name))
	return err
}
func (windowsNetworkService) stop(ctx context.Context) error {
	state, err := (windowsNetworkService{}).status(ctx)
	if err != nil {
		return err
	}
	if state == "not registered" {
		return nil
	}
	if taskSchedulerState(state) == "running" {
		if _, err = networkServiceCommand(ctx, "schtasks.exe", "/End", "/TN", windowsNetworkTask); err != nil {
			return err
		}
	}
	_, err = networkServiceCommand(ctx, "schtasks.exe", "/Delete", "/F", "/TN", windowsNetworkTask)
	return err
}
func (windowsNetworkService) status(ctx context.Context) (string, error) {
	output, exists, err := queryWindowsNetworkTask(ctx, windowsNetworkTask, "/FO", "LIST", "/V")
	if err != nil {
		return "", err
	}
	if !exists {
		return "not registered", nil
	}
	state := taskSchedulerState(output)
	if state == "" {
		return "", errors.New("could not determine whether the scheduled network worker is running")
	}
	return "registered, " + state, nil
}
