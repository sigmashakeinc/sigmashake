package server

import (
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

const authSessionCookie = "ssg_session"

const authSessionClearCookie = authSessionCookie + "=; Path=/; HttpOnly; SameSite=Lax; Max-Age=0"

func (r *Router) initSessions() {
	store := newAuthSessionStore()
	r.sessions = store
	if r.tokens == nil {
		return
	}
	seen := r.tokens.SessionsEpoch()
	lastCur := ""
	if st := r.tokens.Load(); st != nil {
		lastCur = st.cur
	}
	r.tokens.OnChange(func(ev ChangeEvent) {
		rotated := ev.State != nil && ev.State.cur != lastCur
		if ev.State != nil {
			lastCur = ev.State.cur
		}
		if ev.SessionsEpoch > seen || (rotated && !store.expiry) {
			seen = ev.SessionsEpoch
			store.RevokeAll()
		}
	})
}

func (r *Router) registerSessionRoutes() {
	r.mux.HandleFunc("POST /api/session/logout", r.handleSessionLogout)
	r.mux.HandleFunc("POST /api/session/code", r.handleSessionCode)
	r.mux.HandleFunc("GET /session/exchange", r.handleSessionExchange)
	r.mux.HandleFunc("GET /session/reauth", r.handleSessionReauth)
	r.mux.HandleFunc("POST "+sessionLoginPath, r.handleSessionLogin)
	r.mux.HandleFunc("POST /api/dashboard/rotate", r.handleDashboardRotate)
}

func (r *Router) handleSessionLogout(w http.ResponseWriter, req *http.Request) {
	if id := sessionCookieID(req); id != "" && r.sessions != nil {
		r.sessions.Revoke(id)
	}
	w.Header().Add("Set-Cookie", cookieForRequest(req, authSessionClearCookie))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func sessionCookieID(req *http.Request) string {
	c, err := req.Cookie(authSessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func (o ownerAuth) session(req *http.Request) (authSession, string, bool) {
	if o.sessions == nil {
		return authSession{}, "", false
	}
	id := sessionCookieID(req)
	if id == "" {
		return authSession{}, "", false
	}
	sess, ok := o.sessions.Lookup(id)
	return sess, id, ok
}

func (o ownerAuth) sessionPrincipal(sess authSession) (principal, bool) {
	if sess.principal == authPrincipalOwner {
		return ownerPrincipal(), true
	}
	var op operators.Operator
	active := false
	if o.opStore != nil {
		op, active = o.opStore.Active(sess.principal, o.now)
	}
	if !active {
		o.sessions.RevokeOperator(sess.principal)
		return principal{}, false
	}
	return operatorPrincipal(op), true
}

func isPresenceRequest(req *http.Request) bool {
	if req.Header.Get(presenceHeader) == "1" {
		return true
	}
	return req.Method == http.MethodGet &&
		req.Header.Get("Sec-Fetch-Mode") == "navigate" &&
		req.Header.Get("Sec-Fetch-Dest") == "document"
}

func authStepSession(req *http.Request, o ownerAuth, _ operatorLookup) (authResult, bool) {
	sess, id, ok := o.session(req)
	if !ok {
		return authResult{}, false
	}
	p, ok := o.sessionPrincipal(sess)
	if !ok {
		return authResult{}, false
	}
	if sess.restored && staleSessionBearer(req, sess) {
		return authResult{}, false
	}
	if isPresenceRequest(req) {
		o.sessions.Touch(id)
	}
	return authResult{
		authed:     true,
		explicit:   constantTimeEquals(requestHeaderToken(req), sess.csrf),
		principal:  p,
		credential: sess.csrf,
		session:    true,
	}, true
}

func staleSessionBearer(req *http.Request, sess authSession) bool {
	h := requestHeaderToken(req)
	return strings.HasPrefix(h, authSessionCSRFPref) && !constantTimeEquals(h, sess.csrf)
}

func sessionCSRFOK(req *http.Request, o ownerAuth) bool {
	sess, _, ok := o.session(req)
	return ok && constantTimeEquals(requestHeaderToken(req), sess.csrf)
}

func (r *Router) liveSessionCurrent(id gateIdentity) bool {
	if r.sessions == nil {
		return false
	}
	sess, ok := r.sessions.LookupByCSRF(id.credential)
	if !ok {
		return false
	}
	p, ok := r.ownerAuthAt(r.now()).sessionPrincipal(sess)
	return ok && p.ID == id.p.ID && p.Role == id.p.Role
}
