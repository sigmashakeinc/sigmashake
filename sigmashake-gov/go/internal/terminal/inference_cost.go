package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	SpendOK           = "ok"
	SpendNoAdminKey   = "no_admin_key"
	SpendUnauthorized = "unauthorized"
	SpendUnavailable  = "unavailable"
	SpendError        = "error"
)

const (
	HybridReasonNotHybrid = "provider_not_hybrid"
	HybridReasonGlobalOff = "global_off"
	HybridReasonNoAPIKey  = "no_api_key"
	HybridReasonBudget    = "budget"

	HybridReasonAllRefused = "all_refused"
)

const (
	anthropicAPIVersion       = "2023-06-01"
	defaultCostBaseURL        = "https://api.anthropic.com"
	costReportPath            = "/v1/organizations/cost_report"
	costCacheTTL              = 5 * time.Minute
	costMinGap                = 60 * time.Second
	costFetchTimeout          = 12 * time.Second
	costSpawnWait             = 8 * time.Second
	costMaxPages              = 10
	costMaxBody               = 4 << 20
	costErrBodyMax            = 64 << 10
	costAmountMaxLen          = 64
	microsPerCent       int64 = 10_000
)

type SpendSnapshot struct {
	MonthSpendMicros int64  `json:"month_spend_micros"`
	MonthStart       string `json:"month_start"`
	FetchedAt        string `json:"fetched_at"`
	Status           string `json:"status"`
	Error            string `json:"error"`
	Stale            bool   `json:"stale"`
}

func (s SpendSnapshot) Usable() bool {
	return s.FetchedAt != "" && (s.Status == SpendOK || s.Stale)
}

func BudgetState(budgetMicros int64, sp SpendSnapshot) (over, blocks bool) {
	if budgetMicros <= 0 {
		return false, false
	}
	if !sp.Usable() {
		return false, true
	}
	over = sp.MonthSpendMicros >= budgetMicros
	return over, over
}

type costFlight struct {
	done chan struct{}
	key  [sha256.Size]byte
}

type costClient struct {
	mu      sync.Mutex
	baseURL string
	hc      *http.Client
	now     func() time.Time

	keyHash     [sha256.Size]byte
	have        bool
	value       int64
	monthStart  time.Time
	fetchedAt   time.Time
	lastAttempt time.Time
	lastStatus  string
	lastErr     string
	flight      *costFlight
	calls       int
}

