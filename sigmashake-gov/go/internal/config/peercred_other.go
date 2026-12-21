//go:build !linux && !darwin

package config

import "net"

func realPeerUID(conn net.Conn) (uid uint32, supported bool, err error) {
	return 0, false, nil
}
