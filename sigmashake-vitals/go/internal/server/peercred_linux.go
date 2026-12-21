//go:build linux

package server

import (
	"net/netip"
	"os"
)

var procNetTCPPath = "/proc/net/tcp"

func lookupPeerUID(remote, server netip.AddrPort) (uint32, peerStatus) {
	local, ok := procNetTCPLocal(remote)
	if !ok {
		return 0, peerUnavailable
	}
	if !server.IsValid() {
		return 0, peerNotFound
	}
	rem, ok := procNetTCPLocal(server)
	if !ok {
		return 0, peerUnavailable
	}
	f, err := os.Open(procNetTCPPath)
	if err != nil {
		return 0, peerUnavailable
	}
	defer f.Close()
	uid, found, rows, err := parseProcNetTCP(f, local, rem)
	if err != nil || rows == 0 {
		return 0, peerUnavailable
	}
	if !found {
		return 0, peerNotFound
	}
	return uid, peerOK
}