func newCostClient(base string, hc *http.Client, now func() time.Time) *costClient {
	if hc == nil {
		hc = &http.Client{Timeout: costFetchTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if now == nil {
		now = time.Now
	}
	return &costClient{baseURL: strings.TrimRight(base, "/"), hc: hc, now: now}
}

const costMaxClients = 16

type costRegistry struct {
	mu      sync.Mutex
	base    string
	hc      *http.Client
	now     func() time.Time
	clients map[[sha256.Size]byte]*costClient
	order   [][sha256.Size]byte
}

func newCostRegistry(base string, hc *http.Client, now func() time.Time) *costRegistry {
	if hc == nil {
		hc = &http.Client{Timeout: costFetchTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if now == nil {
		now = time.Now
	}
	return &costRegistry{base: base, hc: hc, now: now, clients: map[[sha256.Size]byte]*costClient{}}
}

func (r *costRegistry) clientFor(adminKey string) *costClient {
	h := sha256.Sum256([]byte(adminKey))
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.clients[h]; ok {
		return c
	}
	if len(r.order) >= costMaxClients {
		delete(r.clients, r.order[0])
		r.order = r.order[1:]
	}
	c := newCostClient(r.base, r.hc, r.now)
	r.clients[h] = c
	r.order = append(r.order, h)
	return c
}

func (r *costRegistry) prune(keep []string) {
	want := make(map[[sha256.Size]byte]bool, len(keep))
	for _, k := range keep {
		if k != "" {
			want[sha256.Sum256([]byte(k))] = true
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.order[:0]
	for _, h := range r.order {
		if want[h] {
			next = append(next, h)
			continue
		}
		delete(r.clients, h)
	}
	r.order = next
}

func (r *costRegistry) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.clients)
}

var (
	costMu  sync.Mutex
	costReg = newCostRegistry(defaultCostBaseURL, nil, nil)
)

func activeCostRegistry() *costRegistry {
	costMu.Lock()
	defer costMu.Unlock()
	return costReg
}

func SetCostClientForTest(base string, hc *http.Client, now func() time.Time) func() {
	costMu.Lock()
	prev := costReg
	costReg = newCostRegistry(base, hc, now)
	costMu.Unlock()
	return func() {
		costMu.Lock()
		costReg = prev
		costMu.Unlock()
	}
}

func CurrentSpend(ctx context.Context, adminKey string) SpendSnapshot {
	reg := activeCostRegistry()
	if adminKey == "" {
		return SpendSnapshot{MonthStart: utcMonthStart(reg.now()).Format(time.RFC3339), Status: SpendNoAdminKey}
	}
	return reg.clientFor(adminKey).get(ctx, adminKey)
}

func pruneCostClients(keep []string) { activeCostRegistry().prune(keep) }

func adminKeysOf(list []Credential) []string {
	out := make([]string, 0, len(list))
	for _, c := range list {
		if c.AdminKey != "" {
			out = append(out, c.AdminKey)
		}
	}
	return out
}

func utcMonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func (c *costClient) snapshotLocked(ms time.Time) SpendSnapshot {
	sp := SpendSnapshot{MonthStart: ms.Format(time.RFC3339), Status: c.lastStatus, Error: c.lastErr}
	if sp.Status == "" {
		sp.Status = SpendError
		sp.Error = "spend not fetched yet"
	}
	if c.have && c.monthStart.Equal(ms) {
		sp.MonthSpendMicros = c.value
		sp.FetchedAt = c.fetchedAt.UTC().Format(time.RFC3339)
		sp.Stale = sp.Status != SpendOK
	}
	return sp
}

func (c *costClient) get(ctx context.Context, adminKey string) SpendSnapshot {
	c.mu.Lock()
	now := c.now()
	ms := utcMonthStart(now)
	fl, sp, answered := c.beginLocked(adminKey, now, ms)
	c.mu.Unlock()
	if answered {
		return sp
	}
	select {
	case <-fl.done:
	case <-ctx.Done():
	}
	c.mu.Lock()
	sp = c.snapshotLocked(ms)
	c.mu.Unlock()
	return sp
}

func (c *costClient) beginLocked(adminKey string, now, ms time.Time) (*costFlight, SpendSnapshot, bool) {
	if adminKey == "" {
		c.resetLocked()
		return nil, SpendSnapshot{MonthStart: ms.Format(time.RFC3339), Status: SpendNoAdminKey}, true
	}
	h := sha256.Sum256([]byte(adminKey))
	c.adoptKeyAndMonthLocked(h, ms)
	if c.freshLocked(now) {
		return nil, c.snapshotLocked(ms), true
	}
	if fl := c.flight; fl != nil && fl.key == h {
		return fl, SpendSnapshot{}, false
	}
	if c.inRetryGapLocked(now) {
		return nil, c.snapshotLocked(ms), true
	}
	return c.startFlightLocked(h, adminKey, now, ms), SpendSnapshot{}, false
}

func (c *costClient) adoptKeyAndMonthLocked(h [sha256.Size]byte, ms time.Time) {
	if h != c.keyHash {
		c.resetLocked()
		c.keyHash = h
	}
	if c.have && !c.monthStart.Equal(ms) {
		c.have = false
	}
}

func (c *costClient) freshLocked(now time.Time) bool {
	return c.have && c.lastStatus == SpendOK && now.Sub(c.fetchedAt) < costCacheTTL
}

func (c *costClient) inRetryGapLocked(now time.Time) bool {
	return !c.lastAttempt.IsZero() && now.Sub(c.lastAttempt) < costMinGap
}

func (c *costClient) startFlightLocked(h [sha256.Size]byte, adminKey string, now, ms time.Time) *costFlight {
	fl := &costFlight{done: make(chan struct{}), key: h}
	c.flight = fl
	c.lastAttempt = now
	c.calls++
	go c.run(fl, adminKey, ms)
	return fl
}

func (c *costClient) resetLocked() {
	c.keyHash = [sha256.Size]byte{}
	c.have, c.value, c.lastStatus, c.lastErr = false, 0, "", ""
	c.monthStart, c.fetchedAt, c.lastAttempt = time.Time{}, time.Time{}, time.Time{}
}

func (c *costClient) run(fl *costFlight, adminKey string, ms time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), costFetchTimeout)
	micros, status, msg := c.fetch(ctx, adminKey, ms)
	cancel()
	c.mu.Lock()
	if c.keyHash == fl.key {
		c.lastStatus, c.lastErr = status, msg
		switch status {
		case SpendOK:
			c.have, c.value, c.monthStart, c.fetchedAt = true, micros, ms, c.now()
		case SpendUnauthorized, SpendUnavailable:
			c.have = false
		}
	}
	if c.flight == fl {
		c.flight = nil
	}
	c.mu.Unlock()
	close(fl.done)
}

type costReportPage struct {
	Data []struct {
		Results []struct {
			Amount   string `json:"amount"`
			Currency string `json:"currency"`
		} `json:"results"`
	} `json:"data"`
	HasMore  bool   `json:"has_more"`
	NextPage string `json:"next_page"`
}

func (c *costClient) fetch(ctx context.Context, adminKey string, ms time.Time) (int64, string, string) {
	total := new(big.Rat)
	page := ""
	for i := 0; i < costMaxPages; i++ {
		pg, status, msg := c.fetchPage(ctx, adminKey, ms, page)
		if status != SpendOK {
			return 0, status, msg
		}
		if msg := addPageCents(total, pg); msg != "" {
			return 0, SpendError, msg
		}
		if !pg.HasMore {
			return totalMicros(total)
		}
		if pg.NextPage == "" {
			return 0, SpendError, "the cost report paging was incomplete"
		}
		page = pg.NextPage
	}
	return 0, SpendError, "the cost report had too many pages"
}

func (c *costClient) fetchPage(ctx context.Context, adminKey string, ms time.Time, page string) (costReportPage, string, string) {
	if testing.Testing() && c.baseURL == defaultCostBaseURL {
		return costReportPage{}, SpendError, "the Anthropic Admin API is not called under test"
	}
	req, err := c.newPageRequest(ctx, adminKey, ms, page)
	if err != nil {
		return costReportPage{}, SpendError, "could not build the cost report request"
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return costReportPage{}, SpendError, "could not reach the Anthropic Admin API"
	}
	return readCostPage(resp)
}

func (c *costClient) newPageRequest(ctx context.Context, adminKey string, ms time.Time, page string) (*http.Request, error) {
	q := url.Values{}
	q.Set("starting_at", ms.Format(time.RFC3339))
	q.Set("bucket_width", "1d")
	q.Set("limit", "31")
	if page != "" {
		q.Set("page", page)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+costReportPath+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", adminKey)
	req.Header.Set("anthropic-version", anthropicAPIVersion)
	return req, nil
}

func addPageCents(total *big.Rat, pg costReportPage) string {
	for _, b := range pg.Data {
		for _, r := range b.Results {
			if msg := addResultCents(total, r.Amount, r.Currency); msg != "" {
				return msg
			}
		}
	}
	return ""
}

func addResultCents(total *big.Rat, amount, currency string) string {
	if currency != "" && !strings.EqualFold(currency, "USD") {
		return "the cost report used an unexpected currency"
	}
	v, err := parseCents(amount)
	if err != nil {
		return "the cost report had an amount that could not be read"
	}
	total.Add(total, v)
	return ""
}

func totalMicros(total *big.Rat) (int64, string, string) {
	micros, err := centsToMicros(total)
	if err != nil {
		return 0, SpendError, err.Error()
	}
	return micros, SpendOK, ""
}

func readCostPage(resp *http.Response) (costReportPage, string, string) {
	defer resp.Body.Close()
	var pg costReportPage
	switch {
	case resp.StatusCode == http.StatusOK:
		raw, err := io.ReadAll(io.LimitReader(resp.Body, costMaxBody))
		if err != nil || json.Unmarshal(raw, &pg) != nil {
			return pg, SpendError, "the cost report had a bad body"
		}
		return pg, SpendOK, ""
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return pg, SpendUnauthorized, "Anthropic rejected the admin key"
	case resp.StatusCode == http.StatusNotFound:
		return pg, SpendUnavailable, "the Admin API is not available for this account"
	case resp.StatusCode == http.StatusBadRequest:
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, costErrBodyMax))
		if strings.Contains(strings.ToLower(string(raw)), "individual") {
			return pg, SpendUnavailable, "the Admin API is not available for individual accounts"
		}
		return pg, SpendError, "the cost report request was rejected (HTTP 400)"
	}
	return pg, SpendError, fmt.Sprintf("the Admin API answered HTTP %d", resp.StatusCode)
}

func parseCents(s string) (*big.Rat, error) {
	if !validCentsText(s) {
		return nil, errors.New("bad amount")
	}
	v, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, errors.New("bad amount")
	}
	return v, nil
}

