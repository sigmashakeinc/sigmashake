package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

var trustedEditorPrefixes = []string{
	"vscode-webview://",
	"vscode-file://",
}

func constantTimeEquals(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func isTrustedEditorRequest(r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		for _, p := range trustedEditorPrefixes {
			if strings.HasPrefix(origin, p) {
				return true
			}
		}
	}
	dest := r.Header.Get("Sec-Fetch-Dest")
	if dest != "iframe" && dest != "frame" {
		return false
	}
	ref := r.Header.Get("Referer")
	if ref == "" {
		return false
	}
	for _, p := range trustedEditorPrefixes {
		if strings.HasPrefix(ref, p) {
			return true
		}
	}
	return false
}

func hostnameFromHeader(h string) string {
	h = strings.TrimSpace(h)
	if strings.HasPrefix(h, "[") {
		end := strings.IndexByte(h, ']')
		if end != -1 {
			return strings.ToLower(h[1:end])
		}
		return strings.ToLower(h)
	}
	colonCount := strings.Count(h, ":")
	if colonCount == 1 {
		return strings.ToLower(h[:strings.IndexByte(h, ':')])
	}
	return strings.ToLower(h)
}

var allowedHostsParsed struct {
	wildcard bool
	set      map[string]struct{}
}

func init() {
	raw := strings.TrimSpace(os.Getenv("SSG_ALLOWED_HOSTS"))
	allowedHostsParsed.set = make(map[string]struct{})
	if raw == "" {
		return
	}
	for _, part := range strings.Split(raw, ",") {
		h := strings.ToLower(strings.TrimSpace(part))
		if h == "" {
			continue
		}
		if h == "*" {
			allowedHostsParsed.wildcard = true
		} else {
			allowedHostsParsed.set[h] = struct{}{}
		}
	}
}

func isAllowedHost(r *http.Request) bool {
	return hostAllowed(r.Host)
}

func validHostPort(p string) bool {
	if len(p) > 5 {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
	}
	return true
}

func parseHostHeader(h string) (host string, isIP, ok bool) {
	h = strings.TrimSpace(h)
	if strings.HasPrefix(h, "[") {
		end := strings.IndexByte(h, ']')
		if end == -1 {
			return "", false, false
		}
		rest := h[end+1:]
		if rest != "" && (rest[0] != ':' || !validHostPort(rest[1:])) {
			return "", false, false
		}
		addr := h[1:end]
		if net.ParseIP(addr) == nil {
			return "", false, false
		}
		return strings.ToLower(addr), true, true
	}
	name := h
	if i := strings.IndexByte(h, ':'); i != -1 {
		name = h[:i]
		if !validHostPort(h[i+1:]) {
			return "", false, false
		}
	}
	if strings.ContainsAny(name, "[]") {
		return "", false, false
	}
	return strings.ToLower(name), net.ParseIP(name) != nil, true
}

func hostAllowed(hostHeader string) bool {
	if hostHeader == "" {
		return true
	}
	host, isIP, ok := parseHostHeader(hostHeader)
	if !ok {
		return false
	}
	if host == "" || host == "localhost" || isIP {
		return true
	}
	if allowedHostsParsed.wildcard {
		return true
	}
	_, ok = allowedHostsParsed.set[host]
	return ok
}

type authResult struct {
	plugin       browserPluginPrincipal
	principal    principal
	credential   string
	popProof     string
	attest       *attestClaims
	exchange     *sessionExchange
	authed       bool
	urlTokenAuth bool
	legacyCookie bool
	explicit     bool
	session      bool
	popBusy      bool
}

type browserPluginAuthKey [32]byte

const browserPluginTokenPrefix = "ssg-plugin-v3."

const (
	browserPluginScopeOrdinary  = "ordinary"
	browserPluginScopeWorkspace = "workspace"
	browserPluginScopeTerminal  = "terminal"
	browserPluginScopeFactory   = "factory"
	browserPluginScopeDiscord   = "discord"
	browserPluginScopeAgentOS   = "agentos"
)

type browserPluginPrincipal struct {
	ID     string
	Scope  string
	Role   string
	Minter string
}

var browserPluginIDRE = lazyRe(`^[a-z0-9][a-z0-9-]{1,39}$`)

const browserPluginKeyLabel = "ssg-plugin-auth-v3/hmac-key"

func deriveBrowserPluginAuthKey(dashboardToken string) browserPluginAuthKey {
	var key browserPluginAuthKey
	if dashboardToken == "" {
		return key
	}
	mac := hmac.New(sha256.New, []byte(dashboardToken))
	_, _ = mac.Write([]byte(browserPluginKeyLabel))
	copy(key[:], mac.Sum(nil))
	return key
}

var browserPluginScopeIDs = map[string]string{
	browserPluginScopeWorkspace: "workspace",
	browserPluginScopeTerminal:  "terminal",
	browserPluginScopeFactory:   "factory",
	browserPluginScopeDiscord:   discordPluginID,
	browserPluginScopeAgentOS:   agentOSPluginID,
}

