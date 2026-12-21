package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/hubmanifest"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var pluginsPackIDRE = lazyRe(`^[a-z0-9][a-z0-9-]{0,63}$`)
var pluginsNavQueryKeyRE = lazyRe(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
var pluginsNavQueryValueRE = lazyRe(`^[A-Za-z0-9._~:+-]{1,255}$`)

const hubDiscontinuedMessage = "The SigmaShake Hub is discontinued."

var errHubDiscontinued = errors.New("the SigmaShake Hub is discontinued")

func hubAPIURL() string {
	return os.Getenv("SSG_HUB_API_URL")
}

func writeHubDiscontinued(w http.ResponseWriter) {
	writeJSON(w, http.StatusGone, map[string]any{
		"ok":      false,
		"error":   "hub_discontinued",
		"message": hubDiscontinuedMessage,
	})
}

const (
	hubAPITimeout = 5 * time.Second
	hubUserAgent  = "ssg-dashboard"
)

func hubRulesetIDValid(id string) bool {
	if len(id) == 0 || len(id) > 63 {
		return false
	}
	if !hubIDAlnum(id[0]) {
		return false
	}
	for i := 1; i < len(id); i++ {
		if c := id[i]; !hubIDAlnum(c) && c != '-' {
			return false
		}
	}
	return true
}

func hubIDAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

var pluginsCategoryWhitelist = []string{
	"tools", "observability", "productivity", "integrations", "developer",
}

var hubHTTPClient = &http.Client{Timeout: hubAPITimeout, CheckRedirect: hubStripCredentialOnRedirect}

func hubConfiguredOrigin() string {
	u, err := url.Parse(hubAPIURL())
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func hubStripCredentialOnRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	origin := req.URL.Scheme + "://" + req.URL.Host
	if origin != hubConfiguredOrigin() {
		req.Header.Del("Authorization")
	}
	return nil
}

func (r *Router) registerHubPlugins() {
	r.mux.HandleFunc("GET /api/json/hub", r.handleHubList)
	r.mux.HandleFunc("GET /api/json/hub/installed", r.handleHubInstalled)
	r.mux.HandleFunc("GET /api/json/hub/{id}", r.handleHubDetail)
	r.mux.HandleFunc("POST /api/hub/install", r.handleHubInstall)
	r.mux.HandleFunc("POST /api/hub/uninstall", r.handleHubUninstall)
	r.mux.HandleFunc("POST /api/hub/gh-connect", r.handleHubGhConnect)
	r.mux.HandleFunc("POST /api/hub/device-start", r.handleHubDeviceStart)
	r.mux.HandleFunc("GET /api/hub/device-poll", r.handleHubDevicePoll)
	r.mux.HandleFunc("POST /api/hub/publish", r.handleHubPublish)
	r.mux.HandleFunc("POST /api/hub/disconnect", r.handleHubDisconnect)

	r.mux.HandleFunc("GET /api/json/plugins", r.handlePluginsList)
	r.mux.HandleFunc("GET /api/json/plugins/manifest", r.handlePluginsManifest)
	r.mux.HandleFunc("GET /api/json/plugins/available", r.handlePluginsAvailable)
	r.mux.HandleFunc("GET /api/json/plugins/categories", r.handlePluginsCategories)
	r.mux.HandleFunc("GET /api/json/plugins/updates", r.handlePluginsUpdates)
	r.mux.HandleFunc("POST /api/json/plugins/install", r.handlePluginsInstall)
	r.mux.HandleFunc("POST /api/json/plugins/update", r.handlePluginsUpdate)
	r.mux.HandleFunc("POST /api/json/plugins/uninstall", r.handlePluginsUninstall)
	r.mux.HandleFunc("POST /api/json/plugins/enable", r.handlePluginsEnable)
	r.mux.HandleFunc("POST /api/json/plugins/disable", r.handlePluginsDisable)
	r.mux.HandleFunc("POST /api/json/plugins/reload", r.handlePluginsReload)
	r.mux.HandleFunc("POST /api/json/plugins/grant", r.handlePluginsGrant)
	r.mux.HandleFunc("POST /api/json/plugins/revoke", r.handlePluginsRevoke)

	r.mux.HandleFunc("GET /api/json/adapters", r.handleAdaptersList)
	r.mux.HandleFunc("GET /api/json/adapters/recent", r.handleAdaptersRecent)
	r.mux.HandleFunc("GET /api/json/adapters/toggles", r.handleAdaptersToggles)
	r.mux.HandleFunc("POST /api/json/adapters/install", r.handleAdaptersInstall)
	r.mux.HandleFunc("POST /api/json/adapters/active", r.handleAdaptersActive)
	r.mux.HandleFunc("POST /api/json/adapters/toggles", r.handleAdaptersTogglesPost)

	r.mux.HandleFunc("GET /api/json/profile", r.handleProfile)
}

func hubGetLive(req *http.Request, apiPath string, v any) (status int, err error) {
	httpReq, e := hubNewRequest(req.Context(), apiPath)
	if e != nil {
		return -1, e
	}
	status, body, e := hubFetch(httpReq)
	if e != nil {
		return status, e
	}
	return status, hubDecode(body, v)
}

func hubNewRequest(ctx context.Context, apiPath string) (*http.Request, error) {
	base := hubAPIURL()
	if base == "" {
		return nil, errHubDiscontinued
	}
	full := strings.TrimRight(base, "/") + apiPath
	httpReq, e := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
	if e != nil {
		return nil, e
	}
	httpReq.Header.Set("User-Agent", hubUserAgent)
	httpReq.Header.Set("Accept", "application/json")
	return httpReq, nil
}

func hubFetch(httpReq *http.Request) (status int, body []byte, err error) {
	resp, e := hubHTTPClient.Do(httpReq)
	if e != nil {
		return -1, nil, e
	}
	defer func() { _ = resp.Body.Close() }()
	body, e = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if e != nil {
		return resp.StatusCode, nil, e
	}
	return resp.StatusCode, body, nil
}

func hubDecode(body []byte, v any) error {
	if v != nil && len(body) > 0 {
		return json.Unmarshal(body, v)
	}
	return nil
}

var (
	hubCacheTTL      = 60 * time.Second
	hubCacheMaxStale = 24 * time.Hour
	hubCacheMaxItems = 64
	hubCacheMaxBody  = 512 << 10
	hubCacheNow      = time.Now
)

type hubCacheEntry struct {
	status int
	body   []byte
	at     time.Time
}

type hubFlight struct {
	done   chan struct{}
	status int
	body   []byte
	err    error
}

var hubCache = struct {
	mu       sync.Mutex
	entries  map[string]hubCacheEntry
	inflight map[string]*hubFlight
}{entries: map[string]hubCacheEntry{}, inflight: map[string]*hubFlight{}}

func hubCacheReset() {
	hubCache.mu.Lock()
	hubCache.entries = map[string]hubCacheEntry{}
	hubCache.inflight = map[string]*hubFlight{}
	hubCache.mu.Unlock()
}

func hubCacheKey(httpReq *http.Request) string {
	return httpReq.URL.String()
}

func hubStartFlight(key string) (f *hubFlight, isNew bool) {
	if f = hubCache.inflight[key]; f != nil {
		return f, false
	}
	f = &hubFlight{done: make(chan struct{})}
	hubCache.inflight[key] = f
	return f, true
}

func hubRunFlight(key string, f *hubFlight, httpReq *http.Request) {
	f.status, f.body, f.err = hubFetch(httpReq)
	hubCache.mu.Lock()
	if hubCache.inflight[key] == f {
		delete(hubCache.inflight, key)
		hubSettleFlight(key, f)
	}
	hubCache.mu.Unlock()
	close(f.done)
}

func hubSettleFlight(key string, f *hubFlight) {
	switch {
	case f.err == nil && f.status >= 200 && f.status < 300:
		if len(f.body) <= hubCacheMaxBody && (len(f.body) == 0 || json.Valid(f.body)) {
			hubCacheStore(key, hubCacheEntry{status: f.status, body: f.body, at: hubCacheNow()})
		}
	case f.err == nil && f.status < 500:
		delete(hubCache.entries, key)
	}
}

func hubCacheStore(key string, e hubCacheEntry) {
	hubCache.entries[key] = e
	if len(hubCache.entries) <= hubCacheMaxItems {
		return
	}
	now := hubCacheNow()
	for k, v := range hubCache.entries {
		if now.Sub(v.at) > hubCacheMaxStale {
			delete(hubCache.entries, k)
		}
	}
	for len(hubCache.entries) > hubCacheMaxItems {
		oldest, first := "", true
		var oldestAt time.Time
		for k, v := range hubCache.entries {
			if first || v.at.Before(oldestAt) {
				oldest, oldestAt, first = k, v.at, false
			}
		}
		delete(hubCache.entries, oldest)
	}
}

func hubGet(req *http.Request, apiPath string, v any) (status int, err error) {
	httpReq, e := hubNewRequest(req.Context(), apiPath)
	if e != nil {
		return -1, e
	}
	key := hubCacheKey(httpReq)
	now := hubCacheNow()

	hubCache.mu.Lock()
	if ent, ok := hubCache.entries[key]; ok && now.Sub(ent.at) <= hubCacheMaxStale {
		if now.Sub(ent.at) > hubCacheTTL {
			if f, isNew := hubStartFlight(key); isNew {
				bg := httpReq.WithContext(context.WithoutCancel(req.Context()))
				go hubRunFlight(key, f, bg)
			}
		}
		hubCache.mu.Unlock()
		return ent.status, hubDecode(ent.body, v)
	}
	f, isNew := hubStartFlight(key)
	hubCache.mu.Unlock()
	if isNew {
		go hubRunFlight(key, f, httpReq.WithContext(context.WithoutCancel(req.Context())))
	}
	select {
	case <-f.done:
	case <-req.Context().Done():
		return -1, req.Context().Err()
	}
	if f.err != nil {
		return f.status, f.err
	}
	return f.status, hubDecode(f.body, v)
}

var hubWarmPaths = []string{
	"/rulesets?limit=20&page=0",
	"/plugins?page=0",
	"/plugins?page=0&sort=popular",
	"/plugins?limit=100",
}

func hubWarmConnected() bool {
	u, err := url.Parse(hubAPIURL())
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	return true
}

func hubWarmOne(ctx context.Context, apiPath string) {
	httpReq, err := hubNewRequest(ctx, apiPath)
	if err != nil {
		return
	}
	key := hubCacheKey(httpReq)
	hubCache.mu.Lock()
	if _, ok := hubCache.entries[key]; ok {
		hubCache.mu.Unlock()
		return
	}
	f, isNew := hubStartFlight(key)
	hubCache.mu.Unlock()
	if !isNew {
		select {
		case <-f.done:
		case <-ctx.Done():
		}
		return
	}
	hubRunFlight(key, f, httpReq)
}

func hubWarm(ctx context.Context) {
	if !hubWarmConnected() {
		return
	}
	for _, p := range hubWarmPaths {
		if ctx.Err() != nil {
			return
		}
		hubWarmOne(ctx, p)
	}
}

func (r *Router) startHubWarmOutsideTests() {
	if testing.Testing() {
		return
	}
	r.tokenomicsGo(hubWarm)
}

type hubCategoryCount struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
}

type hubRulesetSummary struct {
	ID             string             `json:"id"`
	Title          string             `json:"title"`
	Author         string             `json:"author"`
	RuleCount      int                `json:"rule_count"`
	Technologies   []string           `json:"technologies"`
	DownloadCount  int                `json:"download_count"`
	Version        int                `json:"version"`
	TestedVersions []string           `json:"tested_versions"`
	Categories     []hubCategoryCount `json:"categories,omitempty"`
	Installed      *bool              `json:"installed,omitempty"`
}

type hubListResponse struct {
	Data    []hubRulesetSummary `json:"data"`
	Page    int                 `json:"page"`
	Limit   int                 `json:"limit"`
	HasMore bool                `json:"has_more"`
}

func hubFiltersToQuery(q url.Values) string {
	page := 0
	if p, err := strconv.Atoi(q.Get("page")); err == nil && p > 0 {
		page = p
	}
	params := url.Values{}
	params.Set("limit", "20")
	params.Set("page", strconv.Itoa(page))
	for _, f := range hubFilterClips {
		if v := hubClipParam(q, f.key, f.max); v != "" {
			params.Set(f.param, v)
		}
	}
	if sortV := hubClipParam(q, "sort", 20); sortV != "" && sortV != "downloads" {
		params.Set("sort", sortV)
	}
	return params.Encode()
}

var hubFilterClips = []struct {
	param, key string
	max        int
}{
	{"q", "search", 100},
	{"tech", "tech", 50},
	{"decision", "decision", 20},
	{"severity", "severity", 20},
	{"rule_range", "rule_range", 10},
	{"category", "category", 40},
}

func hubClipParam(q url.Values, key string, max int) string {
	v := q.Get(key)
	if len(v) > max {
		v = v[:max]
	}
	return v
}

