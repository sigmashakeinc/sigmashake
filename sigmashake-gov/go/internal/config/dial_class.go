package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"syscall"
	"time"
)

type DialClass int

const (
	DialNoDaemon DialClass = iota
	DialNotOurs
)

const (
	wsaeWouldBlock  syscall.Errno = 10035
	wsaeTimedOut    syscall.Errno = 10060
	wsaeConnRefused syscall.Errno = 10061
	wsaeInval       syscall.Errno = 10022
	wsaeNameTooLong syscall.Errno = 10063
)

var DialPathLstat = func(path string) error {
	_, err := os.Lstat(path)
	return err
}

func dialPathAbsent(path string) bool {
	if path == "" {
		return false
	}
	err := DialPathLstat(path)
	return err != nil && errors.Is(err, fs.ErrNotExist)
}

func dialPathIsNotASocket(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket == 0
}

func ClassifyDialError(sock string, err error) (DialClass, string) {
	if err == nil {
		return DialNoDaemon, ""
	}
	var peer *PeerCheckError
	if errors.As(err, &peer) || errors.Is(err, ErrDaemonPeerUID) {
		return DialNotOurs, fmt.Sprintf("the process that listens on it is not shown to be a process of this user (%v)", err)
	}
	if dialPathAbsent(sock) {
		return DialNoDaemon, ""
	}
	if errors.Is(err, syscall.ENOTSOCK) && dialPathIsNotASocket(sock) {
		return DialNoDaemon, ""
	}
	if dialIsBusyOrTimeout(err) {
		return DialNotOurs, fmt.Sprintf("the connection did not open (%v): a daemon with a full queue, or a peer that does not take the connection", err)
	}
	if dialIsAbsentOrRefused(err) {
		return DialNoDaemon, ""
	}
	return DialNotOurs, fmt.Sprintf("the connection failed with an error that does not show that no daemon runs (%v)", err)
}

func dialIsBusyOrTimeout(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, wsaeWouldBlock) || errors.Is(err, wsaeTimedOut) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func dialIsAbsentOrRefused(err error) bool {
	return errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, wsaeConnRefused) ||
		errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENAMETOOLONG) ||
		errors.Is(err, wsaeInval) || errors.Is(err, wsaeNameTooLong)
}

type SocketState int

const (
	SocketDead SocketState = iota
	SocketLive
	SocketUnclear
)

var dialDaemonFn = DialDaemon

func ProbeDialClass(path string, timeout time.Duration) (SocketState, string) {
	return ProbeDialClassWith(dialDaemonFn, path, timeout)
}

func ProbeDialClassWith(dial func(string, time.Duration) (net.Conn, error), path string, timeout time.Duration) (SocketState, string) {
	if path == "" {
		return SocketDead, ""
	}
	conn, err := dial(path, timeout)
	if err == nil {
		_ = conn.Close()
		return SocketLive, ""
	}
	if class, why := ClassifyDialError(path, err); class == DialNotOurs {
		return SocketUnclear, why
	}
	return SocketDead, ""
}
