package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	profileExitUsage       = 2
	profileExitUnreachable = 3
	profileExitAuth        = 4
	profileExitBusy        = 5

	profileDefaultSeconds = 10
	profileDefaultTop     = 10
	profileMaxSeconds     = 30
	profileMaxTop         = 50
	profileClientGrace    = 2 * time.Second
	profileReadCap        = 32 << 20
)

type profileExitError struct {
	code int
	msg  string
}

func (e *profileExitError) Error() string    { return e.msg }
func (e *profileExitError) SSGExitCode() int { return e.code }

type profileRoute struct {
	Route    string           `json:"route"`
	Count    int64            `json:"count"`
	TotalMs  float64          `json:"total_ms"`
	P95Ms    float64          `json:"p95_ms"`
	MaxMs    float64          `json:"max_ms"`
	Bytes    int64            `json:"bytes"`
	ByCaller map[string]int64 `json:"by_caller,omitempty"`
}

type profileGoHot struct {
	Fn       string  `json:"fn"`
	File     string  `json:"file"`
	SelfPct  float64 `json:"self_pct"`
	TotalPct float64 `json:"total_pct"`
}

type profileClientTop struct {
	Type    string  `json:"type"`
	Name    string  `json:"name"`
	Count   int64   `json:"count"`
	TotalMs float64 `json:"total_ms"`
}

type profileClientFetch struct {
	URL     string  `json:"url"`
	Count   int64   `json:"count"`
	TotalMs float64 `json:"total_ms"`
	Bytes   int64   `json:"bytes"`
}

type profileClient struct {
	ClientID   string               `json:"client_id"`
	UA         string               `json:"ua"`
	Caps       map[string]bool      `json:"caps,omitempty"`
	LagTotalMs float64              `json:"lag_total_ms"`
	LagMaxMs   float64              `json:"lag_max_ms"`
	LongTasks  int64                `json:"long_tasks"`
	Top        []profileClientTop   `json:"top,omitempty"`
	Fetch      []profileClientFetch `json:"fetch,omitempty"`
}

type profileFinding struct {
	Kind     string `json:"kind"`
	What     string `json:"what"`
	Evidence string `json:"evidence"`
	Subject  string `json:"subject,omitempty"`
}

func profileFindingKey(f profileFinding) string {
	if f.Subject != "" {
		return f.Kind + "\x00s\x00" + f.Subject
	}
	return f.Kind + "\x00w\x00" + f.What
}

type profileSummary struct {
	V         int    `json:"v"`
	ID        string `json:"id"`
	StartedMs int64  `json:"started_ms"`
	Seconds   int    `json:"seconds"`
	TracePath string `json:"trace_path"`
	OpenWith  string `json:"open_with"`
	Caps      struct {
		GoCPU   bool `json:"go_cpu"`
		Clients int  `json:"clients"`
	} `json:"caps"`
	Routes      []profileRoute   `json:"routes"`
	BytesRoutes []profileRoute   `json:"routes_by_bytes,omitempty"`
	GoHot       []profileGoHot   `json:"go_hot"`
	Clients     []profileClient  `json:"clients"`
	Findings    []profileFinding `json:"findings"`
	Truncated   []string         `json:"truncated"`
	Notes       []string         `json:"notes,omitempty"`
}

type profileRoutesDoc struct {
	SinceMs int64          `json:"since_ms"`
	Routes  []profileRoute `json:"routes"`
}

type profileListDoc struct {
	Captures []profileSummary `json:"captures"`
}

func profileNewRequest(method, path string, body any) (*http.Request, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, &profileExitError{1, "encode request: " + err.Error()}
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, dashMakeURL("")+path, rdr)
	if err != nil {
		return nil, &profileExitError{1, err.Error()}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	evalSetOwnerAuth(req)
	return req, nil
}

func profileTransportError(err error, capture bool) error {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		if capture {
			return &profileExitError{1, "capture timed out (the serve did not answer in time)"}
		}
		return &profileExitError{1, "serve did not answer in time"}
	}
	return &profileExitError{profileExitUnreachable, "ssg serve is not reachable (start it with `ssg serve`)"}
}

