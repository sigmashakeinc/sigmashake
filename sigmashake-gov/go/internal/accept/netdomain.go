package accept

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/loopback"
)

const (
	DefaultNetDomainURL = "http://127.0.0.1:7949"
	SourceNetDomain     = "network-domain"

	netWaitMS      = 8000
	netMaxWaitMS   = 10000
	netMaxRequest  = 16 << 10
	netMaxResponse = 64 << 10
	netSlack       = time.Second
	netMaxHosts    = 16
	netMaxHostLen  = 253

	envNetURL   = "NETWORK_DOMAIN_URL"
	envNetAlias = "SSG_NETWORK_DOMAIN_URL"
	envNetOff   = "SSG_ACCEPT_NETDOMAIN"
)

const netInertNotice = "accept: the network-domain fast path (SSG_ACCEPT_NETDOMAIN) is inert in this build: " +
	"an SSG ASK dialog goes to the judge and never to the fast path"

type NetRequest struct {
	Tool    string `json:"tool"`
	Command string `json:"command,omitempty"`
	URL     string `json:"url,omitempty"`
	WaitMS  int    `json:"wait_ms"`
}

type NetHost struct {
	Host    string   `json:"host"`
	Verdict string   `json:"verdict"`
	Source  string   `json:"source"`
	AgeS    *float64 `json:"age_s"`
	TTLS    *float64 `json:"ttl_s"`
	Reason  string   `json:"reason"`
}

type NetResult struct {
	Decision string    `json:"decision"`
	Reason   string    `json:"reason"`
	ReadOnly bool      `json:"read_only"`
	Hosts    []NetHost `json:"hosts"`
}

func (r NetResult) allowed() bool {
	if r.Decision != "allow" || !r.ReadOnly || len(r.Hosts) == 0 {
		return false
	}
	for _, h := range r.Hosts {
		if h.Verdict != "clean" {
			return false
		}
	}
	return true
}

type NetDomain interface {
	Analyze(ctx context.Context, req NetRequest) (NetResult, error)
}

type NetClient struct {
	endpoint string
	hc       *http.Client
	slack    time.Duration
}

var _ NetDomain = (*NetClient)(nil)

func NewNetClient(base string) (*NetClient, error) {
	u, err := loopback.Base(base)
	if err != nil {
		return nil, fmt.Errorf("accept: network-domain URL: %w", err)
	}
	tr := &http.Transport{
		Proxy:             nil,
		DialContext:       (&net.Dialer{Control: loopback.Control}).DialContext,
		DisableKeepAlives: true,
	}
	hc := &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &NetClient{endpoint: "http://" + u.Host + "/v1/analyze", hc: hc, slack: netSlack}, nil
}

func NetFromEnv(getenv func(string) string) NetDomain {
	switch strings.ToLower(strings.TrimSpace(getenv(envNetOff))) {
	case "1", "true", "on", "yes":
	default:
		return nil
	}
	base := getenv(envNetAlias)
	if base == "" {
		base = getenv(envNetURL)
	}
	if base == "" {
		base = DefaultNetDomainURL
	}
	c, err := NewNetClient(base)
	if err != nil {
		return nil
	}
	return c
}

func (c *NetClient) Analyze(ctx context.Context, r NetRequest) (NetResult, error) {
	if r.WaitMS < 0 || r.WaitMS > netMaxWaitMS {
		return NetResult{}, fmt.Errorf("accept: wait_ms %d is outside 0..%d", r.WaitMS, netMaxWaitMS)
	}
	body, err := json.Marshal(r)
	if err != nil {
		return NetResult{}, err
	}
	if len(body) > netMaxRequest {
		return NetResult{}, errors.New("accept: network-domain request is too large")
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(r.WaitMS)*time.Millisecond+c.slack)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return NetResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return NetResult{}, fmt.Errorf("accept: network-domain call: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return NetResult{}, fmt.Errorf("accept: network-domain status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, netMaxResponse+1))
	if err != nil {
		return NetResult{}, fmt.Errorf("accept: network-domain read: %w", err)
	}
	if len(raw) > netMaxResponse {
		return NetResult{}, errors.New("accept: network-domain answer is too large")
	}
	return decodeNetResult(raw)
}

func decodeNetResult(raw []byte) (NetResult, error) {
	var r NetResult
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return NetResult{}, fmt.Errorf("accept: network-domain answer is not valid: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return NetResult{}, errors.New("accept: network-domain answer has text after the object")
	}
	if r.Decision != "allow" && r.Decision != "human" {
		return NetResult{}, fmt.Errorf("accept: network-domain decision %q is unknown", r.Decision)
	}
	return r, nil
}

type netPass struct {
	keys   string
	label  string
	reason string
	hosts  []string
}

