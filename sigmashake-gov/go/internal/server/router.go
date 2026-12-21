package server

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/anomalies"
	"github.com/sigmashakeinc/ssg-go/internal/configguard"
	"github.com/sigmashakeinc/ssg-go/internal/dashpop"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/diskauto"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
	"github.com/sigmashakeinc/ssg-go/internal/operators"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/transcriptscan"
)

const (
	editorCORSAllowHeaders = "X-SigmaShake-Token, X-SigmaShake-Channel, Authorization, Content-Type, Accept, " + presenceHeader
	editorCORSAllowMethods = "GET, POST, DELETE, OPTIONS"

	inlineThemeBootScriptHash = "sha256-Ps/uoZsqi7XDkHY2tQioFLnLSBhq1Bz5XyepZkxFolQ="
)

type Router struct {
	pluginSeed <-chan struct{}

	hpCache hpSnapCache

	tokLife *tokenomicsLife

	hpMemo hpAuditMemo

	privateRouterState

	sfpSnap  routeSnapCache
	sfpBuild func(r *Router, ctx context.Context) sfpSnapshot

	auditSnap auditSnapCache

	anomalySampler *anomalies.Sampler

	inboxAuto *ruleInboxAutoRunner

	slackWaitBudget time.Duration

	guardModeMu   sync.Mutex
	guardModeErrs map[configguard.Domain]string

	tokens   *tokenHolder
	keyCache atomic.Pointer[pluginKeyEntry]
	sessions *authSessionStore
	tokenRot *tokenRotator
	popOnce  sync.Once
	popV     *dashpop.Verifier

	opStore    *operators.Store
	opClock    func() time.Time
	attest     attestState
	rbacAudit  func(rbacDecision)
	rbacSink   *rbacAuditSink
	rbacOff    bool
	live       liveWatch
	liveTick   func() (<-chan time.Time, func())
	hub        *SSEHub
	version    string
	commit     string
	commitUnix int64
	mux        *http.ServeMux
	instance   string

	db *db.DB

	configGuard      *configguard.Watcher
	memoryGuard      *configguard.Watcher
	rulesFSWatcher   *rulesFSWatcher
	rulesFSWatcherMu sync.Mutex
	store            *Store

	evalOnce      sync.Once
	goEvalAdapter *goengine.GoEvalAdapter

	updateCheckMu        sync.Mutex
	updateCheckLatest    string
	updateCheckCheckedAt time.Time
	updateCheckInflight  atomic.Bool

	termHub *terminal.Hub

	termMem termMemCache

	acceptEngine *accept.Engine

	diskCleanup *diskauto.Scheduler

	decisionsGates decisionsGateMemo

	netAllow atomic.Pointer[netallow.Store]

	scan      scanState
	scanRoots func() []transcriptscan.Root
	push      pushHolder

	chatbridge *chatbridgeManager

	shutdownMu          sync.Mutex
	shutdownClaimed     bool
	shutdownOperationID string
	shutdownFn          func()

	reexecMu          sync.Mutex
	reexecClaimed     bool
	reexecOperationID string
	reexecFn          func(binaryPath string)

	serveBootID string

	approvers approverPresence

	healthSnap healthSnapshot

	termWS terminalWSRegistry

	reattach *reattachLedger

	gateFeedOnce sync.Once
	gateFeedVal  *gateStateFeed

	emergencyOnce sync.Once
	emergencyVal  *emergencyRuntime

	perf perfState

	authFail authFailLimiter

	authThrottle authThrottle

	authFlood authFloodDetector
}

var newTerminalHubFn = func() *terminal.Hub { return terminal.NewHubWithStore("") }

func newRouter(token, version string, hub *SSEHub) *Router {
	BootMark("new-prelude")
	wsrunSetKnownToken(token)
	tokens := newTokenHolder()
	tokens.Swap(tokenState{cur: token, source: tokenSourceFile}, 0)
	primeAuthOffPluginKey(token == "")
	r := &Router{
		tokens:  tokens,
		hub:     hub,
		version: version,
		store:   newStore(),
		termHub: newTerminalHubFn(),
	}
	BootMark("router-hub")
	r.initSessions()
	r.mux = http.NewServeMux()
	r.registerRoutes()
	r.registerPluginIntrospect()
	r.registerSessionRoutes()
	BootMark("router-routes")
	return r
}

