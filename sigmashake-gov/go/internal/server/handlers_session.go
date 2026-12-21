package server

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

func init() { AuthCaps = append(AuthCaps, "session1", "code1") }

const (
	sessionExchangePath = "/session/exchange"
	exchangeNextMax     = 2048
	exchangeBodyMax     = 4096
)

type sessionExchange struct {
	id    string
	next  string
	frame bool
}

func sanitizeExchangeNext(next string) string {
	if next == "" || len(next) > exchangeNextMax || next[0] != '/' ||
		strings.HasPrefix(next, "//") || strings.Contains(next, `\`) || strings.Contains(next, "://") {
		return "/"
	}
	for i := 0; i < len(next); i++ {
		if next[i] < 0x20 || next[i] == 0x7f {
			return "/"
		}
	}
	return next
}

func mayMintCode(id gateIdentity) bool {
	if id.session || id.legacyCookie {
		return false
	}
	switch id.p.Source {
	case principalSourceOwner, operators.SourceLocal, operators.SourceFleet:
		return id.p.Role != roleHook && id.p.Role != roleAttest
	}
	return false
}

func (r *Router) handleSessionCode(w http.ResponseWriter, req *http.Request) {
	id, ok := req.Context().Value(principalCtxKey{}).(gateIdentity)
	if !ok || gateSkippedAuth(req) || r.sessions == nil || r.ownerToken() == "" || !mayMintCode(id) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "An explicit owner or operator credential is required to mint a sign-in code."})
		return
	}
	var body struct {
		Next string `json:"next"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, req.Body, exchangeBodyMax))
	if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad request body"})
		return
	}
	next := sanitizeExchangeNext(body.Next)
	code, err := r.sessions.IssueCode(authCodeGrant{principal: id.p.ID, next: next})
	if errors.Is(err, ErrCodeStoreFull) {
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many sign-in codes are open. Wait and retry."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Could not make a sign-in code"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"code":       code,
		"expires_in": int(authCodeTTL / time.Second),
		"exchange":   sessionExchangePath + "?code=" + url.QueryEscape(code) + "&next=" + url.QueryEscape(next),
	})
}

const reauthTemplate = `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width, initial-scale=1">` +
	`<title>The dashboard session ended</title>` +
	`<meta name="ssg-reauth" content="1">` +
	`<meta name="referrer" content="no-referrer">` +
	`<meta name="color-scheme" content="dark">` +
	`<style nonce="{{NONCE}}">` +
	`*{box-sizing:border-box}` +
	`body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;` +
	`background:#121212;color:#d9d9d9;font:16px/1.5 "Noto Sans","Lato",-apple-system,BlinkMacSystemFont,"Segoe UI",system-ui,sans-serif}` +
	`main{width:100%;max-width:480px;background:#1a1a1a;border:1px solid #262626;border-radius:12px;padding:24px;box-shadow:0 8px 24px rgba(0,0,0,.48)}` +
	`h1{margin:0 0 8px;font-size:24px;line-height:1.25;color:#fff}` +
	`p{margin:0 0 12px}.muted{color:#9e9e9e;font-size:14px}` +
	`code{font-family:ui-monospace,"SF Mono","JetBrains Mono","Cascadia Mono",Menlo,Consolas,monospace;background:#0a0a0a;border-radius:4px;padding:1px 4px}` +
	`label{display:block;margin:16px 0 4px;font-size:14px;font-weight:700;color:#fff}` +
	`input[type=password]{width:100%;padding:8px 12px;font:inherit;color:#fff;background:#0a0a0a;border:1px solid #757575;border-radius:8px}` +
	`button{margin-top:12px;padding:8px 16px;font:inherit;font-weight:700;color:#000;background:#f00;border:1px solid #f00;border-radius:8px;cursor:pointer}` +
	`button:hover{background:#fff;border-color:#fff}` +
	`input:focus-visible,button:focus-visible{outline:2px solid #f00;outline-offset:2px}` +
	`.err{color:#fff;background:#262626;border-left:4px solid #f00;border-radius:4px;padding:8px 12px}` +
	`</style></head><body><main>` +
	`<h1>The dashboard session ended</h1>` +
	`<p>Enter the owner token to sign in again.</p>{{ERROR}}` +
	`<form method="post" action="` + sessionLoginPath + `">` +
	`<input type="hidden" name="next" value="{{NEXT}}">` +
	`<label for="ssg-owner-token">Owner token</label>` +
	`<input id="ssg-owner-token" type="password" name="token" autocomplete="off" spellcheck="false" required>` +
	`<button type="submit">Sign in</button></form>` +
	`<p class="muted">To get the token, run <code>ssg dashboard token</code> in a terminal on the machine that runs ssg. To open a signed-in tab, run <code>ssg dashboard open</code>.</p>` +
	`<p class="muted">SigmaShake Desktop reloads this page by itself.</p>` +
	`<p class="muted">{{LIMITS}} An in-place update of serve keeps it. A sign-in link works once and for 60 seconds.</p>` +
	`</main></body></html>`

