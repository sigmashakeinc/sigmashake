//go:build windows

package hook

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	_DETACHED_PROCESS         = 0x00000008
	_CREATE_NEW_PROCESS_GROUP = 0x00000200
)

func spawnDetachedDaemon(opts EvalOptions, args []string) bool {
	logf, _ := os.OpenFile(config.DaemonLogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	cmd := exec.Command(config.SSGBinary(), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: _DETACHED_PROCESS | _CREATE_NEW_PROCESS_GROUP,
	}
	winhide.Hide(cmd)
	cmd.Env = daemonSpawnEnv()
	if logf != nil {
		defer logf.Close() //nolint:errcheck -- the log is best effort
		cmd.Stdout = logf
		cmd.Stderr = logf
	}
	if err := cmd.Start(); err != nil {
		logv(opts, "autostart: %v", err)
		return false
	}
	_ = cmd.Process.Release()
	return true
}
