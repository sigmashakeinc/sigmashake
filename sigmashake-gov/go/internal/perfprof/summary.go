package perfprof

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	pollWindowSec      = 10
	hotRouteP95Ms      = 100
	hotRouteShare      = 0.10
	bigPayloadBytes    = 256 << 10
	mainThreadShare    = 0.10
	mainThreadLagMaxMs = 200
	goCPUSelfPct       = 20
	maxFindings        = 8
	bytesRouteRows     = 3
)

const SummaryTargetBytes = 4096

type SummaryCaps struct {
	GoCPU   bool `json:"go_cpu"`
	Clients int  `json:"clients"`
}

type RouteSummary struct {
	Route   string  `json:"route"`
	Count   int     `json:"count"`
	TotalMs float64 `json:"total_ms"`
	P95Ms   float64 `json:"p95_ms"`
	MaxMs   float64 `json:"max_ms"`
	Bytes   int64   `json:"bytes"`
}

type ClientTop struct {
	Type    string  `json:"type"`
	Name    string  `json:"name"`
	Count   int     `json:"count"`
	TotalMs float64 `json:"total_ms"`
}

type ClientFetch struct {
	URL     string  `json:"url"`
	Count   int     `json:"count"`
	TotalMs float64 `json:"total_ms"`
	Bytes   int64   `json:"bytes"`
}

type ClientSummary struct {
	ClientID   string        `json:"client_id"`
	UA         string        `json:"ua"`
	Caps       ClientCaps    `json:"caps"`
	LagTotalMs float64       `json:"lag_total_ms"`
	LagMaxMs   float64       `json:"lag_max_ms"`
	LongTasks  int           `json:"long_tasks"`
	Top        []ClientTop   `json:"top"`
	Fetch      []ClientFetch `json:"fetch"`
}

type Finding struct {
	Kind     string `json:"kind"`
	Subject  string `json:"subject"`
	What     string `json:"what"`
	Evidence string `json:"evidence"`
}

type Summary struct {
	V           int             `json:"v"`
	ID          string          `json:"id"`
	StartedMs   int64           `json:"started_ms"`
	Seconds     int             `json:"seconds"`
	TracePath   string          `json:"trace_path"`
	OpenWith    string          `json:"open_with"`
	Caps        SummaryCaps     `json:"caps"`
	Routes      []RouteSummary  `json:"routes"`
	BytesRoutes []RouteSummary  `json:"routes_by_bytes,omitempty"`
	GoHot       []HotFunc       `json:"go_hot"`
	Clients     []ClientSummary `json:"clients"`
	Findings    []Finding       `json:"findings"`
	Truncated   []string        `json:"truncated"`
	Notes       []string        `json:"notes,omitempty"`
}

const NoClientsNote = "0 SPA clients joined: open or hard-reload the SS Terminal home tab " +
	"(a live-replace does not reload open tabs; the monitor mounts only in HomeTerminalShell)"

const OpenWithText = "drag the trace file into https://profiler.firefox.com"

