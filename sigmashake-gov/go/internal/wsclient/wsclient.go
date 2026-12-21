package wsclient

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	acceptGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

	OpContinuation byte = 0x0
	OpText         byte = 0x1
	OpBinary       byte = 0x2
	OpClose        byte = 0x8
	OpPing         byte = 0x9
	OpPong         byte = 0xA

	DefaultMaxMessage = 32 << 20

	handshakeTimeout = 10 * time.Second
)

type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	if e.Code == 0 {
		return "websocket: closed by peer"
	}
	return fmt.Sprintf("websocket: closed by peer (code %d: %s)", e.Code, e.Reason)
}

func (e *CloseError) Is(target error) bool { return target == io.EOF }

type HandshakeError struct {
	Status int
	Line   string
}

func (e *HandshakeError) Error() string { return "websocket handshake: " + e.Line }

func AcceptKey(clientKey string) string {
	h := sha1.New()
	h.Write([]byte(clientKey + acceptGUID))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func Mask(payload []byte, key [4]byte) []byte {
	out := make([]byte, len(payload))
	for i := range payload {
		out[i] = payload[i] ^ key[i%4]
	}
	return out
}

func WriteFrame(c net.Conn, mu *sync.Mutex, opcode byte, payload []byte) error {
	mu.Lock()
	defer mu.Unlock()

	header := []byte{0x80 | opcode}
	n := len(payload)
	switch {
	case n < 126:
		header = append(header, 0x80|byte(n))
	case n < 65536:
		header = append(header, 0x80|126)
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		header = append(header, ext[:]...)
	default:
		header = append(header, 0x80|127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		header = append(header, ext[:]...)
	}
	var maskKey [4]byte
	if _, err := rand.Read(maskKey[:]); err != nil {
		return err
	}
	header = append(header, maskKey[:]...)
	masked := Mask(payload, maskKey)

	_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	defer func() { _ = c.SetWriteDeadline(time.Time{}) }()
	if _, err := c.Write(header); err != nil {
		return err
	}
	if len(masked) > 0 {
		if _, err := c.Write(masked); err != nil {
			return err
		}
	}
	return nil
}

func ReadMessage(br *bufio.Reader, onPing func(payload []byte), maxLen int) ([]byte, error) {
	_, msg, err := ReadMessageOp(br, onPing, maxLen)
	return msg, err
}

func ReadMessageOp(br *bufio.Reader, onPing func(payload []byte), maxLen int) (byte, []byte, error) {
	var asm messageAssembler
	for {
		fin, opcode, payload, err := readFrame(br, maxLen)
		if err != nil {
			return 0, nil, err
		}
		done, err := asm.handle(opcode, fin, payload, onPing, maxLen)
		if err != nil {
			return 0, nil, err
		}
		if done {
			return asm.op, asm.msg, nil
		}
	}
}

type messageAssembler struct {
	msg []byte
	op  byte
}

func (a *messageAssembler) handle(opcode byte, fin bool, payload []byte, onPing func(payload []byte), maxLen int) (bool, error) {
	switch opcode {
	case OpPing:
		if onPing != nil {
			onPing(payload)
		}
	case OpPong:
	case OpClose:
		return false, closeErrorOf(payload)
	case OpContinuation, OpText, OpBinary:
		return a.addData(opcode, fin, payload, maxLen)
	default:
	}
	return false, nil
}

func (a *messageAssembler) addData(opcode byte, fin bool, payload []byte, maxLen int) (bool, error) {
	if opcode != OpContinuation && a.op == 0 {
		a.op = opcode
	}
	a.msg = append(a.msg, payload...)
	if maxLen > 0 && len(a.msg) > maxLen {
		return false, errors.New("websocket: message too large")
	}
	return fin, nil
}

func closeErrorOf(payload []byte) *CloseError {
	ce := &CloseError{}
	if len(payload) >= 2 {
		ce.Code = int(binary.BigEndian.Uint16(payload[:2]))
		ce.Reason = string(payload[2:])
	}
	return ce
}

func readFrame(br *bufio.Reader, maxLen int) (fin bool, opcode byte, payload []byte, err error) {
	var h [2]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		return false, 0, nil, err
	}
	fin = h[0]&0x80 != 0
	opcode = h[0] & 0x0f
	masked := h[1]&0x80 != 0
	ln, err := readFrameLen(br, int(h[1]&0x7f))
	if err != nil {
		return false, 0, nil, err
	}
	if ln < 0 || (maxLen > 0 && ln > maxLen) {
		return false, 0, nil, errors.New("websocket: frame too large")
	}
	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(br, maskKey[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload = make([]byte, ln)
	if _, err := io.ReadFull(br, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		payload = Mask(payload, maskKey)
	}
	return fin, opcode, payload, nil
}

func readFrameLen(br *bufio.Reader, ln int) (int, error) {
	switch ln {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return 0, err
		}
		return int(binary.BigEndian.Uint16(ext[:])), nil
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return 0, err
		}
		return int(binary.BigEndian.Uint64(ext[:])), nil
	}
	return ln, nil
}

type Conn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

func NewConn(c net.Conn, br *bufio.Reader) *Conn {
	if br == nil {
		br = bufio.NewReader(c)
	}
	return &Conn{conn: c, br: br}
}

func (c *Conn) Raw() (net.Conn, *bufio.Reader) { return c.conn, c.br }

func (c *Conn) SetReadDeadline(t time.Time) error { return c.conn.SetReadDeadline(t) }

func (c *Conn) ReadMessage() ([]byte, error) {
	return ReadMessage(c.br, func(p []byte) { _ = c.WritePong(p) }, DefaultMaxMessage)
}

func (c *Conn) ReadMessageOp() (byte, []byte, error) {
	return ReadMessageOp(c.br, func(p []byte) { _ = c.WritePong(p) }, DefaultMaxMessage)
}

func (c *Conn) WriteClose(code uint16) error {
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], code)
	return WriteFrame(c.conn, &c.wmu, OpClose, p[:])
}

