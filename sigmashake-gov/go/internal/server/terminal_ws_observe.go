package server

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	terminalConnectPath    = "/api/terminal/connect"
	terminalWSRejectBurst  = 5
	terminalWSRejectWindow = 10 * time.Second
)

var terminalWSRejectNow = time.Now

var terminalWSRejectLog = func(line string) { log.Print(line) }

type terminalWSRejectLimiter struct {
	mu      sync.Mutex
	buckets map[string]*terminalWSRejectBucket
}

type terminalWSRejectBucket struct {
	start      time.Time
	n          int
	suppressed int
}

var terminalWSRejects terminalWSRejectLimiter

func (l *terminalWSRejectLimiter) allow(reason string, now time.Time) (ok bool, held int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = make(map[string]*terminalWSRejectBucket)
	}
	b := l.buckets[reason]
	if b == nil {
		b = &terminalWSRejectBucket{}
		l.buckets[reason] = b
	}
	if b.start.IsZero() || now.Sub(b.start) >= terminalWSRejectWindow {
		held = b.suppressed
		b.start, b.n, b.suppressed = now, 0, 0
	}
	if b.n >= terminalWSRejectBurst {
		b.suppressed++
		return false, 0
	}
	b.n++
	return true, held
}

func safeTerminalSessionID(id string) string {
	var sb strings.Builder
	for _, c := range id {
		if sb.Len() >= 8 {
			break
		}
		if terminalSessionIDSafeChar(c) {
			sb.WriteRune(c)
		}
	}
	if sb.Len() == 0 {
		return "-"
	}
	return sb.String()
}

func terminalSessionIDSafeChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

func logTerminalWSReject(reason, sessionID string, status int) {
	ok, held := terminalWSRejects.allow(reason, terminalWSRejectNow())
	if !ok {
		return
	}
	line := fmt.Sprintf("[terminal/ws-reject] reason=%s status=%d session=%s", reason, status, safeTerminalSessionID(sessionID))
	if held > 0 {
		line += fmt.Sprintf(" suppressed=%d", held)
	}
	terminalWSRejectLog(line)
}

type terminalWSObs struct {
	reason   string
	id       string
	status   int
	hijacked bool
	logged   bool
}

type terminalWSObsKey struct{}

func terminalWSObsFrom(req *http.Request) *terminalWSObs {
	obs, _ := req.Context().Value(terminalWSObsKey{}).(*terminalWSObs)
	return obs
}

func noteTerminalWSReason(req *http.Request, reason string) {
	if obs := terminalWSObsFrom(req); obs != nil && obs.reason == "" {
		obs.reason = reason
	}
}

func rejectTerminalWS(req *http.Request, reason, sessionID string, status int) {
	logTerminalWSReject(reason, sessionID, status)
	if obs := terminalWSObsFrom(req); obs != nil {
		obs.logged = true
	}
}

func terminalWSUpgradeRequest(req *http.Request) bool {
	return req.URL != nil && req.URL.Path == terminalConnectPath &&
		strings.EqualFold(req.Header.Get("Upgrade"), "websocket")
}

type terminalWSObsWriter struct {
	http.ResponseWriter
	obs *terminalWSObs
}

func (w *terminalWSObsWriter) WriteHeader(code int) {
	if w.obs.status == 0 {
		w.obs.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *terminalWSObsWriter) Write(b []byte) (int, error) {
	if w.obs.status == 0 {
		w.obs.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *terminalWSObsWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	conn, brw, err := hj.Hijack()
	if err == nil {
		w.obs.hijacked = true
	}
	return conn, brw, err
}

func (w *terminalWSObsWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *terminalWSObsWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

var terminalWSObsNoop = func() {}

func observeTerminalWS(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request, func()) {
	if !terminalWSUpgradeRequest(req) {
		return w, req, terminalWSObsNoop
	}
	obs := &terminalWSObs{id: req.URL.Query().Get("id")}
	req = req.WithContext(context.WithValue(req.Context(), terminalWSObsKey{}, obs))
	return &terminalWSObsWriter{ResponseWriter: w, obs: obs}, req, func() {
		if obs.logged || obs.hijacked || obs.status < 400 {
			return
		}
		reason := obs.reason
		if reason == "" {
			switch obs.status {
			case http.StatusUnauthorized:
				reason = "auth"
			case http.StatusForbidden:
				reason = "forbidden"
			case http.StatusNotFound:
				reason = "not_found"
			case http.StatusBadRequest:
				reason = "bad_request"
			default:
				reason = fmt.Sprintf("http_%d", obs.status)
			}
		}
		logTerminalWSReject(reason, obs.id, obs.status)
	}
}
