package ccusage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/hostguard"
)

const maxUsageBytes = 1 << 20

const (
	usageURL                  = "https://api.anthropic.com/api/oauth/usage"
	cacheTTLMs          int64 = 120_000
	backoff429Ms        int64 = 600_000
	backoffCapMs        int64 = 30 * 60_000
	rateLimitLogEveryMs int64 = 10 * 60_000
	httpTimeout               = 5 * time.Second

	StaleAfterMs = 2 * cacheTTLMs
)

const (
	errRateLimited = "rate_limited"
	errNetwork     = "network"
	errBadBody     = "bad_body"
	errNoCreds     = "no_credentials"
)

var logf = log.Printf

type Snapshot struct {
	SessionPct      *float64 `json:"sessionPct"`
	WeekPct         *float64 `json:"weekPct"`
	SessionResetMin *int64   `json:"sessionResetMin"`
	WeekResetMin    *int64   `json:"weekResetMin"`
}

type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type Fetcher struct {
	cached       Snapshot
	detail       Detail
	cachedAt     int64
	oauth        tokenRefreshState
	Client       HTTPClient
	CredPath     string
	ConfigDir    string
	lastErr      string
	keysDay      string
	NowMs        func() int64
	backoffUntil int64
	fetchedAt    int64
	rlLogAt      int64
	fetchMu      sync.Mutex
	mu           sync.Mutex
	asyncRunning atomic.Bool
	invalidated  bool
	rlLogged     bool
}

var Default = &Fetcher{}

func (f *Fetcher) credPath() string {
	p := f.resolveCredPath()
	hostguard.Check(p)
	return p
}

func (f *Fetcher) resolveCredPath() string {
	if f.CredPath != "" {
		return f.CredPath
	}
	if f.ConfigDir != "" {
		return filepath.Join(f.ConfigDir, ".credentials.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", ".credentials.json")
}

func (f *Fetcher) client() HTTPClient {
	if f.Client != nil {
		return f.Client
	}
	return &http.Client{Timeout: httpTimeout}
}

func (f *Fetcher) nowMs() int64 {
	if f.NowMs != nil {
		return f.NowMs()
	}
	return time.Now().UnixMilli()
}

func (f *Fetcher) readCreds() (token, plan string) {
	data, err := os.ReadFile(f.credPath())
	if err != nil {
		if f.CredPath != "" || !errors.Is(err, fs.ErrNotExist) {
			return "", ""
		}
		data = keychainCredential(f.ConfigDir)
		return parseCreds(data)
	}
	if f.CredPath == "" && lacksClaudeOAuth(data) {
		return parseCreds(keychainCredential(f.ConfigDir))
	}
	return parseCreds(data)
}

func lacksClaudeOAuth(data []byte) bool {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	_, ok := raw["claudeAiOauth"]
	return !ok
}

func parseCreds(data []byte) (token, plan string) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return "", ""
	}
	oauthRaw, ok := raw["claudeAiOauth"]
	if !ok {
		return "", ""
	}
	var oauth map[string]json.RawMessage
	if err := json.Unmarshal(oauthRaw, &oauth); err != nil {
		return "", ""
	}
	if planRaw, ok := oauth["subscriptionType"]; ok {
		_ = json.Unmarshal(planRaw, &plan)
	}
	tokenRaw, ok := oauth["accessToken"]
	if !ok {
		return "", plan
	}
	if err := json.Unmarshal(tokenRaw, &token); err != nil {
		return "", plan
	}
	return token, plan
}

func pct(u float64) *float64 {
	v := math.Round(u*10) / 10
	return &v
}

func parseResetMs(t string) (ms int64, ok bool) {
	parsed, err := time.Parse(time.RFC3339, t)
	if err != nil {
		parsed, err = time.Parse("2006-01-02T15:04:05Z", t)
		if err != nil {
			parsed, err = time.Parse("2006-01-02T15:04:05-07:00", t)
			if err != nil {
				return 0, false
			}
		}
	}
	return parsed.UnixMilli(), true
}

func minsUntil(t string, nowMs int64) *int64 {
	ms, ok := parseResetMs(t)
	if !ok {
		return nil
	}
	diff := float64(ms-nowMs) / 60_000.0
	v := int64(math.Max(0, math.Ceil(diff)))
	return &v
}