type netPlan struct {
	req   NetRequest
	keys  string
	label string
	ask   EgressAsk
}

func (w *acceptWork) netFast(d Decision) (passed, ok bool) {
	plan, eligible := w.netEligible(d)
	if !eligible {
		return false, true
	}
	w.lane.free()
	res, err := w.e.cfg.Net.Analyze(w.ctx, plan.req)
	if w.ctx.Err() != nil {
		return false, false
	}
	if err != nil || !res.allowed() {
		return false, true
	}
	return w.netConfirm(d, res, plan)
}

func (w *acceptWork) netEligible(d Decision) (netPlan, bool) {
	cfg := w.e.cfg
	if cfg.Net == nil || cfg.RecentEgressAsk == nil || cfg.KnownHookMessage == nil || d.Risky {
		return netPlan{}, false
	}
	screen, hook, egress := egressWithHook(d, cfg.KnownHookMessage)
	keys, label, plain := plainYes(d)
	if !egress || !plain || !hook.known {
		return netPlan{}, false
	}
	now := cfg.Now()
	bind := askBinding{msg: hook.msg, prefix: hook.prefix, seen: w.seen, unavailable: w.e.askUnavailable, consumed: w.e.askConsumed, dialog: d.Text}
	req, hit, trusted := trustedRequest(now, cfg.RecentEgressAsk(now), screen, bind)
	return netPlan{req: req, keys: keys, label: label, ask: hit}, trusted
}

func (w *acceptWork) netConfirm(d Decision, res NetResult, plan netPlan) (passed, ok bool) {
	e := w.e
	if !w.takeLane(skipInfo{label: d.Label, excerpt: d.Excerpt}) {
		return false, false
	}
	d2, ok := e.look(w.ctx, w.t, w.v, w.start)
	if !ok {
		return false, false
	}
	if dialogChanged(d, d2) {
		e.skip(w.ctx, w.v, skipInfo{reason: SkipDialogChanged, label: d.Label, excerpt: d.Excerpt, retry: retryShort})
		return false, false
	}
	if !e.claimAsk(plan.ask) {
		return false, true
	}
	w.net = &netPass{keys: plan.keys, label: plan.label, reason: truncate(strings.TrimSpace(res.Reason), maxVerdictReason), hosts: hostNames(res.Hosts)}
	return true, true
}

func hostNames(hosts []NetHost) []string {
	out := make([]string, 0, min(len(hosts), netMaxHosts))
	for _, h := range hosts[:min(len(hosts), netMaxHosts)] {
		out = append(out, truncate(h.Host, netMaxHostLen))
	}
	return out
}

var plainRe = regexp.MustCompile(`^Yes(?: \((?:shift\+tab|tab|enter|y)\))?$`)

func plainYes(d Decision) (keys, label string, ok bool) {
	for i, o := range d.Options {
		if alwaysRe.MatchString(o) {
			continue
		}
		if plainRe.MatchString(o) {
			return strconv.Itoa(i + 1), o, true
		}
	}
	return "", "", false
}

const (
	fetchQuestion  = "fetch this content"
	minWidth       = 40
	wrapMargin     = 8
	maxDescRows    = 1
	maxHookRows    = 1
	maxExtraFields = 4
)

const hookTagPat = `\[[A-Za-z][A-Za-z0-9 ._-]{0,63}\]`

var (
	egressCmdRe   = regexp.MustCompile(`^(?:curl|wget|xh|http|https)\s`)
	shellHeaderRe = regexp.MustCompile(`(?i)^(?:bash command(?: \([^)]*\))?(?: · .*)?|run shell command)$`)
	fetchHeaderRe = regexp.MustCompile(`(?i)^fetch(?: · .*)?$`)
	subtitleRe    = regexp.MustCompile(`(?i)^run shell command$`)
	dashRe        = regexp.MustCompile(`^[\s│]*╌{8,}\s*$`)
	fetchURLRe    = regexp.MustCompile(`^https?://\S+$`)
	cutRowRe      = regexp.MustCompile(`…|\+\d+ lines?\b`)
	descRowRe     = regexp.MustCompile(`^(?:Fetch|Check|Download|Retrieve|Request|Load|Probe|Show|List|Verify)(?: [A-Za-z0-9,]+)+$`)
	hookRowRe     = regexp.MustCompile(`^Hook PreToolUse:[A-Za-z]+ requires confirmation for this (?:command|tool)(?::|\.(?: ` + hookTagPat + `)?)$`)
	hookMsgRe     = regexp.MustCompile(`^(?:What|Is|Are|Does|Do|Should|Can|Confirm|Outbound|Please|Verify|Review|Approval) [A-Za-z0-9 ,'()?.:\[\]-]*$`)
	hookConfigRe  = regexp.MustCompile(`^(?:settings\.json|plugin hooks\.json|SKILL\.md) to update hooks$`)
	hookTagRe     = regexp.MustCompile(`(?:^|\s)` + hookTagPat + `$`)
	hookCutRe     = regexp.MustCompile(`…\s*\(\+\d+ more lines?\)$`)
)

func SqueezeSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

type row struct{ raw, txt string }

func trimBorder(s string) string { return strings.Trim(s, " \t│") }

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func firstWord(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

func mayWrap(raw, next string, width int) bool {
	return runeLen(raw)+1+runeLen(firstWord(trimBorder(next))) > width-wrapMargin
}

func egressOf(d Decision) (NetRequest, bool) { return egressOfKnown(d, nil) }

func egressOfKnown(d Decision, known func(string, bool) bool) (NetRequest, bool) {
	req, _, ok := egressWithHook(d, known)
	return req, ok
}

type hookInfo struct {
	msg    string
	prefix bool
	known  bool
}

func egressWithHook(d Decision, known func(string, bool) bool) (NetRequest, hookInfo, bool) {
	if !egressKindOK(d) {
		return NetRequest{}, hookInfo{}, false
	}
	rows := strings.Split(d.Text, "\n")
	q, width := questionRow(rows)
	if q < 0 || width < minWidth {
		return NetRequest{}, hookInfo{}, false
	}
	header, body, hook, ok := dialogBody(rows, q, known)
	if !ok {
		return NetRequest{}, hookInfo{}, false
	}
	req, ok := egressByHeader(header, rows[q], body, width)
	return req, hook, ok
}

func egressKindOK(d Decision) bool {
	return d.Skip == "" && !d.Truncated && d.Kind == KindPermission
}

func questionRow(rows []string) (q, width int) {
	q = -1
	for i, r := range rows {
		if strings.Contains(r, "Do you want") {
			q = i
		}
		width = max(width, runeLen(strings.TrimRight(r, " \t")))
	}
	return q, width
}

func egressByHeader(header, question string, body []row, width int) (NetRequest, bool) {
	switch {
	case shellHeaderRe.MatchString(header):
		return bashRequest(body, width)
	case fetchHeaderRe.MatchString(header) && strings.Contains(question, fetchQuestion):
		return webFetchRequest(body, width)
	}
	return NetRequest{}, false
}

func dialogBody(rows []string, q int, known func(string, bool) bool) (header string, body []row, hook hookInfo, ok bool) {
	header, start, sub, ok := findHeader(rows, q)
	if !ok {
		return "", nil, hookInfo{}, false
	}
	end, ok := hookRowEnd(rows, start, q)
	if !ok {
		return "", nil, hookInfo{}, false
	}
	body, ok = bodyRows(rows, bodyRowIdx(rows, start, end, sub))
	if !ok {
		return "", nil, hookInfo{}, false
	}
	if end < q {
		tail := rows[end+1 : q]
		if known != nil {
			hook.msg, hook.prefix, hook.known = knownHookText(tail, known)
		}
		return header, body, hook, hook.known || hookMessageOK(tail)
	}
	return header, body, hook, true
}

func findHeader(rows []string, q int) (header string, start, sub int, ok bool) {
	start, sub = -1, -1
	for i := 0; i < q; i++ {
		t := trimBorder(rows[i])
		if !toolHeaderRe.MatchString(rows[i]) && !shellHeaderRe.MatchString(t) && !fetchHeaderRe.MatchString(t) {
			continue
		}
		if start < 0 {
			header, start = t, i
			continue
		}
		if !subtitleRowOK(rows, start, sub, i, q) {
			return "", -1, -1, false
		}
		sub = i
	}
	return header, start, sub, start >= 0
}

func subtitleRowOK(rows []string, start, sub, i, q int) bool {
	return sub < 0 && subtitleRe.MatchString(trimBorder(rows[i])) &&
		nextFilled(rows, start+1, q) == i && dashRe.MatchString(rows[nextFilled(rows, i+1, q)])
}

func hookRowEnd(rows []string, start, q int) (end int, ok bool) {
	end, hooks := q, 0
	for i := start + 1; i < q; i++ {
		if !hookRowRe.MatchString(trimBorder(rows[i])) {
			continue
		}
		if !realHookCol(rows[start], rows[i]) {
			return q, false
		}
		if hooks == 0 {
			end = i
		}
		hooks++
	}
	return end, hooks <= 1
}

func indentOf(s string) int {
	return len(s) - len(strings.TrimLeft(s, " \t"))
}

func realHookCol(headerRow, hookRow string) bool {
	return indentOf(hookRow) <= indentOf(headerRow)
}

func bodyRowIdx(rows []string, start, end, sub int) []int {
	var kept []int
	for i := start + 1; i < end; i++ {
		if i != sub && trimBorder(rows[i]) != "" {
			kept = append(kept, i)
		}
	}
	if n := len(kept); n >= 2 && dashRe.MatchString(rows[kept[0]]) && dashRe.MatchString(rows[kept[n-1]]) {
		kept = kept[1 : n-1]
	}
	return kept
}

func bodyRows(rows []string, kept []int) ([]row, bool) {
	var body []row
	for _, i := range kept {
		if borderRe.MatchString(rows[i]) {
			return nil, false
		}
		body = append(body, row{raw: rows[i], txt: trimBorder(rows[i])})
	}
	return body, true
}

func nextFilled(rows []string, i, to int) int {
	for ; i < to; i++ {
		if trimBorder(rows[i]) != "" {
			return i
		}
	}
	return to
}

func hookMessageOK(rows []string) bool {
	n := 0
	for i, r := range rows {
		t := trimBorder(r)
		if t == "" {
			continue
		}
		if hookConfigRe.MatchString(t) && nextFilled(rows, i+1, len(rows)) == len(rows) {
			continue
		}
		if n++; n > maxHookRows || !hookMsgRe.MatchString(t) {
			return false
		}
	}
	return true
}

func knownHookMessage(rows []string, known func(string, bool) bool) bool {
	_, _, ok := knownHookText(rows, known)
	return ok
}

func knownHookText(rows []string, known func(string, bool) bool) (text string, prefix, ok bool) {
	var msg []string
	for _, r := range rows {
		if t := trimBorder(r); t != "" {
			msg = append(msg, t)
		}
	}
	if n := len(msg); n > 0 && hookConfigRe.MatchString(msg[n-1]) {
		msg = msg[:n-1]
	}
	if len(msg) == 0 {
		return "", false, false
	}
	last := len(msg) - 1
	msg[last] = strings.TrimSpace(hookTagRe.ReplaceAllString(msg[last], ""))
	if msg[last] == "" {
		if msg = msg[:last]; len(msg) == 0 {
			return "", false, false
		}
		last--
	}
	if loc := hookCutRe.FindStringIndex(msg[last]); loc != nil {
		prefix = true
		msg[last] = msg[last][:loc[0]]
	}
	text = SqueezeSpace(strings.Join(msg, ""))
	return text, prefix, text != "" && known(text, prefix)
}

func nextRaw(body []row, i int) string {
	if i < len(body) {
		return body[i].raw
	}
	return ""
}

func bashRequest(body []row, width int) (NetRequest, bool) {
	if len(body) == 0 || !egressCmdRe.MatchString(body[0].txt) {
		return NetRequest{}, false
	}
	cmd, ok := bashLine(body, width, descRowRe)
	if !ok {
		return NetRequest{}, false
	}
	return NetRequest{Tool: "Bash", Command: cmd, WaitMS: netWaitMS}, true
}

func bashLine(body []row, width int, desc *regexp.Regexp) (string, bool) {
	if len(body) == 0 || hasCutRow(body) || !plainRows(body) {
		return "", false
	}
	if wrapRisk(body, 1, width) || !descRowsOK(body[1:], desc) {
		return "", false
	}
	return body[0].txt, true
}

func hasCutRow(body []row) bool {
	for _, r := range body {
		if cutRowRe.MatchString(r.txt) {
			return true
		}
	}
	return false
}

func plainRows(body []row) bool {
	for _, r := range body {
		if strings.HasSuffix(r.txt, `\`) {
			return false
		}
		for _, c := range r.txt {
			if c < 0x20 || c > 0x7e {
				return false
			}
		}
	}
	return true
}

func wrapRisk(body []row, n, width int) bool {
	for k := 0; k < n; k++ {
		if mayWrap(body[k].raw, nextRaw(body, k+1), width) {
			return true
		}
	}
	return false
}

func descRowsOK(extra []row, desc *regexp.Regexp) bool {
	if len(extra) > maxDescRows {
		return false
	}
	for _, r := range extra {
		if !desc.MatchString(r.txt) {
			return false
		}
	}
	return true
}

func webFetchRequest(body []row, width int) (NetRequest, bool) {
	if len(body) == 0 || len(body) > maxExtraFields+1 || !fetchURLRe.MatchString(body[0].txt) || !plainRows(body) {
		return NetRequest{}, false
	}
	if mayWrap(body[0].raw, nextRaw(body, 1), width) {
		return NetRequest{}, false
	}
	for i, r := range body {
		if cutRowRe.MatchString(r.txt) || (i > 0 && strings.Contains(r.txt, "://")) {
			return NetRequest{}, false
		}
	}
	return NetRequest{Tool: "WebFetch", URL: body[0].txt, WaitMS: netWaitMS}, true
}