const (
	reauthLimitsOn  = "A session ends after 30 minutes with no activity, after 12 hours, when the owner token is rotated, and when serve stops and starts again."
	reauthLimitsOff = "A session has no time limit. It ends when you sign out, when the owner token is rotated, when serve stops and starts again, and when more than 64 sessions are open."
)

func reauthPage(nonce string, expiry bool, next, errLine string) string {
	limits := reauthLimitsOff
	if expiry {
		limits = reauthLimitsOn
	}
	if errLine != "" {
		errLine = `<p class="err" role="alert">` + html.EscapeString(errLine) + `</p>`
	}
	return strings.NewReplacer(
		"{{NONCE}}", nonce, "{{ERROR}}", errLine, "{{NEXT}}", html.EscapeString(next), "{{LIMITS}}", limits,
	).Replace(reauthTemplate)
}

func (r *Router) writeReauthPage(w http.ResponseWriter, next, errLine string, dispatched bool) {
	nonce := phostNonce()
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	if dispatched {
		h.Set("X-CSP-Nonce", nonce)
	}
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(reauthPage(nonce, r.sessions != nil && r.sessions.expiry, reauthNext(next), errLine)))
}

const sessionReauthPath = "/session/reauth"

const sessionLoginPath = "/session/login"

func reauthNext(next string) string {
	next = sanitizeExchangeNext(next)
	if strings.HasPrefix(next, sessionReauthPath) {
		return "/"
	}
	return next
}

