package cli

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"unicode/utf16"
)

//go:embed campus_windows.ps1
var campusWindowsScript string

func windowsEncodedCommand(script string) string {
	units := utf16.Encode([]rune(script))
	data := make([]byte, len(units)*2)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(data[i*2:], unit)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func readCampusView(ctx context.Context, action string) (object, error) {
	if runtime.GOOS == "windows" && !campusClientRunning() {
		return object{"state": "client_not_running", "error": "数智东南客户端未运行"}, nil
	}
	var output []byte
	switch runtime.GOOS {
	case "windows":
		_, scriptBody, found := strings.Cut(campusWindowsScript, "\n")
		if !found {
			return nil, errors.New("Windows UI Automation 脚本无效")
		}
		action = strings.ReplaceAll(action, "'", "''")
		script := "& { param([string]$Action)\n" + scriptBody + "\n} '" + action + "'"
		command := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", windowsEncodedCommand(script))
		var err error
		output, err = command.Output()
		if err != nil && len(output) == 0 {
			return nil, err
		}
	case "darwin":
		bin, err := campusExecutable()
		if err != nil {
			return nil, err
		}
		command := exec.CommandContext(ctx, bin, action)
		var runErr error
		output, runErr = command.Output()
		if runErr != nil && len(output) == 0 {
			return nil, runErr
		}
	default:
		return nil, errCampusUnsupported
	}
	var report object
	if err := json.Unmarshal(output, &report); err != nil {
		return nil, errors.New("无法解析数智东南辅助程序输出")
	}
	return report, nil
}