func profileStatusError(status int, raw []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	detail := e.Error
	if detail == "" {
		detail = http.StatusText(status)
	}
	msg := fmt.Sprintf("serve answered HTTP %d: %s", status, detail)
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &profileExitError{profileExitAuth, msg}
	case http.StatusConflict:
		return &profileExitError{profileExitBusy, "a capture is already running (" + msg + ")"}
	case http.StatusBadRequest:
		return &profileExitError{profileExitUsage, msg}
	}
	return &profileExitError{1, msg}
}

func profileCall(method, path string, body any, timeout time.Duration) ([]byte, error) {
	req, err := profileNewRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, profileTransportError(err, method == http.MethodPost)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, profileReadCap))
	if err != nil {
		return nil, &profileExitError{profileExitUnreachable, "read response: " + err.Error()}
	}
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return raw, nil
	}
	return nil, profileStatusError(resp.StatusCode, raw)
}

func profileCheckBounds(seconds, top int) error {
	if seconds < 1 || seconds > profileMaxSeconds {
		return &profileExitError{profileExitUsage, fmt.Sprintf("seconds must be 1..%d", profileMaxSeconds)}
	}
	if top < 1 || top > profileMaxTop {
		return &profileExitError{profileExitUsage, fmt.Sprintf("top must be 1..%d", profileMaxTop)}
	}
	return nil
}

func profileCapture(seconds, top int) ([]byte, error) {
	if err := profileCheckBounds(seconds, top); err != nil {
		return nil, err
	}
	timeout := time.Duration(seconds)*time.Second + profileClientGrace + 5*time.Second
	return profileCall(http.MethodPost, "/api/debug/profile",
		map[string]int{"seconds": seconds, "top": top}, timeout)
}

func profileFetchList() (*profileListDoc, error) {
	raw, err := profileCall(http.MethodGet, "/api/debug/profile", nil, 15*time.Second)
	if err != nil {
		return nil, err
	}
	var doc profileListDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, &profileExitError{1, "parse list response: " + err.Error()}
	}
	return &doc, nil
}

func newDebugProfileCmd() *cobra.Command {
	var (
		seconds = profileDefaultSeconds
		top     = profileDefaultTop
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Capture a bounded profile of the running ssg serve and print a summary",
		Long: `ssg debug profile — capture a bounded profile of the running ssg serve.

The serve records Go CPU, per-route timing and, for each open dashboard tab,
browser timing for --seconds seconds. The command prints a short summary and
the path of the trace file. To open the trace, drag the file into
https://profiler.firefox.com. The file stays on this machine.

Exit codes: 0 ok, 2 usage, 3 serve not reachable, 4 auth refused,
5 a capture is already running.`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return &profileExitError{profileExitUsage, "unknown argument " + args[0] + " (use list, routes or compare)"}
			}
			return nil
		},
		RunE: func(c *cobra.Command, _ []string) error {
			raw, err := profileCapture(seconds, top)
			if err != nil {
				return err
			}
			return profilePrintSummary(c.OutOrStdout(), raw, jsonOut)
		},
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &profileExitError{profileExitUsage, err.Error()}
	})
	f := cmd.Flags()
	f.IntVar(&seconds, "seconds", profileDefaultSeconds, "capture length in seconds (1..30)")
	f.IntVar(&top, "top", profileDefaultTop, "entries per section (1..50)")
	f.BoolVar(&jsonOut, "json", false, "print the raw Summary JSON")
	cmd.AddCommand(newDebugProfileListCmd(), newDebugProfileRoutesCmd(), newDebugProfileCompareCmd())
	return cmd
}

func profileNoArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return &profileExitError{profileExitUsage, "unexpected argument " + args[0]}
	}
	return nil
}

func newDebugProfileListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the newest stored captures",
		Args:  profileNoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			raw, err := profileCall(http.MethodGet, "/api/debug/profile", nil, 15*time.Second)
			if err != nil {
				return err
			}
			out := c.OutOrStdout()
			if jsonOut {
				_, _ = fmt.Fprintln(out, strings.TrimSpace(string(raw)))
				return nil
			}
			var doc profileListDoc
			if err := json.Unmarshal(raw, &doc); err != nil {
				return &profileExitError{1, "parse list response: " + err.Error()}
			}
			if len(doc.Captures) == 0 {
				_, _ = fmt.Fprintln(out, "no captures")
				return nil
			}
			for _, s := range doc.Captures {
				_, _ = fmt.Fprintf(out, "%s  %s  %ds  routes=%d findings=%d  %s\n", s.ID,
					time.UnixMilli(s.StartedMs).UTC().Format("2006-01-02T15:04:05Z"),
					s.Seconds, len(s.Routes), len(s.Findings), s.TracePath)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the raw JSON")
	return cmd
}

func newDebugProfileRoutesCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "routes",
		Short: "Show the always-on per-route counters of the serve",
		Args:  profileNoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			raw, err := profileCall(http.MethodGet, "/api/debug/perf/routes", nil, 15*time.Second)
			if err != nil {
				return err
			}
			out := c.OutOrStdout()
			if jsonOut {
				_, _ = fmt.Fprintln(out, strings.TrimSpace(string(raw)))
				return nil
			}
			var doc profileRoutesDoc
			if err := json.Unmarshal(raw, &doc); err != nil {
				return &profileExitError{1, "parse routes response: " + err.Error()}
			}
			_, _ = fmt.Fprintf(out, "since %s\n", time.UnixMilli(doc.SinceMs).UTC().Format("2006-01-02T15:04:05Z"))
			profilePrintRoutes(out, doc.Routes, 0)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the raw JSON")
	return cmd
}

func newDebugProfileCompareCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "compare <A> <B>",
		Short: "Compare two captures (ids or summary file paths)",
		Long: `Compare two captures. A and B are capture ids or paths of summary files.
A path must name a regular summary file of 4 MiB or less. When both are
paths, the command reads the files and does not call the serve.
The output shows the change per route, per Go function and per client user
agent, and the findings that exist on one side only.`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return &profileExitError{profileExitUsage, "compare needs exactly two arguments: <A> <B>"}
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			cmp, err := profileCompareRefs(args[0], args[1], true)
			if err != nil {
				return err
			}
			out := c.OutOrStdout()
			if jsonOut {
				b, _ := json.MarshalIndent(cmp, "", "  ")
				_, _ = fmt.Fprintln(out, string(b))
				return nil
			}
			profilePrintCompare(out, cmp)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the compare JSON")
	return cmd
}

func profilePrintSummary(out io.Writer, raw []byte, jsonOut bool) error {
	if jsonOut {
		_, _ = fmt.Fprintln(out, strings.TrimSpace(string(raw)))
		return nil
	}
	var s profileSummary
	if err := json.Unmarshal(raw, &s); err != nil {
		return &profileExitError{1, "parse summary: " + err.Error()}
	}
	_, _ = fmt.Fprintf(out, "capture %s  %ds  go_cpu=%t clients=%d\n", s.ID, s.Seconds, s.Caps.GoCPU, s.Caps.Clients)
	_, _ = fmt.Fprintf(out, "trace: %s\n%s\n", s.TracePath, s.OpenWith)
	if len(s.Routes) > 0 {
		_, _ = fmt.Fprintln(out, "\nroutes:")
		profilePrintRoutes(out, s.Routes, 0)
	}
	if len(s.BytesRoutes) > 0 {
		_, _ = fmt.Fprintln(out, "\nroutes by bytes (not in the list above):")
		profilePrintRoutes(out, s.BytesRoutes, 0)
	}
	profilePrintGoHot(out, s.GoHot)
	for _, c := range s.Clients {
		profilePrintClient(out, c)
	}
	profilePrintFindings(out, s.Findings)
	for _, t := range s.Truncated {
		_, _ = fmt.Fprintf(out, "truncated: %s\n", t)
	}
	for _, n := range s.Notes {
		_, _ = fmt.Fprintf(out, "note: %s\n", n)
	}
	return nil
}

func profilePrintFindings(out io.Writer, findings []profileFinding) {
	if len(findings) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, "\nfindings:")
	for _, f := range findings {
		_, _ = fmt.Fprintf(out, "  [%s] %s (%s)\n", f.Kind, f.What, f.Evidence)
	}
}

