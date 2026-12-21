package attention

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/winopts"
)

const pollInterval = 4 * time.Second

const requestTimeout = 5 * time.Second

const maxPeerBodyBytes = 1 << 20

var errPeerBodyTooLarge = errors.New("peer response body over the size cap")

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errPeerBodyTooLarge
	}
	return raw, nil
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

var errDialDenied = errors.New("peer dial refused")

var errDialOutsidePolicy = errors.New("resolved address is not loopback or tailnet and the peer did not opt in with an https url")

var tailnetPrefixes = []netip.Prefix{
	netip.PrefixFrom(netip.AddrFrom4([4]byte{100, 64, 0, 0}), 10),
	netip.PrefixFrom(netip.AddrFrom16([16]byte{0xfd, 0x7a, 0x11, 0x5c, 0xa1, 0xe0}), 48),
}

type allowPublicCtxKey struct{}

func defaultPeerAddr(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	if a.IsLoopback() {
		return true
	}
	for _, p := range tailnetPrefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func deniedPeerIP(ip net.IP) bool {
	return ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
}

func denyDialAddr(_, address string, _ syscall.RawConn) error {
	return checkDialAddr(address, false)
}

func denyDialAddrCtx(ctx context.Context, _, address string, _ syscall.RawConn) error {
	allow, _ := ctx.Value(allowPublicCtxKey{}).(bool)
	return checkDialAddr(address, allow)
}

func (src Source) withDialPolicy(req *http.Request) *http.Request {
	if src.AllowPublic && req.URL.Scheme == "https" {
		return req.WithContext(context.WithValue(req.Context(), allowPublicCtxKey{}, true))
	}
	return req
}

func checkDialAddr(address string, allowPublic bool) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		auditOnce("peer_dial_refused", "warn", "not-host-port", map[string]string{"reason": "address is not host:port"})
		return errors.Join(errDialDenied, err)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		auditOnce("peer_dial_refused", "warn", "not-ip", map[string]string{"reason": "address is not an IP literal"})
		return errors.Join(errDialDenied, errors.New("address is not an IP literal"))
	}
	if deniedPeerIP(ip) {
		auditOnce("peer_dial_refused", "warn", ip.String(), map[string]string{"reason": "resolved address is unspecified, multicast or link-local", "address": ip.String()})
		return errDialDenied
	}
	if !allowPublic && !defaultPeerAddr(ip) {
		auditOnce("peer_dial_refused", "warn", ip.String(), map[string]string{"reason": "resolved address is not loopback or tailnet and the peer did not opt in with an https url", "address": ip.String()})
		return errors.Join(errDialDenied, errDialOutsidePolicy)
	}
	return nil
}

var (
	auditMu   sync.Mutex
	auditFn   func(event, severity string, fields map[string]string)
	auditSeen = map[string]bool{}
)

func SetAudit(f func(event, severity string, fields map[string]string)) {
	auditMu.Lock()
	auditFn = f
	auditSeen = map[string]bool{}
	auditMu.Unlock()
}

func auditOnce(event, severity, key string, fields map[string]string) {
	auditMu.Lock()
	f := auditFn
	seen := auditSeen[event+"|"+key]
	if f != nil {
		auditSeen[event+"|"+key] = true
	}
	auditMu.Unlock()
	if f != nil && !seen {
		f(event, severity, fields)
	}
}

func newPeerClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DialContext = (&net.Dialer{Timeout: requestTimeout, KeepAlive: 30 * time.Second, ControlContext: denyDialAddrCtx}).DialContext
	return &http.Client{Transport: tr, Timeout: requestTimeout, CheckRedirect: refuseRedirect}
}

type Notifier interface {
	Notify(id, title, body string)
}

type PendingCountSetter interface {
	SetPendingCount(n int)
}

type PendingBreakdownSetter interface {
	SetPendingBreakdown(parts []SourcePending)
}

type SourcePending struct {
	Name string
	N    int
}

type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

type Source struct {
	Name        string
	BaseURL     string
	Token       func() string
	Local       bool
	AllowPublic bool
}

