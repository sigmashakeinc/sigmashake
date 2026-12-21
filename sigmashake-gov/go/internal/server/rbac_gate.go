package server

import (
	"net/http"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

const (
	rbacAllow = "allow"
	rbacDeny  = "deny"
)

type rbacDecision struct {
	TS          int64
	PrincipalID string
	Role        string
	Method      string
	Pattern     string
	Class       routeClass
	Decision    string
	Remote      string
}

var rbacAuditedClasses = map[routeClass]bool{
	classApprove:       true,
	classRulesWrite:    true,
	classConfigAdmin:   true,
	classExec:          true,
	classOperatorAdmin: true,
}

func (r *Router) lookupOperator(token string) (operators.Operator, bool) {
	if r.opStore == nil {
		return operators.Operator{}, false
	}
	return r.opStore.Lookup(token, r.now())
}

func (r *Router) now() time.Time {
	if r.opClock != nil {
		return r.opClock()
	}
	return time.Now()
}

func (r *Router) routePattern(req *http.Request) string {
	_, pattern := r.mux.Handler(req)
	return pattern
}

func (r *Router) anonymousAuth() authResult {
	auth := authResult{authed: true, explicit: true}
	if r.ownerToken() == "" {
		auth.principal = ownerPrincipal()
	}
	return auth
}

func (r *Router) roleGate(w http.ResponseWriter, req *http.Request, p principal, public bool) bool {
	if public || r.rbacOff || (p.Role == roleOwner && r.rbacAudit == nil) {
		return true
	}
	pattern := r.routePattern(req)
	class := requiredClass(pattern)
	allowed := roleAllows(p.Role, class)
	r.auditRole(req, p, pattern, class, allowed)
	if allowed {
		return true
	}
	noteTerminalWSReason(req, "role_denied")
	d := &r.authFlood
	r.announceFlood(d.noteDeny(d.now(), acceptPeerHost(req.RemoteAddr), p.ID))
	writeJSON(w, http.StatusForbidden, map[string]any{
		"ok":       false,
		"error":    "role_denied",
		"role":     p.Role,
		"required": string(class),
	})
	return false
}

func (r *Router) admitRequest(w http.ResponseWriter, req *http.Request, auth authResult, public bool) (*http.Request, bool) {
	if auth.principal.Role == roleAttest {
		return r.attestAdmit(w, req, auth)
	}
	if auth.principal.Role == roleHook {
		return r.hookAdmit(w, req, auth)
	}
	req, bridged, ok := r.bridgeGate(w, req, auth, public)
	if !ok || (!bridged && !r.roleGate(w, req, auth.principal, public)) {
		return req, false
	}
	path := req.URL.Path
	if auth.plugin.ID != "" && !browserPluginCanAccess(auth.plugin, req.Method, path) {
		noteTerminalWSReason(req, "plugin_capability_denied")
		writeAPIPluginCapabilityDenied(w, path, "403 — Plugin capability denied", auth.plugin.Scope)
		return req, false
	}
	return req, true
}

func (r *Router) auditRole(req *http.Request, p principal, pattern string, class routeClass, allowed bool) {
	if r.rbacAudit == nil || (allowed && !rbacAuditedClasses[class]) {
		return
	}
	if allowed && class == classExec && p.Role == roleOwner {
		return
	}
	decision := rbacDeny
	if allowed {
		decision = rbacAllow
	}
	r.rbacAudit(rbacDecision{
		TS:          r.now().UnixMilli(),
		PrincipalID: p.ID,
		Role:        p.Role,
		Method:      req.Method,
		Pattern:     pattern,
		Class:       class,
		Decision:    decision,
		Remote:      req.RemoteAddr,
	})
}
