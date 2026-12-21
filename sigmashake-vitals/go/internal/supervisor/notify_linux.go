//go:build linux

package supervisor

import (
	"net"
	"os"
)

func sdNotify(msg string) {
	socketPath := os.Getenv("NOTIFY_SOCKET")
	if socketPath == "" {
		return
	}
	conn, err := net.Dial("unixgram", socketPath)
	if err != nil {
		return
	}
	_, _ = conn.Write([]byte(msg))
	_ = conn.Close()
}