type Poller struct {
	sources  []Source
	notifier Notifier
	counter  PendingCountSetter
	client   HTTPDoer
	logFunc  func(string)

	notifiedIds map[string]map[string]bool

	hostHinted map[string]bool

	healthFailed map[string]string
}

type Config struct {
	Sources  []Source
	Notifier Notifier
	Counter  PendingCountSetter
	Client   HTTPDoer
	LogFunc  func(string)
}

func New(cfg Config) *Poller {
	if len(cfg.Sources) == 0 {
		panic("attention.New: at least one Source is required")
	}
	for i := range cfg.Sources {
		if cfg.Sources[i].Token == nil {
			panic("attention.New: Source.Token must not be nil (" + cfg.Sources[i].Name + ")")
		}
	}
	if cfg.Notifier == nil {
		panic("attention.New: Notifier must not be nil")
	}
	client := cfg.Client
	if client == nil {
		client = newPeerClient()
	}
	logFn := cfg.LogFunc
	if logFn == nil {
		logFn = func(string) {}
	}
	notified := make(map[string]map[string]bool, len(cfg.Sources))
	for _, s := range cfg.Sources {
		notified[s.Name] = make(map[string]bool)
	}
	return &Poller{
		sources:      cfg.Sources,
		notifier:     cfg.Notifier,
		counter:      cfg.Counter,
		client:       client,
		logFunc:      logFn,
		notifiedIds:  notified,
		hostHinted:   make(map[string]bool),
		healthFailed: make(map[string]string),
	}
}

func (p *Poller) Run(stop <-chan struct{}) {
	p.run(stop, nil)
}

func (p *Poller) run(stop <-chan struct{}, tickC <-chan time.Time) {
	p.pollOnce()

	var ticker *time.Ticker
	if tickC == nil {
		ticker = time.NewTicker(pollInterval)
		defer ticker.Stop()
		tickC = ticker.C
	}
	for {
		select {
		case <-stop:
			return
		case <-tickC:
			p.pollOnce()
		}
	}
}

func (p *Poller) pollOnce() {
	parts := make([]SourcePending, 0, len(p.sources))
	total := 0
	for i := range p.sources {
		n := p.pollSource(p.sources[i])
		if n < 0 {
			continue
		}
		total += n
		parts = append(parts, SourcePending{Name: p.sources[i].Name, N: n})
	}
	p.setPendingCount(total)
	p.setPendingBreakdown(parts)
}

func (p *Poller) pollSource(src Source) int {
	base, ok := src.resolveBaseURL()
	if !ok {
		p.logFunc(fmt.Sprintf("attention[%s]: no live dashboard port — skipping", src.Name))
		return -1
	}
	healthURL := base + "/api/health"
	req, err := http.NewRequest("GET", healthURL, nil)
	if err != nil {
		p.logFunc(fmt.Sprintf("attention[%s]: build /api/health request: %s", src.Name, err.Error()))
		return -1
	}
	req = src.withDialPolicy(req)

	resp, err := p.client.Do(req)
	if err != nil {
		p.logHealthFail(src, "unreachable", fmt.Sprintf("attention[%s]: /api/health unreachable: %s", src.Name, err.Error()))
		return -1
	}
	defer resp.Body.Close()

	if p.hostGuardHinted(src, base, resp) {
		return -1
	}

	if resp.StatusCode != 200 {
		p.logHealthFail(src, fmt.Sprintf("status %d", resp.StatusCode), fmt.Sprintf("attention[%s]: /api/health status %d", src.Name, resp.StatusCode))
		return -1
	}

	raw, err := readBounded(resp.Body, maxPeerBodyBytes)
	if err != nil {
		p.logHealthFail(src, "read", fmt.Sprintf("attention[%s]: read /api/health body: %s", src.Name, err.Error()))
		return -1
	}

	var health struct {
		Pending int `json:"pending"`
	}
	if err := json.Unmarshal(raw, &health); err != nil {
		p.logHealthFail(src, "decode", fmt.Sprintf("attention[%s]: decode /api/health: %s", src.Name, err.Error()))
		return -1
	}
	if _, failed := p.healthFailed[src.Name]; failed {
		delete(p.healthFailed, src.Name)
		p.logFunc(fmt.Sprintf("attention[%s]: /api/health recovered", src.Name))
	}

	if health.Pending == 0 {
		p.notifiedIds[src.Name] = make(map[string]bool)
		return 0
	}

	p.fetchPending(src, health.Pending)
	return health.Pending
}

