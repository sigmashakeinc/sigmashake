package server

import (
	"net/http"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/dashpop"
	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

type ownerAuth struct {
	state    *tokenState
	keys     pluginKeySet
	now      time.Time
	sessions *authSessionStore
	opStore  *operators.Store
	pop      *dashpop.Verifier
}

func (o ownerAuth) enabled() bool {
	return o.state != nil && o.state.cur != ""
}

func (o ownerAuth) match(candidate string) bool {
	return o.state.Match(candidate, o.now) != tokenMatchNone
}

func (o ownerAuth) pluginPrincipal(token string) browserPluginPrincipal {
	if p := browserPluginPrincipalFromToken(token, o.keys.Cur); p.ID != "" {
		return p
	}
	if o.keys.Prev != (browserPluginAuthKey{}) && o.now.Before(o.keys.PrevUntil) {
		return browserPluginPrincipalFromToken(token, o.keys.Prev)
	}
	return browserPluginPrincipal{}
}

type pluginKeyEntry struct {
	state *tokenState
	keys  pluginKeySet
}

func (r *Router) ownerState() *tokenState {
	if r.tokens == nil {
		return nil
	}
	return r.tokens.Load()
}

func (r *Router) ownerToken() string {
	if s := r.ownerState(); s != nil {
		return s.cur
	}
	return ""
}

func (r *Router) ownerMatch(candidate string, now time.Time) tokenMatch {
	return r.ownerState().Match(candidate, now)
}

func (r *Router) pluginKeys() pluginKeySet {
	return r.pluginKeysOf(r.ownerState())
}

func (r *Router) pluginKeysOf(st *tokenState) pluginKeySet {
	if st == nil {
		return pluginKeySet{}
	}
	if e := r.keyCache.Load(); e != nil && e.state == st {
		return e.keys
	}
	ks := st.PluginKeys()
	r.keyCache.Store(&pluginKeyEntry{state: st, keys: ks})
	return ks
}

func (r *Router) ownerAuthAt(now time.Time) ownerAuth {
	st := r.ownerState()
	return ownerAuth{state: st, keys: r.pluginKeysOf(st), now: now, sessions: r.sessions, opStore: r.opStore, pop: r.popVerifier()}
}

type operatorLookup func(token string) (operators.Operator, bool)

func credentialAuth(token string, o ownerAuth, ops operatorLookup) (authResult, bool) {
	if o.match(token) {
		return authResult{authed: true, explicit: true, principal: ownerPrincipal(), credential: token}, true
	}
	if plugin := o.pluginPrincipal(token); plugin.ID != "" {
		return authResult{authed: true, plugin: plugin, explicit: true, principal: pluginPrincipal(plugin), credential: token}, true
	}
	if ops == nil {
		return authResult{}, false
	}
	if op, ok := ops(token); ok {
		return authResult{authed: true, explicit: true, principal: operatorPrincipal(op), credential: token}, true
	}
	return authResult{}, false
}

type authStep func(r *http.Request, o ownerAuth, ops operatorLookup) (res authResult, done bool)

var authSteps = []authStep{authStepPoP, authStepHook, authStepExplicitQuery, authStepHeader, authStepSession, authStepCookie}

func authStepExplicitQuery(r *http.Request, o ownerAuth, ops operatorLookup) (authResult, bool) {
	tokenParam, present := explicitQueryToken(r)
	if !present {
		return authResult{}, false
	}
	if res, ok := o.queryBearer(r, tokenParam); ok {
		return res, true
	}
	res, _ := credentialAuth(tokenParam, o, ops)
	res.urlTokenAuth = res.authed && res.plugin.ID == ""
	return res, true
}

func authStepHeader(r *http.Request, o ownerAuth, ops operatorLookup) (authResult, bool) {
	if res, ok := o.headerBearer(r); ok {
		return res, true
	}
	return credentialAuth(requestHeaderToken(r), o, ops)
}

func authStepCookie(r *http.Request, o ownerAuth, ops operatorLookup) (authResult, bool) {
	c, err := r.Cookie("ssg_token")
	if err != nil {
		return authResult{}, true
	}
	if o.match(c.Value) {
		return authResult{authed: true, principal: ownerPrincipal(), credential: c.Value, legacyCookie: true}, true
	}
	if ops != nil {
		if op, ok := ops(c.Value); ok {
			return authResult{authed: true, principal: operatorPrincipal(op), credential: c.Value, legacyCookie: true}, true
		}
	}
	return authResult{}, true
}

func checkRequestAuth(r *http.Request, o ownerAuth, ops operatorLookup) authResult {
	if !o.enabled() {
		return authResult{authed: true, explicit: true, principal: ownerPrincipal()}
	}
	for _, step := range authSteps {
		if res, done := step(r, o, ops); done {
			return res
		}
	}
	return authResult{}
}

func requestPluginPrincipal(r *http.Request, o ownerAuth) browserPluginPrincipal {
	if tokenParam, present := explicitQueryToken(r); present {
		return o.pluginPrincipal(tokenParam)
	}
	return o.pluginPrincipal(requestHeaderToken(r))
}

func checkRequestCSRF(r *http.Request, o ownerAuth, ops operatorLookup) bool {
	if !o.enabled() {
		return true
	}
	if _, ok := credentialAuth(requestHeaderToken(r), o, ops); ok {
		return true
	}
	if o.hookMatch(r.Header.Get(hookKeyHeader)) {
		return true
	}
	return sessionCSRFOK(r, o) || o.frameBearerCSRF(r)
}