func (c *Conn) WriteText(b []byte) error { return WriteFrame(c.conn, &c.wmu, OpText, b) }

func (c *Conn) WritePong(b []byte) error { return WriteFrame(c.conn, &c.wmu, OpPong, b) }

func (c *Conn) Close() {
	_ = WriteFrame(c.conn, &c.wmu, OpClose, nil)
	_ = c.conn.Close()
}

func Dial(ctx context.Context, rawURL string) (*Conn, error) {
	return DialTLS(ctx, rawURL, nil)
}

func DialHeaders(ctx context.Context, rawURL string, hdr http.Header) (*Conn, error) {
	return dialTLS(ctx, rawURL, nil, hdr)
}

func DialTLS(ctx context.Context, rawURL string, cfg *tls.Config) (*Conn, error) {
	return dialTLS(ctx, rawURL, cfg, nil)
}

func dialTLS(ctx context.Context, rawURL string, cfg *tls.Config, hdr http.Header) (*Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	extra, err := headerLines(hdr)
	if err != nil {
		return nil, err
	}
	conn, err := dialWSConn(ctx, u, cfg)
	if err != nil {
		return nil, err
	}
	br, err := wsHandshake(conn, u, extra)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &Conn{conn: conn, br: br}, nil
}

func dialWSConn(ctx context.Context, u *url.URL, cfg *tls.Config) (net.Conn, error) {
	var nd net.Dialer
	switch u.Scheme {
	case "ws", "http":
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "80")
		}
		return nd.DialContext(ctx, "tcp", host)
	case "wss", "https", "":
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "443")
		}
		tc := clientTLSConfig(cfg, u.Hostname())
		return (&tls.Dialer{NetDialer: &nd, Config: tc}).DialContext(ctx, "tcp", host)
	}
	return nil, fmt.Errorf("websocket: unsupported scheme %q", u.Scheme)
}

func clientTLSConfig(cfg *tls.Config, host string) *tls.Config {
	var tc *tls.Config
	if cfg != nil {
		tc = cfg.Clone()
	} else {
		tc = &tls.Config{}
	}
	if tc.ServerName == "" {
		tc.ServerName = host
	}
	if tc.MinVersion == 0 {
		tc.MinVersion = tls.VersionTLS13
	}
	return tc
}

func wsHandshake(conn net.Conn, u *url.URL, extra string) (*bufio.Reader, error) {
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)

	path := u.RequestURI()
	if path == "" {
		path = "/"
	}
	handshake := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n" + extra + "\r\n"
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	if _, err := conn.Write([]byte(handshake)); err != nil {
		return nil, err
	}

	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if !strings.Contains(statusLine, " 101 ") {
		he := &HandshakeError{Line: strings.TrimSpace(statusLine)}
		if f := strings.Fields(he.Line); len(f) >= 2 {
			he.Status, _ = strconv.Atoi(f[1])
		}
		return nil, he
	}
	gotAccept, err := readHandshakeAccept(br)
	if err != nil {
		return nil, err
	}
	if gotAccept != AcceptKey(key) {
		return nil, errors.New("websocket handshake: bad Sec-WebSocket-Accept")
	}
	_ = conn.SetDeadline(time.Time{})
	return br, nil
}

func readHandshakeAccept(br *bufio.Reader) (string, error) {
	gotAccept := ""
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return "", err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			return gotAccept, nil
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok &&
			strings.EqualFold(strings.TrimSpace(k), "Sec-WebSocket-Accept") {
			gotAccept = strings.TrimSpace(v)
		}
	}
}

func headerLines(hdr http.Header) (string, error) {
	var b strings.Builder
	for k, vs := range hdr {
		if !validHeaderName(k) || reservedHeaderName(k) {
			return "", fmt.Errorf("websocket: bad header name %q", k)
		}
		for _, v := range vs {
			if strings.ContainsAny(v, "\r\n") {
				return "", fmt.Errorf("websocket: bad value for header %q", k)
			}
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	return b.String(), nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

func reservedHeaderName(name string) bool {
	n := strings.ToLower(name)
	return n == "host" || n == "upgrade" || n == "connection" || strings.HasPrefix(n, "sec-websocket-")
}
