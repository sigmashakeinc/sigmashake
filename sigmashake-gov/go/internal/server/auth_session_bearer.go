package server

import (
	"net/http"
	"strings"
)

func (o ownerAuth) bearerResult(sess authSession) (authResult, bool) {
	p, ok := o.sessionPrincipal(sess)
	if !ok {
		return authResult{}, false
	}
	return authResult{authed: true, explicit: true, principal: p, credential: sess.csrf, session: true}, true
}

func (o ownerAuth) frameBearer(value string) (authSession, bool) {
	if o.sessions == nil || !strings.HasPrefix(value, authSessionCSRFPref) {
		return authSession{}, false
	}
	sess, ok := o.sessions.LookupByCSRF(value)
	return sess, ok && sess.frame
}

func (o ownerAuth) cookieBearer(req *http.Request, value string) (authSession, bool) {
	if !strings.HasPrefix(value, authSessionCSRFPref) {
		return authSession{}, false
	}
	sess, _, ok := o.session(req)
	return sess, ok && constantTimeEquals(value, sess.csrf)
}

func (o ownerAuth) queryBearer(req *http.Request, value string) (authResult, bool) {
	sess, ok := o.cookieBearer(req, value)
	if !ok {
		sess, ok = o.frameBearer(value)
		if ok {
			o.touchFrameOnPresence(req, sess)
		}
	}
	if !ok {
		return authResult{}, false
	}
	return o.bearerResult(sess)
}

func (o ownerAuth) touchFrameOnPresence(req *http.Request, sess authSession) {
	if isPresenceRequest(req) {
		o.sessions.TouchByCSRF(sess.csrf)
	}
}

func (o ownerAuth) headerBearer(req *http.Request) (authResult, bool) {
	value := requestHeaderToken(req)
	if _, ok := o.cookieBearer(req, value); ok {
		return authResult{}, false
	}
	sess, ok := o.frameBearer(value)
	if !ok {
		return authResult{}, false
	}
	o.touchFrameOnPresence(req, sess)
	return o.bearerResult(sess)
}

func (o ownerAuth) frameBearerCSRF(req *http.Request) bool {
	_, ok := o.frameBearer(requestHeaderToken(req))
	return ok
}