func profilePrintGoHot(out io.Writer, hot []profileGoHot) {
	if len(hot) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, "\ngo hot functions:")
	for _, g := range hot {
		_, _ = fmt.Fprintf(out, "  %5.1f%% self %5.1f%% total  %s  %s\n", g.SelfPct, g.TotalPct, g.Fn, g.File)
	}
}

func profilePrintClient(out io.Writer, c profileClient) {
	_, _ = fmt.Fprintf(out, "\nclient %s  lag_total=%.0fms lag_max=%.0fms long_tasks=%d\n",
		c.ClientID, c.LagTotalMs, c.LagMaxMs, c.LongTasks)
	for _, t := range c.Top {
		_, _ = fmt.Fprintf(out, "  %-14s %6d x %9.1f ms  %s\n", t.Type, t.Count, t.TotalMs, t.Name)
	}
	for _, fe := range c.Fetch {
		_, _ = fmt.Fprintf(out, "  fetch %6d x %9.1f ms %9d B  %s\n", fe.Count, fe.TotalMs, fe.Bytes, fe.URL)
	}
}

func profilePrintRoutes(out io.Writer, routes []profileRoute, limit int) {
	_, _ = fmt.Fprintf(out, "  %8s %11s %9s %9s %11s  %s\n", "count", "total_ms", "p95_ms", "max_ms", "bytes", "route")
	for i, r := range routes {
		if limit > 0 && i >= limit {
			break
		}
		_, _ = fmt.Fprintf(out, "  %8d %11.1f %9.1f %9.1f %11d  %s\n", r.Count, r.TotalMs, r.P95Ms, r.MaxMs, r.Bytes, r.Route+profileTopCaller(r))
	}
}

func profileTopCaller(r profileRoute) string {
	var best string
	var n, total int64
	for k, v := range r.ByCaller {
		total += v
		if v > n || (v == n && k < best) {
			best, n = k, v
		}
	}
	if total == 0 {
		return ""
	}
	return fmt.Sprintf("  [%s %d%%]", best, n*100/total)
}

type profileRouteStat struct {
	Count   int64   `json:"count"`
	TotalMs float64 `json:"total_ms"`
	P95Ms   float64 `json:"p95_ms"`
	Bytes   int64   `json:"bytes"`
}

type profileRouteDelta struct {
	Route string           `json:"route"`
	Only  string           `json:"only,omitempty"`
	A     profileRouteStat `json:"a"`
	B     profileRouteStat `json:"b"`
	Delta profileRouteStat `json:"delta"`
}

type profileGoHotDelta struct {
	Fn         string  `json:"fn"`
	Only       string  `json:"only,omitempty"`
	ASelfPct   float64 `json:"a_self_pct"`
	BSelfPct   float64 `json:"b_self_pct"`
	DeltaSelfP float64 `json:"delta_self_pct"`
}

type profileLagStat struct {
	LagTotalMs float64 `json:"lag_total_ms"`
	LagMaxMs   float64 `json:"lag_max_ms"`
	LongTasks  int64   `json:"long_tasks"`
	Clients    int     `json:"clients"`
}

type profileClientDelta struct {
	UA    string         `json:"ua"`
	Only  string         `json:"only,omitempty"`
	A     profileLagStat `json:"a"`
	B     profileLagStat `json:"b"`
	Delta profileLagStat `json:"delta"`
}

type profileCompareDoc struct {
	A       string               `json:"a"`
	B       string               `json:"b"`
	Routes  []profileRouteDelta  `json:"routes"`
	GoHot   []profileGoHotDelta  `json:"go_hot"`
	Clients []profileClientDelta `json:"clients"`
	OnlyInA []profileFinding     `json:"findings_only_in_a"`
	OnlyInB []profileFinding     `json:"findings_only_in_b"`
}

func profileRouteStatOf(r profileRoute) profileRouteStat {
	return profileRouteStat{Count: r.Count, TotalMs: r.TotalMs, P95Ms: r.P95Ms, Bytes: r.Bytes}
}

func profileOnlySide(inA, inB bool) string {
	if inA && !inB {
		return "a"
	}
	if inB && !inA {
		return "b"
	}
	return ""
}

