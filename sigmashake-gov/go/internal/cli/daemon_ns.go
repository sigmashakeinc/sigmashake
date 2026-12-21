package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var daemonOwnSocket = config.DaemonSocketPath

var daemonOwnReprobeTimeout = time.Second

func daemonOwnTarget(answering string) (target string, foreign bool) {
	own := daemonOwnSocket()
	if answering == "" || answering == own || daemonSameSocketFile(answering, own) {
		return own, false
	}
	if daemonOwnAnswers(own) {
		return own, false
	}
	return answering, true
}

var daemonOwnAnswers = func(own string) bool {
	conn, err := config.DialDaemon(own, daemonOwnReprobeTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func daemonSameSocketFile(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

func daemonForeignDescription(answering string) string {
	return fmt.Sprintf("the daemon on %s belongs to another workspace namespace, or it is a legacy daemon "+
		"that has no namespace and holds the legacy socket. "+
		"Run `ssg daemon --stop` in the workspace of that daemon. "+
		"A legacy daemon with no namespace (for example under launchd) is stopped with its service manager "+
		"(macOS: launchctl bootout or launchctl kickstart -k; Linux: systemctl --user stop), or with `kill <pid>`",
		answering)
}

func daemonForeignStopError(answering string) error {
	return fmt.Errorf("refusing to stop: no daemon of this workspace namespace answers on %s; %s",
		daemonOwnSocket(), daemonForeignDescription(answering))
}