func (r *Router) lazyGoAdapter() *goengine.GoEvalAdapter {
	r.evalOnce.Do(func() {
		r.goEvalAdapter = goengine.NewConfiguredGoEvalAdapter()
	})
	return r.goEvalAdapter
}

func (r *Router) shutdownEvalClient() {}

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w, req, endObserve := observeTerminalWS(w, req)
	defer endObserve()
	if !r.waitPluginSeed(w, req) {
		return
	}
	origin := req.Header.Get("Origin")
	trustedEditor := isTrustedEditorRequest(req)

	applyResponseCORS(w.Header(), origin, trustedEditor)

	opaquePlugin, ok := r.serveHTTPPrelude(w, req, origin, trustedEditor)
	if !ok {
		return
	}

	path := req.URL.Path
	isPublicProbe := isPublicProbeRequest(req, path)

	auth, ok := r.serveHTTPAuthGate(w, req, path, isPublicProbe, opaquePlugin)
	if !ok {
		return
	}
	req, ok = r.serveHTTPAdmit(w, req, auth, opaquePlugin, isPublicProbe)
	if !ok {
		return
	}
	req, endLive := r.watchLive(req, auth)
	defer endLive()
	r.serveHTTPDispatch(w, req, path, trustedEditor, origin)
}

func (r *Router) serveHTTPPrelude(w http.ResponseWriter, req *http.Request, origin string, trustedEditor bool) (browserPluginPrincipal, bool) {
	if !isAllowedHost(req) {
		noteTerminalWSReason(req, "host_not_allowed")
		http.Error(w, "403 — Host not allowed", http.StatusForbidden)
		return browserPluginPrincipal{}, false
	}

	if maybeRedirectLocalhostToLoopback(w, req) {
		return browserPluginPrincipal{}, false
	}

	if writeCORSPreflight(w, req, origin, trustedEditor) {
		return browserPluginPrincipal{}, false
	}

	return r.serveHTTPOpaquePlugin(w, req, origin)
}

func (r *Router) serveHTTPOpaquePlugin(w http.ResponseWriter, req *http.Request, origin string) (browserPluginPrincipal, bool) {
	opaquePlugin := browserPluginPrincipal{}
	path := req.URL.Path
	if origin != "null" || !strings.HasPrefix(path, "/api/") || isTerminalPreviewCapRequest(req, path) {
		return opaquePlugin, true
	}
	explicitToken, tokenPresent := explicitQueryToken(req)
	if !tokenPresent {
		explicitToken = requestHeaderToken(req)
	}
	opaquePlugin = r.ownerAuthAt(r.now()).pluginPrincipal(explicitToken)
	if opaquePlugin.ID == "" {
		noteTerminalWSReason(req, "origin_needs_scoped_token")
		writeAPIOrPlainError(w, path, http.StatusForbidden, "403 — Opaque plugin origin requires a scoped credential")
		return opaquePlugin, false
	}
	return opaquePlugin, true
}

func isPublicProbeRequest(req *http.Request, path string) bool {
	if req.Method == http.MethodPost {
		return path == sessionLoginPath
	}
	return isTerminalPreviewCapRequest(req, path) || req.Method == http.MethodGet &&
		(path == "/healthz" || path == "/readyz" || path == "/api/health" || path == sessionReauthPath || isPluginStaticAssetRequest(req))
}

