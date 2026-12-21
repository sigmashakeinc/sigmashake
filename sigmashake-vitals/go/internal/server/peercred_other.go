//go:build !linux

package server

import "net/netip"

func lookupPeerUID(_, _ netip.AddrPort) (uint32, peerStatus) {
	return 0, peerUnavailable
}