func profileCompareRoutes(a, b []profileRoute) []profileRouteDelta {
	out := make([]profileRouteDelta, 0, len(a)+len(b))
	ar := map[string]profileRoute{}
	br := map[string]profileRoute{}
	keys := map[string]bool{}
	for _, r := range a {
		ar[r.Route] = r
		keys[r.Route] = true
	}
	for _, r := range b {
		br[r.Route] = r
		keys[r.Route] = true
	}
	for k := range keys {
		x, inA := ar[k]
		y, inB := br[k]
		d := profileRouteDelta{Route: k, A: profileRouteStatOf(x), B: profileRouteStatOf(y)}
		d.Delta = profileRouteStat{Count: y.Count - x.Count, TotalMs: y.TotalMs - x.TotalMs,
			P95Ms: y.P95Ms - x.P95Ms, Bytes: y.Bytes - x.Bytes}
		d.Only = profileOnlySide(inA, inB)
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := absF(out[i].Delta.TotalMs), absF(out[j].Delta.TotalMs)
		if di != dj {
			return di > dj
		}
		return out[i].Route < out[j].Route
	})
	return out
}

func profileCompareGoHot(a, b []profileGoHot) []profileGoHotDelta {
	out := make([]profileGoHotDelta, 0, len(a)+len(b))
	ag := map[string]float64{}
	bg := map[string]float64{}
	gkeys := map[string]bool{}
	for _, g := range a {
		ag[g.Fn] = g.SelfPct
		gkeys[g.Fn] = true
	}
	for _, g := range b {
		bg[g.Fn] = g.SelfPct
		gkeys[g.Fn] = true
	}
	for k := range gkeys {
		x, inA := ag[k]
		y, inB := bg[k]
		out = append(out, profileGoHotDelta{Fn: k, ASelfPct: x, BSelfPct: y, DeltaSelfP: y - x,
			Only: profileOnlySide(inA, inB)})
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := absF(out[i].DeltaSelfP), absF(out[j].DeltaSelfP)
		if di != dj {
			return di > dj
		}
		return out[i].Fn < out[j].Fn
	})
	return out
}