func validBrowserPluginScope(id, scope string) bool {
	if scope == browserPluginScopeOrdinary {
		return true
	}
	want, ok := browserPluginScopeIDs[scope]
	return ok && want == id
}

func validBrowserPluginRole(role string) bool {
	for _, name := range rbacRoles {
		if name == role {
			return true
		}
	}
	return false
}

func browserPluginMAC(key browserPluginAuthKey, scope, role, id string) []byte {
	return browserPluginMACWith(key[:], scope, role, id)
}

func browserPluginMACWith(signingKey []byte, scope, role, id string) []byte {
	mac := hmac.New(sha256.New, signingKey)
	_, _ = mac.Write([]byte("browser-plugin\x00" + scope + "\x00" + role + "\x00" + id))
	return mac.Sum(nil)
}

func mintBrowserPluginToken(id string, key browserPluginAuthKey, scope ...string) string {
	return mintBrowserPluginTokenRole(id, key, roleOwner, scope...)
}

func mintBrowserPluginTokenRole(id string, key browserPluginAuthKey, role string, scope ...string) string {
	selected := browserPluginScopeOrdinary
	if len(scope) > 0 {
		selected = scope[0]
	}
	if key == (browserPluginAuthKey{}) || !browserPluginIDRE().MatchString(id) || !validBrowserPluginScope(id, selected) || role != roleOwner {
		return ""
	}
	mac := browserPluginMAC(key, selected, role, id)
	return browserPluginTokenPrefix + selected + "." + role + "." + id + "." + base64.RawURLEncoding.EncodeToString(mac)
}

func browserPluginPrincipalFromToken(token string, key browserPluginAuthKey) browserPluginPrincipal {
	if key == (browserPluginAuthKey{}) || !strings.HasPrefix(token, browserPluginTokenPrefix) {
		return browserPluginPrincipal{}
	}
	parts := strings.Split(strings.TrimPrefix(token, browserPluginTokenPrefix), ".")
	if len(parts) != 4 {
		return browserPluginPrincipal{}
	}
	scope, role, id := parts[0], parts[1], parts[2]
	if !browserPluginIDRE().MatchString(id) || !validBrowserPluginScope(id, scope) || !validBrowserPluginRole(role) {
		return browserPluginPrincipal{}
	}
	provided, err := base64.RawURLEncoding.Strict().DecodeString(parts[3])
	if err != nil {
		return browserPluginPrincipal{}
	}
	if role != roleOwner {
		return browserPluginOperatorPrincipal(key, scope, role, id, provided)
	}
	if !hmac.Equal(provided, browserPluginMAC(key, scope, role, id)) {
		return browserPluginPrincipal{}
	}
	return browserPluginPrincipal{ID: id, Scope: scope, Role: role}
}

func requestHeaderToken(r *http.Request) string {
	headerToken := r.Header.Get("X-SigmaShake-Token")
	if headerToken == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			headerToken = auth[7:]
		}
	}
	return headerToken
}

func explicitQueryToken(r *http.Request) (string, bool) {
	raw := r.URL.RawQuery
	for raw != "" {
		pair, remainder, _ := strings.Cut(raw, "&")
		raw = remainder
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil || key != "token" {
			continue
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			return "", true
		}
		return value, true
	}
	return "", false
}

var browserPluginWorkspaceReadRoutes = map[string]bool{
	"/api/json/pending":                true,
	"/api/json/tokenomics/enforcement": true,
}

func browserPluginCanAccess(plugin browserPluginPrincipal, method, path string) bool {
	if isTestSlotsRoute(path) && plugin.Scope != browserPluginScopeTerminal {
		return browserPluginLiveTestSlotsAllowed(plugin.ID, method, path)
	}
	if browserPluginScopeAllows(plugin.Scope, method, path) {
		return true
	}
	if ordinaryBaselineAllows(plugin.Scope, method, path) {
		return true
	}
	if browserPluginAvailabilityAllowed(plugin.ID, method, path) {
		return true
	}
	if browserPluginScionAllowed(plugin.ID, method, path) {
		return true
	}
	return pluginGrantAllowsAPI(plugin.ID, method, path)
}

func browserPluginScopeAllows(scope, method, path string) bool {
	switch scope {
	case browserPluginScopeWorkspace:
		return browserPluginWorkspaceAllowed(method, path)
	case browserPluginScopeTerminal:
		return browserPluginTerminalAllowed(method, path)
	case browserPluginScopeFactory:
		return browserPluginFactoryAllowed(method, path)
	case browserPluginScopeDiscord:
		return browserPluginDiscordAllowed(method, path)
	case browserPluginScopeAgentOS:
		return browserPluginAgentOSAllowed(method, path)
	}
	return false
}

