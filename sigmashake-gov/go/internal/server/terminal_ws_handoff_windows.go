//go:build windows

package server

import "errors"

func wsConnHasFD(*wsServerConn) bool { return false }

func wsDupFD(*wsServerConn) (int, error) {
	return -1, errors.New("server: ws hand-off is not supported on windows")
}

func wsCloseFD(int) {}

func wsSetFDCloexec(int, bool) error { return nil }

func adoptReexecWS() {}
