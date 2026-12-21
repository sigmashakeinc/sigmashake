package config

import (
	"net"
	"testing"
)

func OverridePeerUIDForTest(uid uint32) (restore func()) {
	return overridePeerUIDIf(testing.Testing(), uid)
}

func overridePeerUIDIf(enabled bool, uid uint32) (restore func()) {
	if !enabled {
		return func() {}
	}
	prev := peerUID
	peerUID = func(net.Conn) (uint32, bool, error) { return uid, true, nil }
	return func() { peerUID = prev }
}
