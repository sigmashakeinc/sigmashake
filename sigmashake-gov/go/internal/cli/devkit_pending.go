package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/procreap"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var devkitSpawn = defaultDevkitSpawn

func devkitPendingPath() string {
	return filepath.Join(config.Path("devkit"), devkitPendingName)
}

func devkitPendingTrigger() {
	initStarterInstallPending(os.Stderr)
	if devkitEnvOff() {
		return
	}
	if _, err := os.Stat(devkitPendingPath()); err != nil {
		return
	}
	if !devkitInstallAllowed() {
		return
	}
	if logPath, ok := devkitStartInstall(os.Stderr); ok {
		fmt.Fprintf(os.Stderr, "devkit: the install finishes in the background (log: %s)\n", logPath)
	}
}

func devkitStartInstall(w io.Writer) (logPath string, ok bool) {
	exe, err := devkitExecutable()
	if err != nil {
		fmt.Fprintf(w, "devkit: could not find ssg to finish the install: %v\n", err)
		return "", false
	}
	logPath = config.Path("logs", "devkit.log")
	if err := devkitSpawn(exe, []string{"devkit", "install", "--yes"}, logPath); err != nil {
		fmt.Fprintf(w, "devkit: could not start the install (run ssg devkit install): %v\n", err)
		return "", false
	}
	return logPath, true
}

func defaultDevkitSpawn(exe string, args []string, logPath string) error {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return err
	}
	logF, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logF.Close()
	cmd := exec.Command(exe, args...)
	cmd.Stdin = nil
	cmd.Stdout = logF
	cmd.Stderr = logF
	winhide.Hide(cmd)
	serveDetach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	procreap.Watch(pid)
	return nil
}
