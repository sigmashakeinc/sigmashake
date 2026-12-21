//go:build !linux && !darwin && !windows

package config

import "net"

func peerProcessOf(conn net.Conn) (PeerProcess, error) {
	return PeerProcess{}, ErrPeerUnsupported
}

func peerIsSelf(PeerProcess) bool { return false }

func processStart(uint32) (uint64, error) { return 0, ErrPeerUnsupported }