func (r *Router) handleHubList(w http.ResponseWriter, req *http.Request) {
	qs := hubFiltersToQuery(req.URL.Query())
	var data hubListResponse
	status, err := hubGet(req, "/rulesets?"+qs, &data)
	if errors.Is(err, errHubDiscontinued) {
		writeHubDiscontinued(w)
		return
	}
	if err != nil || status < 200 || status >= 300 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "Could not reach hub"})
		return
	}
	if data.Data == nil {
		data.Data = []hubRulesetSummary{}
	}
	installed := hubInstalledIDSet()
	rulesDir := r.rulesDir()
	for i := range data.Data {
		v := hubIsRulesetInstalled(data.Data[i].ID, data.Data[i].Technologies, installed, rulesDir)
		data.Data[i].Installed = &v
	}
	writeJSON(w, http.StatusOK, data)
}

func (r *Router) handleHubDetail(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if len(id) > 64 {
		id = id[:64]
	}
	if !hubRulesetIDValid(id) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid ruleset ID"})
		return
	}

	if detail := r.hubManifestDetail(id); detail != nil {
		writeJSON(w, http.StatusOK, detail)
		return
	}

	var raw json.RawMessage
	status, err := hubGetLive(req, "/rulesets/"+id, &raw)
	if errors.Is(err, errHubDiscontinued) {
		writeHubDiscontinued(w)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "Could not reach hub"})
		return
	}
	hubWriteDetailUpstream(w, status, raw)
}

