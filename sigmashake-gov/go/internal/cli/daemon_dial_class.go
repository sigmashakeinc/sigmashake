package cli

import (
	"fmt"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type dialClass = config.DialClass

const (
	dialNoDaemon = config.DialNoDaemon
	dialNotOurs  = config.DialNotOurs
)

func classifyDialError(sock string, err error) (dialClass, string) {
	return config.ClassifyDialError(sock, err)
}

func dialUnclearReason(sock string, err error) string {
	if class, why := classifyDialError(sock, err); class == dialNotOurs {
		return why
	}
	return ""
}

var serveDialDaemon = config.DialDaemon

func daemonOwnSocketUntrusted() string {
	sock := daemonOwnSocket()
	conn, err := serveDialDaemon(sock, daemonOwnReprobeTimeout)
	if err == nil {
		_ = conn.Close()
		return ""
	}
	if why := dialUnclearReason(sock, err); why != "" {
		return fmt.Sprintf("%s: %s", sock, why)
	}
	return ""
}