func profileCompareClients(a, b []profileClient) []profileClientDelta {
	out := make([]profileClientDelta, 0, len(a)+len(b))
	al, bl := profileLagByUA(a), profileLagByUA(b)
	ukeys := map[string]bool{}
	for k := range al {
		ukeys[k] = true
	}
	for k := range bl {
		ukeys[k] = true
	}
	for k := range ukeys {
		x, inA := al[k]
		y, inB := bl[k]
		out = append(out, profileClientDelta{UA: k, A: x, B: y, Only: profileOnlySide(inA, inB),
			Delta: profileLagStat{LagTotalMs: y.LagTotalMs - x.LagTotalMs, LagMaxMs: y.LagMaxMs - x.LagMaxMs,
				LongTasks: y.LongTasks - x.LongTasks, Clients: y.Clients - x.Clients}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UA < out[j].UA })
	return out
}

func profileFindingsMissingFrom(src, other []profileFinding) []profileFinding {
	seen := map[string]bool{}
	for _, f := range other {
		seen[profileFindingKey(f)] = true
	}
	out := []profileFinding{}
	for _, f := range src {
		k := profileFindingKey(f)
		if !seen[k] {
			seen[k] = true
			out = append(out, f)
		}
	}
	return out
}

func profileCompareSummaries(a, b *profileSummary) *profileCompareDoc {
	return &profileCompareDoc{A: a.ID, B: b.ID,
		Routes:  profileCompareRoutes(a.Routes, b.Routes),
		GoHot:   profileCompareGoHot(a.GoHot, b.GoHot),
		Clients: profileCompareClients(a.Clients, b.Clients),
		OnlyInA: profileFindingsMissingFrom(a.Findings, b.Findings),
		OnlyInB: profileFindingsMissingFrom(b.Findings, a.Findings)}
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func profileLagByUA(cs []profileClient) map[string]profileLagStat {
	m := map[string]profileLagStat{}
	for _, c := range cs {
		s := m[c.UA]
		s.LagTotalMs += c.LagTotalMs
		if c.LagMaxMs > s.LagMaxMs {
			s.LagMaxMs = c.LagMaxMs
		}
		s.LongTasks += c.LongTasks
		s.Clients++
		m[c.UA] = s
	}
	return m
}

var profileIDPattern = lazyRe(`^p-\d{8}T\d{6}-[0-9a-f]{6}$`)

const profileSummaryFileCap = 4 << 20

func profileNotSummary(ref string) error {
	return &profileExitError{profileExitUsage, "not a summary file: " + ref}
}

func profileReadSummaryFile(ref string) (*profileSummary, error) {
	raw, ok := profileReadRegular(ref)
	if !ok {
		return nil, profileNotSummary(ref)
	}
	var s profileSummary
	if json.Unmarshal(raw, &s) != nil || s.V != 1 || !profileIDPattern().MatchString(s.ID) {
		return nil, profileNotSummary(ref)
	}
	return &s, nil
}

func profileReadRegular(ref string) ([]byte, bool) {
	if st, err := os.Stat(ref); err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	f, err := profileOpenSummary(ref)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > profileSummaryFileCap {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, profileSummaryFileCap+1))
	if err != nil || len(raw) > profileSummaryFileCap {
		return nil, false
	}
	return raw, true
}

func profileLoadSummary(ref string, allowPaths bool, list **profileListDoc) (*profileSummary, error) {
	if !profileIDPattern().MatchString(ref) {
		if allowPaths {
			return profileReadSummaryFile(ref)
		}
		return nil, &profileExitError{profileExitUsage, "capture id expected (form p-YYYYMMDDThhmmss-xxxxxx): " + ref}
	}
	if *list == nil {
		l, err := profileFetchList()
		if err != nil {
			return nil, err
		}
		*list = l
	}
	for i := range (*list).Captures {
		if (*list).Captures[i].ID == ref {
			return &(*list).Captures[i], nil
		}
	}
	return nil, &profileExitError{profileExitUsage, "unknown capture id " + ref + " (see: ssg debug profile list)"}
}

func profileCompareRefs(refA, refB string, allowPaths bool) (*profileCompareDoc, error) {
	var list *profileListDoc
	if !allowPaths {
		for _, ref := range []string{refA, refB} {
			if !profileIDPattern().MatchString(ref) {
				return nil, &profileExitError{profileExitUsage, "capture id expected (form p-YYYYMMDDThhmmss-xxxxxx): " + ref}
			}
		}
	}
	a, err := profileLoadSummary(refA, allowPaths, &list)
	if err != nil {
		return nil, err
	}
	b, err := profileLoadSummary(refB, allowPaths, &list)
	if err != nil {
		return nil, err
	}
	return profileCompareSummaries(a, b), nil
}

func profileOnlyNote(only string) string {
	if only == "" {
		return ""
	}
	return "  (only in " + strings.ToUpper(only) + ")"
}

func profilePrintCompareRoutes(out io.Writer, routes []profileRouteDelta) {
	if len(routes) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out, "\nroutes:\n  %8s %11s %9s %11s  %s\n", "d_count", "d_total_ms", "d_p95_ms", "d_bytes", "route")
	for _, r := range routes {
		_, _ = fmt.Fprintf(out, "  %+8d %+11.1f %+9.1f %+11d  %s%s\n",
			r.Delta.Count, r.Delta.TotalMs, r.Delta.P95Ms, r.Delta.Bytes, r.Route, profileOnlyNote(r.Only))
	}
}

func profilePrintCompareGoHot(out io.Writer, hot []profileGoHotDelta) {
	if len(hot) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, "\ngo hot functions (self %):")
	for _, g := range hot {
		_, _ = fmt.Fprintf(out, "  %+6.1f  (%.1f -> %.1f)  %s%s\n", g.DeltaSelfP, g.ASelfPct, g.BSelfPct, g.Fn, profileOnlyNote(g.Only))
	}
}

