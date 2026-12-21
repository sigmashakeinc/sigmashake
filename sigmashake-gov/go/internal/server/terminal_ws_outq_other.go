//go:build !linux && !darwin

package server

func wsSendQueueEmpty(*wsServerConn) (empty, ok bool) { return false, false }