func hubWriteDetailUpstream(w http.ResponseWriter, status int, raw json.RawMessage) {
	if status < 200 || status >= 300 {
		writeJSON(w, status, map[string]any{"error": "Hub returned " + strconv.Itoa(status)})
		return
	}
	if !hubLooksLikeRuleset(raw) {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "Invalid hub response"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func hubLooksLikeRuleset(raw json.RawMessage) bool {
	var probe struct {
		ID        *string         `json:"id"`
		Title     *string         `json:"title"`
		Author    *string         `json:"author"`
		RuleCount *float64        `json:"rule_count"`
		Rules     json.RawMessage `json:"rules"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return false
	}
	if probe.ID == nil || probe.Title == nil || probe.Author == nil || probe.RuleCount == nil {
		return false
	}
	rules := strings.TrimSpace(string(probe.Rules))
	return strings.HasPrefix(rules, "[")
}

type hubFlatInstall struct {
	ID          string   `json:"id"`
	Version     string   `json:"version"`
	Hash        string   `json:"hash"`
	Path        string   `json:"path"`
	Files       []string `json:"files"`
	InstalledAt int64    `json:"installed_at"`
	InSync      bool     `json:"in_sync"`
	DriftReason *string  `json:"drift_reason,omitempty"`
}

func hubPinsPath() string { return config.Path("hub-pins.json") }

type hubSyncStatus struct {
	InSync      bool
	DriftReason string
}

func hubCheckLocalSync(install hubInstallEntry) hubSyncStatus {
	if _, err := os.Stat(install.Path); err != nil {
		return hubSyncStatus{DriftReason: "rules directory missing"}
	}
	if len(install.Files) == 0 {
		return hubSyncStatus{InSync: true}
	}
	for _, f := range install.Files {
		full := filepath.Join(install.Path, f)
		info, err := os.Stat(full)
		if err != nil {
			if os.IsNotExist(err) {
				return hubSyncStatus{DriftReason: f + " missing on disk"}
			}
			return hubSyncStatus{DriftReason: "cannot stat " + f}
		}
		if info.Size() == 0 {
			return hubSyncStatus{DriftReason: f + " is empty"}
		}
	}
	return hubSyncStatus{InSync: true}
}

type hubInstallEntry struct {
	Path        string   `json:"path"`
	Files       []string `json:"files"`
	InstalledAt int64    `json:"installed_at"`
}

type hubPin struct {
	Hash     string            `json:"hash"`
	Installs []hubInstallEntry `json:"installs"`
}

func hubLoadPins() map[string]hubPin {
	out := map[string]hubPin{}
	raw, err := os.ReadFile(hubPinsPath())
	if err != nil {
		return out
	}
	var rawMap map[string]json.RawMessage
	if json.Unmarshal(raw, &rawMap) != nil {
		return out
	}
	for key, val := range rawMap {
		out[key] = hubNormalizePin(val)
	}
	return out
}

func hubNormalizePin(val json.RawMessage) hubPin {
	var s string
	if json.Unmarshal(val, &s) == nil {
		return hubPin{Hash: s, Installs: []hubInstallEntry{}}
	}
	var p hubPin
	if json.Unmarshal(val, &p) != nil {
		return hubPin{Installs: []hubInstallEntry{}}
	}
	filtered := make([]hubInstallEntry, 0, len(p.Installs))
	for _, e := range p.Installs {
		if len(e.Files) == 0 && e.InstalledAt == 0 {
			continue
		}
		if e.Files == nil {
			e.Files = []string{}
		}
		filtered = append(filtered, e)
	}
	p.Installs = filtered
	return p
}

func hubFlattenInstalls() []hubFlatInstall {
	pins := hubLoadPins()
	out := []hubFlatInstall{}
	for key, pin := range pins {
		id, version := hubSplitPinKey(key)
		for _, inst := range pin.Installs {
			files := inst.Files
			if files == nil {
				files = []string{}
			}
			sync := hubCheckLocalSync(inst)
			entry := hubFlatInstall{
				ID:          id,
				Version:     version,
				Hash:        pin.Hash,
				Path:        inst.Path,
				Files:       files,
				InstalledAt: inst.InstalledAt,
				InSync:      sync.InSync,
			}
			if !sync.InSync {
				reason := sync.DriftReason
				entry.DriftReason = &reason
			}
			//goperf:ignore GP003 count is the sum of installs over all pins, not known before the loop
			out = append(out, entry)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func hubSplitPinKey(key string) (id, version string) {
	if at := strings.IndexByte(key, '@'); at >= 0 {
		return key[:at], key[at+1:]
	}
	return key, ""
}

type HubPruneCandidate struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func HubPruneCandidates() []HubPruneCandidate {
	out := []HubPruneCandidate{}
	for _, fi := range hubFlattenInstalls() {
		if _, err := os.Stat(fi.Path); err != nil && os.IsNotExist(err) {
			out = append(out, HubPruneCandidate{
				ID:     fi.ID,
				Path:   fi.Path,
				Reason: "install path does not exist",
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func HubPruneApply(candidates []HubPruneCandidate) {
	for _, c := range candidates {
		hubRemoveInstall(c.ID, c.Path)
	}
}

func hubInstalledIDSet() map[string]bool {
	set := map[string]bool{}
	for key, pin := range hubLoadPins() {
		if len(pin.Installs) > 0 {
			id, _ := hubSplitPinKey(key)
			set[id] = true
		}
	}
	return set
}

func hubIsRulesetInstalled(id string, technologies []string, pinned map[string]bool, rulesDir string) bool {
	if pinned[id] {
		return true
	}
	if len(technologies) == 0 {
		return false
	}
	for _, tech := range technologies {
		if _, err := os.Stat(filepath.Join(rulesDir, tech+".rules")); err != nil {
			return false
		}
	}
	return true
}

func (r *Router) handleHubInstalled(w http.ResponseWriter, req *http.Request) {
	installs := hubFlattenInstalls()
	seen := map[string]bool{}
	installed := []string{}
	for _, i := range installs {
		if !seen[i.ID] {
			seen[i.ID] = true
			installed = append(installed, i.ID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installed": installed,
		"installs":  installs,
	})
}

func hubWantsJSON(req *http.Request) bool {
	return strings.Contains(req.Header.Get("Accept"), "application/json")
}

func hubReadIDPath(req *http.Request) (id, path string) {
	ct := req.Header.Get("Content-Type")
	if strings.Contains(ct, "application/json") {
		var body struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		}
		if readJSONBody(req, &body) == nil {
			return strings.TrimSpace(body.ID), strings.TrimSpace(body.Path)
		}
		return "", ""
	}
	if err := req.ParseForm(); err == nil {
		return strings.TrimSpace(req.PostFormValue("id")), strings.TrimSpace(req.PostFormValue("path"))
	}
	return "", ""
}

func hubComputeContentHash(rules []hubRule) string {
	sorted := make([]hubRule, len(rules))
	copy(sorted, rules)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	parts := make([]string, len(sorted))
	for i, rl := range sorted {
		parts[i] = rl.RawText
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n---\n")))
	return hex.EncodeToString(sum[:])
}

func (r *Router) handleHubInstall(w http.ResponseWriter, req *http.Request) {
	if config.IsMAS() {
		hubInstallEnvelope(w, req, http.StatusForbidden, false, "Hub install is disabled in App Store builds")
		return
	}
	id, path := hubReadIDPath(req)
	if id == "" {
		hubInstallEnvelope(w, req, http.StatusBadRequest, false, "Invalid request")
		return
	}
	if !hubRulesetIDValid(id) {
		hubInstallEnvelope(w, req, http.StatusBadRequest, false, "Invalid ruleset ID")
		return
	}

	if preset, ok := getStarterPreset(id); ok {
		r.hubInstallPreset(w, req, id, path, preset)
		return
	}

	installDir := hubResolveInstallDir(r.rulesDir(), path)
	res := r.installHubRuleset(req, id, installDir)
	hubWriteInstallResult(w, req, id, installDir, res)
}

func (r *Router) hubInstallPreset(w http.ResponseWriter, req *http.Request, id, path string, preset starterPreset) {
	installDir := hubResolveInstallDir(r.rulesDir(), path)
	files, already, err := r.installStarterPreset(req.Context(), id, preset, installDir)
	if err != nil {
		hubInstallEnvelope(w, req, http.StatusInternalServerError, false,
			"Could not install "+preset.Filename+": "+err.Error())
		return
	}
	if already {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"already_installed": true,
			"ruleset_id":        id,
			"path":              installDir,
			"message":           id + " — already installed at " + installDir,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"already_installed": false,
		"ruleset_id":        id,
		"title":             id,
		"files_written":     files,
		"path":              installDir,
		"message":           "Installed " + id + " at " + installDir,
	})
}

func hubWriteInstallResult(w http.ResponseWriter, req *http.Request, id, installDir string, res hubInstallResult) {
	if res.errMsg != "" {
		hubInstallEnvelope(w, req, res.status, false, res.errMsg)
		return
	}
	if res.already {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"already_installed": true,
			"ruleset_id":        id,
			"path":              installDir,
			"message":           "Already installed at " + installDir,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"already_installed": false,
		"ruleset_id":        id,
		"title":             res.title,
		"files_written":     res.files,
		"path":              installDir,
		"message":           "Installed " + res.title + " → " + installDir,
	})
}

func (r *Router) handleHubUninstall(w http.ResponseWriter, req *http.Request) {
	id, path := hubReadIDPath(req)
	if id == "" {
		hubInstallEnvelope(w, req, http.StatusBadRequest, false, "Invalid request")
		return
	}
	if !hubRulesetIDValid(id) {
		hubInstallEnvelope(w, req, http.StatusBadRequest, false, "Invalid ruleset ID")
		return
	}

	if preset, ok := getStarterPreset(id); ok {
		files, err := r.uninstallStarterPreset(req.Context(), id, preset)
		if err != nil {
			hubInstallEnvelope(w, req, http.StatusInternalServerError, false,
				"Could not uninstall "+id+": "+err.Error())
			return
		}
		if len(files) == 0 {
			hubInstallEnvelope(w, req, http.StatusNotFound, false, id+" is not installed")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"ruleset_id":    id,
			"files_removed": files,
			"message":       "Uninstalled " + id,
		})
		return
	}

	removed, matched := r.uninstallHubRuleset(req, id, path)
	if len(removed) == 0 && !matched {
		hubInstallEnvelope(w, req, http.StatusOK, false, "No installed files found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"ruleset_id":    id,
		"files_removed": removed,
		"message":       "Uninstalled " + id,
	})
}

func hubInstallEnvelope(w http.ResponseWriter, req *http.Request, status int, ok bool, msg string) {
	if ok {
		writeJSON(w, status, map[string]any{"ok": true, "message": msg})
	} else {
		writeJSON(w, status, map[string]any{"ok": false, "error": msg})
	}
}

type hubRule struct {
	Name       string `json:"name"`
	Technology string `json:"technology"`
	RawText    string `json:"raw_text"`
}

type hubRulesetDetail struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Version     int       `json:"version"`
	ContentHash *string   `json:"content_hash"`
	Rules       []hubRule `json:"rules"`
}

type hubInstallResult struct {
	files   []string
	already bool
	title   string
	status  int
	errMsg  string
}

func (r *Router) installHubRuleset(req *http.Request, id, installDir string) hubInstallResult {
	if config.IsMAS() {
		return hubInstallResult{status: http.StatusForbidden, errMsg: "Hub install is disabled in App Store builds"}
	}

	if abs, e := filepath.Abs(installDir); e == nil {
		installDir = abs
	}
	if starterAlreadyPinned(id, installDir) {
		return hubInstallResult{already: true, title: id}
	}

	if res, handled := r.installFromManifest(req.Context(), id, installDir); handled {
		return res
	}

	return r.installHubRulesetLegacy(req, id, installDir)
}

func (r *Router) installHubRulesetLegacy(req *http.Request, id, installDir string) hubInstallResult {
	var raw json.RawMessage
	st, err := hubGetLive(req, "/rulesets/"+id, &raw)
	if errors.Is(err, errHubDiscontinued) {
		return hubInstallResult{status: http.StatusGone, errMsg: hubDiscontinuedMessage}
	}
	if err != nil {
		return hubInstallResult{status: http.StatusBadGateway, errMsg: "Network error — could not reach hub"}
	}
	if fail := hubLegacyCheckStatus(st, raw); fail != nil {
		return *fail
	}
	detail, fail := hubLegacyDecode(raw)
	if fail != nil {
		return *fail
	}
	title := detail.Title
	if title == "" {
		title = id
	}

	byTech, order := hubGroupByTech(detail.Rules)

	if bad, refused := hubRefuseInvalidRuleset(id, byTech, order); refused {
		return bad
	}

	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return hubInstallResult{status: http.StatusInternalServerError, errMsg: "Could not create rules dir: " + err.Error()}
	}
	written, fail := r.hubLegacyWriteFiles(req.Context(), installDir, byTech, order)
	if fail != nil {
		return *fail
	}

	hubLegacyRecordPin(id, installDir, detail, written)

	go hubBumpDownloads(strings.TrimRight(hubAPIURL(), "/") + "/downloads/" + id)

	r.hub.Broadcast("rules-changed", nil)
	return hubInstallResult{files: written, title: title}
}

func hubLegacyCheckStatus(st int, raw json.RawMessage) *hubInstallResult {
	if st == http.StatusNotFound {
		return &hubInstallResult{status: http.StatusNotFound, errMsg: "Ruleset not found"}
	}
	if st < 200 || st >= 300 {
		return &hubInstallResult{status: http.StatusBadGateway, errMsg: "Hub error " + strconv.Itoa(st)}
	}
	if !hubLooksLikeRuleset(raw) {
		return &hubInstallResult{status: http.StatusBadGateway, errMsg: "Unexpected hub response format"}
	}
	return nil
}

func hubLegacyDecode(raw json.RawMessage) (hubRulesetDetail, *hubInstallResult) {
	var detail hubRulesetDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		return detail, &hubInstallResult{status: http.StatusBadGateway, errMsg: "Invalid hub response"}
	}
	if detail.ContentHash != nil && *detail.ContentHash != "" {
		if hubComputeContentHash(detail.Rules) != *detail.ContentHash {
			return detail, &hubInstallResult{status: http.StatusBadGateway, errMsg: "Integrity check failed — ruleset may be corrupted"}
		}
	}
	return detail, nil
}

func hubGroupByTech(ruleList []hubRule) (byTech map[string][]string, order []string) {
	byTech = map[string][]string{}
	order = []string{}
	for _, rule := range ruleList {
		tech := rule.Technology
		if tech == "" {
			tech = "rules"
		}
		if _, seen := byTech[tech]; !seen {
			order = append(order, tech)
		}
		byTech[tech] = append(byTech[tech], rule.RawText)
	}
	return byTech, order
}

func (r *Router) hubLegacyWriteFiles(ctx context.Context, installDir string, byTech map[string][]string, order []string) ([]string, *hubInstallResult) {
	written := []string{}
	for _, tech := range order {
		fname := tech + ".rules"
		full := filepath.Join(installDir, fname)
		content := strings.Join(byTech[tech], "\n\n") + "\n"
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return nil, &hubInstallResult{status: http.StatusInternalServerError, errMsg: "Could not write " + fname + ": " + err.Error()}
		}
		written = append(written, fname)
		r.hubUpsertRulesFromContent(ctx, content, full)
	}
	return written, nil
}

func hubLegacyRecordPin(id, installDir string, detail hubRulesetDetail, written []string) {
	version := "1"
	if detail.Version > 0 {
		version = strconv.Itoa(detail.Version)
	}
	hash := "dashboard-install"
	if detail.ContentHash != nil && *detail.ContentHash != "" {
		hash = *detail.ContentHash
	}
	if err := hubRecordInstall(id, version, hash, installDir, written); err != nil {
		fmt.Fprintf(os.Stderr, "hub install: pin write non-fatal: %v\n", err)
	}
}

func hubRefuseInvalidRuleset(id string, byTech map[string][]string, order []string) (hubInstallResult, bool) {
	for _, tech := range order {
		content := strings.Join(byTech[tech], "\n\n") + "\n"
		if cerr := rulechain.Check(content, tech+".rules"); cerr != nil {
			return hubInstallResult{status: http.StatusUnprocessableEntity, errMsg: "Refusing to install " + id + ": it holds an invalid rule.\n" + cerr.Error()}, true
		}
	}
	return hubInstallResult{}, false
}

func (r *Router) installFromManifest(ctx context.Context, id, installDir string) (hubInstallResult, bool) {
	resolved, err := hubmanifest.Resolve(id)
	if err != nil {
		var ve *hubmanifest.VerifyError
		if errors.As(err, &ve) {
			return hubInstallResult{
				status: http.StatusBadGateway,
				errMsg: "Refusing to install " + id + ": " + ve.Error() + ". Report to security@sigmashake.com",
			}, true
		}
		return hubInstallResult{}, false
	}

	title := resolved.Entry.Title
	if title == "" {
		title = id
	}
	for _, f := range resolved.Files {
		if cerr := rulechain.Check(f.Content, f.Filename); cerr != nil {
			return hubInstallResult{status: http.StatusUnprocessableEntity, errMsg: "Refusing to install " + id + ": it holds an invalid rule.\n" + cerr.Error()}, true
		}
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return hubInstallResult{status: http.StatusInternalServerError, errMsg: "Could not create rules dir: " + err.Error()}, true
	}
	written := make([]string, 0, len(resolved.Files))
	for _, f := range resolved.Files {
		full := filepath.Join(installDir, f.Filename)
		if err := os.WriteFile(full, []byte(f.Content), 0o644); err != nil {
			return hubInstallResult{status: http.StatusInternalServerError, errMsg: "Could not write " + f.Filename + ": " + err.Error()}, true
		}
		written = append(written, f.Filename)
		r.hubUpsertRulesFromContent(ctx, f.Content, full)
	}

	if err := hubRecordInstall(id, "1", resolved.ContentHash, installDir, written); err != nil {
		fmt.Fprintf(os.Stderr, "hub install: pin write non-fatal: %v\n", err)
	}

	go hubBumpDownloads(strings.TrimRight(hubAPIURL(), "/") + "/downloads/" + id)

	r.hub.Broadcast("rules-changed", nil)
	return hubInstallResult{files: written, title: title}, true
}

func (r *Router) hubManifestDetail(id string) map[string]any {
	resolved, err := hubmanifest.Resolve(id)
	if err != nil || resolved == nil {
		return nil
	}
	entry := resolved.Entry

	primaryTech := ""
	if len(entry.Technologies) > 0 {
		primaryTech = entry.Technologies[0]
	}

	rulesOut := make([]map[string]any, 0, len(resolved.Files))
	for _, f := range resolved.Files {
		rulesOut = append(rulesOut, hubManifestFileRules(f.Filename, f.Content, primaryTech)...)
	}

	title := entry.Title
	if title == "" {
		title = id
	}
	ruleCount := entry.RuleCount
	if ruleCount == 0 {
		ruleCount = len(rulesOut)
	}
	technologies := entry.Technologies
	if technologies == nil {
		technologies = []string{}
	}

	return map[string]any{
		"id":              entry.ID,
		"title":           title,
		"author":          "sigmashakeinc",
		"github_repo":     hubmanifest.RulesMonorepo,
		"rule_count":      ruleCount,
		"technologies":    technologies,
		"version":         1,
		"download_count":  0,
		"tested_versions": []string{},
		"rules":           rulesOut,
	}
}

func hubManifestFileRules(filename, content, primaryTech string) []map[string]any {
	structured := map[string]rules.ParsedRule{}
	if parsed, perr := rules.ParseRulesText(content, filename); perr == nil {
		for _, p := range parsed {
			structured[p.ID] = p
		}
	}
	var out []map[string]any
	for _, block := range hubmanifest.RuleBlocks(content) {
		out = append(out, hubManifestRuleRow(block.Name, block.RawText, primaryTech, structured))
	}
	return out
}

func hubManifestRuleRow(name, rawText, primaryTech string, structured map[string]rules.ParsedRule) map[string]any {
	rule := map[string]any{
		"id":         name,
		"name":       name,
		"technology": primaryTech,
		"capability": nil,
		"severity":   "",
		"decision":   "",
		"message":    "",
		"raw_text":   rawText,
	}
	if p, ok := structured[name]; ok {
		rule["severity"] = p.Severity
		rule["decision"] = p.Decision
		rule["message"] = p.Message
		if p.Target != "" {
			rule["capability"] = p.Target
		}
	}
	return rule
}

func (r *Router) uninstallHubRuleset(req *http.Request, id, targetPath string) (removed []string, matched bool) {
	ctx := req.Context()
	var installs []hubFlatInstall
	for _, fi := range hubFlattenInstalls() {
		if fi.ID == id {
			installs = append(installs, fi)
		}
	}

	wanted := ""
	if strings.TrimSpace(targetPath) != "" {
		wanted = hubResolveInstallDir(r.rulesDir(), targetPath)
	}
	removed, matched = r.hubUninstallPinned(ctx, installs, wanted)

	if len(installs) == 0 && wanted == "" {
		techRemoved, techMatched := r.hubUninstallByTechs(req, id)
		removed = append(removed, techRemoved...)
		matched = matched || techMatched
	}

	if wanted != "" {
		hubRemoveInstall(id, wanted)
	} else {
		for _, fi := range installs {
			hubRemoveInstall(id, fi.Path)
		}
	}

	r.hub.Broadcast("rules-changed", nil)
	return removed, matched
}

func (r *Router) hubUninstallPinned(ctx context.Context, installs []hubFlatInstall, wanted string) (removed []string, matched bool) {
	for _, fi := range installs {
		if wanted != "" && fi.Path != wanted {
			continue
		}
		matched = true
		for _, f := range fi.Files {
			if r.hubPruneAndRemove(ctx, filepath.Join(fi.Path, f)) {
				removed = append(removed, fi.Path+"/"+f)
			}
		}
	}
	return removed, matched
}

func (r *Router) hubPruneAndRemove(ctx context.Context, full string) bool {
	r.hubPruneRulesFromFile(ctx, full)
	err := os.Remove(full)
	if err == nil {
		return true
	}
	if !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "hub uninstall: remove %s non-fatal: %v\n", full, err)
	}
	return false
}

func (r *Router) hubUninstallByTechs(req *http.Request, id string) (removed []string, matched bool) {
	var raw json.RawMessage
	st, err := hubGetLive(req, "/rulesets/"+id, &raw)
	if err != nil || st < 200 || st >= 300 || !hubLooksLikeRuleset(raw) {
		return nil, false
	}
	var detail hubRulesetDetail
	if json.Unmarshal(raw, &detail) != nil {
		return nil, false
	}
	ctx := req.Context()
	dir := r.rulesDir()
	seen := map[string]bool{}
	for _, rl := range detail.Rules {
		if rl.Technology == "" || seen[rl.Technology] {
			continue
		}
		seen[rl.Technology] = true
		if r.hubPruneAndRemove(ctx, filepath.Join(dir, rl.Technology+".rules")) {
			matched = true
			removed = append(removed, dir+"/"+rl.Technology+".rules")
		}
	}
	return removed, matched
}

func (r *Router) hubUpsertRulesFromContent(ctx context.Context, content, fullPath string) {
	if r.db == nil {
		return
	}
	parsed, err := rules.ParseRulesText(content, fullPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hub install: parse %s non-fatal: %v\n", filepath.Base(fullPath), err)
		return
	}
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		rule, cErr := starterParsedRuleToDB(pr)
		if cErr != nil {
			fmt.Fprintf(os.Stderr, "hub install: convert %q non-fatal: %v\n", pr.ID, cErr)
			continue
		}
		if uErr := r.db.UpsertRule(ctx, rule); uErr != nil {
			fmt.Fprintf(os.Stderr, "hub install: upsert %q non-fatal: %v\n", pr.ID, uErr)
		}
	}
}

func (r *Router) hubPruneRulesFromFile(ctx context.Context, fullPath string) {
	if r.db == nil {
		return
	}
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return
	}
	parsed, err := rules.ParseRulesText(string(data), fullPath)
	if err != nil {
		return
	}
	sqlDB, ok := r.sqlDB()
	if !ok {
		return
	}
	for _, pr := range parsed {
		_, _ = sqlDB.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, pr.ID)
	}
}

func hubBumpDownloads(fullURL string) {
	if u, err := url.Parse(fullURL); err != nil || u.Scheme == "" || u.Host == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hubAPITimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, nil)
	if err != nil {
		return
	}
	httpReq.Header.Set("User-Agent", hubUserAgent)
	resp, err := hubHTTPClient.Do(httpReq)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

func hubNotSupportedEnvelope(w http.ResponseWriter, status int, what, alternative string) {
	writeJSON(w, status, map[string]any{
		"ok":      false,
		"error":   "not_supported_in_this_build",
		"message": what + " is not yet available in the Go runtime; " + alternative,
	})
}

func (r *Router) handleHubGhConnect(w http.ResponseWriter, req *http.Request) {
	hubNotSupportedEnvelope(w, http.StatusNotImplemented,
		"GitHub Connect (gh CLI session pickup)",
		"run `gh auth login` yourself and use `ssg plugins publish --repo=<owner/repo>` from the CLI instead")
}

func (r *Router) handleHubDeviceStart(w http.ResponseWriter, req *http.Request) {
	clientID := os.Getenv("SSG_GITHUB_CLIENT_ID")
	if clientID == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"ok":      false,
			"error":   "not_configured",
			"message": "GitHub OAuth not configured. Set the SSG_GITHUB_CLIENT_ID environment variable to enable GitHub Connect.",
			"setup_steps": []string{
				"1. Go to https://github.com/settings/applications/new",
				"2. Create a new OAuth App (Application name: SSG Dashboard)",
				"3. Set Homepage URL to http://localhost:5599",
				"4. Leave Authorization callback URL blank (device flow does not use it)",
				"5. Copy the Client ID and set: export SSG_GITHUB_CLIENT_ID=<your-client-id>",
				"6. Restart ssg serve",
			},
		})
		return
	}
	hubNotSupportedEnvelope(w, http.StatusNotImplemented,
		"The GitHub device-code authorization flow",
		"run `gh auth login` yourself and use `ssg plugins publish --repo=<owner/repo>` from the CLI instead")
}

func (r *Router) handleHubDevicePoll(w http.ResponseWriter, req *http.Request) {
	hubNotSupportedEnvelope(w, http.StatusNotImplemented,
		"The GitHub device-code authorization flow",
		"run `gh auth login` yourself and use `ssg plugins publish --repo=<owner/repo>` from the CLI instead")
}

func (r *Router) handleHubPublish(w http.ResponseWriter, req *http.Request) {
	hubNotSupportedEnvelope(w, http.StatusNotImplemented,
		"Publishing a ruleset to the hub from the dashboard",
		"use `ssg plugins publish [path] --repo=<owner/repo>` from the CLI instead")
}

func (r *Router) handleHubDisconnect(w http.ResponseWriter, req *http.Request) {
	w.Header().Add("Set-Cookie", "ssg_gh_session=; Path=/; HttpOnly; SameSite=Strict; Max-Age=0")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func pluginsRoot() string {
	if d := os.Getenv("SSG_PLUGINS_DIR"); d != "" {
		return d
	}
	return config.Path("plugins")
}

type pluginsNavEntry struct {
	Label   string `json:"label"`
	Path    string `json:"path"`
	Section string `json:"section,omitempty"`
	Order   *int   `json:"order,omitempty"`
}

type pluginsManifest struct {
	ID                 string               `json:"id"`
	Version            string               `json:"version"`
	Name               string               `json:"name"`
	Description        string               `json:"description"`
	ArtifactSHA256     string               `json:"artifact_sha256"`
	SigningFingerprint string               `json:"signing_fingerprint"`
	Entry              string               `json:"entry"`
	Nav                []pluginsNavEntry    `json:"nav"`
	Icon               *string              `json:"icon"`
	Capabilities       *pluginsCapabilities `json:"capabilities,omitempty"`
}

type pluginsInstallRecord struct {
	ID                    string               `json:"id"`
	Version               string               `json:"version"`
	InstalledAt           string               `json:"installed_at"`
	SourcePackID          *string              `json:"source_pack_id"`
	SourceRepo            *string              `json:"source_repo"`
	ContentHash           string               `json:"content_hash"`
	SigningFingerprint    string               `json:"signing_fingerprint"`
	Enabled               bool                 `json:"enabled"`
	Category              *string              `json:"category"`
	AuthorGithub          *string              `json:"author_github"`
	HomepageURL           *string              `json:"homepage_url"`
	RepoURL               *string              `json:"repo_url"`
	Source                string               `json:"source,omitempty"`
	GrantedCapabilities   *pluginsCapabilities `json:"granted_capabilities,omitempty"`
	GrantedForContentHash string               `json:"granted_for_content_hash,omitempty"`
}

const pluginsSourceLocal = "local"

type pluginsLoaded struct {
	manifest pluginsManifest
	install  pluginsInstallRecord
}

type pluginsLoadError struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

func pluginsScan() (loaded []pluginsLoaded, errs []pluginsLoadError) {
	root := pluginsRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !e.IsDir() {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(root, name, "plugin.json")); statErr != nil {
			continue
		}
		ids = append(ids, name)
	}
	sort.Strings(ids)

	for _, id := range ids {
		l, e := pluginsLoadOne(root, id)
		if e != "" {
			errs = append(errs, pluginsLoadError{ID: id, Error: e})
			continue
		}
		loaded = append(loaded, l)
	}
	return loaded, errs
}

const pluginsFileMaxBytes = 8 << 20

func pluginsRealRoot(root string) (string, error) {
	return filepath.EvalSymlinks(root)
}

func pluginsReadFile(real, id, name string) ([]byte, string) {
	if _, err := safeDirUnderRoot(real, id); err != nil {
		if errors.Is(err, errSafeSymlink) {
			return nil, "plugin directory is a symbolic link — refusing to load it"
		}
		return nil, "missing " + name
	}
	raw, err := safeReadUnderRoot(real, filepath.Join(id, name), pluginsFileMaxBytes)
	if err != nil {
		if errors.Is(err, errSafeSymlink) {
			return nil, name + " is a symbolic link — refusing to load it"
		}
		return nil, "missing " + name
	}
	return raw, ""
}

func pluginsWriteRecordFile(root, id string, data []byte) error {
	real, err := pluginsRealRoot(root)
	if err != nil {
		return err
	}
	return safeWriteUnderRoot(real, filepath.Join(id, ".installed.json"), data, 0o644)
}

func pluginsCheckNavEntry(id string, entry pluginsNavEntry) string {
	if !pluginsValidNavPath(id, entry.Path) {
		return "manifest: nav path escapes plugin namespace"
	}
	if len(entry.Label) == 0 || len(entry.Label) > 128 || len(entry.Section) > 64 {
		return "manifest: nav text fields exceed dashboard limits"
	}
	if entry.Order != nil && (*entry.Order < -10_000 || *entry.Order > 10_000) {
		return "manifest: nav order exceeds dashboard limits"
	}
	return ""
}

func pluginsCheckManifestIdentity(manifest *pluginsManifest, id string) string {
	if manifest.ID != id {
		return "manifest.id '" + manifest.ID + "' does not match directory name '" + id + "'"
	}
	if !pluginsPackIDRE().MatchString(manifest.ID) || len(manifest.Name) == 0 || len(manifest.Name) > 128 || len(manifest.Version) == 0 || len(manifest.Version) > 64 {
		return "manifest: plugin identity fields exceed dashboard limits"
	}
	return ""
}

func pluginsCheckManifest(manifest *pluginsManifest, id string) string {
	if reason := pluginsCheckManifestIdentity(manifest, id); reason != "" {
		return reason
	}
	if manifest.Nav == nil {
		manifest.Nav = []pluginsNavEntry{}
	}
	if len(manifest.Nav) > 1024 {
		return "manifest: nav exceeds dashboard limits"
	}
	seenPaths := make(map[string]struct{}, len(manifest.Nav))
	for _, entry := range manifest.Nav {
		if reason := pluginsCheckNavEntry(id, entry); reason != "" {
			return reason
		}
		if _, duplicate := seenPaths[entry.Path]; duplicate {
			return "manifest: duplicate nav path"
		}
		seenPaths[entry.Path] = struct{}{}
	}
	return ""
}

func pluginsLoadInstallRecord(real, id string) (pluginsInstallRecord, string) {
	iRaw, reason := pluginsReadFile(real, id, ".installed.json")
	if strings.HasPrefix(reason, "missing ") {
		return pluginsInstallRecord{}, "missing .installed.json — plugin not registered"
	}
	if reason != "" {
		return pluginsInstallRecord{}, reason
	}
	install := pluginsInstallRecord{Enabled: true}
	if json.Unmarshal(iRaw, &install) != nil {
		return pluginsInstallRecord{}, "install record: invalid JSON"
	}
	if install.ID != id {
		return pluginsInstallRecord{}, "install record id mismatch"
	}
	return install, ""
}

func pluginsLoadOne(root, id string) (pluginsLoaded, string) {
	real, rerr := pluginsRealRoot(root)
	if rerr != nil {
		return pluginsLoaded{}, "plugins root cannot be resolved"
	}
	mRaw, reason := pluginsReadFile(real, id, "plugin.json")
	if reason != "" {
		return pluginsLoaded{}, reason
	}
	var manifest pluginsManifest
	if json.Unmarshal(mRaw, &manifest) != nil {
		return pluginsLoaded{}, "manifest: invalid JSON"
	}
	if reason = pluginsCheckManifest(&manifest, id); reason != "" {
		return pluginsLoaded{}, reason
	}
	install, reason := pluginsLoadInstallRecord(real, id)
	if reason != "" {
		return pluginsLoaded{}, reason
	}
	return pluginsLoaded{manifest: manifest, install: install}, ""
}

func pluginsValidNavPath(id, value string) bool {
	prefix := "/plugins/" + id + "/"
	queryAt := strings.IndexByte(value, '?')
	pathname := value
	query := ""
	if queryAt >= 0 {
		pathname = value[:queryAt]
		query = value[queryAt+1:]
	}
	if !pluginsNavPrefixOK(pathname, value, prefix) {
		return false
	}
	if !pluginsNavNoControl(value) {
		return false
	}
	if !pluginsNavSegmentsOK(pathname, prefix) {
		return false
	}
	if queryAt >= 0 && !pluginsNavQueryOK(query) {
		return false
	}
	return pluginsNavParsedOK(value, pathname, query)
}

func pluginsNavPrefixOK(pathname, value, prefix string) bool {
	return strings.HasPrefix(pathname, prefix) && len(value) <= 512 && !strings.ContainsAny(value, "%\\#")
}

func pluginsNavNoControl(value string) bool {
	for _, char := range value {
		if char <= 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

func pluginsNavSegmentsOK(pathname, prefix string) bool {
	suffix := strings.TrimPrefix(pathname, prefix)
	if suffix != "" {
		for _, segment := range strings.Split(suffix, "/") {
			if segment == "" {
				return false
			}
		}
	}
	for _, segment := range strings.Split(pathname, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func pluginsNavQueryOK(query string) bool {
	if query == "" {
		return false
	}
	for _, pair := range strings.Split(query, "&") {
		key, valuePart, found := strings.Cut(pair, "=")
		if !found || !pluginsNavQueryKeyRE().MatchString(key) || !pluginsNavQueryValueRE().MatchString(valuePart) {
			return false
		}
	}
	return true
}

func pluginsNavParsedOK(value, pathname, query string) bool {
	parsed, err := url.ParseRequestURI(value)
	return err == nil && parsed.RawQuery == query && parsed.Fragment == "" && parsed.Path == pathname
}

func (r *Router) handlePluginsList(w http.ResponseWriter, req *http.Request) {
	loaded, errs := pluginsScan()
	plugins := make([]map[string]any, 0, len(loaded))
	for _, p := range loaded {
		if phostRemovedPlugin(p.manifest.ID) {
			continue
		}
		plugins = append(plugins, map[string]any{
			"id":                  p.manifest.ID,
			"name":                p.manifest.Name,
			"version":             p.manifest.Version,
			"description":         p.manifest.Description,
			"enabled":             p.install.Enabled,
			"nav":                 p.manifest.Nav,
			"icon":                p.manifest.Icon,
			"installed_at":        p.install.InstalledAt,
			"source_pack_id":      p.install.SourcePackID,
			"source_repo":         p.install.SourceRepo,
			"signing_fingerprint": p.install.SigningFingerprint,
			"category":            p.install.Category,
			"author_github":       p.install.AuthorGithub,
			"homepage_url":        p.install.HomepageURL,
			"repo_url":            p.install.RepoURL,
			"capabilities":        pluginsCapabilityReport(p),
		})
	}
	visibleErrs := make([]pluginsLoadError, 0, len(errs))
	for _, e := range errs {
		if !phostRemovedPlugin(e.ID) {
			visibleErrs = append(visibleErrs, e)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": plugins, "errors": visibleErrs})
}

func pluginsCapabilityReport(p pluginsLoaded) map[string]any {
	requestedAPI, requestedConnect := pluginRequestedCapabilities(p.manifest)
	grantedAPI, grantedConnect := pluginEffectiveGrants(p)
	return map[string]any{
		"requested": map[string]any{
			"api": capsJSONList(requestedAPI), "connect": capsJSONList(requestedConnect),
		},
		"granted": map[string]any{
			"api": capsJSONList(grantedAPI), "connect": capsJSONList(grantedConnect),
		},
		"scope":     phostTrustedBuiltinScope(p),
		"grantable": pluginGrantIdentity(p.install) != "",
		"catalog":   pluginCapabilityCatalog,
	}
}

type pluginsManifestNav struct {
	PluginID string `json:"pluginId"`
	Label    string `json:"label"`
	Path     string `json:"path"`
	Section  string `json:"section"`
	Order    int    `json:"order"`
}

func (r *Router) handlePluginsManifest(w http.ResponseWriter, req *http.Request) {
	loaded, _ := pluginsScan()
	plugins := make([]map[string]any, 0, len(loaded))
	nav := []pluginsManifestNav{}
	for _, p := range loaded {
		if !p.install.Enabled || phostRemovedPlugin(p.manifest.ID) {
			continue
		}
		if len(plugins) >= 256 {
			break
		}
		plugins = append(plugins, map[string]any{
			"id": p.manifest.ID, "name": p.manifest.Name, "version": p.manifest.Version,
		})
		nav = pluginsAppendNav(nav, p)
	}
	sort.SliceStable(nav, func(i, j int) bool {
		if nav[i].Section != nav[j].Section {
			return nav[i].Section < nav[j].Section
		}
		if nav[i].Order != nav[j].Order {
			return nav[i].Order < nav[j].Order
		}
		return nav[i].Label < nav[j].Label
	})
	writeJSON(w, http.StatusOK, map[string]any{"plugins": plugins, "nav": nav})
}

func pluginsAppendNav(nav []pluginsManifestNav, p pluginsLoaded) []pluginsManifestNav {
	for _, entry := range p.manifest.Nav {
		if len(nav) >= 1024 {
			break
		}
		section := entry.Section
		if section == "" {
			section = "tools"
		}
		order := 100
		if entry.Order != nil {
			order = *entry.Order
		}
		nav = append(nav, pluginsManifestNav{
			PluginID: p.manifest.ID,
			Label:    entry.Label,
			Path:     entry.Path,
			Section:  section,
			Order:    order,
		})
	}
	return nav
}

func pluginsNormalizeCategory(s string) string {
	lower := strings.ToLower(s)
	for _, c := range pluginsCategoryWhitelist {
		if c == lower {
			return lower
		}
	}
	return "tools"
}

func (r *Router) handlePluginsAvailable(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	page := 0
	if rp, err := strconv.Atoi(q.Get("page")); err == nil && rp > 0 {
		page = rp - 1
	}
	params := url.Values{}
	params.Set("page", strconv.Itoa(page))
	for _, k := range []string{"q", "category", "featured", "sort"} {
		if v := q.Get(k); v != "" {
			params.Set(k, v)
		}
	}

	var hub map[string]json.RawMessage
	status, err := hubGet(req, "/plugins?"+params.Encode(), &hub)
	if errors.Is(err, errHubDiscontinued) {
		writeHubDiscontinued(w)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "hub unreachable: " + err.Error()})
		return
	}
	if status < 200 || status >= 300 {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "hub HTTP " + strconv.Itoa(status)})
		return
	}

	var rawItems []map[string]json.RawMessage
	if d, ok := hub["data"]; ok {
		_ = json.Unmarshal(d, &rawItems)
	}
	data := make([]map[string]any, 0, len(rawItems))
	for _, item := range rawItems {
		data = append(data, pluginsAvailableItem(item))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"data":  data,
		"total": pluginsAvailableTotal(hub, len(data)),
		"page":  page + 1,
		"limit": pluginsAvailableLimit(hub),
	})
}

func pluginsRawStrFirst(item map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		if v := pluginsRawStr(item, k); v != "" {
			return v
		}
	}
	return ""
}

func pluginsAvailableItem(item map[string]json.RawMessage) map[string]any {
	version := pluginsRawStrFirst(item, "version")
	if version == "" {
		version = "1.0.0"
	}
	minVer := pluginsRawStrFirst(item, "min_ssg_version")
	if minVer == "" {
		minVer = "0.0.0"
	}
	installCount := pluginsRawNum(item, "install_count")
	if installCount == 0 {
		installCount = pluginsRawNum(item, "download_count")
	}
	return map[string]any{
		"id":                  pluginsRawStr(item, "id"),
		"name":                pluginsRawStrFirst(item, "name", "title", "id"),
		"description":         pluginsRawStr(item, "description"),
		"version":             version,
		"author_github":       pluginsRawStrFirst(item, "author_github", "author"),
		"category":            pluginsNormalizeCategory(pluginsRawStr(item, "category")),
		"featured":            pluginsRawBool(item, "featured"),
		"verified":            pluginsRawBool(item, "verified"),
		"icon":                pluginsRawStrOrNil(item, "icon"),
		"preview":             pluginsRawStrOrNil(item, "preview"),
		"install_count":       installCount,
		"platforms":           pluginsRawStrArray(item, "platforms"),
		"min_ssg_version":     minVer,
		"manifest_url":        pluginsRawStr(item, "manifest_url"),
		"artifact_url":        pluginsRawStr(item, "artifact_url"),
		"artifact_sha256":     pluginsRawStr(item, "artifact_sha256"),
		"signing_fingerprint": pluginsRawStr(item, "signing_fingerprint"),
	}
}

func pluginsAvailableTotal(hub map[string]json.RawMessage, dataLen int) int {
	total := dataLen
	if t, ok := hub["total"]; ok {
		var n float64
		if json.Unmarshal(t, &n) == nil {
			total = int(n)
		}
	} else if pluginsRawBoolRaw(hub["has_more"]) {
		total = dataLen + 1
	}
	return total
}

func pluginsAvailableLimit(hub map[string]json.RawMessage) int {
	limit := 20
	if l, ok := hub["limit"]; ok {
		var n float64
		if json.Unmarshal(l, &n) == nil {
			limit = int(n)
		}
	}
	return limit
}

func (r *Router) handlePluginsCategories(w http.ResponseWriter, req *http.Request) {
	var hub map[string]json.RawMessage
	status, err := hubGet(req, "/plugins?limit=100", &hub)
	if err != nil || status < 200 || status >= 300 {
		writeJSON(w, http.StatusOK, map[string]any{"categories": pluginsDefaultCategories()})
		return
	}
	var rawItems []map[string]json.RawMessage
	if d, ok := hub["data"]; ok {
		_ = json.Unmarshal(d, &rawItems)
	}
	counts := map[string]int{}
	for _, c := range pluginsCategoryWhitelist {
		counts[c] = 0
	}
	for _, item := range rawItems {
		cat := pluginsNormalizeCategory(pluginsRawStr(item, "category"))
		counts[cat]++
	}
	categories := make([]map[string]any, 0, len(pluginsCategoryWhitelist))
	for _, c := range pluginsCategoryWhitelist {
		categories = append(categories, map[string]any{"name": c, "count": counts[c]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": categories})
}

func pluginsDefaultCategories() []map[string]any {
	out := make([]map[string]any, 0, len(pluginsCategoryWhitelist))
	for _, c := range pluginsCategoryWhitelist {
		out = append(out, map[string]any{"name": c, "count": 0})
	}
	return out
}

func (r *Router) handlePluginsInstall(w http.ResponseWriter, req *http.Request) {
	var body map[string]any
	if readJSONBody(req, &body) != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "expected JSON body"})
		return
	}
	packID, _ := body["packId"].(string)
	if packID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing 'packId'"})
		return
	}
	if !pluginsPackIDRE().MatchString(packID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid 'packId'"})
		return
	}

	exe := config.SSGBinary()
	ctx, cancel := context.WithTimeout(req.Context(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "plugins", "install", packID)
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0")
	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	if runErr := cmd.Run(); runErr != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = strings.TrimSpace(stdoutBuf.String())
		}
		if msg == "" {
			msg = "plugin install failed: " + runErr.Error()
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": msg})
		return
	}

	plugin := map[string]any{"id": packID}
	if loaded, lerr := pluginsLoadOne(pluginsRoot(), packID); lerr == "" {
		plugin = map[string]any{
			"id":      loaded.manifest.ID,
			"version": loaded.manifest.Version,
			"name":    loaded.manifest.Name,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plugin": plugin})
}

func (r *Router) handlePluginsUpdate(w http.ResponseWriter, req *http.Request) {
	var body map[string]any
	if readJSONBody(req, &body) != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "expected JSON body"})
		return
	}
	packID, _ := body["packId"].(string)
	if packID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing 'packId'"})
		return
	}
	if !pluginsPackIDRE().MatchString(packID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid 'packId'"})
		return
	}

	exe := config.SSGBinary()
	ctx, cancel := context.WithTimeout(req.Context(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "plugins", "update", packID)
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0")
	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	if runErr := cmd.Run(); runErr != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = strings.TrimSpace(stdoutBuf.String())
		}
		if msg == "" {
			msg = "plugin update failed: " + runErr.Error()
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": msg})
		return
	}

	plugin := map[string]any{"id": packID}
	if loaded, lerr := pluginsLoadOne(pluginsRoot(), packID); lerr == "" {
		plugin = map[string]any{
			"id":      loaded.manifest.ID,
			"version": loaded.manifest.Version,
			"name":    loaded.manifest.Name,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plugin": plugin})
}

func (r *Router) pluginsFetchHubVersionMap(req *http.Request) map[string]string {
	out := map[string]string{}
	var hub map[string]json.RawMessage
	status, err := hubGet(req, "/plugins?limit=100", &hub)
	if err != nil || status < 200 || status >= 300 {
		return out
	}
	var rawItems []map[string]json.RawMessage
	if d, ok := hub["data"]; ok {
		_ = json.Unmarshal(d, &rawItems)
	}
	for _, item := range rawItems {
		id := pluginsRawStr(item, "id")
		version := pluginsRawStr(item, "version")
		if id != "" && version != "" {
			out[id] = version
		}
	}
	return out
}

func (r *Router) handlePluginsUpdates(w http.ResponseWriter, req *http.Request) {
	hub := r.pluginsFetchHubVersionMap(req)
	loaded, _ := pluginsScan()
	updates := make([]map[string]any, 0, len(loaded))
	for _, p := range loaded {
		if phostRemovedPlugin(p.manifest.ID) {
			continue
		}
		packID := p.manifest.ID
		if p.install.SourcePackID != nil && *p.install.SourcePackID != "" {
			packID = *p.install.SourcePackID
		}
		installed := p.manifest.Version
		var latest any
		hasUpdate := false
		if v, ok := hub[packID]; ok {
			latest = v
			hasUpdate = pluginsSemverGT(v, installed)
		}
		updates = append(updates, map[string]any{
			"id":        p.manifest.ID,
			"name":      p.manifest.Name,
			"installed": installed,
			"latest":    latest,
			"hasUpdate": hasUpdate,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"updates": updates})
}

func pluginsSemverGT(a, b string) bool {
	parse := func(v string) [3]int {
		core := v
		if i := strings.IndexByte(v, '-'); i >= 0 {
			core = v[:i]
		}
		parts := strings.Split(core, ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			out[i], _ = strconv.Atoi(parts[i])
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return true
		}
		if pa[i] < pb[i] {
			return false
		}
	}
	return false
}

func pluginsBodyID(w http.ResponseWriter, req *http.Request) (string, bool) {
	var body map[string]any
	if readJSONBody(req, &body) != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "expected JSON body"})
		return "", false
	}
	id, _ := body["id"].(string)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing 'id'"})
		return "", false
	}
	return id, true
}

func pluginsIDReserved(id string) bool {
	switch id {
	case "workspace", "terminal", "sigma":
		return true
	}
	return false
}

func pluginsIDBadSlug(id string) bool {
	return id != filepath.Base(id) || strings.ContainsAny(id, `/\`) || id == "." || id == ".."
}

func pluginsIDRefusal(id string, uninstall bool) (int, string) {
	reserved := pluginsIDReserved(id)
	if uninstall {
		if reserved || id == discordPluginID {
			return http.StatusForbidden, "plugin '" + id + "' is a reserved first-party plugin and cannot be uninstalled"
		}
	} else if reserved {
		return http.StatusForbidden, "plugin '" + id + "' is a reserved first-party plugin and cannot be enabled or disabled"
	}
	if pluginsIDBadSlug(id) {
		if uninstall {
			return http.StatusBadRequest, "invalid plugin id"
		}
		return http.StatusInternalServerError, "plugin '" + id + "' not installed"
	}
	return 0, ""
}

func (r *Router) handlePluginsUninstall(w http.ResponseWriter, req *http.Request) {
	id, ok := pluginsBodyID(w, req)
	if !ok {
		return
	}
	if status, msg := pluginsIDRefusal(id, true); status != 0 {
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	dir := filepath.Join(pluginsRoot(), id)
	if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "plugin '" + id + "' not installed"})
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to remove plugin: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (r *Router) handlePluginsEnable(w http.ResponseWriter, req *http.Request) {
	r.pluginsSetEnabled(w, req, true)
}

func (r *Router) handlePluginsDisable(w http.ResponseWriter, req *http.Request) {
	r.pluginsSetEnabled(w, req, false)
}

func (r *Router) pluginsSetEnabled(w http.ResponseWriter, req *http.Request, enabled bool) {
	id, ok := pluginsBodyID(w, req)
	if !ok {
		return
	}
	if status, msg := pluginsIDRefusal(id, false); status != 0 {
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	root := pluginsRoot()
	loaded, errMsg := pluginsLoadOne(root, id)
	if errMsg != "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "plugin '" + id + "' not installed"})
		return
	}
	if loaded.install.Enabled == enabled {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "enabled": enabled})
		return
	}
	loaded.install.Enabled = enabled
	b, err := json.MarshalIndent(loaded.install, "", "  ")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to encode install record"})
		return
	}
	if err := pluginsWriteRecordFile(root, id, b); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to write install record: " + err.Error()})
		return
	}
	if id == discordPluginID {
		r.discordPluginToggled()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "enabled": enabled})
}

func (r *Router) handlePluginsGrant(w http.ResponseWriter, req *http.Request) {
	loaded, root, body, ok := r.pluginsGrantTarget(w, req)
	if !ok {
		return
	}
	id := body.ID

	identity := pluginGrantIdentity(loaded.install)
	if identity == "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "plugin '" + id + "' has no verifiable content hash — capabilities cannot be granted to an unsigned or locally-installed tree",
		})
		return
	}

	requestedAPI, requestedConnect := pluginRequestedCapabilities(loaded.manifest)
	grant, refusal := pluginsBuildGrant(id, body, requestedAPI, requestedConnect)
	if refusal != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": refusal})
		return
	}

	if len(grant.API) == 0 && len(grant.Connect) == 0 {
		loaded.install.GrantedCapabilities = nil
		loaded.install.GrantedForContentHash = ""
	} else {
		loaded.install.GrantedCapabilities = grant
		loaded.install.GrantedForContentHash = identity
	}
	if !pluginsWriteInstallRecord(w, root, id, loaded.install) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "id": id,
		"granted": map[string]any{
			"api": capsJSONList(grant.API), "connect": capsJSONList(grant.Connect),
		},
		"granted_for_content_hash": loaded.install.GrantedForContentHash,
	})
}

func pluginsBuildGrant(id string, body pluginsGrantBody, requestedAPI, requestedConnect []string) (*pluginsCapabilities, string) {
	grant := &pluginsCapabilities{}
	if refusal := pluginsGrantAPIEntries(id, body.API, requestedAPI, grant); refusal != "" {
		return nil, refusal
	}
	if refusal := pluginsGrantConnectOrigins(id, body.Connect, requestedConnect, grant); refusal != "" {
		return nil, refusal
	}
	return grant, ""
}

func pluginsGrantAPIEntries(id string, entries, requestedAPI []string, grant *pluginsCapabilities) string {
	for _, entry := range entries {
		if !pluginCapabilityAllowed(entry) {
			return "capability '" + entry + "' is not a grantable capability"
		}
		if !capsHas(requestedAPI, entry) {
			return "plugin '" + id + "' does not request capability '" + entry + "'"
		}
		if !capsHas(grant.API, entry) {
			grant.API = append(grant.API, entry)
		}
	}
	return ""
}

func pluginsGrantConnectOrigins(id string, origins, requestedConnect []string, grant *pluginsCapabilities) string {
	for _, origin := range origins {
		if !pluginConnectOriginOK(origin) {
			return "connect origin '" + origin + "' is not an absolute https:// origin (or http:// loopback) without wildcards or paths"
		}
		if !capsHas(requestedConnect, origin) {
			return "plugin '" + id + "' does not request connect origin '" + origin + "'"
		}
		if !capsHas(grant.Connect, origin) {
			grant.Connect = append(grant.Connect, origin)
		}
	}
	return ""
}

func (r *Router) handlePluginsRevoke(w http.ResponseWriter, req *http.Request) {
	loaded, root, body, ok := r.pluginsGrantTarget(w, req)
	if !ok {
		return
	}
	id := body.ID
	loaded.install.GrantedCapabilities = nil
	loaded.install.GrantedForContentHash = ""
	if !pluginsWriteInstallRecord(w, root, id, loaded.install) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "id": id,
		"granted": map[string]any{"api": []string{}, "connect": []string{}},
	})
}

func (r *Router) pluginsGrantTarget(w http.ResponseWriter, req *http.Request) (pluginsLoaded, string, pluginsGrantBody, bool) {
	var body pluginsGrantBody
	if principal := requestPluginPrincipal(req, r.ownerAuthAt(r.now())); principal.ID != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "capability grants are operator-only — a plugin credential cannot grant or revoke capabilities"})
		return pluginsLoaded{}, "", body, false
	}
	if readJSONBody(req, &body) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "expected JSON body"})
		return pluginsLoaded{}, "", body, false
	}
	if body.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing 'id'"})
		return pluginsLoaded{}, "", body, false
	}
	if !pluginsPackIDRE().MatchString(body.ID) || body.ID != filepath.Base(body.ID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid plugin id"})
		return pluginsLoaded{}, "", body, false
	}
	root := pluginsRoot()
	loaded, loadErr := pluginsLoadOne(root, body.ID)
	if loadErr != "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "plugin '" + body.ID + "' not installed"})
		return pluginsLoaded{}, "", body, false
	}
	return loaded, root, body, true
}

type pluginsGrantBody struct {
	ID      string   `json:"id"`
	API     []string `json:"api"`
	Connect []string `json:"connect"`
}

func pluginsWriteInstallRecord(w http.ResponseWriter, root, id string, install pluginsInstallRecord) bool {
	b, err := json.MarshalIndent(install, "", "  ")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to encode install record"})
		return false
	}
	if err := pluginsWriteRecordFile(root, id, b); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to write install record: " + err.Error()})
		return false
	}
	return true
}

func (r *Router) handlePluginsReload(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func pluginsRawStr(m map[string]json.RawMessage, key string) string {
	raw, ok := m[key]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func pluginsRawStrOrNil(m map[string]json.RawMessage, key string) any {
	raw, ok := m[key]
	if !ok {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return nil
}

func pluginsRawNum(m map[string]json.RawMessage, key string) float64 {
	raw, ok := m[key]
	if !ok {
		return 0
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	return 0
}

func pluginsRawBool(m map[string]json.RawMessage, key string) bool {
	return pluginsRawBoolRaw(m[key])
}

func pluginsRawBoolRaw(raw json.RawMessage) bool {
	var b bool
	return json.Unmarshal(raw, &b) == nil && b
}

func pluginsRawStrArray(m map[string]json.RawMessage, key string) []string {
	out := []string{}
	raw, ok := m[key]
	if !ok {
		return out
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) != nil {
		return out
	}
	for _, e := range arr {
		var s string
		if json.Unmarshal(e, &s) == nil {
			out = append(out, s)
		}
	}
	return out
}

func (r *Router) handleAdaptersList(w http.ResponseWriter, req *http.Request) {
	active := config.DetectClient()
	var activeOut any
	if active != "" {
		activeOut = active
	}
	pinned := config.ReadActiveClientPin()
	var pinnedOut any
	if pinned != "" {
		pinnedOut = pinned
	}
	cwd, _ := os.Getwd()
	looksLikeProject := false
	for _, marker := range []string{".sigmashake", ".claude", ".git", "package.json"} {
		if _, err := os.Stat(filepath.Join(cwd, marker)); err == nil {
			looksLikeProject = true
			break
		}
	}
	var home any
	if h := adaptersHomeDir(); h != "" {
		home = h
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"adapters": buildAdapterList(active, pinned),
		"active":   activeOut,
		"pinned":   pinnedOut,
		"context": map[string]any{
			"cwd":              cwd,
			"looksLikeProject": looksLikeProject,
			"home":             home,
		},
	})
}

func (r *Router) handleAdaptersRecent(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"recents": adaptersGetRecent()})
}

const adaptersRecentMax = 8

type adaptersRecentProject struct {
	Path     string `json:"path"`
	LastUsed string `json:"lastUsed"`
}

func adaptersGetRecent() []adaptersRecentProject {
	out := []adaptersRecentProject{}
	raw, err := os.ReadFile(config.Path("recent-projects.json"))
	if err != nil {
		return out
	}
	var items []map[string]any
	if json.Unmarshal(raw, &items) != nil {
		return out
	}
	for _, it := range items {
		p, pOK := it["path"].(string)
		lu, luOK := it["lastUsed"].(string)
		if !pOK || !luOK {
			continue
		}
		out = append(out, adaptersRecentProject{Path: p, LastUsed: lu})
		if len(out) >= adaptersRecentMax {
			break
		}
	}
	return out
}

func (r *Router) handleAdaptersToggles(w http.ResponseWriter, req *http.Request) {
	projectDir := req.URL.Query().Get("projectDir")
	if projectDir == "" {
		projectDir, _ = os.Getwd()
	}
	agentFilter := req.URL.Query().Get("agent")

	resolved := adaptersLoadResolvedToggles(projectDir)
	var output map[string]any
	if agentFilter != "" {
		output = map[string]any{agentFilter: resolved[agentFilter]}
	} else {
		output = resolved
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"catalog": map[string]any{
			"hooks":             adaptersHookCatalog,
			"mcp":               adaptersMcpCatalog,
			"hookApplicability": adaptersHookApplicability,
			"mcpApplicability":  adaptersMcpApplicability,
		},
		"resolved": output,
	})
}

var adaptersPreToolWhy = "This is how SSG actually blocks anything. Without it, rules are loaded but never consulted — a rule that says \"deny " + "rm " + "-rf /\" will not stop the call from running."

var adaptersHookCatalog = []map[string]any{
	{
		"id": "PreToolUse", "ssgSubcommand": "eval", "label": "Pre-tool gate",
		"description": "Evaluates every tool call against governance rules before it runs.",
		"whyNeeded":   adaptersPreToolWhy,
		"impact":      "required",
		"metric":      "Median eval < 2ms · blocks 100% of denied calls",
	},
	{
		"id": "PostToolUse", "ssgSubcommand": "post-eval", "label": "Post-tool feed",
		"description": "Sends tool results to the dashboard graph after each tool call.",
		"whyNeeded":   "Powers the session graph, blocked-commands view, and the dashboard timeline. Without it the dashboard stays empty and audit replay loses tool outputs.",
		"impact":      "recommended",
		"metric":      "Powers the session graph + audit replay",
	},
	{
		"id": "UserPromptSubmit", "ssgSubcommand": "health", "label": "Health check",
		"description": "Verifies the ssg daemon is running at the start of each user prompt.",
		"whyNeeded":   "If the daemon crashed, every later PreToolUse silently no-ops and the agent runs ungoverned. This hook surfaces \"daemon down\" before you give the agent a new task.",
		"impact":      "recommended",
		"metric":      "~1 check per prompt · fails open on daemon down",
	},
	{
		"id": "SessionStart", "ssgSubcommand": "session-start", "label": "Session start",
		"description": "Emits a session-open audit row and self-heals settings on session startup.",
		"whyNeeded":   "Anchors every later audit row to a session. Also re-applies the rules-active banner and repairs settings.json if Claude Code overwrote SSG's hook block.",
		"impact":      "recommended",
		"metric":      "Self-heals settings.json · banner shown on launch",
	},
	{
		"id": "PreCompact", "ssgSubcommand": "pre-compact", "label": "Pre-compact",
		"description": "Runs before context compaction so governance state is saved.",
		"whyNeeded":   "Snapshots pending approvals + active session id before Claude Code compacts the conversation, so post-compact tool calls stay attached to the right audit thread.",
		"impact":      "optional",
		"metric":      "Preserves audit continuity across compactions",
	},
	{
		"id": "SessionEnd", "ssgSubcommand": "session-end", "label": "Session end",
		"description": "Emits a session-close audit row when the session ends.",
		"whyNeeded":   "Closes the audit envelope cleanly so the dashboard knows the session ended (vs. crashed). Affects session-duration metrics and the \"active sessions\" counter.",
		"impact":      "optional",
		"metric":      "Marks sessions closed in the dashboard",
	},
	{
		"id": "Stop", "ssgSubcommand": "stop", "label": "Stop marker",
		"description": "Records a completion marker when the agent finishes a task.",
		"whyNeeded":   "Used by the dashboard's session timeline to mark turn boundaries. Lets the analytics view group tool calls by turn instead of treating one long session as a single blob.",
		"impact":      "optional",
		"metric":      "Turn boundaries in the session timeline",
	},
	{
		"id": "SubagentStop", "ssgSubcommand": "subagent-stop", "label": "Subagent stop",
		"description": "Records a completion marker when a spawned subagent finishes.",
		"whyNeeded":   "Same as Stop but for Task-spawned subagents. Without it, subagent activity is attributed to the parent and the dashboard's \"agents per session\" count is wrong.",
		"impact":      "optional",
		"metric":      "Attributes subagent work correctly",
	},
}

var adaptersHookIDs = func() []string {
	ids := make([]string, 0, len(adaptersHookCatalog))
	for _, h := range adaptersHookCatalog {
		ids = append(ids, h["id"].(string))
	}
	return ids
}()

var adaptersCodexHookIDs = func() []string {
	ids := make([]string, 0, len(adaptersHookCatalog)-1)
	for _, h := range adaptersHookCatalog {
		id := h["id"].(string)
		if id == "SessionEnd" {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}()

var adaptersMcpToolGroups = []map[string]any{
	{"id": "core", "label": "Core", "description": "Evaluate, check, status, blocked, memory, debug snapshot/RCA/watch/replay."},
	{"id": "fleet", "label": "Fleet", "description": "Fleet MDM control-plane tools (device policy, enrollment, telemetry)."},
	{"id": "onboarding", "label": "Onboarding", "description": "Guided first-run and team onboarding tools."},
	{"id": "orch", "label": "Orchestrator", "description": "Release orchestration tools for multi-platform ssg releases."},
	{"id": "coder", "label": "Coder Bridge", "description": "Aider-as-tool: exposes write/ask/run tools backed by aider for MCP hosts whose native write tools are disabled (Pi \"little coder extension\", chat-only modes)."},
}

var adaptersMcpCatalog = []map[string]any{
	{
		"id": "ssg-governance", "label": "SSG Governance MCP", "transport": "stdio",
		"toolGroups": adaptersMcpToolGroups,
		"whyNeeded":  "For agents without a PreToolUse hook (Cursor, Copilot, …) this MCP is the ONLY way SSG can be consulted — the agent has to call ssg_evaluate itself before running a tool. Disabling it leaves the agent ungoverned.",
		"impact":     "required",
		"metric":     "Exposes ssg_evaluate · the only gate for non-Claude agents",
	},
}

var adaptersHookApplicability = map[string][]string{
	"claude-code": adaptersHookIDs,
	"cursor":      {},
	"grok":        {},
	"grok-bot":    {},
	"copilot":     {},
	"codex":       adaptersCodexHookIDs,
	"antigravity": {},
	"pi":          {},
	"aider":       {},
	"opencode":    {},
	"replit":      {},
	"generic":     {},
}

var adaptersMcpApplicability = map[string][]string{
	"claude-code": {},
	"cursor":      {"ssg-governance"},
	"grok":        {"ssg-governance"},
	"grok-bot":    {"ssg-governance"},
	"copilot":     {"ssg-governance"},
	"codex":       {"ssg-governance"},
	"antigravity": {"ssg-governance"},
	"pi":          {"ssg-governance"},
	"aider":       {},
	"opencode":    {"ssg-governance"},
	"replit":      {"ssg-governance"},
	"generic":     {},
}

var adaptersMcpServerIDs = func() []string {
	ids := make([]string, 0, len(adaptersMcpCatalog))
	for _, s := range adaptersMcpCatalog {
		ids = append(ids, s["id"].(string))
	}
	return ids
}()

var adaptersAgentOrder = []string{"claude-code", "cursor", "grok", "grok-bot", "copilot", "codex", "antigravity", "pi", "aider", "opencode", "replit", "generic"}

type adaptersToggleFile struct {
	Version int                                `json:"version"`
	Agents  map[string]adaptersAgentToggleFile `json:"agents"`
}

type adaptersAgentToggleFile struct {
	Hooks map[string]bool                       `json:"hooks,omitempty"`
	Mcp   map[string]adaptersMcpServerToggleRaw `json:"mcp,omitempty"`
}

type adaptersMcpServerToggleRaw struct {
	Enabled    *bool    `json:"enabled"`
	ToolGroups []string `json:"toolGroups"`
}

func adaptersReadToggleFile(filePath string) *adaptersToggleFile {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}
	var f adaptersToggleFile
	if json.Unmarshal(raw, &f) != nil {
		return nil
	}
	if f.Version != 1 {
		return nil
	}
	if f.Agents == nil {
		f.Agents = map[string]adaptersAgentToggleFile{}
	}
	return &f
}

type AgentToggleState struct {
	Hooks map[string]bool
	Mcp   map[string]McpToggleState
}

type McpToggleState struct {
	Enabled    *bool
	ToolGroups []string
}

type AgentTogglesFile struct {
	Agents map[string]AgentToggleState
}

func exportToggleFile(f *adaptersToggleFile) *AgentTogglesFile {
	if f == nil {
		return nil
	}
	out := &AgentTogglesFile{Agents: make(map[string]AgentToggleState, len(f.Agents))}
	for id, a := range f.Agents {
		state := AgentToggleState{}
		if a.Hooks != nil {
			state.Hooks = make(map[string]bool, len(a.Hooks))
			for k, v := range a.Hooks {
				state.Hooks[k] = v
			}
		}
		if a.Mcp != nil {
			state.Mcp = make(map[string]McpToggleState, len(a.Mcp))
			for k, v := range a.Mcp {
				state.Mcp[k] = McpToggleState{Enabled: v.Enabled, ToolGroups: v.ToolGroups}
			}
		}
		out.Agents[id] = state
	}
	return out
}

func ReadGlobalAgentToggles() (*AgentTogglesFile, error) {
	path := config.Path("agent-toggles.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("could not read %s: %w", path, err)
	}
	var f adaptersToggleFile
	if jsonErr := json.Unmarshal(raw, &f); jsonErr != nil {
		return nil, fmt.Errorf(
			"%s is not valid JSON (%v) — fix the file, or reset to defaults by deleting it: rm %s",
			path, jsonErr, path)
	}
	if f.Version != 1 {
		return nil, fmt.Errorf(
			"%s has unknown schema version %d (expected 1) — fix the file, or reset to defaults by deleting it: rm %s",
			path, f.Version, path)
	}
	if f.Agents == nil {
		f.Agents = map[string]adaptersAgentToggleFile{}
	}
	return exportToggleFile(&f), nil
}

func ResolvedGlobalHooksFor(agentID string) (hooks map[string]bool, ok bool) {
	resolved := adaptersLoadResolvedToggles("")
	agent, exists := resolved[agentID].(map[string]any)
	if !exists {
		return nil, false
	}
	h, exists := agent["hooks"].(map[string]bool)
	if !exists {
		return nil, false
	}
	return h, true
}

func adaptersLoadResolvedToggles(projectDir string) map[string]any {
	globalFile := adaptersReadToggleFile(config.Path("agent-toggles.json"))
	var projectFile *adaptersToggleFile
	if projectDir != "" {
		projectFile = adaptersReadToggleFile(filepath.Join(projectDir, ".sigmashake", "agent-toggles.json"))
	}

	result := map[string]any{}
	for _, agentID := range adaptersAgentOrder {
		globalAgent := adaptersAgentLayer(globalFile, agentID)
		projectAgent := adaptersAgentLayer(projectFile, agentID)
		result[agentID] = map[string]any{
			"hooks": adaptersResolveHooks(agentID, projectAgent, globalAgent),
			"mcp":   adaptersResolveMcp(agentID, projectAgent, globalAgent),
		}
	}
	return result
}

func adaptersAgentLayer(file *adaptersToggleFile, agentID string) *adaptersAgentToggleFile {
	if file == nil {
		return nil
	}
	if a, ok := file.Agents[agentID]; ok {
		return &a
	}
	return nil
}

func adaptersIDSet(ids []string) map[string]bool {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func adaptersResolveHooks(agentID string, projectAgent, globalAgent *adaptersAgentToggleFile) map[string]bool {
	hooks := map[string]bool{}
	applicableHooks := adaptersIDSet(adaptersHookApplicability[agentID])
	for _, hookID := range adaptersHookIDs {
		if !applicableHooks[hookID] {
			continue
		}
		hooks[hookID] = adaptersResolveBool(
			adaptersHookVal(projectAgent, hookID),
			adaptersHookVal(globalAgent, hookID),
		)
	}
	return hooks
}

func adaptersResolveMcp(agentID string, projectAgent, globalAgent *adaptersAgentToggleFile) map[string]any {
	mcp := map[string]any{}
	applicableMcp := adaptersIDSet(adaptersMcpApplicability[agentID])
	for _, serverID := range adaptersMcpServerIDs {
		if !applicableMcp[serverID] {
			continue
		}
		pMcp := adaptersMcpVal(projectAgent, serverID)
		gMcp := adaptersMcpVal(globalAgent, serverID)
		mcp[serverID] = map[string]any{
			"enabled":    adaptersMcpEnabled(pMcp, gMcp),
			"toolGroups": adaptersResolveMcpToolGroups(pMcp, gMcp),
		}
	}
	return mcp
}

func adaptersMcpEnabled(pMcp, gMcp *adaptersMcpServerToggleRaw) bool {
	if pMcp != nil && pMcp.Enabled != nil {
		return *pMcp.Enabled
	}
	if gMcp != nil && gMcp.Enabled != nil {
		return *gMcp.Enabled
	}
	return true
}

func adaptersResolveMcpToolGroups(pMcp, gMcp *adaptersMcpServerToggleRaw) []string {
	if pMcp != nil && pMcp.ToolGroups != nil {
		return pMcp.ToolGroups
	}
	if gMcp != nil && gMcp.ToolGroups != nil {
		return gMcp.ToolGroups
	}
	return []string{"core"}
}

func adaptersHookVal(agent *adaptersAgentToggleFile, hookID string) *bool {
	if agent == nil || agent.Hooks == nil {
		return nil
	}
	if v, ok := agent.Hooks[hookID]; ok {
		return &v
	}
	return nil
}

func adaptersMcpVal(agent *adaptersAgentToggleFile, serverID string) *adaptersMcpServerToggleRaw {
	if agent == nil || agent.Mcp == nil {
		return nil
	}
	if v, ok := agent.Mcp[serverID]; ok {
		return &v
	}
	return nil
}

func adaptersResolveBool(project, global *bool) bool {
	if project != nil {
		return *project
	}
	if global != nil {
		return *global
	}
	return true
}

func adapterKnownIDs() []string {
	ids := make([]string, 0, len(adapterMetaDefs))
	for _, d := range adapterMetaDefs {
		ids = append(ids, d.id)
	}
	return ids
}

func adapterIsKnown(name string) bool {
	if name == "" {
		return false
	}
	for _, d := range adapterMetaDefs {
		if d.id == name {
			return true
		}
	}
	return false
}

func homeFromEnv() string {
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

func adaptersHomeDir() string {
	if h := homeFromEnv(); h != "" {
		return h
	}
	return config.Home()
}

func adaptersProtectedInstallPath(dir, goos string) bool {
	switch filepath.ToSlash(filepath.Clean(dir)) {
	case "/", "/etc", "/usr", "/var", "/bin", "/sbin", "/dev", "/proc", "/sys", "/root",
		"/System", "/Library", "/Applications", "/private/etc", "/private/var":
		return true
	}
	if goos == "windows" {
		switch strings.ToLower(filepath.Clean(dir)) {
		case `c:\`, `c:\windows`, `c:\program files`, `c:\program files (x86)`, `c:\programdata`:
			return true
		}
	}
	return false
}

func adaptersValidateInstallTarget(dir string) (bool, string) {
	fi, err := os.Stat(dir)
	if err != nil {
		return false, "Directory does not exist: " + dir
	}
	if !fi.IsDir() {
		return false, "Not a directory: " + dir
	}
	if adaptersProtectedInstallPath(dir, runtime.GOOS) {
		return false, "Refusing to install into a protected system path: " + dir
	}
	if home := adaptersHomeDir(); home != "" && dir == home {
		return false, "Refusing to install into your home directory root. Pick a project subdirectory instead."
	}
	return true, ""
}

func adaptersAddRecent(dir string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00")
	next := []adaptersRecentProject{{Path: abs, LastUsed: now}}
	for _, rp := range adaptersGetRecent() {
		if rp.Path == abs {
			continue
		}
		next = append(next, rp)
		if len(next) >= adaptersRecentMax {
			break
		}
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return
	}
	path := config.Path("recent-projects.json")
	if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

type adaptersInstallStep struct {
	Label  string `json:"label"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

var (
	adInitReCreated   = lazyRe(`^Created:\s+(.+)$`)
	adInitReDeleted   = lazyRe(`^Deleted:\s+(.+)$`)
	adInitReAdapter   = lazyRe(`^\[ssg\]\s*──\s*([\w-]+)\s*──`)
	adInitReWarn      = lazyRe(`^\[ssg\]\s+Warning:\s+([\w-]+)\s+install failed:\s+(.+)$`)
	adInitReNoClient  = lazyRe(`^\[ssg\]\s+No AI client detected`)
	adInitReAutostart = lazyRe(`^\[ssg\]\s+([✓⚠])\s+Daemon auto-start:\s+(.+)$`)
	adInitReAutoSkip  = lazyRe(`^\[ssg\]\s+\(autostart skipped:\s+(.+)\)$`)
	adInitReSmart     = lazyRe(`^ssg init --smart\s+Detected:\s+(.+)$`)
)

func parseAdaptersInstallSteps(stdout, stderr string, exitCode int) []adaptersInstallStep {
	steps := []adaptersInstallStep{}
	combined := stdout + "\n" + stderr
	for _, ln := range strings.Split(strings.ReplaceAll(combined, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(ln)
		if line == "" {
			continue
		}
		steps, _ = adaptersParseInitLine(line, steps)
	}
	return adaptersFinishInstallSteps(steps, stdout, stderr, exitCode)
}

func adaptersParseInitLine(line string, steps []adaptersInstallStep) ([]adaptersInstallStep, bool) {
	if m := adInitReCreated().FindStringSubmatch(line); m != nil {
		return append(steps, adaptersInstallStep{Label: "Create " + m[1], Status: "ok"}), true
	}
	if m := adInitReDeleted().FindStringSubmatch(line); m != nil {
		return append(steps, adaptersInstallStep{Label: "Delete " + m[1], Status: "ok"}), true
	}
	if m := adInitReAdapter().FindStringSubmatch(line); m != nil {
		return append(steps, adaptersInstallStep{Label: "Wire " + m[1] + " adapter", Status: "ok"}), true
	}
	if m := adInitReWarn().FindStringSubmatch(line); m != nil {
		return adaptersFlipWireStep(steps, m[1], m[2]), true
	}
	if adInitReNoClient().MatchString(line) {
		return append(steps, adaptersInstallStep{
			Label:  "Detect AI client",
			Status: "skip",
			Detail: "No client detected — using the generic adapter as a fallback.",
		}), true
	}
	if m := adInitReAutostart().FindStringSubmatch(line); m != nil {
		status := "skip"
		if m[1] == "✓" {
			status = "ok"
		}
		return append(steps, adaptersInstallStep{Label: "Enable daemon autostart", Status: status, Detail: m[2]}), true
	}
	if m := adInitReAutoSkip().FindStringSubmatch(line); m != nil {
		return append(steps, adaptersInstallStep{Label: "Enable daemon autostart", Status: "skip", Detail: m[1]}), true
	}
	if m := adInitReSmart().FindStringSubmatch(line); m != nil {
		return append(steps, adaptersInstallStep{Label: "Detect project stack", Status: "ok", Detail: m[1]}), true
	}
	return steps, false
}

func adaptersFlipWireStep(steps []adaptersInstallStep, name, detail string) []adaptersInstallStep {
	label := "Wire " + name + " adapter"
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Label == label {
			steps[i].Status = "error"
			steps[i].Detail = detail
			return steps
		}
	}
	return append(steps, adaptersInstallStep{Label: label, Status: "error", Detail: detail})
}

func adaptersFinishInstallSteps(steps []adaptersInstallStep, stdout, stderr string, exitCode int) []adaptersInstallStep {
	if len(steps) == 0 {
		if exitCode == 0 {
			return append(steps, adaptersInstallStep{Label: "Setup complete", Status: "ok"})
		}
		return append(steps, adaptersInstallStep{Label: "Setup failed", Status: "error", Detail: adaptersInstallFailDetail(stdout, stderr, exitCode)})
	}
	if exitCode != 0 && !adaptersStepsHaveError(steps) {
		steps = append(steps, adaptersInstallStep{Label: "Setup failed", Status: "error", Detail: adaptersInstallFailDetail(stdout, stderr, exitCode)})
	}
	return steps
}

func adaptersInstallFailDetail(stdout, stderr string, exitCode int) string {
	if d := strings.TrimSpace(stderr); d != "" {
		return d
	}
	if d := strings.TrimSpace(stdout); d != "" {
		return d
	}
	return fmt.Sprintf("Exit code %d", exitCode)
}

func adaptersStepsHaveError(steps []adaptersInstallStep) bool {
	for _, s := range steps {
		if s.Status == "error" {
			return true
		}
	}
	return false
}

func (r *Router) handleAdaptersInstall(w http.ResponseWriter, req *http.Request) {
	var body map[string]any
	if readJSONBody(req, &body) != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Body must be an object"})
		return
	}
	adapterName, _ := body["adapter"].(string)
	adapterName = strings.TrimSpace(adapterName)
	if !adapterIsKnown(adapterName) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": `Unknown adapter "` + adapterName + `". Available: ` + strings.Join(adapterKnownIDs(), ", "),
		})
		return
	}

	projectDir := adaptersInstallProjectDir(body)
	if ok, msg := adaptersValidateInstallTarget(projectDir); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg})
		return
	}

	ctx, cancel := context.WithTimeout(req.Context(), 120*time.Second)
	defer cancel()
	stdout, stderr, exitCode, runErr := adaptersRunInit(ctx, adapterName, projectDir)
	if runErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  "Failed to launch ssg",
			"detail": runErr.Error(),
		})
		return
	}

	steps := parseAdaptersInstallSteps(stdout, stderr, exitCode)
	if exitCode == 0 {
		adaptersAddRecent(projectDir)
	}

	status := http.StatusOK
	if exitCode != 0 {
		status = http.StatusInternalServerError
	}
	writeJSON(w, status, map[string]any{
		"ok":         exitCode == 0,
		"exitCode":   exitCode,
		"adapter":    adapterName,
		"projectDir": projectDir,
		"stdout":     stdout,
		"stderr":     stderr,
		"steps":      steps,
	})
}

