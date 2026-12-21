package hook

import (
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const startLockStaleAge = 5 * time.Second

var startDetached = func(opts EvalOptions, args []string) bool {
	if autostartUnsafeFromTestBinary() {
		return false
	}
	return spawnDetachedDaemon(opts, args)
}

func autostartDaemon(opts EvalOptions) bool {
	return startDaemonLocked(opts, daemonAutostartArgs(), nil)
}

func healDaemon(opts EvalOptions) bool {
	return startDaemonLocked(opts, healSpawnArgs(), claimHealStamp)
}

func healSpawnArgs() []string {
	return ownDaemonSpawnArgs(daemonHealArgs())
}

func claimHealStamp() bool {
	stamp := config.DaemonSocketPath() + healStampSuffix
	if fi, err := os.Stat(stamp); err == nil {
		if age := time.Since(fi.ModTime()); age >= 0 && age < healMinInterval {
			return false
		}
	}
	body := strconv.FormatInt(time.Now().UnixNano(), 10)
	return os.WriteFile(stamp, []byte(body), 0o600) == nil
}

func startDaemonLocked(opts EvalOptions, args []string, mayStart func() bool) bool {
	lock := config.DaemonLockPath()
	_ = os.MkdirAll(filepath.Dir(lock), 0o755)

	if fi, err := os.Stat(lock); err == nil && time.Since(fi.ModTime()) > startLockStaleAge {
		_ = os.Remove(lock)
	}
	if !config.TryCreateStartupLock() {
		return true
	}

	if mayStart != nil && !mayStart() {
		_ = os.Remove(lock)
		return false
	}
	if !startDetached(opts, args) {
		_ = os.Remove(lock)
		return false
	}
	return true
}
