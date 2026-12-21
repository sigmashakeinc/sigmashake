package hook

import (
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func daemonAutostartArgs() []string {
	return []string{"daemon", "--ns=" + config.WorkspaceHash()}
}

func daemonHealArgs() []string {
	return append(daemonAutostartArgs(), "--handoff")
}

func daemonRefreshArgs() []string {
	return append(daemonAutostartArgs(), "--refresh")
}

func daemonSpawnEnv() []string {
	return append(config.StripStartupLockEnv(os.Environ()), config.StartupLockEnvEntry())
}

func ownDaemonSpawnArgs(whenLive []string) []string {
	if config.SocketIsLive(config.DaemonSocketPath()) {
		return whenLive
	}
	return daemonAutostartArgs()
}
