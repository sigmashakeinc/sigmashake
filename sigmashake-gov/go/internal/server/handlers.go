package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/resourcelimit"
	"github.com/sigmashakeinc/ssg-go/internal/spaota"
)

var startTime = time.Now()

func (r *Router) isStoreManaged() bool {
	return processStoreManaged()
}

func processStoreManaged() bool {
	execPath, err := os.Executable()
	if err != nil {
		execPath = ""
	}
	return execPathIsStoreManaged(execPath, os.Getenv("SSG_MAS"))
}

func execPathIsStoreManaged(execPath, masEnv string) bool {
	if masEnv == "1" {
		return true
	}
	return strings.Contains(strings.ToLower(execPath), `\windowsapps\`)
}

var serverReady atomic.Int32

func markReady() { serverReady.Store(1) }

func (r *Router) registerRoutes() {
	r.mux.HandleFunc("GET /healthz", r.handleHealthz)
	r.mux.HandleFunc("GET /readyz", r.handleReadyz)
	r.mux.HandleFunc("GET /api/health", r.handleAPIHealth)

	r.mux.HandleFunc("GET /api/events", r.hub.handleSSE)
	r.mux.HandleFunc("GET /api/events/stats", r.hub.handleSSEStats)
	r.registerWhoami()
	r.registerOperatorsAdmin()

	r.registerApprovals()
	r.registerAutostart()
	r.registerEvalMode()
	r.registerRules()
	r.registerRuleCategories()
	r.registerAllowedDomains()
	r.registerAllowlist()
	r.registerAudit()
	r.registerGraphTree()
	r.registerTokenomics()
	r.registerStats()
	r.registerAgentOSActivity()
	r.registerHubPlugins()
	r.registerMisc()
	r.registerNotifications()
	r.registerAuth()
	r.registerSleepMode()
	r.registerSessionBanner()
	r.registerChangelog()
	r.registerDetectStack()
	r.registerSelfProtection()
	r.registerBudget()
	r.registerAIGenerate()
	r.registerUsageLimit()
	r.registerTokenUsage()
	r.registerCountersJSON()
	r.registerStreamState()
	r.registerPickFile()
	r.registerBrowseDir()
	r.registerRuleTriggers()
	r.registerConfigGuard()
	r.registerResourceGuard()
	r.registerFirewall()
	r.registerSecurity()
	r.registerLifecycleShutdown()
	r.registerDebugProfile()

	r.registerProjectsJSON()
	r.registerWorkspaceContext()
	r.registerWorkspaceProjects()
	r.registerWorkspaceHealth()
	r.registerWorkspaceSettings()
	r.registerResourceLimits()
	r.registerWorkspaceAiNative()
	r.registerWorkspaceCreate()
	r.registerWorkspaceEdit()
	r.registerWorkspaceFleet()
	r.registerWorkspaceInfrastructure()
	r.registerWorkspaceTestReport()
	r.registerWorkspaceRun()
	r.registerWorkspaceAttention()
	r.registerWorkspaceCertify()
	r.registerWorkspaceHarnessParity()
	r.registerWorkspaceSsgFeatureParity()
	r.registerPrivateRoutes()
	r.registerFactory()
	r.registerDictate()
	r.registerPluginHost()
	r.registerTerminalPlugin()
	r.registerAgentOSPlugin()
	r.registerAgenticPlugins()
	r.registerSsgUpdate()
	r.registerTerminal()
	r.registerTerminalAccept()
	r.registerTerminalDiskCleanup()
	r.registerTerminalWorktrees()
	r.registerTerminalNetworkAllow()
	r.registerScan()
	r.registerTerminalHibernate()
	r.registerChatbridge()
	r.registerDiscordPlugin()

	r.registerVoice()

	r.mux.HandleFunc("GET /assets/", r.handleAsset)
	r.mux.HandleFunc("GET /", r.handleSPA)
}

func (r *Router) handleHealthz(w http.ResponseWriter, req *http.Request) {
	uptime := time.Since(startTime).Milliseconds()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"uptime_ms": uptime,
	})
}

func (r *Router) handleReadyz(w http.ResponseWriter, req *http.Request) {
	if serverReady.Load() != 0 {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	} else {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
	}
}

func (r *Router) handleAPIHealth(w http.ResponseWriter, req *http.Request) {
	snap := r.healthSnap.read(r)
	ruleCount, healthy := snap.rules, snap.healthy

	mode := evalModeReadState().Mode

	storeManaged := r.isStoreManaged()

	var latestNpmVersion string
	var updateAvailable bool
	if !storeManaged {
		r.triggerUpdateCheck()

		r.updateCheckMu.Lock()
		latestNpmVersion = r.updateCheckLatest
		r.updateCheckMu.Unlock()

		updateAvailable = updateOffered(latestNpmVersion, r.version)
	}

	healthResp := map[string]any{
		"ok":                true,
		"healthy":           healthy,
		"version":           r.version,
		"commit":            r.commit,
		"commitUnix":        r.commitUnix,
		"pid":               os.Getpid(),
		"instance":          r.instance,
		"lastEval":          r.store.LastEvalMs(),
		"rules":             ruleCount,
		"pending":           r.store.PendingCount(),
		"mode":              mode,
		"probe21ReleaseKey": ppAptPinnedFPR,
		"askApproverLive":   r.approverLive(time.Now()),
		"configGuard":       snap.configGuard,
		"memoryGuard":       snap.memoryGuard,
		"startedAt":         startTime.UnixMilli(),
		"serveBootId":       r.serveBootID,
		"auth_caps":         CurrentAuthCaps(),
		"spaVersion":        spaota.CurrentVersion(),
		"spaDigest":         spaota.CurrentDigest(),
		"updateAvailable":   updateAvailable,
		"latestVersion":     latestNpmVersion,
		"storeManaged":      storeManaged,
		"resourceLimits": func() map[string]any {
			rlCfg, _ := resourcelimit.Load()
			rlApplied := resourcelimit.Apply(rlCfg)
			return map[string]any{
				"config":  rlCfg,
				"applied": rlApplied,
			}
		}(),
		"resourceGuard":    snap.resourceGuard,
		"snapshotAgeMs":    snap.ageMs,
		"rbacAuditDropped": r.rbacAuditDropped(),
	}
	for k, v := range r.rbacAuditHealthFields() {
		healthResp[k] = v
	}
	if snap.cold {
		healthResp["snapshotCold"] = true
	}

	if sup := os.Getenv("SSG_SUPERVISOR"); sup != "" {
		healthResp["supervisor"] = sup
	}

	if isLoopbackRemote(req.RemoteAddr) {
		if exe, err := os.Executable(); err == nil {
			healthResp["binaryPath"] = exe
		}
	}

	writeJSON(w, http.StatusOK, healthResp)
}

const updateCheckInterval = time.Hour

const updateCheckManifestURL = "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/cli-latest.json"

func (r *Router) triggerUpdateCheck() {
	if r.isStoreManaged() {
		return
	}

	r.updateCheckMu.Lock()
	stale := r.updateCheckCheckedAt.IsZero() || time.Since(r.updateCheckCheckedAt) > updateCheckInterval
	r.updateCheckMu.Unlock()

	if !stale {
		return
	}
	if !r.updateCheckInflight.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer r.updateCheckInflight.Store(false)
		latest, ok := fetchLatestCLIVersion()
		if !ok {
			return
		}
		r.updateCheckMu.Lock()
		r.updateCheckLatest = latest
		r.updateCheckCheckedAt = time.Now()
		r.updateCheckMu.Unlock()
	}()
}

func fetchLatestCLIVersion() (string, bool) {
	client := &netHTTPClientForUpdateCheck
	req, err := http.NewRequestWithContext(
		context.Background(), http.MethodGet, updateCheckManifestURL, nil,
	)
	if err != nil {
		return "", false
	}
	req.Header.Set("Accept", "application/json")
	resp, err := (*client).Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var payload struct {
		Version string `json:"version"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload) != nil {
		return "", false
	}
	v := strings.TrimPrefix(strings.TrimSpace(payload.Version), "v")
	if v == "" {
		return "", false
	}
	return v, true
}