func adaptersInstallProjectDir(body map[string]any) string {
	rawDir := ""
	if s, ok := body["projectDir"].(string); ok && strings.TrimSpace(s) != "" {
		rawDir = strings.TrimSpace(s)
	} else {
		rawDir, _ = os.Getwd()
	}
	projectDir, err := filepath.Abs(rawDir)
	if err != nil {
		projectDir = rawDir
	}
	return projectDir
}

func adaptersRunInit(ctx context.Context, adapterName, projectDir string) (stdout, stderr string, exitCode int, err error) {
	exe := config.SSGBinary()
	cmd := exec.CommandContext(ctx, exe, "init", "--client="+adapterName)
	cmd.Dir = projectDir
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0")
	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	if runErr := cmd.Run(); runErr != nil {
		ee, ok := runErr.(*exec.ExitError)
		if !ok {
			return "", "", 0, runErr
		}
		exitCode = ee.ExitCode()
	}
	return stdoutBuf.String(), stderrBuf.String(), exitCode, nil
}

func (r *Router) handleAdaptersActive(w http.ResponseWriter, req *http.Request) {
	var body map[string]any
	if readJSONBody(req, &body) != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Body must be an object"})
		return
	}
	name, errMsg := adaptersActiveTarget(body)
	if errMsg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": errMsg})
		return
	}

	if err := config.WriteActiveClientPin(name); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  "Failed to persist preference",
			"detail": err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"pinned": adaptersStringOrNil(config.ReadActiveClientPin()),
		"active": adaptersStringOrNil(config.DetectClient()),
	})
}