func profilePrintCompareClients(out io.Writer, clients []profileClientDelta) {
	if len(clients) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, "\nclient lag by user agent:")
	for _, cl := range clients {
		_, _ = fmt.Fprintf(out, "  clients %d -> %d  d_lag_total=%+.0fms d_lag_max=%+.0fms d_long_tasks=%+d  %s%s\n",
			cl.A.Clients, cl.B.Clients, cl.Delta.LagTotalMs, cl.Delta.LagMaxMs, cl.Delta.LongTasks, cl.UA, profileOnlyNote(cl.Only))
	}
}

func profilePrintCompare(out io.Writer, c *profileCompareDoc) {
	_, _ = fmt.Fprintf(out, "compare A=%s B=%s (delta = B - A)\n", c.A, c.B)
	profilePrintCompareRoutes(out, c.Routes)
	profilePrintCompareGoHot(out, c.GoHot)
	profilePrintCompareClients(out, c.Clients)
	for _, f := range c.OnlyInA {
		_, _ = fmt.Fprintf(out, "finding only in A: [%s] %s (%s)\n", f.Kind, f.What, f.Evidence)
	}
	for _, f := range c.OnlyInB {
		_, _ = fmt.Fprintf(out, "finding only in B: [%s] %s (%s)\n", f.Kind, f.What, f.Evidence)
	}
}

func mcpProfileTools() []mcpToolDef {
	return []mcpToolDef{
		{
			Name: "ssg_profile",
			Description: "Capture a bounded profile of the running ssg serve and return the Summary JSON " +
				"(routes, routes_by_bytes, Go hot functions, browser lag, findings, notes, trace file path). " +
				"routes is sorted by total time and routes_by_bytes adds up to 3 large routes that routes does not show. " +
				"findings keeps one finding of each kind present (poll, hot-route, big-payload, main-thread, go-cpu) first, unless the size trim must cut more. " +
				"notes tells what to do when no browser client joined. " +
				"The call blocks for the capture time. A human opens the trace file in https://profiler.firefox.com.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": profileMaxSeconds,
						"default": profileDefaultSeconds, "description": "Capture length in seconds (1..30)."},
					"top": map[string]any{"type": "integer", "minimum": 1, "maximum": profileMaxTop,
						"default": profileDefaultTop, "description": "Entries per section (1..50)."},
				},
				"required": []string{},
			},
		},
		{
			Name: "ssg_profile_compare",
			Description: "Compare two profile captures and return the compare JSON " +
				"(delta per route, Go function and client; findings on one side only). " +
				"Each capture keeps one finding of each kind present first, so a kind can show on one side only. " +
				"Each of a and b is a capture id (form p-YYYYMMDDThhmmss-xxxxxx). File paths are not accepted.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"a": map[string]any{"type": "string", "pattern": `^p-\d{8}T\d{6}-[0-9a-f]{6}$`, "description": "Capture id (baseline)."},
					"b": map[string]any{"type": "string", "pattern": `^p-\d{8}T\d{6}-[0-9a-f]{6}$`, "description": "Capture id (candidate)."},
				},
				"required": []string{"a", "b"},
			},
		},
	}
}

func mcpHandleProfile(args json.RawMessage) mcpToolResult {
	a := struct {
		Seconds *int `json:"seconds"`
		Top     *int `json:"top"`
	}{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return mcpErrorResult("ssg_profile: invalid arguments: " + err.Error())
		}
	}
	seconds, top := profileDefaultSeconds, profileDefaultTop
	if a.Seconds != nil {
		seconds = *a.Seconds
	}
	if a.Top != nil {
		top = *a.Top
	}
	raw, err := profileCapture(seconds, top)
	if err != nil {
		return mcpErrorResult("ssg_profile: " + err.Error())
	}
	return mcpTextResult(strings.TrimSpace(string(raw)), false)
}

func mcpHandleProfileCompare(args json.RawMessage) mcpToolResult {
	var a struct {
		A string `json:"a"`
		B string `json:"b"`
	}
	if err := json.Unmarshal(args, &a); err != nil || a.A == "" || a.B == "" {
		return mcpErrorResult("ssg_profile_compare: arguments a and b are required")
	}
	doc, err := profileCompareRefs(a.A, a.B, false)
	if err != nil {
		return mcpErrorResult("ssg_profile_compare: " + err.Error())
	}
	b, _ := json.Marshal(doc)
	return mcpTextResult(string(b), false)
}
