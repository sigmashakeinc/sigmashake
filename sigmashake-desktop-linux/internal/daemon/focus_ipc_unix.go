//go:build !windows

package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	focusSocketName    = "desktop.sock"
	focusMaxSocketPath = 100
	focusMaxMessage    = 64 * 1024
	focusConnDeadline  = 2 * time.Second
	focusDialTimeout   = 1 * time.Second
)

type FocusMessage struct {
	Args []string `json:"args"`
	Cwd  string   `json:"cwd"`
}

type focusServer struct {
	ln   net.Listener
	path string
	once sync.Once
}

var (
	focusMu      sync.Mutex
	focusCurrent *focusServer
)

func FocusSocketPath() string {
	return filepath.Join(SigmashakeHome(), focusSocketName)
}

func StartFocusServer(onMessage func(FocusMessage)) (stop func(), err error) {
	if onMessage == nil {
		return nil, errors.New("focus-ipc: onMessage is nil")
	}
	if !holdsSingleInstanceLock() {
		return nil, errors.New("focus-ipc: this process does not hold the single-instance lock")
	}
	path := FocusSocketPath()
	if len(path) > focusMaxSocketPath {
		return nil, fmt.Errorf("focus-ipc: socket path is too long (%d bytes, limit %d): %s",
			len(path), focusMaxSocketPath, path)
	}

	focusMu.Lock()
	defer focusMu.Unlock()
	if focusCurrent != nil {
		return nil, errors.New("focus-ipc: server is already running")
	}
	if !holdsSingleInstanceLock() {
		return nil, errors.New("focus-ipc: this process does not hold the single-instance lock")
	}

	ln, err := listenFocusSocket(path)
	if err != nil {
		return nil, err
	}
	srv := &focusServer{ln: ln, path: path}
	focusCurrent = srv
	go serveFocusMessages(ln, onMessage)
	return srv.stop, nil
}

func listenFocusSocket(path string) (net.Listener, error) {
	if rmErr := os.Remove(path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		return nil, fmt.Errorf("focus-ipc: cannot remove stale socket %s: %w", path, rmErr)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("focus-ipc: cannot listen on %s: %w", path, err)
	}
	if chErr := os.Chmod(path, 0o600); chErr != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("focus-ipc: cannot set mode 0600 on %s: %w", path, chErr)
	}
	return ln, nil
}

func serveFocusMessages(ln net.Listener, onMessage func(FocusMessage)) {
	var cbMu sync.Mutex
	for {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		go func() {
			msg, ok := readFocusMessage(conn)
			if !ok {
				return
			}
			cbMu.Lock()
			defer cbMu.Unlock()
			onMessage(msg)
		}()
	}
}

func (s *focusServer) stop() {
	s.once.Do(func() {
		_ = s.ln.Close()
		_ = os.Remove(s.path)
		focusMu.Lock()
		if focusCurrent == s {
			focusCurrent = nil
		}
		focusMu.Unlock()
	})
}

func stopFocusServer() {
	focusMu.Lock()
	s := focusCurrent
	focusMu.Unlock()
	if s != nil {
		s.stop()
	}
}

func readFocusMessage(conn net.Conn) (FocusMessage, bool) {
	defer conn.Close()
	var msg FocusMessage
	_ = conn.SetDeadline(time.Now().Add(focusConnDeadline))

	if !peerIsSameUser(conn) {
		logLine("focus-ipc: dropped a connection from a different user")
		return msg, false
	}
	line, readErr := bufio.NewReader(io.LimitReader(conn, focusMaxMessage+2)).ReadBytes('\n')
	if len(bytes.TrimRight(line, "\n")) > focusMaxMessage {
		logLine(fmt.Sprintf("focus-ipc: dropped a message over %d bytes", focusMaxMessage))
		return msg, false
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		logLine(fmt.Sprintf("focus-ipc: read failed: %v", readErr))
		return msg, false
	}
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return msg, false
	}
	if jsonErr := json.Unmarshal(line, &msg); jsonErr != nil {
		logLine(fmt.Sprintf("focus-ipc: dropped a malformed message: %v", jsonErr))
		return FocusMessage{}, false
	}
	return msg, true
}

func ForwardToRunningInstance(args []string) error {
	conn, err := net.DialTimeout("unix", FocusSocketPath(), focusDialTimeout)
	if err != nil {
		return fmt.Errorf("focus-ipc: no running instance: %w", err)
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(focusDialTimeout))

	cwd, _ := os.Getwd()
	b, err := json.Marshal(FocusMessage{Args: args, Cwd: cwd})
	if err != nil {
		return fmt.Errorf("focus-ipc: cannot encode message: %w", err)
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("focus-ipc: cannot send message: %w", err)
	}
	return nil
}
