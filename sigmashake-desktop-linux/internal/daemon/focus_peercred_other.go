//go:build !linux && !windows

package daemon

import "net"

func peerIsSameUser(conn net.Conn) bool {
	_, ok := conn.(*net.UnixConn)
	return ok
}