type summaryInput struct {
	ID        string
	Started   time.Time
	Seconds   int
	Top       int
	TracePath string
	Spans     []Span
	Clients   []ClientTracks
	CPU       *cpuAnalysis
	Truncated []string
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func buildSummary(in summaryInput) *Summary {
	s := &Summary{
		V:         1,
		ID:        in.ID,
		StartedMs: in.Started.UnixMilli(),
		Seconds:   in.Seconds,
		TracePath: in.TracePath,
		OpenWith:  OpenWithText,
		Caps:      SummaryCaps{GoCPU: in.CPU != nil, Clients: len(in.Clients)},
		GoHot:     clipHotFuncs(in.CPU.hotFuncs(in.Top)),
		Clients:   []ClientSummary{},
		Findings:  []Finding{},
		Truncated: append([]string{}, in.Truncated...),
	}
	if len(in.Clients) == 0 {
		s.Notes = []string{NoClientsNote}
	}
	allRoutes := summarizeRoutes(in.Spans)
	shown := allRoutes
	if len(shown) > in.Top {
		shown = shown[:in.Top]
	}
	s.Routes = clipRoutes(shown)
	s.BytesRoutes = clipRoutes(routesByBytes(allRoutes, shown))
	for _, c := range in.Clients {
		s.Clients = append(s.Clients, summarizeClient(c, in.Top))
	}
	s.Findings = findAll(in, allRoutes)
	return s
}

func summarizeRoutes(spans []Span) []RouteSummary {
	type agg struct {
		durs  []time.Duration
		total time.Duration
		bytes int64
	}
	byRoute := map[string]*agg{}
	for _, sp := range spans {
		a := byRoute[sp.Route]
		if a == nil {
			a = &agg{}
			byRoute[sp.Route] = a
		}
		a.durs = append(a.durs, sp.Dur)
		a.total += sp.Dur
		a.bytes += sp.Bytes
	}
	out := make([]RouteSummary, 0, len(byRoute))
	for route, a := range byRoute {
		sort.Slice(a.durs, func(i, j int) bool { return a.durs[i] < a.durs[j] })
		idx := int(math.Ceil(float64(len(a.durs))*0.95)) - 1
		if idx < 0 {
			idx = 0
		}
		out = append(out, RouteSummary{
			Route:   route,
			Count:   len(a.durs),
			TotalMs: roundMs(a.total),
			P95Ms:   roundMs(a.durs[idx]),
			MaxMs:   roundMs(a.durs[len(a.durs)-1]),
			Bytes:   a.bytes,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalMs != out[j].TotalMs {
			return out[i].TotalMs > out[j].TotalMs
		}
		return out[i].Route < out[j].Route
	})
	return out
}

const nameChars = 80

func shortName(s string) string {
	s = noControl(s)
	if utf8.RuneCountInString(s) <= nameChars {
		return s
	}
	r := []rune(s)
	return "…" + string(r[len(r)-(nameChars-1):])
}

func clipRoutes(in []RouteSummary) []RouteSummary {
	if len(in) == 0 {
		return in
	}
	out := make([]RouteSummary, len(in))
	for i, r := range in {
		r.Route = shortName(r.Route)
		out[i] = r
	}
	return out
}

func clipHotFuncs(in []HotFunc) []HotFunc {
	for i := range in {
		in[i].Func = shortName(in[i].Func)
	}
	return in
}

func routesByBytes(all, shown []RouteSummary) []RouteSummary {
	seen := make(map[string]bool, len(shown))
	for _, r := range shown {
		seen[r.Route] = true
	}
	var rest []RouteSummary
	for _, r := range all {
		if r.Bytes > 0 && !seen[r.Route] {
			rest = append(rest, r)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		if rest[i].Bytes != rest[j].Bytes {
			return rest[i].Bytes > rest[j].Bytes
		}
		return rest[i].Route < rest[j].Route
	})
	if len(rest) > bytesRouteRows {
		rest = rest[:bytesRouteRows]
	}
	return rest
}

type topKey struct{ typ, name string }

func summarizeClient(c ClientTracks, top int) ClientSummary {
	lag := summarizeLag(c)
	tops, fetches, longTasks := aggregateEntries(c)
	return ClientSummary{
		ClientID:   c.Client,
		UA:         c.UA,
		Caps:       c.Caps,
		LagTotalMs: round2(lag.total),
		LagMaxMs:   round2(lag.max),
		LongTasks:  longTasks,
		Top:        rankTops(tops, top),
		Fetch:      rankFetches(fetches, top),
	}
}

func longEntryType(caps ClientCaps) string {
	if !caps.Longtask && caps.LongAnimationFrame {
		return "long-animation-frame"
	}
	return "longtask"
}

func aggregateEntries(c ClientTracks) (map[topKey]*ClientTop, map[string]*ClientFetch, int) {
	longType := longEntryType(c.Caps)
	tops := map[topKey]*ClientTop{}
	fetches := map[string]*ClientFetch{}
	longTasks := 0
	for _, e := range c.Entries {
		if e.Type == longType {
			longTasks++
		}
		if e.Type == "resource" {
			addFetch(fetches, e)
		} else {
			addTop(tops, e)
		}
	}
	return tops, fetches, longTasks
}

func addFetch(fetches map[string]*ClientFetch, e ClientEntry) {
	p := urlPath(e.Name)
	f := fetches[p]
	if f == nil {
		f = &ClientFetch{URL: p}
		fetches[p] = f
	}
	f.Count++
	f.TotalMs += e.Dur
	f.Bytes += int64(e.Bytes)
}

func addTop(tops map[topKey]*ClientTop, e ClientEntry) {
	k := topKey{e.Type, e.Name}
	t := tops[k]
	if t == nil {
		t = &ClientTop{Type: e.Type, Name: e.Name}
		tops[k] = t
	}
	t.Count++
	t.TotalMs += e.Dur
}

func rankTops(tops map[topKey]*ClientTop, top int) []ClientTop {
	out := make([]ClientTop, 0, len(tops))
	for _, t := range tops {
		t.TotalMs = round2(t.TotalMs)
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalMs != out[j].TotalMs {
			return out[i].TotalMs > out[j].TotalMs
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > top {
		out = out[:top]
	}
	return out
}

func rankFetches(fetches map[string]*ClientFetch, top int) []ClientFetch {
	out := make([]ClientFetch, 0, len(fetches))
	for _, f := range fetches {
		f.TotalMs = round2(f.TotalMs)
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalMs != out[j].TotalMs {
			return out[i].TotalMs > out[j].TotalMs
		}
		return out[i].URL < out[j].URL
	})
	if len(out) > top {
		out = out[:top]
	}
	return out
}

func findAll(in summaryInput, routes []RouteSummary) []Finding {
	windowMs := float64(in.Seconds) * 1000
	var out []Finding
	out = append(out, findPolls(in, routes)...)
	out = append(out, findHotRoutes(routes, windowMs)...)
	out = append(out, findBigPayloads(routes)...)
	out = append(out, findMainThread(in, windowMs)...)
	out = append(out, findGoCPU(in)...)
	out = pickFindings(out, maxFindings)
	if out == nil {
		out = []Finding{}
	}
	return out
}

func pickFindings(all []Finding, limit int) []Finding {
	if len(all) <= limit {
		return all
	}
	var kinds []string
	groups := map[string][]Finding{}
	for _, f := range all {
		if _, ok := groups[f.Kind]; !ok {
			kinds = append(kinds, f.Kind)
		}
		groups[f.Kind] = append(groups[f.Kind], f)
	}
	take := map[string]int{}
	for n := 0; n < limit; {
		for _, k := range kinds {
			if n < limit && take[k] < len(groups[k]) {
				take[k]++
				n++
			}
		}
	}
	out := make([]Finding, 0, limit)
	for _, k := range kinds {
		out = append(out, groups[k][:take[k]]...)
	}
	return out
}

func findPolls(in summaryInput, routes []RouteSummary) []Finding {
	ix := routePatterns(routes)
	var out []Finding
	for _, c := range in.Clients {
		//goperf:ignore GP003 each client yields a variable number of findings and a nil result is kept for callers
		out = append(out, clientPolls(c, in.Seconds, ix)...)
	}
	return out
}

func clientPolls(c ClientTracks, seconds int, ix *routeIndex) []Finding {
	counts := map[string]int{}
	totals := map[string]float64{}
	for _, e := range c.Entries {
		if e.Type != "resource" {
			continue
		}
		p := pollKey(urlPath(e.Name), ix)
		counts[p]++
		totals[p] += e.Dur
	}
	paths := make([]string, 0, len(counts))
	for p := range counts {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var out []Finding
	for _, p := range paths {
		n := counts[p]
		if n >= 2 && float64(n)*pollWindowSec > float64(seconds) {
			shown := pathSubject(p)
			out = append(out, Finding{
				Kind:    "poll",
				Subject: uaSubject(c.UA) + " " + shown,
				What:    fmt.Sprintf("client %s calls %s every %.1f s", c.Client, shown, float64(seconds)/float64(n)),
				Evidence: fmt.Sprintf("%d calls in %d s, %.0f ms total", n, seconds,
					totals[p]),
			})
		}
	}
	return out
}

type pathPattern struct {
	path string
	segs []string
}

type routeIndex struct {
	paths map[string]bool
	pats  []pathPattern
	keys  map[string]string
}

func isParamSeg(seg string) bool {
	return len(seg) > 2 && seg[0] == '{' && seg[len(seg)-1] == '}' && seg != "{$}"
}

func routePatterns(routes []RouteSummary) *routeIndex {
	ix := &routeIndex{paths: map[string]bool{}, keys: map[string]string{}}
	for _, r := range routes {
		p := r.Route
		if i := strings.IndexByte(p, ' '); i >= 0 {
			p = p[i+1:]
		}
		if !strings.HasPrefix(p, "/") || ix.paths[p] {
			continue
		}
		ix.paths[p] = true
		segs := strings.Split(p, "/")
		for _, sg := range segs {
			if isParamSeg(sg) {
				ix.pats = append(ix.pats, pathPattern{path: p, segs: segs})
				break
			}
		}
	}
	return ix
}

func matchPattern(pat, segs []string) (int, bool) {
	fixed := 0
	for i, ps := range pat {
		switch {
		case isParamSeg(ps) && strings.HasSuffix(ps, "...}"):
			return fixed, i <= len(segs)
		case i >= len(segs):
			return 0, false
		case isParamSeg(ps):
			if segs[i] == "" {
				return 0, false
			}
		case ps == "{$}" && segs[i] == "":
		case ps != segs[i]:
			return 0, false
		default:
			fixed++
		}
	}
	return fixed, len(pat) == len(segs)
}

func pollKey(path string, ix *routeIndex) string {
	if k, ok := ix.keys[path]; ok {
		return k
	}
	k := computePollKey(path, ix)
	ix.keys[path] = k
	return k
}

func computePollKey(path string, ix *routeIndex) string {
	if ix.paths[path] {
		return path
	}
	segs := strings.Split(path, "/")
	best, bestFixed := "", -1
	for _, pp := range ix.pats {
		n, ok := matchPattern(pp.segs, segs)
		if ok && (n > bestFixed || n == bestFixed && pp.path < best) {
			best, bestFixed = pp.path, n
		}
	}
	if bestFixed >= 0 {
		return best
	}
	for i, sg := range segs {
		if idLikeSeg(sg) {
			segs[i] = "{id}"
		}
	}
	return strings.Join(segs, "/")
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return s != ""
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func isUUID(s string) bool {
	parts := strings.Split(s, "-")
	if len(parts) != 5 {
		return false
	}
	for i, n := range [...]int{8, 4, 4, 4, 12} {
		if len(parts[i]) != n || !isHexString(parts[i]) {
			return false
		}
	}
	return true
}

func idLikeSeg(seg string) bool {
	return isDigits(seg) || isUUID(seg) || len(seg) >= 8 && isHexString(seg)
}

func findHotRoutes(routes []RouteSummary, windowMs float64) []Finding {
	var out []Finding
	for _, r := range routes {
		if r.P95Ms > hotRouteP95Ms || r.TotalMs > windowMs*hotRouteShare {
			out = append(out, Finding{
				Kind:    "hot-route",
				Subject: shortName(r.Route),
				What:    fmt.Sprintf("%s is slow or busy", shortName(r.Route)),
				Evidence: fmt.Sprintf("p95 %.1f ms, total %.0f ms of %.0f ms, %d calls",
					r.P95Ms, r.TotalMs, windowMs, r.Count),
			})
		}
	}
	return out
}

func findBigPayloads(routes []RouteSummary) []Finding {
	var out []Finding
	for _, r := range routes {
		if r.Count > 0 && r.Bytes/int64(r.Count) > bigPayloadBytes {
			out = append(out, Finding{
				Kind:    "big-payload",
				Subject: shortName(r.Route),
				What:    fmt.Sprintf("%s sends large bodies", shortName(r.Route)),
				Evidence: fmt.Sprintf("%d KiB per call, %d calls", r.Bytes/int64(r.Count)/1024,
					r.Count),
			})
		}
	}
	return out
}

func findMainThread(in summaryInput, windowMs float64) []Finding {
	var out []Finding
	for _, c := range in.Clients {
		cs := summarizeLag(c)
		if cs.total > windowMs*mainThreadShare || cs.max > mainThreadLagMaxMs {
			out = append(out, Finding{
				Kind:    "main-thread",
				Subject: uaSubject(c.UA),
				What:    fmt.Sprintf("client %s main thread stalls", c.Client),
				Evidence: fmt.Sprintf("lag total %.0f ms of %.0f ms, max %.0f ms",
					cs.total, windowMs, cs.max),
			})
		}
	}
	return out
}

func findGoCPU(in summaryInput) []Finding {
	if in.CPU == nil || in.CPU.Samples == 0 {
		return nil
	}
	var out []Finding
	for _, f := range in.CPU.hotFuncs(len(in.CPU.Funcs)) {
		if f.SelfPct > goCPUSelfPct {
			out = append(out, Finding{
				Kind:    "go-cpu",
				Subject: shortName(f.Func),
				What:    fmt.Sprintf("%s uses most of the Go CPU time", shortName(f.Func)),
				Evidence: fmt.Sprintf("self %.1f%%, total %.1f%% of %d samples", f.SelfPct,
					f.TotalPct, in.CPU.Samples),
			})
		}
	}
	return out
}

const subjectUAChars = 60

const subjectPathChars = 60

func pathSubject(p string) string {
	return clip(noControl(p), subjectPathChars)
}

func uaSubject(ua string) string {
	ua = clip(noControl(ua), subjectUAChars)
	if strings.TrimSpace(ua) == "" {
		return "(no ua)"
	}
	return ua
}

type lagStat struct{ total, max float64 }

func summarizeLag(c ClientTracks) lagStat {
	var s lagStat
	for _, l := range c.Lag {
		s.total += l.Ms
		if l.Ms > s.max {
			s.max = l.Ms
		}
	}
	return s
}

func summaryLimit(top int) int {
	limit := SummaryTargetBytes
	if top > 10 {
		limit += (top - 10) * 400
	}
	return limit
}

func encodeSummary(s *Summary) ([]byte, error) {
	return MarshalPlain(s)
}

func MarshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("perfprof: encode summary: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func shortenUAs(s *Summary, n int) bool {
	ch := false
	for i := range s.Clients {
		if short := clip(s.Clients[i].UA, n); short != s.Clients[i].UA {
			s.Clients[i].UA = short
			ch = true
		}
	}
	return ch
}

func trimSteps(s *Summary) []func() bool {
	return []func() bool{
		func() bool { return shortenUAs(s, 60) },
		func() bool { return trimClientRows(s, 5) },
		func() bool { return trimClientRows(s, 3) },
		func() bool { return shortenNames(s, 60) },
		func() bool { return trimFindings(s, 5) },
		func() bool { return trimRows(s, 6) },
		func() bool { return trimBytesRoutes(s, 1) },
		func() bool { return trimClientRows(s, 1) },
		func() bool { return trimRows(s, 3) },
		func() bool { return trimFindings(s, 2) },
		func() bool { return trimClients(s, 4) },
		func() bool { return shortenNames(s, 30) },
		func() bool { return trimBytesRoutes(s, 0) },
	}
}

func fitSummary(s *Summary, top int) ([]byte, error) {
	limit := summaryLimit(top)
	b, err := encodeSummary(s)
	if err != nil || len(b) <= limit {
		return b, err
	}
	noted := false
	for _, step := range trimSteps(s) {
		if !step() {
			continue
		}
		if !noted {
			s.Truncated = append(s.Truncated, "summary trimmed to fit the size target")
			noted = true
		}
		if b, err = encodeSummary(s); err != nil || len(b) <= limit {
			return b, err
		}
	}
	return b, nil
}

func trimClientRows(s *Summary, n int) bool {
	ch := false
	for i := range s.Clients {
		if len(s.Clients[i].Top) > n {
			s.Clients[i].Top = s.Clients[i].Top[:n]
			ch = true
		}
		if len(s.Clients[i].Fetch) > n {
			s.Clients[i].Fetch = s.Clients[i].Fetch[:n]
			ch = true
		}
	}
	return ch
}

func trimRows(s *Summary, n int) bool {
	ch := false
	if len(s.Routes) > n {
		s.Routes = s.Routes[:n]
		ch = true
	}
	if len(s.GoHot) > n {
		s.GoHot = s.GoHot[:n]
		ch = true
	}
	return ch
}

func trimBytesRoutes(s *Summary, n int) bool {
	if len(s.BytesRoutes) > n {
		s.BytesRoutes = s.BytesRoutes[:n]
		return true
	}
	return false
}

func trimFindings(s *Summary, n int) bool {
	if len(s.Findings) > n {
		s.Findings = pickFindings(s.Findings, n)
		return true
	}
	return false
}

func shortenNames(s *Summary, n int) bool {
	ch := false
	cut := func(v *string) {
		if short := clip(*v, n); short != *v {
			*v = short
			ch = true
		}
	}
	for i := range s.Clients {
		for j := range s.Clients[i].Top {
			cut(&s.Clients[i].Top[j].Name)
		}
		for j := range s.Clients[i].Fetch {
			cut(&s.Clients[i].Fetch[j].URL)
		}
	}
	for i := range s.Findings {
		cut(&s.Findings[i].What)
		cut(&s.Findings[i].Evidence)
	}
	return ch
}

func trimClients(s *Summary, n int) bool {
	if len(s.Clients) > n {
		s.Clients = s.Clients[:n]
		return true
	}
	return false
}
