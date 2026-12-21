package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

const (
	hookKeyLabel        = "ssg-hook-key-v1"
	hookKeyHeader       = "X-SSG-Hook-Key"
	roleHook            = "hook"
	principalSourceHook = "hook"
)

var hookKeyRoutes = map[string]bool{
	"POST /api/notify-eval":           true,
	"POST /api/notify-tool-complete":  true,
	"POST /api/pending":               true,
	"GET /api/pending/{id}/wait":      true,
	"POST /api/terminal/claude-state": true,
}

func deriveHookKey(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte(hookKeyLabel))
	return hex.EncodeToString(mac.Sum(nil))
}

func hookPrincipal() principal {
	return principal{ID: roleHook, Name: roleHook, Role: roleHook, Source: principalSourceHook}
}

func (o ownerAuth) hookMatch(candidate string) bool {
	if candidate == "" || o.state == nil || o.state.cur == "" {
		return false
	}
	curOK := constantTimeEquals(candidate, deriveHookKey(o.state.cur))
	prevOK := false
	if o.state.prev != "" && o.now.Before(o.state.prevUntil) {
		prevOK = constantTimeEquals(candidate, deriveHookKey(o.state.prev))
	}
	return curOK || prevOK
}

func authStepHook(req *http.Request, o ownerAuth, _ operatorLookup) (authResult, bool) {
	key := req.Header.Get(hookKeyHeader)
	if key == "" {
		return authResult{}, false
	}
	if !o.hookMatch(key) {
		return authResult{}, true
	}
	return authResult{authed: true, explicit: true, principal: hookPrincipal()}, true
}

func (r *Router) hookAdmit(w http.ResponseWriter, req *http.Request, auth authResult) (*http.Request, bool) {
	pattern := r.routePattern(req)
	if hookKeyRoutes[pattern] && strings.HasPrefix(pattern, req.Method+" ") {
		return req, true
	}
	r.auditRole(req, auth.principal, pattern, requiredClass(pattern), false)
	noteTerminalWSReason(req, "hook_key_route_denied")
	writeJSON(w, http.StatusForbidden, map[string]any{
		"ok":    false,
		"error": "hook_key_route_denied",
	})
	return req, false
}