func validCentsText(s string) bool {
	if s == "" || len(s) > costAmountMaxLen {
		return false
	}
	body := strings.TrimPrefix(s, "-")
	dot := strings.IndexByte(body, '.')
	if body == "" || dot == 0 || dot == len(body)-1 || strings.Count(body, ".") > 1 {
		return false
	}
	return strings.IndexFunc(body, notCentsRune) < 0
}

func notCentsRune(r rune) bool { return (r < '0' || r > '9') && r != '.' }

func centsToMicros(cents *big.Rat) (int64, error) {
	m := new(big.Rat).Mul(cents, big.NewRat(microsPerCent, 1))
	q := new(big.Int).Quo(m.Num(), m.Denom())
	if m.Sign() < 0 {
		q.SetInt64(0)
	}
	if !q.IsInt64() {
		return 0, errors.New("the cost report total is out of range")
	}
	return q.Int64(), nil
}

func hybridDecision(ctx context.Context, s InferenceSettings, sessionOn bool) (bool, string) {
	if !sessionOn {
		return false, ""
	}
	if !s.APIUsageEnabled() {
		return false, HybridReasonGlobalOff
	}
	if s.APIKey == "" {
		return false, HybridReasonNoAPIKey
	}
	if spawnBudgetBlocks(ctx, s) {
		return false, HybridReasonBudget
	}
	return true, ""
}

var spawnBudgetBlocks = spawnBudgetBlocksNow

func spawnBudgetBlocksNow(ctx context.Context, s InferenceSettings) bool {
	if s.BudgetMonthlyMicros <= 0 {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, costSpawnWait)
	sp := CurrentSpend(cctx, s.AdminKey)
	cancel()
	_, blocks := BudgetState(s.BudgetMonthlyMicros, sp)
	return blocks
}

type HybridWindow struct {
	Effective bool
	Reason    string
}

func HybridWindowStatus(ctx context.Context, sessionOn bool) HybridWindow {
	s := LoadInferenceSettings()
	if s.Provider != ProviderHybrid {
		return HybridWindow{Reason: HybridReasonNotHybrid}
	}
	inject, reason := hybridDecisionCreds(ctx, s, sessionOn)
	return HybridWindow{Effective: inject, Reason: reason}
}