func adaptersActiveTarget(body map[string]any) (target, errMsg string) {
	raw, present := body["adapter"]
	switch {
	case present && raw == nil:
		return "", ""
	case present:
		s, ok := raw.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return "", `Body must contain "adapter": string | null`
		}
		target = strings.TrimSpace(s)
		if !adapterIsKnown(target) {
			return "", `Unknown adapter "` + target + `". Available: ` + strings.Join(adapterKnownIDs(), ", ")
		}
		return target, ""
	}
	return "", `Body must contain "adapter": string | null`
}

func adaptersStringOrNil(s string) any {
	if s != "" {
		return s
	}
	return nil
}

func adaptersSaveToggles(agentID string, changes map[string]any, projectDir, scope string) error {
	filePath := adaptersToggleFilePath(projectDir, scope)

	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return err
	}

	release, lockErr := adaptersAcquireToggleLock(filePath)
	if lockErr != nil {
		return lockErr
	}
	defer release()

	rawDoc := adaptersReadRawToggleDoc(filePath)

	existing := adaptersReadToggleFile(filePath)
	if existing == nil {
		existing = &adaptersToggleFile{Version: 1, Agents: map[string]adaptersAgentToggleFile{}}
	}
	if existing.Agents == nil {
		existing.Agents = map[string]adaptersAgentToggleFile{}
	}

	agentEntry := existing.Agents[agentID]
	adaptersApplyHookChanges(&agentEntry, changes)
	adaptersApplyMcpChanges(&agentEntry, changes)
	existing.Agents[agentID] = agentEntry

	data, err := adaptersMergeToggleDoc(existing, rawDoc)
	if err != nil {
		return err
	}
	return adaptersAtomicWriteToggleFile(filePath, data)
}