func (p *Poller) logHealthFail(src Source, class, msg string) {
	if p.healthFailed[src.Name] == class {
		return
	}
	p.healthFailed[src.Name] = class
	p.logFunc(msg)
}

const hostGuardBody = "Host not allowed"

func (p *Poller) hostGuardHinted(src Source, base string, resp *http.Response) bool {
	if resp.StatusCode != http.StatusForbidden {
		delete(p.hostHinted, src.Name)
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if !strings.Contains(string(raw), hostGuardBody) {
		delete(p.hostHinted, src.Name)
		return false
	}
	if !p.hostHinted[src.Name] {
		p.hostHinted[src.Name] = true
		host := base
		if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
		p.logFunc(fmt.Sprintf("attention[%s]: 403 Host not allowed — the peer serve rejects host %q. Set SSG_ALLOWED_HOSTS=%s in the environment of the serve on that peer and restart it, or use the peer IP in attention-peers.json",
			src.Name, host, host))
	}
	return true
}

func (src Source) resolveBaseURL() (string, bool) {
	if src.Local {
		if p, ok := winopts.LiveDashboardPort(); ok {
			return localBaseURL(p), true
		}
	}
	if src.BaseURL == "" {
		return "", false
	}
	return src.BaseURL, true
}

const tokenHeader = "X-SigmaShake-Token"

const redactedToken = "REDACTED"

func redactErr(err error, token string) string {
	if err == nil {
		return ""
	}
	var out string
	var ue *url.Error
	if errors.As(err, &ue) {
		inner := ""
		if ue.Err != nil {
			inner = ue.Err.Error()
		}
		out = fmt.Sprintf("%s %q: %s", ue.Op, redactURL(ue.URL), inner)
	} else {
		out = err.Error()
	}
	return scrubToken(out, token)
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		if i := strings.IndexByte(raw, '?'); i >= 0 {
			return raw[:i]
		}
		return raw
	}
	if u.RawQuery == "" {
		return u.String()
	}
	q := u.Query()
	if q.Has("token") {
		q.Set("token", redactedToken)
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func scrubToken(s, token string) string {
	if token == "" {
		return s
	}
	s = strings.ReplaceAll(s, url.QueryEscape(token), redactedToken)
	s = strings.ReplaceAll(s, token, redactedToken)
	return s
}

var errNoPendingBase = errors.New("no base URL for the source")

type pendingRow struct {
	ID          string `json:"id"`
	RuleID      string `json:"ruleId"`
	RuleMessage string `json:"ruleMessage"`
	Prompt      string `json:"prompt"`
	ToolCall    struct {
		Tool  string                 `json:"tool"`
		Input map[string]interface{} `json:"input"`
	} `json:"toolCall"`
}

func (p *Poller) fetchPendingRows(src Source) ([]pendingRow, error) {
	base, ok := src.resolveBaseURL()
	if !ok {
		return nil, errNoPendingBase
	}
	token := src.Token()
	req, err := http.NewRequest("GET", base+"/api/json/pending", nil)
	if err != nil {
		return nil, fmt.Errorf("build /api/json/pending request: %s", redactErr(err, token))
	}
	if token != "" {
		req.Header.Set(tokenHeader, token)
	}
	req = src.withDialPolicy(req)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("/api/json/pending error: %s", redactErr(err, token))
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 {
		return nil, errors.New("/api/json/pending 401 — count-only fallback")
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("/api/json/pending status %d — count-only fallback", resp.StatusCode)
	}

	raw, err := readBounded(resp.Body, maxPeerBodyBytes)
	if err != nil {
		return nil, fmt.Errorf("read /api/json/pending body: %s", redactErr(err, token))
	}

	var rows []pendingRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode /api/json/pending: %s", err.Error())
	}
	return rows, nil
}

func (p *Poller) fetchPending(src Source, countFallback int) {
	rows, err := p.fetchPendingRows(src)
	if err != nil {
		if err != errNoPendingBase {
			p.logFunc(fmt.Sprintf("attention[%s]: %s", src.Name, err.Error()))
		}
		p.fireCountFallback(src, countFallback)
		return
	}

	liveIds := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.ID != "" {
			liveIds[r.ID] = true
		}
	}

	if len(liveIds) == 0 {
		p.logFunc(fmt.Sprintf("attention[%s]: /api/json/pending returned %d row(s) but zero 'id' fields — count-only fallback", src.Name, len(rows)))
		p.fireCountFallback(src, countFallback)
		return
	}

	notified := p.notifiedIds[src.Name]
	if notified == nil {
		notified = make(map[string]bool)
		p.notifiedIds[src.Name] = notified
	}

	for id := range notified {
		if !liveIds[id] {
			delete(notified, id)
		}
	}

	p.notifyNewRows(src, rows, notified)
}

