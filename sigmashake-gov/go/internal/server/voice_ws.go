package server

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	wsOpContinuation byte = 0x0
	wsOpText         byte = 0x1
	wsOpBinary       byte = 0x2
	wsOpClose        byte = 0x8
	wsOpPing         byte = 0x9
	wsOpPong         byte = 0xA
)

const wsMaxMessageBytes = 4 << 20

var errWSNotUpgrade = errors.New("voice_ws: not a websocket upgrade request")

type wsMessage struct {
	opcode byte
	data   []byte
}

type wsServerConn struct {
	conn         net.Conn
	br           *bufio.Reader
	wmu          sync.Mutex
	once         sync.Once
	closeSent    bool
	peerClosed   atomic.Bool
	closing      atomic.Bool
	replyWaited  atomic.Bool
	closeWritten bool
	hmu          sync.Mutex
	hstate       int
	midFrame     bool
	kicked       bool
	rdl          time.Time
	parkClean    bool
	skippedWait  atomic.Bool
}

func acceptWebSocket(w http.ResponseWriter, req *http.Request) (*wsServerConn, error) {
	if !headerContainsToken(req.Header, "Connection", "upgrade") ||
		!strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		return nil, errWSNotUpgrade
	}
	if req.Header.Get("Sec-WebSocket-Version") != "13" {
		return nil, errWSNotUpgrade
	}
	key := req.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return nil, errWSNotUpgrade
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("voice_ws: ResponseWriter does not support hijacking")
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}

	accept := wsAcceptKey(key)
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write([]byte(resp)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetWriteDeadline(time.Time{})

	br := brw.Reader
	if br == nil {
		br = bufio.NewReader(conn)
	}
	return &wsServerConn{conn: conn, br: br}, nil
}

func headerContainsToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func (c *wsServerConn) readMessage() (wsMessage, error) {
	var (
		msg     []byte
		msgOp   byte
		haveMsg bool
	)
	for {
		fin, opcode, payload, err := c.readFrame(len(msg))
		if err != nil {
			return wsMessage{}, err
		}

		switch opcode {
		case wsOpPing:
			_ = c.writeControl(wsOpPong, payload)
			continue
		case wsOpPong:
			continue
		case wsOpClose:
			c.peerClosed.Store(true)
			return wsMessage{}, io.EOF
		case wsOpText, wsOpBinary, wsOpContinuation:
			msg, msgOp, haveMsg, err = voiceWSAppendData(msg, msgOp, haveMsg, opcode, payload)
			if err != nil {
				return wsMessage{}, err
			}
			if fin {
				return wsMessage{opcode: msgOp, data: msg}, nil
			}
		default:
		}
	}
}

func voiceWSAppendData(msg []byte, msgOp byte, haveMsg bool, opcode byte, payload []byte) ([]byte, byte, bool, error) {
	if opcode == wsOpContinuation {
		if !haveMsg {
			return msg, msgOp, haveMsg, errors.New("voice_ws: continuation with no message")
		}
	} else {
		if haveMsg {
			return msg, msgOp, haveMsg, errors.New("voice_ws: unexpected data frame mid-message")
		}
		msgOp = opcode
		haveMsg = true
	}
	return append(msg, payload...), msgOp, haveMsg, nil
}

func (c *wsServerConn) readFrame(msgLen int) (fin bool, opcode byte, payload []byte, err error) {
	if err = c.beginFrame(); err != nil {
		return
	}
	h := make([]byte, 2)
	if _, err = io.ReadFull(c.br, h); err != nil {
		return
	}
	fin = h[0]&0x80 != 0
	opcode = h[0] & 0x0f
	masked := h[1]&0x80 != 0
	ln, err := c.readFrameLen(int(h[1] & 0x7f))
	if err != nil {
		return
	}
	if !masked {
		err = errors.New("voice_ws: client frame not masked")
		return
	}
	if ln < 0 || ln > wsMaxMessageBytes || msgLen+ln > wsMaxMessageBytes {
		err = errors.New("voice_ws: message exceeds size limit")
		return
	}
	var maskKey [4]byte
	if _, err = io.ReadFull(c.br, maskKey[:]); err != nil {
		return
	}
	payload = make([]byte, ln)
	if _, err = io.ReadFull(c.br, payload); err != nil {
		return
	}
	payload = wsMask(payload, maskKey)
	c.endFrame()
	return
}