func (f *Fetcher) refresh() {
	f.fetchMu.Lock()
	defer f.fetchMu.Unlock()
	f.maybeRefreshToken()
	now := f.nowMs()
	f.mu.Lock()
	due := now-f.cachedAt >= cacheTTLMs
	f.mu.Unlock()
	if due {
		f.load(now)
	}
}

func (f *Fetcher) load(now int64) bool {
	f.mu.Lock()
	f.invalidated = false
	f.mu.Unlock()

	token, plan := f.readCreds()
	if token == "" {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.cachedAt = now
		f.cached = Snapshot{}
		f.detail = Detail{}
		f.fetchedAt, f.lastErr = 0, errNoCreds
		return false
	}

	res := f.fetch(token, now)

	f.mu.Lock()
	defer f.mu.Unlock()
	if res.ok {
		f.cached, f.detail = res.snap, res.det
		f.fetchedAt, f.lastErr = now, ""
	} else {
		f.lastErr = res.errCode
	}
	if res.errCode == errRateLimited {
		f.backoffUntil = res.backoffUntil
	}
	f.detail.Plan = plan
	f.cachedAt = res.cachedAt
	if f.invalidated {
		f.markStale()
	}
	return res.ok
}

func (f *Fetcher) Get() Snapshot {
	f.refresh()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cached
}

func (f *Fetcher) Detail() Detail {
	f.refresh()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.view()
}

func (f *Fetcher) Cached() Detail {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.view()
}

func (f *Fetcher) DetailAsync() Detail {
	f.mu.Lock()
	d := f.view()
	due := f.asyncDue()
	f.mu.Unlock()
	f.startAsyncRefresh(due)
	return d
}

func (f *Fetcher) GetAsync() Snapshot {
	f.mu.Lock()
	s := f.cached
	due := f.asyncDue()
	f.mu.Unlock()
	f.startAsyncRefresh(due)
	return s
}

func (f *Fetcher) asyncDue() bool {
	return f.nowMs()-f.cachedAt >= cacheTTLMs || f.lastErr == errRateLimited
}

func (f *Fetcher) startAsyncRefresh(due bool) {
	if due && f.asyncRunning.CompareAndSwap(false, true) {
		go func() {
			defer f.asyncRunning.Store(false)
			f.refresh()
		}()
	}
}

func (f *Fetcher) view() Detail {
	d := f.detail
	d.FetchedAt = f.fetchedAt
	d.FetchError = f.lastErr
	d.Stale = f.fetchedAt > 0 && (f.nowMs()-f.fetchedAt > StaleAfterMs || f.lastErr != "")
	return d
}

func (f *Fetcher) DetailFresh() Detail {
	f.fetchMu.Lock()
	defer f.fetchMu.Unlock()
	f.maybeRefreshToken()
	now := f.nowMs()
	f.mu.Lock()
	inBackoff := now < f.backoffUntil
	f.mu.Unlock()
	if inBackoff || !f.load(now) {
		return Detail{}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.view()
}

func (f *Fetcher) Invalidate() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invalidated = true
	f.markStale()
}

func (f *Fetcher) markStale() {
	f.cachedAt = 0
	if f.backoffUntil > 0 {
		f.cachedAt = f.backoffUntil - cacheTTLMs
	}
}

type fetchResult struct {
	ok           bool
	snap         Snapshot
	det          Detail
	errCode      string
	cachedAt     int64
	backoffUntil int64
}

func (f *Fetcher) fetch(token string, nowMs int64) fetchResult {
	fail := func(code string) fetchResult { return fetchResult{errCode: code, cachedAt: nowMs} }
	ctx, cancel := context.WithTimeout(context.Background(), httpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageURL, nil)
	if err != nil {
		return fail(errNetwork)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Content-Type", "application/json")

	resp, err := f.client().Do(req)
	if err != nil {
		return fail(errNetwork)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests {
		backoff, retryAfter := backoffFor429(resp.Header.Get("Retry-After"))
		f.logRateLimited(nowMs, retryAfter, backoff)
		return fetchResult{errCode: errRateLimited, backoffUntil: nowMs + backoff, cachedAt: nowMs + backoff - cacheTTLMs}
	}

	if resp.StatusCode != http.StatusOK {
		return fail("http_" + strconv.Itoa(resp.StatusCode))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUsageBytes+1))
	if err != nil {
		return fail(errNetwork)
	}
	if len(body) > maxUsageBytes {
		return fail(errBadBody)
	}

	var payload usagePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return fail(errBadBody)
	}
	f.logKeysOnce(body, nowMs)

	return usageResult(&payload, nowMs)
}

