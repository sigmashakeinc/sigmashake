package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const (
	authAuditTool        = "ssg.auth"
	authFailAuditWindow  = time.Minute
	authFailAuditMaxKeys = 256
	maxAuthAuditUA       = 200
)

const (
	authFailUnauthenticated = "unauthenticated"
	authFailNeedsExplicit   = "explicit_credential_required"
	authFailCSRF            = "csrf"
	authFailBadCode         = "bad_code"
	authFailBadLoginToken   = "bad_login_token"
	authLoginOK             = "login_ok"
)

type authFailLimiter struct {
	mu    sync.Mutex
	last  map[string]time.Time
	count map[string]int
}

func (l *authFailLimiter) allow(key string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil || len(l.last) >= authFailAuditMaxKeys {
		l.last = map[string]time.Time{}
		l.count = map[string]int{}
	}
	l.count[key]++
	if t, ok := l.last[key]; ok && now.Sub(t) < authFailAuditWindow {
		return false, 0
	}
	n := l.count[key]
	l.last[key] = now
	l.count[key] = 0
	return true, n
}

type authFailRow struct {
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	RemoteAddr string    `json:"remote_addr"`
	UserAgent  string    `json:"user_agent,omitempty"`
	Requests   int       `json:"requests"`
}

func (r *Router) auditAuthFailure(req *http.Request, kind string) {
	r.noteAuthRefusal(req, kind)
	r.writeAuthAuditRow(req, kind)
}

func (r *Router) writeAuthAuditRow(req *http.Request, kind string) {
	if r.db == nil {
		return
	}
	now := time.Now()
	host := acceptPeerHost(req.RemoteAddr)
	ok, n := r.authFail.allow(kind+"|"+host, now)
	if !ok {
		return
	}
	ua := req.UserAgent()
	if len(ua) > maxAuthAuditUA {
		ua = ua[:maxAuthAuditUA]
	}
	input, _ := json.Marshal(authFailRow{
		At: now, Kind: kind, Method: req.Method, Path: redactCapPath(req.URL.Path),
		RemoteAddr: req.RemoteAddr, UserAgent: ua, Requests: n,
	})
	zero := int64(0)
	source, client := "daemon", "ssg-auth"
	entry := db.AuditEntry{
		ID: randomUUID(), Tool: authAuditTool, Input: string(input), Decision: "log",
		Timestamp: now.Unix(), DurationNS: &zero, RulesEvaluated: &zero,
		Source: &source, Client: &client,
	}
	if host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[auth] audit row for a refused request failed: kind=%s from=%s: %v", kind, req.RemoteAddr, err)
	}
}