func (r *Router) serveHTTPAuthGate(w http.ResponseWriter, req *http.Request, path string, isPublicProbe bool, opaquePlugin browserPluginPrincipal) (authResult, bool) {
	if r.refuseAuthOff(w, isPublicProbe) {
		return authResult{}, false
	}

	if res, handled, ok := r.attestGate(w, req, path); handled {
		return res, ok
	}

	if res, handled, ok := r.exchangeGate(w, req, path); handled {
		return res, ok
	}

	auth := r.anonymousAuth()
	owner := r.ownerAuthAt(r.now())
	if authOffWriteRefused(w, req, path, owner, isPublicProbe, opaquePlugin) {
		return auth, false
	}
	if !owner.enabled() || isPublicProbe {
		if !isPublicProbe && r.refuseForeignOrigin(w, req, path, opaquePlugin.ID != "", false) {
			return auth, false
		}
		return auth, true
	}
	now := time.Now()
	if r.refuseThrottled(w, req, path, now) {
		return auth, false
	}
	auth = checkRequestAuth(req, owner, r.lookupOperator)
	if auth.popBusy {
		w.Header().Set("Retry-After", "5")
		writeAPIOrPlainError(w, path, http.StatusTooManyRequests, "429 — Too many requests. Wait and retry.")
		r.auditAuthFailure(req, authFailThrottled)
		return auth, false
	}
	if !auth.authed {
		noteTerminalWSReason(req, "auth")
		r.serveHTTPUnauthed(w, path)
		r.noteBadCredential(req, now)
		r.auditAuthFailure(req, authFailUnauthenticated)
		return auth, false
	}
	setPoPProof(w, auth)
	if r.refuseForeignOrigin(w, req, path, opaquePlugin.ID != "" || auth.plugin.ID != "", headerCredentialAuth(req, auth)) {
		return auth, false
	}
	auth, proceed := r.legacyUpgrade(w, req, auth, owner)
	if !proceed {
		return auth, false
	}
	return auth, r.serveHTTPPostAuthGuards(w, req, path, auth, owner)
}

func authOffWriteRefused(w http.ResponseWriter, req *http.Request, path string, owner ownerAuth, isPublicProbe bool, opaquePlugin browserPluginPrincipal) bool {
	if !owner.enabled() && !isPublicProbe && opaquePlugin.ID == "" && !authOffMutationAllowed(req) {
		writeAPIOrPlainError(w, path, http.StatusForbidden, authOffCrossSiteRefusal)
		return true
	}
	return false
}

func (r *Router) serveHTTPPostAuthGuards(w http.ResponseWriter, req *http.Request, path string, auth authResult, owner ownerAuth) bool {
	if isProcessExecutionPath(path) && !auth.explicit {
		writeAPIOrPlainError(w, path, http.StatusForbidden, "403 — Explicit operator or plugin capability required")
		r.auditAuthFailure(req, authFailNeedsExplicit)
		return false
	}

	if serveHTTPIsMutating(req.Method) && auth.popProof == "" && !checkRequestCSRF(req, owner, r.lookupOperator) {
		writeAPIOrPlainError(w, path, http.StatusForbidden, "403 — CSRF Token / Header Required")
		r.auditAuthFailure(req, authFailCSRF)
		return false
	}
	return true
}

func serveHTTPIsMutating(method string) bool {
	return method != http.MethodGet && method != http.MethodOptions && method != http.MethodHead
}

const serveHTTPUnauthedHTML = `<!DOCTYPE html><html><body style="font-family:system-ui;background:#0a0a0a;color:#e0e0e0;padding:2rem;max-width:640px;line-height:1.6">` +
	`<h1>401 &#8212; Authentication Required</h1>` +
	`<p>The ssg dashboard is token-gated so it stays local-only. This request didn't include a valid token.</p>` +
	`<p><strong>To get back in, on the machine running ssg:</strong></p>` +
	`<ul>` +
	`<li><code>ssg dashboard</code> &#8212; prints the dashboard URL (with token) and current auth status.</li>` +
	`<li><code>ssg dashboard open</code> &#8212; opens it directly in your default browser.</li>` +
	`</ul>` +
	`<p>Don't have terminal access to this machine? Ask whoever runs it for one of the commands above &#8212; the token is never shown on this page.</p>` +
	`<p style="opacity:0.7">Normal use: open SigmaShake Desktop, or run <code>ssg dashboard open</code> on the machine running ssg.</p>` +
	`</body></html>`

func (r *Router) serveHTTPUnauthed(w http.ResponseWriter, path string) {
	if strings.HasPrefix(path, "/api/") {
		writeError(w, http.StatusUnauthorized,
			"Authentication required. The ssg dashboard is token-gated so it stays local-only. "+
				"On the machine running ssg: `ssg dashboard` prints the dashboard URL (with token), "+
				"or `ssg dashboard open` opens it directly. Normal use: open SigmaShake Desktop or run `ssg dashboard open`.")
		return
	}
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(serveHTTPUnauthedHTML))
}