func usageResult(payload *usagePayload, nowMs int64) fetchResult {
	snap := Snapshot{}
	det := Detail{}
	if w := payload.FiveHour; w != nil {
		snap.SessionPct, snap.SessionResetMin = w.snapshot(nowMs)
	}
	if w := payload.SevenDay; w != nil {
		snap.WeekPct, snap.WeekResetMin = w.snapshot(nowMs)
	}
	det.FiveHourUtil, det.FiveHourResetsAt = payload.FiveHour.read()
	det.SevenDayUtil, det.SevenDayResetsAt = payload.SevenDay.read()
	det.SevenDayOAuthAppsUtil, det.SevenDayOAuthAppsResetsAt = payload.SevenDayOAuthApps.read()
	det.SevenDayOpusUtil, det.SevenDayOpusResetsAt = payload.SevenDayOpus.read()
	det.SevenDaySonnetUtil, det.SevenDaySonnetResetsAt = payload.SevenDaySonnet.read()
	det.Limits, det.LimitsReported = payload.limits()
	det.Known = len(det.Limits) > 0
	for _, u := range [...]*float64{det.FiveHourUtil, det.SevenDayUtil, det.SevenDayOAuthAppsUtil, det.SevenDayOpusUtil, det.SevenDaySonnetUtil} {
		if u != nil {
			det.Known = true
		}
	}
	return fetchResult{ok: true, snap: snap, det: det, cachedAt: nowMs}
}

func backoffFor429(retryAfter string) (backoffMs, retryAfterSec int64) {
	secs, err := strconv.ParseInt(strings.TrimSpace(retryAfter), 10, 64)
	if err != nil || secs <= 0 {
		return backoff429Ms, 0
	}
	if secs > backoffCapMs/1_000 {
		return backoffCapMs, secs
	}
	return max(secs*1_000, cacheTTLMs), secs
}

func (f *Fetcher) logRateLimited(nowMs, retryAfterSec, backoffMs int64) {
	if f.rlLogged && nowMs >= f.rlLogAt && nowMs-f.rlLogAt < rateLimitLogEveryMs {
		return
	}
	f.rlLogged = true
	f.rlLogAt = nowMs
	account := "default"
	if f.ConfigDir != "" {
		account = filepath.Base(f.ConfigDir)
	}
	logf("ccusage: usage fetch account=%s: rate_limited, retry_after=%ds, backoff=%ds", account, retryAfterSec, backoffMs/1_000)
}

type usageWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    *string  `json:"resets_at"`
}

func (w *usageWindow) snapshot(nowMs int64) (pctVal *float64, resetMin *int64) {
	if w.Utilization != nil {
		pctVal = pct(*w.Utilization)
	}
	if w.ResetsAt != nil {
		resetMin = minsUntil(*w.ResetsAt, nowMs)
	}
	return pctVal, resetMin
}

func (w *usageWindow) read() (util *float64, resetsAt int64) {
	if w == nil {
		return nil, 0
	}
	if w.ResetsAt != nil {
		resetsAt, _ = parseResetMs(*w.ResetsAt)
	}
	return w.Utilization, resetsAt
}

type usageLimitRow struct {
	Kind     string   `json:"kind"`
	Group    string   `json:"group"`
	Percent  *float64 `json:"percent"`
	ResetsAt *string  `json:"resets_at"`
	Severity string   `json:"severity"`
	IsActive bool     `json:"is_active"`
	Scope    *struct {
		Model *struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
		Surface *struct {
			DisplayName string `json:"display_name"`
		} `json:"surface"`
	} `json:"scope"`
}

type usagePayload struct {
	FiveHour          *usageWindow    `json:"five_hour"`
	SevenDay          *usageWindow    `json:"seven_day"`
	SevenDayOAuthApps *usageWindow    `json:"seven_day_oauth_apps"`
	SevenDayOpus      *usageWindow    `json:"seven_day_opus"`
	SevenDaySonnet    *usageWindow    `json:"seven_day_sonnet"`
	Limits            json.RawMessage `json:"limits"`
}