var netHTTPClientForUpdateCheck = http.Client{Timeout: 10 * time.Second, CheckRedirect: updateCheckRedirect}

func updateCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("stopped after 5 redirects")
	}
	host := strings.ToLower(req.URL.Hostname())
	if req.URL.Scheme != "https" || (host != "github.com" && !strings.HasSuffix(host, ".githubusercontent.com")) {
		return errors.New("update check redirect refused: " + host)
	}
	return nil
}

func parseSemverParts(s string) [3]int {
	parts := strings.SplitN(strings.TrimPrefix(s, "v"), ".", 3)
	var out [3]int
	for i, p := range parts {
		out[i] = parseSemverNum(p)
	}
	return out
}

func parseSemverNum(p string) int {
	n := 0
	for _, ch := range p {
		if ch < '0' || ch > '9' {
			break
		}
		n = n*10 + int(ch-'0')
	}
	return n
}

func semverGT(a, b string) bool {
	av, bv := parseSemverParts(a), parseSemverParts(b)
	for i := range 3 {
		if av[i] > bv[i] {
			return true
		}
		if av[i] < bv[i] {
			return false
		}
	}
	return false
}

func (r *Router) handleAsset(w http.ResponseWriter, req *http.Request) {
	filename := strings.TrimPrefix(req.URL.Path, "/assets/")
	if filename == "" || strings.Contains(filename, "..") ||
		strings.Contains(filename, "/") || strings.Contains(filename, "\x00") {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	if served := serveOTAAsset(w, req, filename); served {
		return
	}

	if served := serveEmbeddedAsset(w, req, filename); served {
		return
	}

	http.Error(w, "Not Found", http.StatusNotFound)
}

func serveOTAAsset(w http.ResponseWriter, req *http.Request, filename string) bool {
	body, digest, ok := spaota.ReadVerified("assets/" + filename)
	if !ok || len(body) == 0 {
		return false
	}
	phostWriteCached(w, req, otaAssetEntry(body, digest), assetContentType(filename), assetCacheControl(filename))
	return true
}

var otaEntryCache sync.Map

func otaAssetEntry(body []byte, digest string) *phostAssetEntry {
	if v, ok := otaEntryCache.Load(digest); ok {
		return v.(*phostAssetEntry)
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(body)
	_ = zw.Close()
	tag := digest[:32]
	e := &phostAssetEntry{
		size:   int64(len(body)),
		body:   body,
		gz:     buf.Bytes(),
		etag:   `"` + tag + `"`,
		gzETag: `"` + tag + `-gzip"`,
	}
	otaEntryCache.Store(digest, e)
	pruneOTAEntryCache(digest)
	return e
}

func pruneOTAEntryCache(keep string) {
	otaEntryCache.Range(func(k, _ any) bool {
		if d, ok := k.(string); ok && d != keep && !spaota.LiveDigest(d) {
			otaEntryCache.Delete(k)
		}
		return true
	})
}

func (r *Router) handleSPA(w http.ResponseWriter, req *http.Request) {
	if strings.HasPrefix(req.URL.Path, "/api/") {
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error": "not_found",
			"path":  req.URL.Path,
		})
		return
	}

	if strings.Contains(path.Clean("/"+req.URL.Path), "..") {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	if shell, _, ok := spaota.ReadVerified("index.html"); ok && len(shell) > 0 {
		serveSPAShell(w, req, r.injectShellMetas(req, string(shell)))
		return
	}

	if shell := embeddedIndexHTML(); shell != "" {
		serveSPAShell(w, req, r.injectShellMetas(req, shell))
		return
	}

	fallback := `<!DOCTYPE html>
<html lang="en">
<head><meta charset="UTF-8"><title>SigmaShake Governance</title>
<style>body{background:#0a0a0a;color:#e0e0e0;font-family:system-ui;padding:2rem}</style>
</head><body>
<h2>Dashboard client not built</h2>
<p>Run <code>bun run build:client</code> in <code>sigmashake-gov/</code> to build the React dashboard,
then rebuild the Go binary to embed it.</p>
</body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(r.injectShellMetas(req, fallback)))
}

func serveSPAShell(w http.ResponseWriter, req *http.Request, shell string) {
	phostWriteRevalidated(w, req, phostNewAssetEntry([]byte(shell), time.Time{}, int64(len(shell))), "text/html; charset=utf-8")
}

func injectCSRFMeta(shell, token string) string {
	if token == "" || strings.Contains(shell, `name="ssg-csrf"`) {
		return shell
	}
	meta := `<meta name="ssg-csrf" content="` + html.EscapeString(token) + `">`
	if i := strings.Index(shell, "</head>"); i >= 0 {
		return shell[:i] + "    " + meta + "\n  " + shell[i:]
	}
	return meta + "\n" + shell
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(b)
}
