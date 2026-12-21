//go:build windows

package proc

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

const argvTimeout = 60 * time.Second

const argvCommand = "Get-CimInstance Win32_Process | ForEach-Object { $_.CommandLine }"

func runCim() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), argvTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", argvCommand).Output()
}

func argvText() (string, error) {
	out, err := runCim()
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "", errors.New("proc: PowerShell listed no process")
	}
	return string(out), nil
}