func adaptersToggleFilePath(projectDir, scope string) string {
	if scope == "" {
		if projectDir != "" {
			scope = "project"
		} else {
			scope = "global"
		}
	}
	if scope == "project" && projectDir != "" {
		return filepath.Join(projectDir, ".sigmashake", "agent-toggles.json")
	}
	return config.Path("agent-toggles.json")
}

func adaptersReadRawToggleDoc(filePath string) map[string]json.RawMessage {
	rawDoc := map[string]json.RawMessage{}
	if raw, rErr := os.ReadFile(filePath); rErr == nil {
		var decoded map[string]json.RawMessage
		if json.Unmarshal(raw, &decoded) == nil && decoded != nil {
			rawDoc = decoded
		}
	}
	return rawDoc
}

func adaptersApplyHookChanges(agentEntry *adaptersAgentToggleFile, changes map[string]any) {
	hooksRaw, ok := changes["hooks"].(map[string]any)
	if !ok {
		return
	}
	if agentEntry.Hooks == nil {
		agentEntry.Hooks = map[string]bool{}
	}
	for k, v := range hooksRaw {
		if b, ok := v.(bool); ok {
			agentEntry.Hooks[k] = b
		}
	}
}

func adaptersApplyMcpChanges(agentEntry *adaptersAgentToggleFile, changes map[string]any) {
	mcpRaw, ok := changes["mcp"].(map[string]any)
	if !ok {
		return
	}
	if agentEntry.Mcp == nil {
		agentEntry.Mcp = map[string]adaptersMcpServerToggleRaw{}
	}
	for serverID, patchRaw := range mcpRaw {
		patch, ok := patchRaw.(map[string]any)
		if !ok {
			continue
		}
		current, exists := agentEntry.Mcp[serverID]
		if !exists {
			def := true
			current = adaptersMcpServerToggleRaw{Enabled: &def, ToolGroups: []string{"core"}}
		}
		agentEntry.Mcp[serverID] = adaptersPatchMcpToggle(current, patch)
	}
}