func browserPluginDiscordAllowed(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	switch path {
	case "/api/chatbridge/state", "/api/chatbridge/events", "/api/chatbridge/needs-input",
		"/api/chatbridge/mirror", "/api/agent-threads":
		return true
	}
	return false
}

func browserPluginAgentOSAllowed(method, path string) bool {
	return method == http.MethodGet && path == agentOSActivityPath
}

func browserPluginWorkspaceAllowed(method, path string) bool {
	return strings.HasPrefix(path, "/api/json/workspace/") ||
		strings.HasPrefix(path, "/api/terminal/") ||
		(method == http.MethodGet && path == "/api/events") ||
		(method == http.MethodGet && browserPluginWorkspaceReadRoutes[path])
}

func browserPluginTerminalAllowed(method, path string) bool {
	return strings.HasPrefix(path, "/api/terminal/") || browserPluginTerminalRoutes[method+" "+path]
}

var browserPluginTerminalRoutes = map[string]bool{
	http.MethodGet + " /api/json/browse-dir":            true,
	http.MethodGet + " /api/decisions":                  true,
	http.MethodGet + " /api/json/whoami":                true,
	http.MethodGet + " /api/json/factory/pipeline":      true,
	http.MethodGet + " /api/json/factory/checks":        true,
	http.MethodGet + " /api/json/factory/progress":      true,
	http.MethodGet + " /api/json/factory/components":    true,
	http.MethodGet + " /api/json/allowlist":             true,
	http.MethodGet + " /api/json/allowlist/recent-asks": true,
	http.MethodPost + " /api/allowlist/batch":           true,
	http.MethodPost + " /api/allowlist/revoke":          true,
}

var browserPluginFactoryRoutes = map[string]bool{
	http.MethodGet + " /api/json/factory/pipeline":   true,
	http.MethodGet + " /api/json/factory/checks":     true,
	http.MethodGet + " /api/json/factory/progress":   true,
	http.MethodGet + " /api/json/factory/components": true,
	http.MethodGet + " /api/terminal/sessions":       true,
}

func browserPluginFactoryAllowed(method, path string) bool {
	return browserPluginFactoryRoutes[method+" "+path]
}

var browserPluginBaselineGets = map[string]string{
	"/api/health": "GET", "/api/state/counters": "GET",
	"/api/json/rules-stats": "GET", "/api/json/mode": "GET",
}

func ordinaryBaselineAllows(scope, method, path string) bool {
	if want, ok := browserPluginBaselineGets[path]; ok && want == method {
		return true
	}
	return scope == browserPluginScopeOrdinary && method == http.MethodGet && path == "/api/state/activity-tail"
}

var isProcessExecutionPathPrefixes = []string{
	"/api/terminal/",
	monoMailboxPrefix,
	"/api/json/workflows/",
	"/api/json/firewall/",
	"/api/json/security/firewall",
}

var isProcessExecutionPathExact = []string{
	"/api/update/apply",
	"/api/update/rollback",
	"/api/json/uninstall-everything",
}

var isProcessExecutionPathWorkspaceMarks = []string{"/run", "refresh-sentinels", "certify/stream"}

func isProcessExecutionPath(path string) bool {
	for _, prefix := range isProcessExecutionPathPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	if strings.HasPrefix(path, "/api/json/workspace/") {
		for _, mark := range isProcessExecutionPathWorkspaceMarks {
			if strings.Contains(path, mark) {
				return true
			}
		}
		return false
	}
	for _, exact := range isProcessExecutionPathExact {
		if path == exact {
			return true
		}
	}
	return false
}

func checkAuth(r *http.Request, dashToken string) authResult {
	if dashToken == "" {
		return authResult{authed: true}
	}

	tokenParam := r.URL.Query().Get("token")
	cookieToken := ""
	if c, err := r.Cookie("ssg_token"); err == nil {
		cookieToken = c.Value
	}
	headerToken := r.Header.Get("X-SigmaShake-Token")
	if headerToken == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			headerToken = auth[7:]
		}
	}

	urlTokenPresentButInvalid := tokenParam != "" && !constantTimeEquals(tokenParam, dashToken)
	if urlTokenPresentButInvalid {
		return authResult{authed: false}
	}

	urlTokenAuthed := tokenParam != "" && constantTimeEquals(tokenParam, dashToken)

	authed := urlTokenAuthed ||
		constantTimeEquals(cookieToken, dashToken) ||
		constantTimeEquals(headerToken, dashToken)

	return authResult{authed: authed, urlTokenAuth: urlTokenAuthed}
}

func checkCSRF(r *http.Request, dashToken string) bool {
	if dashToken == "" {
		return true
	}
	headerToken := r.Header.Get("X-SigmaShake-Token")
	if headerToken == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			headerToken = auth[7:]
		}
	}
	return constantTimeEquals(headerToken, dashToken)
}

func randomUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("server: randomUUID: crypto/rand failed: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]),
	)
}