func (p *usagePayload) limits() (out []Limit, reported bool) {
	var rows []json.RawMessage
	if len(p.Limits) == 0 || json.Unmarshal(p.Limits, &rows) != nil || rows == nil {
		return nil, false
	}
	for _, raw := range rows {
		var r usageLimitRow
		if json.Unmarshal(raw, &r) != nil || r.Percent == nil {
			continue
		}
		out = append(out, limitFromRow(&r))
	}
	return out, true
}

func limitFromRow(r *usageLimitRow) Limit {
	l := Limit{Kind: r.Kind, Group: r.Group, Percent: *r.Percent, Severity: r.Severity, Active: r.IsActive}
	if r.ResetsAt != nil {
		l.ResetsAt, _ = parseResetMs(*r.ResetsAt)
	}
	if r.Scope != nil {
		if r.Scope.Model != nil {
			l.Model = r.Scope.Model.DisplayName
		}
		if r.Scope.Surface != nil {
			l.Surface = r.Scope.Surface.DisplayName
		}
	}
	return l
}

func (f *Fetcher) logKeysOnce(body []byte, nowMs int64) {
	day := time.UnixMilli(nowMs).UTC().Format("2006-01-02")
	if f.keysDay == day {
		return
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return
	}
	f.keysDay = day
	keys := make([]string, 0, len(top))
	for k := range top {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rowKeys := map[string]struct{}{}
	var rows []map[string]json.RawMessage
	if json.Unmarshal(top["limits"], &rows) == nil {
		for _, r := range rows {
			for k := range r {
				rowKeys[k] = struct{}{}
			}
		}
	}
	lk := make([]string, 0, len(rowKeys))
	for k := range rowKeys {
		lk = append(lk, k)
	}
	sort.Strings(lk)
	account := "default"
	if f.ConfigDir != "" {
		account = filepath.Base(f.ConfigDir)
	}
	logf("[ccusage] usage response keys account=%s day=%s keys=%v limits_row_keys=%v", account, day, keys, lk)
}

type Detail struct { //goperf:ignore GP001 wire key order
	Known                     bool     `json:"known"`
	FiveHourUtil              *float64 `json:"fiveHourUtil"`
	SevenDayUtil              *float64 `json:"sevenDayUtil"`
	FiveHourResetsAt          int64    `json:"fiveHourResetsAt"`
	SevenDayResetsAt          int64    `json:"sevenDayResetsAt"`
	SevenDayOpusUtil          *float64 `json:"sevenDayOpusUtil"`
	SevenDayOpusResetsAt      int64    `json:"sevenDayOpusResetsAt"`
	SevenDaySonnetUtil        *float64 `json:"sevenDaySonnetUtil"`
	SevenDaySonnetResetsAt    int64    `json:"sevenDaySonnetResetsAt"`
	SevenDayOAuthAppsUtil     *float64 `json:"sevenDayOauthAppsUtil"`
	SevenDayOAuthAppsResetsAt int64    `json:"sevenDayOauthAppsResetsAt"`
	Limits                    []Limit  `json:"limits"`
	LimitsReported            bool     `json:"limitsReported"`
	Plan                      string   `json:"plan"`

	FetchedAt  int64  `json:"fetchedAt"`
	FetchError string `json:"fetchError"`
	Stale      bool   `json:"stale"`
}

type Limit struct {
	Kind     string  `json:"kind"`
	Group    string  `json:"group"`
	Percent  float64 `json:"percent"`
	ResetsAt int64   `json:"resetsAt"`
	Severity string  `json:"severity"`
	Active   bool    `json:"active"`
	Model    string  `json:"model"`
	Surface  string  `json:"surface"`
}

var (
	forDirMu sync.Mutex
	forDir   = map[string]*Fetcher{}
)

func ForConfigDir(dir string) *Fetcher {
	if dir == "" {
		return Default
	}
	dir = filepath.Clean(dir)
	hostguard.Check(dir)
	forDirMu.Lock()
	defer forDirMu.Unlock()
	f, ok := forDir[dir]
	if !ok {
		f = &Fetcher{ConfigDir: dir}
		forDir[dir] = f
	}
	return f
}