func (r *Router) serveHTTPAdmit(w http.ResponseWriter, req *http.Request, auth authResult, opaquePlugin browserPluginPrincipal, isPublicProbe bool) (*http.Request, bool) {
	if auth.plugin.ID == "" && opaquePlugin.ID != "" {
		auth.plugin = opaquePlugin
	}
	req = withGateUnauthed(req, r.ownerToken() != "" && isPublicProbe)
	req, ok := r.admitRequest(w, req, auth, isPublicProbe)
	if !ok {
		return req, false
	}
	if !isPublicProbe && isDashboardActivity(req, auth.plugin) {
		r.approvers.noteActivity(time.Now())
	}
	req = withGatePrincipal(req, auth.plugin)
	req = withAuthPrincipal(req, auth)
	return req, true
}

func (r *Router) serveHTTPDispatch(w http.ResponseWriter, req *http.Request, path string, trustedEditor bool, origin string) {
	if ((req.Method == http.MethodGet || req.Method == http.MethodHead) && (isTerminalChatFilePath(path) || isTerminalPreviewCapPath(path))) || (req.Method == http.MethodGet && (isSSEPath(path) || path == auditExportPath)) {
		applySecurityHeaders(w.Header(), req, trustedEditor, origin)
		r.serveUncaptured(w, req)
		return
	}

	cap := newResponseCapture(w)
	r.serveCaptured(cap, req)

	applySecurityHeaders(cap.header, req, trustedEditor, origin)

	cap.compressJSON(req)
	cap.flush()
}

func writeCORSPreflight(w http.ResponseWriter, req *http.Request, origin string, trustedEditor bool) bool {
	if req.Method != http.MethodOptions {
		return false
	}
	h := w.Header()
	switch {
	case trustedEditor:
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Methods", editorCORSAllowMethods)
		h.Set("Access-Control-Allow-Headers", editorCORSAllowHeaders)
		h.Set("Access-Control-Max-Age", "600")
	case origin == "null":
		h.Set("Access-Control-Allow-Origin", "null")
		h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", editorCORSAllowHeaders)
		h.Set("Access-Control-Max-Age", "300")
	default:
		return false
	}
	h.Set("Vary", "Origin")
	w.WriteHeader(http.StatusNoContent)
	return true
}

func withGatePrincipal(req *http.Request, p browserPluginPrincipal) *http.Request {
	if p.ID == "" {
		return req
	}
	return req.WithContext(context.WithValue(req.Context(), gatePluginCtxKey{}, p))
}

func maybeRedirectLocalhostToLoopback(w http.ResponseWriter, req *http.Request) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}
	path := req.URL.Path
	if strings.HasPrefix(path, "/api/") || path == "/healthz" || path == "/readyz" {
		return false
	}
	host := hostnameFromHeader(req.Host)
	if host != "localhost" && host != "::1" {
		return false
	}
	loc := "http://127.0.0.1:" + strconv.Itoa(loopbackRedirectPort(req.Host)) + req.URL.RequestURI()
	w.Header().Set("Location", loc)
	w.WriteHeader(http.StatusFound)
	return true
}

func loopbackRedirectPort(hostHeader string) int {
	port := defaultPort
	if _, portStr, err := net.SplitHostPort(hostHeader); err == nil {
		if p, err := strconv.Atoi(portStr); err == nil && p > 0 {
			port = p
		}
	}
	return port
}