func (c *wsServerConn) readFrameLen(ln int) (int, error) {
	switch ln {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return 0, err
		}
		return int(binary.BigEndian.Uint16(ext[:])), nil
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return 0, err
		}
		return int(binary.BigEndian.Uint64(ext[:])), nil
	}
	return ln, nil
}

func (c *wsServerConn) writeMessage(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.writeFrameLocked(opcode, payload)
}

func (c *wsServerConn) writeText(b []byte) error { return c.writeMessage(wsOpText, b) }

func (c *wsServerConn) writeReadyChecked2s() error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	defer func() { _ = c.conn.SetWriteDeadline(time.Time{}) }()
	payload := []byte(`{"type":"ready"}`)
	header := []byte{0x80 | wsOpText, byte(len(payload))}
	if n, err := c.conn.Write(header); err != nil {
		return err
	} else if n != len(header) {
		return io.ErrShortWrite
	}
	n, err := c.conn.Write(payload)
	if err != nil {
		return err
	}
	if n != len(payload) {
		return io.ErrShortWrite
	}
	return nil
}

func (c *wsServerConn) writeBinary(b []byte) error { return c.writeMessage(wsOpBinary, b) }

const wsScaledWriteUnitBytes = 256 * 1024

func wsFrameWriteTimeout(n int) time.Duration {
	units := (n + wsScaledWriteUnitBytes - 1) / wsScaledWriteUnitBytes
	if units < 1 {
		units = 1
	}
	return time.Duration(units) * wsWriteTimeout
}

func (c *wsServerConn) writeBinaryScaled(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.writeFrameLockedUntil(wsOpBinary, b, time.Now().Add(wsFrameWriteTimeout(len(b))))
}

func (c *wsServerConn) writeControl(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.writeFrameLocked(opcode, payload)
}

var errWSClosed = errors.New("voice_ws: close frame already sent")

const (
	wsWriteTimeout      = 10 * time.Second
	wsCloseWriteTimeout = 2 * time.Second
)

func (c *wsServerConn) writeFrameLocked(opcode byte, payload []byte) error {
	return c.writeFrameLockedUntil(opcode, payload, time.Now().Add(wsWriteTimeout))
}

func (c *wsServerConn) writeFrameLockedUntil(opcode byte, payload []byte, deadline time.Time) error {
	if c.closeSent || (c.closing.Load() && opcode != wsOpClose) {
		return errWSClosed
	}
	var header []byte
	header = append(header, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		header = append(header, byte(n))
	case n < 65536:
		header = append(header, 126)
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		header = append(header, ext[:]...)
	default:
		header = append(header, 127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		header = append(header, ext[:]...)
	}
	_ = c.conn.SetWriteDeadline(deadline)
	defer c.conn.SetWriteDeadline(time.Time{})
	if _, err := c.conn.Write(header); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := c.conn.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (c *wsServerConn) sendClose(code int, reason string) error {
	deadline := time.Now().Add(wsCloseWriteTimeout)
	first := !c.closing.Swap(true)
	if !c.wmu.TryLock() {
		if first {
			_ = c.conn.SetWriteDeadline(deadline)
		}
		c.wmu.Lock()
	}
	defer c.wmu.Unlock()
	if c.closeSent {
		return nil
	}
	var body []byte
	if code != 0 {
		body = append(body, byte(code>>8), byte(code))
		body = append(body, reason...)
	}
	err := c.writeFrameLockedUntil(wsOpClose, body, deadline)
	c.closeSent = true
	c.closeWritten = err == nil
	return err
}

func (c *wsServerConn) sendCloseEndReader(code int, wait time.Duration) {
	if err := c.sendClose(code, ""); err != nil {
		_ = c.conn.Close()
		return
	}
	c.replyWaited.Store(true)
	c.setReadDeadline(time.Now().Add(wait))
}

func (c *wsServerConn) awaitPeerClose(wait time.Duration) {
	if c.peerClosed.Load() {
		return
	}
	if c.handoffRequested() {
		c.skippedWait.Store(true)
		return
	}
	c.setReadDeadline(time.Now().Add(wait))
	for {
		if _, err := c.readMessage(); err != nil {
			return
		}
	}
}

func (c *wsServerConn) awaitCloseReply(wait time.Duration) {
	c.wmu.Lock()
	sent := c.closeSent
	c.wmu.Unlock()
	if sent {
		c.awaitPeerClose(wait)
	}
}

func (c *wsServerConn) close() {
	c.once.Do(func() {
		_ = c.sendClose(0, "")
		_ = c.conn.Close()
	})
}