func (p *Poller) notifyNewRows(src Source, rows []pendingRow, notified map[string]bool) {
	for _, row := range rows {
		if row.ID == "" || notified[row.ID] {
			continue
		}
		tool := row.ToolCall.Tool
		if tool == "" {
			tool = "tool call"
		}
		target := DeriveTarget(row.ToolCall.Input, row.RuleMessage, tool)

		p.notifier.Notify(
			p.dedupKey(src, row.ID),
			"Session needs your approval",
			machineLabel(src, tool+" in "+target+" is waiting"),
		)
		notified[row.ID] = true
	}
}

func (p *Poller) fireCountFallback(src Source, count int) {
	if count <= 0 {
		return
	}
	id := fmt.Sprintf("attention-count-%s-%d", src.Name, count)
	body := machineLabel(src, fmt.Sprintf("%d session(s) are waiting for your review", count))
	p.notifier.Notify(id, "Sessions need your approval", body)
}

func (p *Poller) dedupKey(src Source, id string) string {
	return src.Name + "\x1f" + id
}

func machineLabel(src Source, body string) string {
	if src.Local {
		return body
	}
	return src.Name + " — " + body
}

func (p *Poller) setPendingCount(n int) {
	if p.counter != nil {
		p.counter.SetPendingCount(n)
	}
}

func (p *Poller) setPendingBreakdown(parts []SourcePending) {
	if p.counter == nil {
		return
	}
	if b, ok := p.counter.(PendingBreakdownSetter); ok {
		b.SetPendingBreakdown(parts)
	}
}

func FormatBreakdown(parts []SourcePending) string {
	var positive []SourcePending
	for _, pt := range parts {
		if pt.N > 0 {
			positive = append(positive, pt)
		}
	}
	if len(positive) < 2 {
		return ""
	}
	segs := make([]string, 0, len(positive))
	for _, pt := range positive {
		segs = append(segs, fmt.Sprintf("%s %d", pt.Name, pt.N))
	}
	return "(" + strings.Join(segs, ", ") + ")"
}

func DeriveTarget(input map[string]interface{}, ruleMessage, tool string) string {
	if fp, ok := input["file_path"].(string); ok && fp != "" {
		return filepath.Base(fp)
	}
	if cmd, ok := input["command"].(string); ok && cmd != "" {
		if len(cmd) > 60 {
			return cmd[:60]
		}
		return cmd
	}
	if cwd, ok := input["cwd"].(string); ok && cwd != "" {
		return filepath.Base(cwd)
	}
	if ruleMessage != "" {
		return ruleMessage
	}
	return tool
}

type TrayState interface {
	SetPendingCount(n int)
}

func sortedSourceNames(srcs []Source) []string {
	names := make([]string, 0, len(srcs))
	for _, s := range srcs {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	return names
}
