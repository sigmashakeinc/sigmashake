package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var phostMIME = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".map":   "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

var phostHeadRe = lazyRe(`(?i)<head[^>]*>`)

var phostDocumentTagRe = lazyRe(`(?i)<(script|style)\b([^>]*)>`)
var phostNonceAttrRe = lazyRe(`(?i)\s+nonce\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)

var phostSlugSanitizeRe = lazyRe(`(?i)[^a-z0-9-]`)
var phostSigningFingerprintRe = lazyRe(`^[0-9a-f]{64,512}$`)

const (
	phostWorkspaceOwner     = config.WorkspacePluginOwner
	phostWorkspaceSignerEnv = "SSG_WORKSPACE_PLUGIN_SIGNING_FINGERPRINT"

	phostFactoryOwner     = config.WorkspacePluginOwner
	phostFactorySignerEnv = "SSG_FACTORY_PLUGIN_SIGNING_FINGERPRINT"
)

func phostWorkspaceSignerPin() string {
	return phostSignerPinFromEnv(phostWorkspaceSignerEnv)
}

func phostFactorySignerPin() string {
	return phostSignerPinFromEnv(phostFactorySignerEnv)
}

func phostSignerPinFromEnv(envVar string) string {
	pin := strings.TrimSpace(os.Getenv(envVar))
	if !phostSigningFingerprintRe().MatchString(pin) {
		return ""
	}
	return pin
}

func (r *Router) registerPluginHost() {
	r.mux.HandleFunc("GET /plugins/{id}", r.handlePluginShell)
	r.mux.HandleFunc("GET /plugins/{id}/{path...}", r.handlePluginAssetOrShell)
}

func (r *Router) handlePluginShell(w http.ResponseWriter, req *http.Request) {
	r.phostServeShell(w, req, req.PathValue("id"))
}

func (r *Router) handlePluginAssetOrShell(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	rel := req.PathValue("path")
	if rel == "" || rel == "/" {
		r.phostServeShell(w, req, id)
		return
	}
	r.phostServeAsset(w, req, id, rel)
}

func (r *Router) phostServeShell(w http.ResponseWriter, req *http.Request, id string) {
	if phostRemovedPlugin(id) {
		phostNotInstalled(w, id)
		return
	}
	if gateSkippedAuth(req) {
		http.Error(w, "401 — Authentication required", http.StatusUnauthorized)
		return
	}
	role, admitted := r.shellRole(req)
	if !admitted {
		http.Error(w, "401 — Authentication required", http.StatusUnauthorized)
		return
	}
	loaded, loadErr := pluginsLoadOne(pluginsRoot(), id)
	if loadErr != "" {
		phostNotInstalled(w, id)
		return
	}
	if !loaded.install.Enabled {
		phostDisabled(w, id)
		return
	}

	entry := loaded.manifest.Entry
	if entry == "" {
		entry = "index.html"
	}

	distRoot, entryRel, _, entryOK := phostDistFile(id, entry)
	if !entryOK {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("Plugin '" + id + "' is corrupt: missing dist/" + entry))
		return
	}

	port := phostPort(req)
	nonce := phostNonce()
	theme := phostTheme(req)
	density := phostDensity(req)
	credential := r.mintShellPluginCredential(req, id, role, phostTrustedBuiltinScope(loaded))

	if strings.HasSuffix(entry, ".html") {
		raw, err := safeReadUnderRoot(distRoot, entryRel, phostAssetMaxBytes)
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("Plugin '" + id + "' is corrupt: cannot read dist/" + entry))
			return
		}
		phostWriteInjectedShellFull(w, raw, id, port, credential, nonce, theme, density)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-CSP-Nonce", nonce)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(phostShellHTMLFull(id, entry, port, credential, nonce, theme, density)))
}

func phostTrustedBuiltinScope(loaded pluginsLoaded) string {
	manifest, install := loaded.manifest, loaded.install
	if install.Source == pluginsSourceLocal {
		return browserPluginScopeOrdinary
	}
	if phostSignedHubMatches(manifest, install, "workspace", phostWorkspaceOwner, phostWorkspaceSignerPin()) {
		return browserPluginScopeWorkspace
	}
	for _, seeded := range phostSeededBuiltins() {
		if phostSeededShapeMatches(manifest, install, seeded) {
			return seeded.scope
		}
	}
	if phostSignedHubMatches(manifest, install, "factory", phostFactoryOwner, phostFactorySignerPin()) {
		return browserPluginScopeFactory
	}
	return browserPluginScopeOrdinary
}

type phostSeededShape struct {
	id, version, name, scope string
}

func phostSeededBuiltins() []phostSeededShape {
	return []phostSeededShape{
		{"terminal", terminalPluginVersion, "Terminal", browserPluginScopeTerminal},
		{"workspace", workspacePluginVersion, "Workspace", browserPluginScopeWorkspace},
		{discordPluginID, discordPluginVersion, discordPluginName, browserPluginScopeDiscord},
		{agentOSPluginID, agentOSPluginVersion, agentOSPluginName, browserPluginScopeAgentOS},
		{"factory", factoryPluginVersion, "Software Factory", browserPluginScopeFactory},
	}
}

func phostSeededShapeMatches(manifest pluginsManifest, install pluginsInstallRecord, shape phostSeededShape) bool {
	return manifest.ID == shape.id && install.SourcePackID == nil && install.ContentHash == "" &&
		install.SigningFingerprint == "" && manifest.Version == shape.version &&
		manifest.Name == shape.name && manifest.Entry == "index.html"
}

func phostSignedHubMatches(manifest pluginsManifest, install pluginsInstallRecord, packID, owner, signerPin string) bool {
	return manifest.ID == packID &&
		phostHubSource(install, packID, owner) &&
		phostHubSignature(manifest, install, signerPin)
}

func phostHubSource(install pluginsInstallRecord, packID, owner string) bool {
	return install.SourcePackID != nil && *install.SourcePackID == packID &&
		install.AuthorGithub != nil && *install.AuthorGithub == owner
}

func phostHubSignature(manifest pluginsManifest, install pluginsInstallRecord, signerPin string) bool {
	return signerPin != "" && len(install.ContentHash) == 64 &&
		manifest.ArtifactSHA256 == install.ContentHash &&
		install.SigningFingerprint == signerPin && manifest.SigningFingerprint == install.SigningFingerprint
}

func (r *Router) phostServeAsset(w http.ResponseWriter, req *http.Request, id, relPath string) {
	if phostRemovedPlugin(id) {
		phostNotInstalled(w, id)
		return
	}
	loaded, loadErr := pluginsLoadOne(pluginsRoot(), id)
	if loadErr != "" {
		phostNotInstalled(w, id)
		return
	}
	if !loaded.install.Enabled {
		phostDisabled(w, id)
		return
	}
	if r.phostFactoryAssetHandled(w, id, relPath) {
		return
	}

	distRoot, rel, info, ok := phostDistFile(id, relPath)
	if !ok {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	mime := phostAssetMIME(relPath)
	if id == terminalPluginID && phostIsRevalidatedAsset(relPath) {
		if !phostServeDistRevalidated(w, req, distRoot, rel, info, mime) {
			http.Error(w, "Not Found", http.StatusNotFound)
		}
		return
	}
	body, err := safeReadUnderRoot(distRoot, rel, phostAssetMaxBytes)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", phostAssetCacheControl(id))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (r *Router) phostFactoryAssetHandled(w http.ResponseWriter, id, relPath string) bool {
	if id != factoryPluginID {
		return false
	}
	clean := filepath.Clean(relPath)
	if clean == factoryEngineFile {
		r.serveFactoryEngine(w)
		return true
	}
	if !factoryPluginIsBundleFile(clean) {
		http.Error(w, "Not Found", http.StatusNotFound)
		return true
	}
	return false
}

func phostAssetMIME(relPath string) string {
	if mime := phostMIME[strings.ToLower(filepath.Ext(relPath))]; mime != "" {
		return mime
	}
	return "application/octet-stream"
}

func phostAssetCacheControl(id string) string {
	if id == "factory" || id == agentOSPluginID || agenticIsSeededID(id) {
		return "no-store"
	}
	return "public, max-age=60"
}

type phostAssetEntry struct {
	modTime time.Time
	size    int64
	body    []byte
	gz      []byte
	etag    string
	gzETag  string
}

var phostAssetCache sync.Map

func phostIsRevalidatedAsset(relPath string) bool {
	switch strings.ToLower(filepath.Ext(relPath)) {
	case ".js", ".css":
		return true
	}
	return false
}

func phostNewAssetEntry(body []byte, modTime time.Time, size int64) *phostAssetEntry {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(body)
	_ = zw.Close()
	sum := sha256.Sum256(body)
	tag := hex.EncodeToString(sum[:16])
	return &phostAssetEntry{
		modTime: modTime,
		size:    size,
		body:    body,
		gz:      buf.Bytes(),
		etag:    `"` + tag + `"`,
		gzETag:  `"` + tag + `-gzip"`,
	}
}

func phostLoadAsset(abs string) (*phostAssetEntry, error) {
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if v, ok := phostAssetCache.Load(abs); ok {
		e := v.(*phostAssetEntry)
		if e.size == fi.Size() && e.modTime.Equal(fi.ModTime()) {
			return e, nil
		}
	}
	body, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	e := phostNewAssetEntry(body, fi.ModTime(), fi.Size())
	phostAssetCache.Store(abs, e)
	return e, nil
}

func phostLoadDistAsset(root, rel string, info fs.FileInfo) (*phostAssetEntry, error) {
	key := filepath.Join(root, rel)
	if v, ok := phostAssetCache.Load(key); ok {
		e := v.(*phostAssetEntry)
		if e.size == info.Size() && e.modTime.Equal(info.ModTime()) {
			return e, nil
		}
	}
	body, err := safeReadUnderRoot(root, rel, phostAssetMaxBytes)
	if err != nil {
		return nil, err
	}
	e := phostNewAssetEntry(body, info.ModTime(), info.Size())
	phostAssetCache.Store(key, e)
	return e, nil
}

var phostTerminalWarmFiles = []string{"app.js", "app.css"}

func phostWarmTerminalBundle(ctx context.Context, seeded <-chan struct{}) {
	if seeded != nil {
		select {
		case <-seeded:
		case <-ctx.Done():
			return
		}
	}
	for _, name := range phostTerminalWarmFiles {
		if ctx.Err() != nil {
			return
		}
		root, rel, info, ok := phostDistFile(terminalPluginID, name)
		if !ok {
			continue
		}
		_, _ = phostLoadDistAsset(root, rel, info)
	}
}

func (r *Router) startTerminalBundleWarm() bool {
	seeded := r.pluginSeed
	return r.tokenomicsGo(func(ctx context.Context) {
		phostWarmTerminalBundle(ctx, seeded)
	})
}

func (r *Router) startTerminalBundleWarmOutsideTests() {
	if testing.Testing() {
		return
	}
	r.startTerminalBundleWarm()
}

func phostServeDistRevalidated(w http.ResponseWriter, req *http.Request, root, rel string, info fs.FileInfo, mime string) bool {
	e, err := phostLoadDistAsset(root, rel, info)
	if err != nil {
		return false
	}
	phostWriteRevalidated(w, req, e, mime)
	return true
}

func phostAcceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		if q, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q="); ok {
			if f, err := strconv.ParseFloat(q, 64); err == nil && f == 0 {
				return false
			}
		}
		return true
	}
	return false
}

func phostETagMatches(header, etag string) bool {
	for _, c := range strings.Split(header, ",") {
		c = strings.TrimSpace(c)
		if c == "*" || strings.TrimPrefix(c, "W/") == etag {
			return true
		}
	}
	return false
}

func phostServeRevalidated(w http.ResponseWriter, req *http.Request, abs, mime string) bool {
	e, err := phostLoadAsset(abs)
	if err != nil {
		return false
	}
	phostWriteRevalidated(w, req, e, mime)
	return true
}

func phostWriteRevalidated(w http.ResponseWriter, req *http.Request, e *phostAssetEntry, mime string) {
	phostWriteCached(w, req, e, mime, "no-cache")
}

func phostWriteCached(w http.ResponseWriter, req *http.Request, e *phostAssetEntry, mime, cacheControl string) {
	body, etag := e.body, e.etag
	gzipped := phostAcceptsGzip(req.Header.Get("Accept-Encoding"))
	if gzipped {
		body, etag = e.gz, e.gzETag
	}
	h := w.Header()
	h.Set("Cache-Control", cacheControl)
	h.Set("ETag", etag)
	h.Set("Vary", "Accept-Encoding")
	if phostETagMatches(req.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", mime)
	if gzipped {
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func phostDistDir(id string) string { return filepath.Join(pluginsRoot(), id, "dist") }

const phostAssetMaxBytes = 32 << 20

func phostDistRoot(id string) (string, error) {
	base, err := filepath.Abs(phostDistDir(id))
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(base)
}

func phostDistFile(id, relative string) (root, rel string, info fs.FileInfo, ok bool) {
	if strings.HasPrefix(relative, "/") || strings.Contains(relative, "\x00") {
		return "", "", nil, false
	}
	root, err := phostDistRoot(id)
	if err != nil {
		return "", "", nil, false
	}
	rel = filepath.Clean(relative)
	info, err = safeStatUnderRoot(root, rel)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", nil, false
	}
	return root, rel, info, true
}

func phostPort(req *http.Request) int {
	host := req.Host
	if host != "" {
		if _, portStr, err := net.SplitHostPort(host); err == nil {
			p := 0
			for _, c := range portStr {
				if c < '0' || c > '9' {
					p = 0
					break
				}
				p = p*10 + int(c-'0')
			}
			if p > 0 {
				return p
			}
		}
	}
	if p := int(servePortActual.Load()); p > 0 {
		return p
	}
	return 0
}

func phostNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "0000000000000000"
	}
	return hex.EncodeToString(b)
}

type phostConfig struct {
	ID      string `json:"id"`
	Port    int    `json:"port"`
	Token   string `json:"token"`
	Origin  string `json:"origin"`
	Theme   string `json:"theme,omitempty"`
	Preset  string `json:"preset,omitempty"`
	Density string `json:"density,omitempty"`
}

const phostThemeCookie = "ssg_theme"

const phostDensityCookie = "ssg_density"

func phostDensity(req *http.Request) string {
	c, err := req.Cookie(phostDensityCookie)
	if err != nil {
		return ""
	}
	switch c.Value {
	case "compact", "spacious":
		return c.Value
	}
	return ""
}

func phostTheme(req *http.Request) string {
	c, err := req.Cookie(phostThemeCookie)
	if err != nil {
		return ""
	}
	if phostCompatTheme(c.Value) == "" {
		return ""
	}
	return c.Value
}

func phostCompatTheme(preset string) string {
	switch preset {
	case "dark", "light", "contrast":
		return preset
	case "ash", "onyx":
		return "dark"
	case "light-dark-sidebar":
		return "light"
	}
	return ""
}

func phostWriteInjectedShell(w http.ResponseWriter, raw []byte, id string, port int, credential, nonce, theme string) {
	phostWriteInjectedShellFull(w, raw, id, port, credential, nonce, theme, "")
}

func phostWriteInjectedShellFull(w http.ResponseWriter, raw []byte, id string, port int, credential, nonce, theme, density string) {
	baseTag := `<base href="/plugins/` + id + `/">`
	csrfMeta := ""
	if credential != "" {
		csrfMeta = `<meta name="ssg-csrf" content="` + credential + `">`
	}
	inject := csrfMeta + phostConfigScriptFull(id, port, credential, nonce, theme, density) + phostHotReplaceScript(nonce)
	navScript := phostNavScript(id, nonce)
	withBase := phostHeadRe().ReplaceAllStringFunc(string(raw), func(m string) string {
		return m + baseTag + navScript + inject
	})
	withBase = phostDocumentTagRe().ReplaceAllStringFunc(withBase, func(tag string) string {
		parts := phostDocumentTagRe().FindStringSubmatch(tag)
		if len(parts) != 3 {
			return tag
		}
		attributes := phostNonceAttrRe().ReplaceAllString(parts[2], "")
		return "<" + parts[1] + attributes + ` nonce="` + nonce + `">`
	})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-CSP-Nonce", nonce)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(withBase))
}

func phostConfigScript(id string, port int, token, nonce string) string {
	return phostConfigScriptThemed(id, port, token, nonce, "")
}

func phostConfigScriptThemed(id string, port int, token, nonce, theme string) string {
	return phostConfigScriptFull(id, port, token, nonce, theme, "")
}

func phostConfigScriptFull(id string, port int, token, nonce, theme, density string) string {
	cfg := phostConfig{ID: id, Port: port, Token: token, Origin: "/plugins/" + id, Theme: phostCompatTheme(theme), Density: density}
	if cfg.Theme != "" && cfg.Theme != theme {
		cfg.Preset = theme
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		b = []byte("{}")
	}
	return `<script nonce="` + nonce + `">window.__SSG_PLUGIN_CONFIG__=` + string(b) + `;</script>`
}

func phostShellHTML(id, entry string, port int, token, nonce string) string {
	return phostShellHTMLThemed(id, entry, port, token, nonce, "")
}

func phostShellHTMLThemed(id, entry string, port int, token, nonce, theme string) string {
	return phostShellHTMLFull(id, entry, port, token, nonce, theme, "")
}

func phostShellHTMLFull(id, entry string, port int, token, nonce, theme, density string) string {
	base := "/plugins/" + id + "/"
	csrfMeta := ""
	if token != "" {
		csrfMeta = `<meta name="ssg-csrf" content="` + token + `">`
	}
	return `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width,initial-scale=1">
    <title>SigmaShake · ` + id + `</title>
    <base href="` + base + `">
    ` + phostNavScript(id, nonce) + `
    ` + csrfMeta + `
    ` + phostConfigScriptFull(id, port, token, nonce, theme, density) + `
    ` + phostHotReplaceScript(nonce) + `
  </head>
  <body>
    <div id="root"></div>
    <script type="module" nonce="` + nonce + `" src="` + entry + `"></script>
  </body>
</html>`
}

const phostNavScriptBody = `(function(){
var id=%s,base=%s,w=window,o=new URL(location.href).origin;
if(w.top===w){
var p=location.pathname;
location.replace("/apps/"+id+"/"+(p.indexOf(base)===0?p.slice(base.length):"")+location.search+location.hash);
return}
document.documentElement.setAttribute("data-ss-embedded","");
function tell(m){w.top.postMessage(m,o)}
function where(){tell({type:"ss:location",href:location.pathname+location.search+location.hash})}
if(document.readyState==="loading")document.addEventListener("DOMContentLoaded",where);else where();
["pushState","replaceState"].forEach(function(k){var f=w.history[k];
w.history[k]=function(){var r=f.apply(this,arguments);where();return r}});
document.addEventListener("click",function(e){
var a=e.target&&e.target.closest&&e.target.closest("a[href]");
if(!a||e.defaultPrevented||e.button||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey||a.getAttribute("target")||a.hasAttribute("download"))return;
var h=a.getAttribute("href"),u;
try{u=new URL(h,document.baseURI)}catch(x){return}
if(u.origin!==o||h.charAt(0)==="#"||(u.hash&&u.pathname===location.pathname&&u.search===location.search))return;
e.preventDefault();
tell({type:"ss:navigate",href:u.pathname+u.search+u.hash})},true);
function typing(e){var t=e.composedPath?e.composedPath()[0]:e.target;
return !!(t&&(t.isContentEditable||(t.closest&&t.closest("input,textarea,select,.xterm"))))}
function go(e,d){if(typing(e))return;e.preventDefault();
try{d<0?w.top.history.back():w.top.history.forward()}
catch(x){tell({type:"ss:history",delta:d})}}
document.addEventListener("keydown",function(e){var d=0;
if(e.altKey&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey)d=e.key==="ArrowLeft"?-1:e.key==="ArrowRight"?1:0;
else if(e.metaKey&&!e.altKey&&!e.ctrlKey&&!e.shiftKey)d=e.key==="["?-1:e.key==="]"?1:0;
if(d)go(e,d)},true);
})();`

func phostNavScript(id, nonce string) string {
	if id == terminalPluginID {
		return ""
	}
	jid, _ := json.Marshal(id)
	jbase, _ := json.Marshal("/plugins/" + id + "/")
	return `<script nonce="` + nonce + `">` + fmt.Sprintf(phostNavScriptBody, jid, jbase) + `</script>`
}

func phostHotReplaceScript(nonce string) string {
	return `<script nonce="` + nonce + `">(function(){try{var b=null,rl=false;function check(){var c=window.__SSG_PLUGIN_CONFIG__,h={};if(c&&c.token)h["X-SigmaShake-Token"]=c.token;fetch("/api/health",{credentials:"same-origin",headers:h}).then(function(r){if(r.status===403){if(b!==null&&!rl){rl=true;location.reload()}return null}return r.json()}).then(function(j){if(!j)return;var id=j&&j.serveBootId;if(b===null){b=id||"";return}if(id&&b&&id!==b)location.reload()}).catch(function(){})}window.addEventListener("message",function(e){var d=e&&e.data;if(!d)return;var t=d.type||d.event;if(t==="spa-updated"||t==="ssg-spa-updated"||t==="serveBootId")location.reload()});setInterval(check,15000);check()}catch(e){}})();</script>`
}

func phostRemovedPlugin(id string) bool {
	return strings.EqualFold(id, removedAgentWorldPluginID)
}

func phostNotInstalled(w http.ResponseWriter, id string) {
	safe := phostSlugSanitizeRe().ReplaceAllString(id, "")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`<!doctype html><meta charset=utf-8><title>Plugin not installed</title>
<pre style="font-family:system-ui;padding:24px;line-height:1.5">
Plugin '` + safe + `' is not installed.

Install via the dashboard: /plugins
Or via CLI: ssg plugins install ` + safe + `
</pre>`))
}

func phostDisabled(w http.ResponseWriter, id string) {
	safe := phostSlugSanitizeRe().ReplaceAllString(id, "")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`<!doctype html><meta charset=utf-8><title>Plugin disabled</title>
<pre style="font-family:system-ui;padding:24px;line-height:1.5">
Plugin '` + safe + `' is installed but disabled.

Re-enable from /plugins.
</pre>`))
}