func (r *Router) handleSessionReauth(w http.ResponseWriter, req *http.Request) {
	owner := r.ownerAuthAt(r.now())
	live := !owner.enabled()
	if !live {
		if sess, _, ok := owner.session(req); ok {
			_, live = owner.sessionPrincipal(sess)
		}
	}
	next := req.URL.Query().Get("next")
	if !live {
		r.writeReauthPage(w, next, "", true)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Location", reauthNext(next))
	w.WriteHeader(http.StatusSeeOther)
}

func loginSameOrigin(req *http.Request) bool {
	origin := req.Header.Get("Origin")
	serve := origin != "" && (originIsServeHost(origin, req.Host) || originIsServeLoopbackAlias(origin, req.Host))
	switch req.Header.Get("Sec-Fetch-Site") {
	case "same-origin":
		return origin == "" || origin == "null" || serve
	case "":
		return serve
	}
	return false
}

func (r *Router) handleSessionLogin(w http.ResponseWriter, req *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	if r.sessions == nil || isRemoteListenerRequest(req) {
		http.Error(w, "404 — Not found", http.StatusNotFound)
		return
	}
	if !loginSameOrigin(req) {
		r.auditAuthFailure(req, authFailOrigin)
		http.Error(w, foreignOriginRefusal, http.StatusForbidden)
		return
	}
	req.Body = http.MaxBytesReader(w, req.Body, exchangeBodyMax)
	if err := req.ParseForm(); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "413 — Request too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "400 — Bad request body", http.StatusBadRequest)
		return
	}
	next := req.PostFormValue("next")
	owner := r.ownerAuthAt(r.now())
	if !owner.enabled() {
		h.Set("Location", reauthNext(next))
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	now := time.Now()
	if r.refuseLocked(w, req, sessionLoginPath, now) {
		return
	}
	token := req.PostFormValue("token")
	if token == "" {
		r.writeReauthPage(w, next, "Enter the owner token.", true)
		return
	}
	if owner.state.Match(token, owner.now) != tokenMatchCur {
		if r.authThrottle.fail(acceptPeerHost(req.RemoteAddr), hashCredentialSlots("login", token), now) {
			r.noteAuthLock()
		}
		r.auditAuthFailure(req, authFailBadLoginToken)
		r.writeReauthPage(w, next, "The owner token is not correct. Check it and try again.", true)
		return
	}
	cookieID, _, err := r.sessions.Create(authPrincipalOwner, authSessionKindCode, false)
	if err != nil {
		http.Error(w, "500 — Could not start a session", http.StatusInternalServerError)
		return
	}
	r.writeAuthAuditRow(req, authLoginOK)
	h.Add("Set-Cookie", sessionSetCookieFor(req, cookieID))
	h.Set("Location", reauthNext(next))
	w.WriteHeader(http.StatusSeeOther)
}

func (r *Router) exchangeGate(w http.ResponseWriter, req *http.Request, path string) (res authResult, handled, ok bool) {
	if r.sessions == nil || req.Method != http.MethodGet || path != sessionExchangePath {
		return authResult{}, false, false
	}
	query := req.URL.Query()
	code := query.Get("code")
	owner := r.ownerAuthAt(r.now())
	if code == "" || !owner.enabled() {
		return authResult{}, false, false
	}
	now := time.Now()
	if r.refuseLocked(w, req, path, now) {
		return authResult{}, true, false
	}
	grant, good := r.sessions.RedeemCode(code)
	var p principal
	if good {
		p, good = owner.sessionPrincipal(authSession{principal: grant.principal})
	}
	if !good {
		r.writeReauthPage(w, query.Get("next"), "", false)
		r.authThrottle.fail(acceptPeerHost(req.RemoteAddr), hashCredentialSlots("code", code), now)
		r.auditAuthFailure(req, authFailBadCode)
		return authResult{}, true, false
	}
	_, frame := legacyDocument(req)
	cookieID, sess, err := r.sessions.Create(grant.principal, authSessionKindCode, frame)
	if err != nil {
		writeAPIOrPlainError(w, path, http.StatusInternalServerError, "500 — Could not start a session")
		return authResult{}, true, false
	}
	next := grant.next
	if query.Has("next") {
		next = query.Get("next")
	}
	return authResult{
		authed: true, explicit: true, principal: p, credential: sess.csrf, session: true,
		exchange: &sessionExchange{id: cookieID, next: sanitizeExchangeNext(next), frame: frame},
	}, true, true
}

type noStoreWriter struct{ http.ResponseWriter }

func (n noStoreWriter) WriteHeader(code int) {
	n.Header().Set("Cache-Control", "no-store")
	n.ResponseWriter.WriteHeader(code)
}

func (r *Router) handleSessionExchange(w http.ResponseWriter, req *http.Request) {
	id, _ := req.Context().Value(principalCtxKey{}).(gateIdentity)
	ex := id.exchange
	if ex == nil {
		r.writeReauthPage(w, "", "", true)
		return
	}
	h := w.Header()
	h.Add("Set-Cookie", sessionSetCookieFor(req, ex.id))
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	if !ex.frame {
		h.Set("Location", ex.next)
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	r.handleSPA(noStoreWriter{w}, req)
}

func (r *Router) injectShellMetas(req *http.Request, shell string) string {
	shell = injectCSRFMeta(shell, r.shellCredential(req))
	id, _ := req.Context().Value(principalCtxKey{}).(gateIdentity)
	if id.exchange == nil || !id.exchange.frame {
		return shell
	}
	meta := `<meta name="ssg-path" content="` + html.EscapeString(id.exchange.next) + `">`
	if i := strings.Index(shell, "</head>"); i >= 0 {
		return shell[:i] + "    " + meta + "\n  " + shell[i:]
	}
	return meta + "\n" + shell
}
