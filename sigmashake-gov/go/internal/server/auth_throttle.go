package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/dashpop"
)

const (
	authThrottleMaxBad   = 10
	authThrottleWindow   = time.Minute
	authThrottleLock     = time.Minute
	authThrottleMaxPeers = 256
)

const authFailThrottled = "throttled"

type authThrottlePeer struct {
	start       time.Time
	seen        map[string]struct{}
	lockedUntil time.Time
}

type authThrottle struct {
	mu    sync.Mutex
	peers map[string]*authThrottlePeer
}

func (t *authThrottle) locked(peer string, now time.Time) (time.Duration, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.peers[peer]
	if p == nil || !now.Before(p.lockedUntil) {
		return 0, false
	}
	return p.lockedUntil.Sub(now), true
}

func (t *authThrottle) makeRoom(now time.Time) bool {
	if len(t.peers) < authThrottleMaxPeers {
		return true
	}
	for k, q := range t.peers {
		if !now.Before(q.lockedUntil) {
			delete(t.peers, k)
		}
	}
	return len(t.peers) < authThrottleMaxPeers
}

func (t *authThrottle) fail(peer, fingerprint string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.peers == nil {
		t.peers = map[string]*authThrottlePeer{}
	}
	if t.peers[peer] == nil && !t.makeRoom(now) {
		return false
	}
	p := t.peers[peer]
	if p == nil {
		p = &authThrottlePeer{}
		t.peers[peer] = p
	}
	if p.seen == nil || now.Sub(p.start) >= authThrottleWindow {
		p.start = now
		p.seen = map[string]struct{}{}
	}
	p.seen[fingerprint] = struct{}{}
	if len(p.seen) >= authThrottleMaxBad {
		p.lockedUntil = now.Add(authThrottleLock)
		p.seen = map[string]struct{}{}
		return true
	}
	return false
}

func presentedCredential(req *http.Request) string {
	query, _ := explicitQueryToken(req)
	header := requestHeaderToken(req)
	cookie := ""
	if c, err := req.Cookie("ssg_token"); err == nil {
		cookie = c.Value
	}
	pop := req.Header.Get(dashpop.HeaderName)
	hook := req.Header.Get(hookKeyHeader)
	if query == "" && header == "" && cookie == "" && pop == "" && hook == "" {
		return ""
	}
	if hook != "" {
		return hashCredentialSlots(query, header, cookie, pop, hook)
	}
	if pop != "" {
		return hashCredentialSlots(query, header, cookie, pop)
	}
	return hashCredentialSlots(query, header, cookie)
}

func remotePresentedCredential(req *http.Request) string {
	header := req.Header.Get("X-SigmaShake-Token")
	if header == "" {
		return ""
	}
	return hashCredentialSlots("", header, "")
}

func hashCredentialSlots(slots ...string) string {
	h := sha256.New()
	for _, s := range slots {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (r *Router) refuseThrottled(w http.ResponseWriter, req *http.Request, path string, now time.Time) bool {
	if presentedCredential(req) == "" {
		return false
	}
	return r.refuseLocked(w, req, path, now)
}

func (r *Router) refuseLocked(w http.ResponseWriter, req *http.Request, path string, now time.Time) bool {
	wait, locked := r.authThrottle.locked(acceptPeerHost(req.RemoteAddr), now)
	if !locked {
		return false
	}
	secs := int(wait/time.Second) + 1
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeAPIOrPlainError(w, path, http.StatusTooManyRequests, "429 — Too many wrong credentials from this address. Wait and retry.")
	r.auditAuthFailure(req, authFailThrottled)
	return true
}

func (r *Router) noteBadCredential(req *http.Request, now time.Time) {
	fp := presentedCredential(req)
	if fp == "" {
		return
	}
	if r.authThrottle.fail(acceptPeerHost(req.RemoteAddr), fp, now) {
		r.noteAuthLock()
	}
}

func (r *Router) remoteAuthGate(w http.ResponseWriter, req *http.Request, now time.Time) bool {
	fp := remotePresentedCredential(req)
	if fp != "" && r.refuseLocked(w, req, req.URL.Path, now) {
		return false
	}
	if remoteTokenOK(req) {
		return true
	}
	if fp != "" {
		if r.authThrottle.fail(acceptPeerHost(req.RemoteAddr), fp, now) {
			r.noteAuthLock()
		}
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
	r.auditAuthFailure(req, authFailUnauthenticated)
	return false
}