func adaptersPatchMcpToggle(current adaptersMcpServerToggleRaw, patch map[string]any) adaptersMcpServerToggleRaw {
	if ev, ok := patch["enabled"].(bool); ok {
		current.Enabled = &ev
	}
	if tgRaw, ok := patch["toolGroups"].([]any); ok {
		tg := make([]string, 0, len(tgRaw))
		for _, x := range tgRaw {
			if s, ok := x.(string); ok {
				tg = append(tg, s)
			}
		}
		current.ToolGroups = tg
	}
	return current
}

func adaptersMergeToggleDoc(existing *adaptersToggleFile, rawDoc map[string]json.RawMessage) ([]byte, error) {
	patched, err := json.Marshal(existing)
	if err != nil {
		return nil, err
	}
	var patchedDoc map[string]json.RawMessage
	if uErr := json.Unmarshal(patched, &patchedDoc); uErr != nil {
		return nil, uErr
	}
	for k, v := range patchedDoc {
		rawDoc[k] = v
	}

	data, err := json.MarshalIndent(rawDoc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

const (
	adaptersToggleLockStaleAfter    = 10 * time.Second
	adaptersToggleLockMaxWait       = 2 * time.Second
	adaptersToggleLockRetryInterval = 50 * time.Millisecond
)

var adaptersErrToggleLockBusy = errors.New("agent-toggles file is locked by another process; retry")

func adaptersToggleLockPath(filePath string) string {
	return filePath + ".lock"
}

func adaptersAcquireToggleLock(filePath string) (release func(), err error) {
	lockPath := adaptersToggleLockPath(filePath)
	deadline := time.Now().Add(adaptersToggleLockMaxWait)
	for {
		f, openErr := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if openErr == nil {
			fmt.Fprintf(f, "%d\n%d\n", os.Getpid(), time.Now().UnixNano())
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !os.IsExist(openErr) {
			return nil, fmt.Errorf("could not create lock file %s: %w", lockPath, openErr)
		}
		if fi, statErr := os.Stat(lockPath); statErr == nil {
			if time.Since(fi.ModTime()) > adaptersToggleLockStaleAfter {
				_ = os.Remove(lockPath)
				continue
			}
		}
		if time.Now().After(deadline) {
			return nil, adaptersErrToggleLockBusy
		}
		time.Sleep(adaptersToggleLockRetryInterval)
	}
}

func adaptersAtomicWriteToggleFile(filePath string, data []byte) error {
	dir := filepath.Dir(filePath)
	tmp, err := os.CreateTemp(dir, ".agent-toggles-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, wErr := tmp.Write(data); wErr != nil {
		_ = tmp.Close()
		return wErr
	}
	if sErr := tmp.Sync(); sErr != nil {
		_ = tmp.Close()
		return sErr
	}
	if cErr := tmp.Close(); cErr != nil {
		return cErr
	}
	if chErr := os.Chmod(tmpPath, 0o600); chErr != nil {
		return chErr
	}
	if rErr := os.Rename(tmpPath, filePath); rErr != nil {
		return rErr
	}
	cleanup = false
	return nil
}

func (r *Router) handleAdaptersTogglesPost(w http.ResponseWriter, req *http.Request) {
	var body map[string]any
	if readJSONBody(req, &body) != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Body must be an object"})
		return
	}
	agentID, _ := body["agent"].(string)
	if agentID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "agent is required"})
		return
	}
	scope := ""
	if s, ok := body["scope"].(string); ok {
		scope = s
	}
	projectDir := ""
	if s, ok := body["projectDir"].(string); ok && strings.TrimSpace(s) != "" {
		projectDir = strings.TrimSpace(s)
	} else {
		projectDir, _ = os.Getwd()
	}
	changes, _ := body["changes"].(map[string]any)

	if err := adaptersSaveToggles(agentID, changes, projectDir, scope); err != nil {
		status := http.StatusInternalServerError
		msg := "Failed to save toggles"
		if errors.Is(err, adaptersErrToggleLockBusy) {
			status = http.StatusConflict
			msg = "Toggles are being saved by another process — retry"
		}
		writeJSON(w, status, map[string]any{
			"error":  msg,
			"detail": err.Error(),
		})
		return
	}

	resolved := adaptersLoadResolvedToggles(projectDir)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"agent":    agentID,
		"resolved": resolved[agentID],
	})
}

func (r *Router) handleProfile(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"diagnosis": nil,
		"sessions":  []any{},
	})
}
