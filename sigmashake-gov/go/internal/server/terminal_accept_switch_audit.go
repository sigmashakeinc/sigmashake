package server

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const (
	acceptScopeGlobal  = "global"
	acceptScopeSession = "session"
)

const acceptSwitchKind = "switch"

const maxSwitchUserAgent = 120

var acceptLogFn atomic.Pointer[func(string, ...any)]

func acceptLogf(format string, args ...any) {
	if f := acceptLogFn.Load(); f != nil {
		(*f)(format, args...)
		return
	}
	log.Printf(format, args...)
}

func setAcceptLogf(f func(string, ...any)) func() {
	prev := acceptLogFn.Swap(&f)
	return func() { acceptLogFn.Store(prev) }
}

var acceptSwitchMu sync.Mutex

type acceptSwitchRow struct {
	At         time.Time `json:"at"`
	SessionID  string    `json:"session_id,omitempty"`
	Kind       string    `json:"kind"`
	Scope      string    `json:"scope"`
	Old        any       `json:"old"`
	New        any       `json:"new"`
	RemoteAddr string    `json:"remote_addr"`
	UserAgent  string    `json:"user_agent,omitempty"`
}

func (r *Router) acceptSetEnabled(req *http.Request, v bool) error {
	acceptSwitchMu.Lock()
	defer acceptSwitchMu.Unlock()
	st := r.acceptEngine.Store()
	old := st.Enabled()
	if err := st.SetEnabled(v); err != nil {
		return err
	}
	if old != v {
		r.acceptSwitchAudit(req, acceptScopeGlobal, "", old, v)
	}
	return nil
}

func (r *Router) acceptSetMode(req *http.Request, id, mode string) error {
	acceptSwitchMu.Lock()
	defer acceptSwitchMu.Unlock()
	st := r.acceptEngine.Store()
	old := st.Mode(id)
	if err := st.SetMode(id, mode); err != nil {
		return err
	}
	if old != mode {
		r.acceptSwitchAudit(req, acceptScopeSession, id, old, mode)
	}
	return nil
}

func cutUserAgent(ua string) string {
	if len(ua) <= maxSwitchUserAgent {
		return ua
	}
	ua = ua[:maxSwitchUserAgent]
	for i := len(ua) - 1; i >= 0 && i >= len(ua)-utf8.UTFMax; i-- {
		if utf8.RuneStart(ua[i]) {
			if !utf8.FullRuneInString(ua[i:]) {
				ua = ua[:i]
			}
			break
		}
	}
	return ua
}

func (r *Router) acceptSwitchAudit(req *http.Request, scope, sessionID string, oldV, newV any) {
	if r.db == nil {
		return
	}
	now := time.Now()
	ua := cutUserAgent(req.UserAgent())
	input, _ := json.Marshal(acceptSwitchRow{
		At: now, SessionID: sessionID, Kind: acceptSwitchKind, Scope: scope,
		Old: oldV, New: newV, RemoteAddr: req.RemoteAddr, UserAgent: ua,
	})
	zero := int64(0)
	source := "daemon"
	client := "ssg-accept-switch"
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           acceptAuditTool,
		Input:          string(input),
		Decision:       "log",
		Timestamp:      now.Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if sessionID != "" {
		entry.SessionID = &sessionID
	}
	if host := acceptPeerHost(req.RemoteAddr); host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[terminal/accept] switch audit: scope=%s session=%q old=%v new=%v from=%s: write failed: %v",
			scope, sessionID, oldV, newV, req.RemoteAddr, err)
	}
}

func acceptPeerHost(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}