func isSSEPath(path string) bool {
	if isSSEPathExact[path] {
		return true
	}
	if !strings.HasSuffix(path, "/stream") {
		return false
	}
	for _, prefix := range isSSEPathStreamPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

var isSSEPathExact = map[string]bool{
	"/api/events":                        true,
	"/api/chatbridge/events":             true,
	"/api/json/workspace/certify/stream": true,
	"/api/json/workspace/stream/events":  true,
}

var isSSEPathStreamPrefixes = []string{
	"/api/json/workspace/run/",
	"/api/json/workspace/refresh-sentinels/",
	"/api/update/apply/",
}

func isPluginStaticAssetRequest(req *http.Request) bool {
	escaped := req.URL.EscapedPath()
	if !isPluginStaticAssetPath(escaped) {
		return false
	}
	tail := escaped[len("/plugins/"):]
	if strings.Contains(tail, `\`) || hasEncodedPathChar(tail) {
		return false
	}
	file := tail[strings.IndexByte(tail, '/')+1:]
	if strings.Trim(file, "/") == "" {
		return false
	}
	return isPluginStaticAssetPath(req.URL.Path)
}

func hasEncodedPathChar(s string) bool {
	lower := strings.ToLower(s)
	for _, enc := range []string{"%2f", "%5c", "%2e", "%25"} {
		if strings.Contains(lower, enc) {
			return true
		}
	}
	return false
}

func isPluginStaticAssetPath(escaped string) bool {
	const prefix = "/plugins/"
	if !strings.HasPrefix(escaped, prefix) {
		return false
	}
	rest := escaped[len(prefix):]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		return false
	}
	lower := strings.ToLower(rest)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(rest, "\\") {
		return false
	}
	return assetSegmentsPlain(strings.Split(rest[slash+1:], "/"))
}

func assetSegmentsPlain(segments []string) bool {
	for _, seg := range segments {
		switch strings.ToLower(seg) {
		case "", ".", "..", "%2e", "%2e.", ".%2e", "%2e%2e":
			return false
		}
	}
	return true
}

func writeAPIOrPlainError(w http.ResponseWriter, path string, code int, msg string) {
	if strings.HasPrefix(path, "/api/") {
		writeError(w, code, msg)
		return
	}
	http.Error(w, msg, code)
}

type gatePluginCtxKey struct{}

type gateUnauthedCtxKey struct{}

func withGateUnauthed(req *http.Request, unauthed bool) *http.Request {
	if !unauthed {
		return req
	}
	return req.WithContext(context.WithValue(req.Context(), gateUnauthedCtxKey{}, true))
}

func gateSkippedAuth(req *http.Request) bool {
	v, _ := req.Context().Value(gateUnauthedCtxKey{}).(bool)
	return v
}

func gatePluginFromContext(req *http.Request) (browserPluginPrincipal, bool) {
	p, ok := req.Context().Value(gatePluginCtxKey{}).(browserPluginPrincipal)
	return p, ok && p.ID != ""
}

const ssgPluginCapabilityDeniedCode = "SSG-PLUGIN-0001"

const ssgPluginCapabilityDeniedHint = "The workspace plugin is running without signed privileges — reload after repairing plugin trust."

const ssgPluginCapabilityDeniedHintOrdinary = "This plugin has no access to this endpoint. Open Plugins and grant the capability it requests."

func pluginCapabilityDeniedHint(scope string) string {
	if scope == browserPluginScopeOrdinary {
		return ssgPluginCapabilityDeniedHintOrdinary
	}
	return ssgPluginCapabilityDeniedHint
}

func writeAPIPluginCapabilityDenied(w http.ResponseWriter, path, msg, scope string) {
	if !strings.HasPrefix(path, "/api/") {
		http.Error(w, msg, http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error": msg,
		"code":  ssgPluginCapabilityDeniedCode,
		"hint":  pluginCapabilityDeniedHint(scope),
	})
}

func applyResponseCORS(h http.Header, origin string, trustedEditor bool) {
	if origin == "null" {
		h.Set("Access-Control-Allow-Origin", "null")
		h.Set("Access-Control-Allow-Headers", editorCORSAllowHeaders)
		h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		h.Set("Vary", "Origin")
	}
	if trustedEditor && origin != "" {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Headers", editorCORSAllowHeaders)
		h.Set("Access-Control-Allow-Methods", editorCORSAllowMethods)
		existing := h.Get("Vary")
		if existing != "" {
			h.Set("Vary", existing+", Origin")
		} else {
			h.Set("Vary", "Origin")
		}
	}
}

func styleSrcExtra(pluginID, contentType, nonce string) string {
	if pluginID == "terminal" && strings.HasPrefix(contentType, "text/html") {
		return " 'unsafe-inline'"
	}
	if nonce != "" {
		return " 'nonce-" + nonce + "'"
	}
	return ""
}

var pluginConnectPins = map[string][]string{
	"agent-os":   {"http://127.0.0.1:7930"},
	"thinktrace": {"http://127.0.0.1:7911"},
	"traffic":    {"http://127.0.0.1:7912"},
	"vitals":     {"http://127.0.0.1:7914"},
	"worktrees":  {"http://127.0.0.1:7954"},
	"openrig":    {"http://127.0.0.1:7957"},
}

func PluginConnectPinIDs() []string {
	ids := make([]string, 0, len(pluginConnectPins))
	for id := range pluginConnectPins {
		ids = append(ids, id)
	}
	return ids
}

func pluginWasmScriptSrc(pluginID string) string {
	if pluginID == "voice-dictation" {
		return ""
	}
	return " 'wasm-unsafe-eval'"
}

func pluginWorkerSrc(pluginID string) string {
	if pluginID == "voice-dictation" {
		return "; worker-src 'self'"
	}
	return "; worker-src 'self' blob:"
}

func applySecurityHeaders(h http.Header, req *http.Request, trustedEditor bool, origin string) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-XSS-Protection", "1; mode=block")
	h.Set("Referrer-Policy", "no-referrer")

	pluginID := securityHeadersPluginID(req)
	isPluginRoute := pluginID != ""

	nonce := h.Get("X-CSP-Nonce")
	h.Del("X-CSP-Nonce")

	imgSrc := "img-src 'self' blob: data: https://raw.githubusercontent.com https://avatars.githubusercontent.com"
	if isPluginRoute {
		imgSrc = "img-src 'self' blob: data:"
	}

	connectSrc := securityHeadersConnectSrc(pluginID, req)
	frameAncestors := securityHeadersFrameAncestors(isPluginRoute)

	h.Del("X-Frame-Options")

	scriptExtra := ""
	styleExtra := styleSrcExtra(pluginID, h.Get("Content-Type"), nonce)
	workerSrc := ""
	if nonce != "" {
		scriptExtra += " 'nonce-" + nonce + "'"
	}
	scriptExtra += pluginWasmScriptSrc(pluginID)
	if isPluginRoute {
		workerSrc = pluginWorkerSrc(pluginID)
	}

	frameSrc := ""
	if pluginID == "terminal" {
		frameSrc = terminalFrameSrc(terminalPreviewHeld(os.Executable, os.Getenv("SSG_MAS")))
	}

	sandbox := ""
	if isPluginRoute {
		sandbox = "; sandbox allow-scripts allow-forms allow-modals allow-popups allow-popups-to-escape-sandbox allow-downloads"
	}

	h.Set("Content-Security-Policy",
		"default-src 'self'; script-src 'self' '"+inlineThemeBootScriptHash+"'"+scriptExtra+
			"; style-src 'self'"+styleExtra+"; "+imgSrc+"; "+connectSrc+
			"; "+frameAncestors+frameSrc+workerSrc+sandbox)

}

func terminalPreviewHeld(executable func() (string, error), masEnv string) bool {
	execPath, err := executable()
	if err != nil {
		return true
	}
	return execPathIsStoreManaged(execPath, masEnv)
}

func terminalFrameSrc(storeManaged bool) string {
	src := "; frame-src 'self' https://www.youtube.com https://www.youtube-nocookie.com"
	if !storeManaged {
		src += " http://127.0.0.1:* http://localhost:*"
	}
	return src + " blob:; media-src 'self' blob:"
}

func securityHeadersPluginID(req *http.Request) string {
	if req == nil {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(req.URL.Path, "/"), "/")
	if len(parts) >= 2 && parts[0] == "plugins" && pluginsPackIDRE().MatchString(parts[1]) {
		return parts[1]
	}
	return ""
}

func securityHeadersConnectSrc(pluginID string, req *http.Request) string {
	if pluginID == "" {
		return "connect-src 'self' http://127.0.0.1:7932 blob:"
	}
	connectSrc := "connect-src 'self'"
	seen := make(map[string]struct{}, 8)
	var origins []string
	granted := pluginGrantedConnectForServe(pluginID)
	for _, src := range append(append(append(append([]string{}, pluginConnectPins[pluginID]...), granted...), pluginGrantedSocketTwins(pluginID, granted)...), pluginServeConnectOrigins(req)...) {
		if _, dup := seen[src]; dup {
			continue
		}
		seen[src] = struct{}{}
		origins = append(origins, src)
	}
	if len(origins) > 0 {
		connectSrc += " " + strings.Join(origins, " ")
	}
	return connectSrc
}

const (
	gengPilotPluginID = "geng-pilot"
	gengPilotHubHTTP  = "http://127.0.0.1:7969"
	gengPilotHubWS    = "ws://127.0.0.1:7969"
)

func pluginGrantedConnectForServe(pluginID string) []string {
	if pluginID == gengPilotPluginID && processStoreManaged() {
		return nil
	}
	return pluginGrantedConnectOrigins(pluginID)
}

func pluginGrantedSocketTwins(pluginID string, granted []string) []string {
	if pluginID != gengPilotPluginID {
		return nil
	}
	if len(granted) != 1 || granted[0] != gengPilotHubHTTP {
		return nil
	}
	return []string{gengPilotHubWS}
}

func securityHeadersFrameAncestors(isPluginRoute bool) string {
	faList := make([]string, 0, len(trustedEditorPrefixes)+3)
	faList = append(faList, "'self'")
	for _, p := range trustedEditorPrefixes {
		faList = append(faList, strings.TrimRight(p, "/"))
	}
	if !isPluginRoute {
		faList = append(faList, "http://127.0.0.1:8080", "http://localhost:8080")
	}
	return "frame-ancestors " + strings.Join(faList, " ")
}

func pluginServeConnectOrigins(req *http.Request) []string {
	if req == nil {
		return nil
	}
	host := req.Host
	if host == "" && req.URL != nil {
		host = req.URL.Host
	}
	if host == "" {
		return nil
	}
	hostname := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		hostname = h
	} else {
		hostname = strings.Trim(host, "[]")
	}
	switch strings.ToLower(hostname) {
	case "127.0.0.1", "localhost", "::1":
	default:
		return nil
	}
	originHost := host
	if strings.EqualFold(hostname, "::1") {
		if _, _, err := net.SplitHostPort(host); err != nil {
			originHost = "[::1]"
		}
	}
	httpScheme, wsScheme := "http", "ws"
	if req.TLS != nil {
		httpScheme, wsScheme = "https", "wss"
	}
	return []string{httpScheme + "://" + originHost, wsScheme + "://" + originHost}
}

type responseCapture struct {
	underlying http.ResponseWriter
	header     http.Header
	code       int
	body       []byte
	codeSet    bool
	hijacked   bool
}

func newResponseCapture(w http.ResponseWriter) *responseCapture {
	return &responseCapture{
		underlying: w,
		header:     make(http.Header),
		code:       http.StatusOK,
	}
}

func (rc *responseCapture) Header() http.Header { return rc.header }

func (rc *responseCapture) FlushError() error { return http.ErrNotSupported }

func (rc *responseCapture) Unwrap() http.ResponseWriter { return rc.underlying }

func (rc *responseCapture) WriteHeader(code int) {
	if !rc.codeSet {
		rc.code = code
		rc.codeSet = true
	}
}

func (rc *responseCapture) Write(b []byte) (int, error) {
	if !rc.codeSet {
		rc.code = http.StatusOK
		rc.codeSet = true
	}
	rc.body = append(rc.body, b...)
	return len(b), nil
}

func (rc *responseCapture) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := rc.underlying.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	conn, brw, err := hj.Hijack()
	if err == nil {
		rc.hijacked = true
	}
	return conn, brw, err
}

func (rc *responseCapture) flush() {
	if rc.hijacked {
		return
	}
	dst := rc.underlying.Header()
	for k, vs := range rc.header {
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
	rc.underlying.WriteHeader(rc.code)
	_, _ = rc.underlying.Write(rc.body)
}

func isPluginSeedPath(path string) bool {
	return strings.HasPrefix(path, "/plugins/") || path == "/plugins" ||
		(strings.HasPrefix(path, "/api/") && strings.Contains(path, "plugin"))
}

var pluginSeedWaitMax = 10 * time.Second

func (r *Router) waitPluginSeed(w http.ResponseWriter, req *http.Request) bool {
	ch := r.pluginSeed
	if ch == nil || !isPluginSeedPath(req.URL.Path) {
		return true
	}
	select {
	case <-ch:
		return true
	default:
	}
	timer := time.NewTimer(pluginSeedWaitMax)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-req.Context().Done():
		http.Error(w, "plugin seed interrupted", http.StatusServiceUnavailable)
		return false
	case <-timer.C:
		w.Header().Set("Retry-After", "2")
		http.Error(w, "plugins are not ready yet; retry", http.StatusServiceUnavailable)
		return false
	}
}
