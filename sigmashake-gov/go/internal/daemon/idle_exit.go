package daemon

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const idleExitDisableEnv = "SSG_DAEMON_NO_IDLE_EXIT"

var (
	idleExitAfter  = time.Hour
	idleExitPoll   = time.Minute
	idleUserHomeFn = userHomeOfUID
)

var idleSandboxEnvs = []string{
	"SSG_MAS",
	"APP_SANDBOX_CONTAINER_ID",
	"SNAP",
	"SNAP_USER_DATA",
	"FLATPAK_ID",
}

func inAppSandbox() bool {
	if config.IsMAS() {
		return true
	}
	for _, k := range idleSandboxEnvs {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

var idleBase = time.Now()

func userHomeOfUID() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

func idleExitApplies() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	if v := os.Getenv(idleExitDisableEnv); v != "" && v != "0" {
		return false
	}
	if os.Getenv("SIGMASHAKE_HOME") != "" {
		return false
	}
	if inAppSandbox() {
		return false
	}
	uidHome, err := idleUserHomeFn()
	if err != nil || uidHome == "" {
		return false
	}
	data := config.Home()
	if data == "" {
		return false
	}
	return !sameDir(data, uidHome)
}

func sameDir(data, uidHome string) bool {
	cd, errD := filepath.Abs(data)
	cu, errU := filepath.Abs(uidHome)
	if errD != nil || errU != nil {
		return true
	}
	if cd == cu {
		return true
	}
	ru, err := filepath.EvalSymlinks(cu)
	if err != nil {
		return true
	}
	rd, err := filepath.EvalSymlinks(cd)
	if err != nil {
		return false
	}
	if rd == ru {
		return true
	}
	fd, errD := os.Stat(rd)
	fu, errU := os.Stat(ru)
	if errD != nil || errU != nil {
		return true
	}
	return os.SameFile(fd, fu)
}

func (d *Daemon) touchRequest() {
	d.lastRequest.Store(int64(time.Since(idleBase)) + 1)
}

func (d *Daemon) startIdleWatch() bool {
	if !idleExitApplies() {
		return false
	}
	go d.watchIdle(idleExitAfter, idleExitPoll)
	return true
}

func (d *Daemon) watchIdle(after, poll time.Duration) {
	start := time.Since(idleBase)
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for range ticker.C {
		if d.stopOnce.Load() {
			return
		}
		last := start
		if v := d.lastRequest.Load(); v > 0 && time.Duration(v-1) > last {
			last = time.Duration(v - 1)
		}
		if time.Since(idleBase)-last < after {
			continue
		}
		fmt.Fprintf(os.Stderr, "daemon: no request for %s in a scratch home (%s); draining and exiting\n", after, config.Home())
		d.onSignal()
		return
	}
}
