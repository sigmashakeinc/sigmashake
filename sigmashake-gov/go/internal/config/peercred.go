package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

var ErrDaemonPeerUID = errors.New("daemon socket is owned by another user")

var peerUID = realPeerUID

var peerOSCheck func(net.Conn) error

func peerUIDTrusted(peer, own uint32) bool {
	return peer == own || peer == 0
}

const localSystemSID = "S-1-5-18"

func peerSIDTrusted(peer, own string) bool {
	if peer == "" || own == "" {
		return false
	}
	return peer == own || peer == localSystemSID
}

func VerifyDaemonPeer(conn net.Conn) error {
	uid, supported, err := peerUID(conn)
	if !supported {
		if peerOSCheck != nil {
			return peerOSCheck(conn)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read the user of the daemon socket peer: %w", err)
	}
	own := uint32(os.Geteuid())
	if !peerUIDTrusted(uid, own) {
		return fmt.Errorf("%w (peer uid %d, own uid %d)", ErrDaemonPeerUID, uid, own)
	}
	return nil
}

type PeerCheckError struct {
	Path string
	Err  error
}

func (e *PeerCheckError) Error() string {
	return fmt.Sprintf("dial %s: %v", e.Path, e.Err)
}

func (e *PeerCheckError) Unwrap() error { return e.Err }

func DialDaemon(path string, timeout time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", path, timeout)
	if err != nil {
		return nil, err
	}
	if err := VerifyDaemonPeer(conn); err != nil {
		_ = conn.Close()
		return nil, &PeerCheckError{Path: path, Err: err}
	}
	return conn, nil
}
