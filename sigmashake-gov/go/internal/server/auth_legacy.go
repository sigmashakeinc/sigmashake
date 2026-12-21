package server

import (
	"net/http"
	"net/url"
	"strings"
)

const authLegacyTokenClearCookie = "ssg_token=; Path=/; HttpOnly; SameSite=Lax; Max-Age=0"

func authSessionSetCookie(id string) string {
	return authSessionCookie + "=" + id + "; Path=/; HttpOnly; SameSite=Lax"
}

func cookieForRequest(req *http.Request, value string) string {
	if req != nil && req.TLS != nil {
		return value + "; Secure"
	}
	return value
}

func sessionSetCookieFor(req *http.Request, id string) string {
	return cookieForRequest(req, authSessionSetCookie(id))
}

func legacyDocument(req *http.Request) (document, frame bool) {
	if req.Method != http.MethodGet || strings.HasPrefix(req.URL.Path, "/api/") {
		return false, false
	}
	switch req.Header.Get("Sec-Fetch-Dest") {
	case "document":
		return true, false
	case "iframe", "frame":
		return true, true
	case "":
		return strings.Contains(strings.ToLower(req.Header.Get("Accept")), "text/html"), false
	}
	return false, false
}

func urlWithoutToken(req *http.Request) string {
	loc := "/" + strings.TrimLeft(req.URL.EscapedPath(), `/\`)
	var keep []string
	for raw := req.URL.RawQuery; raw != ""; {
		var pair string
		pair, raw, _ = strings.Cut(raw, "&")
		rawKey, _, _ := strings.Cut(pair, "=")
		if key, err := url.QueryUnescape(rawKey); err == nil && key == "token" {
			continue
		}
		if pair != "" {
			keep = append(keep, pair)
		}
	}
	if len(keep) > 0 {
		loc += "?" + strings.Join(keep, "&")
	}
	return loc
}

func (r *Router) legacySession(req *http.Request, owner ownerAuth, principalID string, frame bool) (string, authSession, error) {
	if sess, _, ok := owner.session(req); ok && sess.principal == principalID {
		if _, live := owner.sessionPrincipal(sess); live {
			return "", sess, nil
		}
	}
	return r.sessions.Create(principalID, authSessionKindLegacy, frame)
}

func (r *Router) legacyUpgrade(w http.ResponseWriter, req *http.Request, auth authResult, owner ownerAuth) (authResult, bool) {
	if r.sessions == nil || !auth.authed || !(auth.urlTokenAuth || auth.legacyCookie) {
		return auth, true
	}
	document, frame := legacyDocument(req)
	if !document {
		return auth, true
	}
	id, sess, err := r.legacySession(req, owner, auth.principal.ID, frame)
	if err != nil {
		writeAPIOrPlainError(w, req.URL.Path, http.StatusInternalServerError, "500 — Could not start a session")
		return auth, false
	}
	h := w.Header()
	if id != "" {
		h.Add("Set-Cookie", sessionSetCookieFor(req, id))
	}
	if _, err := req.Cookie("ssg_token"); err == nil {
		h.Add("Set-Cookie", cookieForRequest(req, authLegacyTokenClearCookie))
	}
	if auth.urlTokenAuth && !frame {
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Location", urlWithoutToken(req))
		w.WriteHeader(http.StatusSeeOther)
		return auth, false
	}
	return authResult{authed: true, explicit: true, principal: auth.principal, credential: sess.csrf, session: true}, true
}
