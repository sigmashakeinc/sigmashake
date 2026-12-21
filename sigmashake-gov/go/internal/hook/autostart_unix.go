//go:build unix

package hook

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func spawnDetachedDaemon(opts EvalOptions, args []string) bool {
	logf, _ := os.OpenFile(config.DaemonLogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	cmd := exec.Command(config.SSGBinary(), args...)
	winhide.Hide(cmd)
	cmd.Env = daemonSpawnEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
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
