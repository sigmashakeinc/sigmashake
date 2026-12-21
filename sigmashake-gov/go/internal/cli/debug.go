package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

const (
	debugInsightsMaxFiles        = 50
	debugInsightsMaxLines        = 50000
	debugInsightsInputSummaryMax = 200
	debugSocketTimeout           = 3 * time.Second
	debugMaxResponseBytes        = 2 * 1024 * 1024
)

var debugMakeWatchCtx = func() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

func newDebugCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "debug",
		Short: "AI-native realtime debugger (snapshot/rca/watch/follow/analyze-sessions/capture/profile)",
		Long: `ssg debug — AI-native realtime debugger

All daemon-backed subcommands connect to the eval daemon over its Unix socket
using one command shape: {"__cmd":"debug","uri",...}. Requires the eval daemon
to be running (SSG_DEBUG_ENABLED=1 for frame emission). Start with: ssg daemon

URI examples:
  ssg://daemon/state            Daemon runtime snapshot
  ssg://daemon/metrics          Latency + counters
  ssg://audit/recent?limit=20   Last N audit rows
  ssg://frames/recent?limit=64  Newest frames across all traces
  ssg://frames/<trace_id>       All debug frames for one eval
  ssg://rules/list              All loaded rules (filter with ?filter=)
  ssg://rca/current             Latest RCA pack

ssg debug profile does not use the daemon socket. It profiles the running
ssg serve over HTTP (see: ssg debug profile --help).`,
	}
	cmd.AddCommand(
		newDebugSnapshotCmd(),
		newDebugRcaCmd(),
		newDebugWatchCmd(),
		newDebugFollowCmd(),
		newDebugAnalyzeSessionsCmd(),
		newDebugCaptureCmd(),
		newDebugProfileCmd(),
	)
	return cmd
}

type debugRequestSpec struct {
	URI   string
	Since string
	Lens  string
	Limit *int
}

func debugRequest(req debugRequestSpec) (map[string]any, error) {
	debugWarnFramesIfDisabled(req.URI)
	sock := config.ResolveDaemonSocket()
	conn, err := serveDialDaemon(sock, debugSocketTimeout)
	if err != nil {
		if why := dialUnclearReason(sock, err); why != "" {
			return nil, fmt.Errorf("daemon socket at %s is not reachable and not shown to be the daemon of this user (%s). Do not start a second daemon; run: ssg daemon --status", sock, why)
		}
		return nil, fmt.Errorf("daemon socket not found at %s. Start with: ssg daemon", sock)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(debugSocketTimeout))

	payload, err := json.Marshal(debugRequestBody(req))
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return nil, err
	}

	buf, err := debugReadResponseLine(conn)
	if err != nil {
		return nil, err
	}

	var env map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(buf))), &env); err != nil {
		return nil, fmt.Errorf("failed to parse daemon response: %v", err)
	}
	return env, nil
}

func debugRequestBody(req debugRequestSpec) map[string]any {
	body := map[string]any{"__cmd": "debug", "uri": req.URI}
	if req.Since != "" {
		body["since"] = req.Since
	}
	if req.Lens != "" {
		body["lens"] = req.Lens
	}
	if req.Limit != nil {
		body["limit"] = *req.Limit
	}
	return body
}

func debugReadResponseLine(r io.Reader) ([]byte, error) {
	reader := bufio.NewReaderSize(r, 64*1024)
	var buf []byte
	for {
		b, err := reader.ReadByte()
		if err != nil {
			if len(buf) == 0 {
				return nil, fmt.Errorf("daemon request timed out after %d ms", debugSocketTimeout.Milliseconds())
			}
			break
		}
		if b == '\n' {
			break
		}
		buf = append(buf, b)
		if len(buf) > debugMaxResponseBytes {
			return nil, fmt.Errorf("daemon response exceeded 2 MB cap")
		}
	}
	return buf, nil
}

func debugEmitError(msg string) {
	b, _ := json.Marshal(map[string]string{"error": msg})
	fmt.Println(string(b))
}

func debugMarshalIndent(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return string(b)
}

func debugWarnFramesIfDisabled(uri string) {
	if !strings.HasPrefix(uri, "ssg://frames/") {
		return
	}
	if os.Getenv("SSG_DEBUG_ENABLED") == "1" {
		return
	}
	fmt.Fprintln(os.Stderr, "ssg debug: SSG_DEBUG_ENABLED is not set to 1 in this shell — "+
		"if the daemon was also started without it, frame queries return empty. "+
		"Restart with: SSG_DEBUG_ENABLED=1 ssg daemon")
}

func newDebugSnapshotCmd() *cobra.Command {
	var (
		since string
		lens  string
		limit int
	)
	cmd := &cobra.Command{
		Use:   "snapshot <ssg://...>",
		Short: "Fetch a single URI snapshot (ssg://<source>/<path>)",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			if len(args) == 0 || args[0] == "" {
				fmt.Fprintln(os.Stderr, "ssg debug snapshot: missing URI.\n"+
					"Usage: ssg debug snapshot <ssg://...> [--since=<hash>] [--lens=<name>] [--limit=N]")
				osExit(1)
			}
			req := debugRequestSpec{URI: args[0]}
			if since != "" {
				req.Since = since
			}
			if lens != "" {
				req.Lens = lens
			}
			if cmd.Flags().Changed("limit") {
				l := limit
				req.Limit = &l
			}
			result, err := debugRequest(req)
			if err != nil {
				debugEmitError(err.Error())
				osExit(1)
			}
			fmt.Println(debugMarshalIndent(result))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&since, "since", "", "return {unchanged:true} if hash matches")
	f.StringVar(&lens, "lens", "", "override default lens")
	f.IntVar(&limit, "limit", 0, "cap collection responses")
	return cmd
}

func newDebugRcaCmd() *cobra.Command {
	var (
		current  bool
		trace    string
		markdown bool
	)
	cmd := &cobra.Command{
		Use:   "rca [ssg://...]",
		Short: "Fetch the current (or specific) RCA pack",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			uri := "ssg://rca/current"
			if len(args) > 0 && strings.HasPrefix(args[0], "ssg://") {
				uri = args[0]
			} else if trace != "" {
				uri = "ssg://rca/" + trace
			}

			env, err := debugRequest(debugRequestSpec{URI: uri})
			if err != nil {
				debugEmitError(err.Error())
				osExit(1)
			}
			if markdown {
				pack := debugExtractRcaPack(env)
				fmt.Println(debugRenderRcaMarkdown(pack))
				return nil
			}
			fmt.Println(debugMarshalIndent(env))
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&current, "current", false, "shorthand for ssg://rca/current (default when no trace/uri)")
	f.StringVar(&trace, "trace", "", "fetch RCA pack for a specific trace")
	f.BoolVar(&markdown, "markdown", false, "render as markdown instead of JSON")
	return cmd
}

func debugExtractRcaPack(env map[string]any) map[string]any {
	if env == nil {
		return nil
	}
	data, ok := env["data"].(map[string]any)
	if !ok {
		return nil
	}
	pack, ok := data["pack"].(map[string]any)
	if !ok {
		return nil
	}
	return pack
}

func debugRenderRcaMarkdown(pack map[string]any) string {
	if pack == nil {
		return strings.Join([]string{
			"# RCA — no pack",
			"",
			"No RCA pack is available. Ensure the daemon is running with",
			"SSG_DEBUG_ENABLED=1 and at least one eval has completed.",
		}, "\n")
	}
	var lines []string
	severity := debugStr(pack["severity"])
	summary := debugStr(pack["summary"])
	lines = append(lines, "# RCA — "+strings.ToUpper(severity))
	lines = append(lines, "")
	lines = append(lines, "**Summary.** "+summary)
	if tid := debugStr(pack["trace_id"]); tid != "" {
		lines = append(lines, "**Trace.** `"+tid+"`")
	}
	lines = append(lines, "")

	lines = append(lines, debugRcaHypothesisLines(pack)...)
	lines = append(lines, debugRcaActionLines(pack)...)
	lines = append(lines, debugRcaSnapshotLines(pack)...)
	return strings.Join(lines, "\n")
}

func debugRcaHypothesisLines(pack map[string]any) []string {
	hyps, ok := pack["hypothesis"].([]any)
	if !ok || len(hyps) == 0 {
		return nil
	}
	lines := []string{"## Hypotheses"}
	for _, h := range hyps {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		cause := debugStr(hm["cause"])
		conf := int(math.Round(debugFloat(hm["confidence"]) * 100))
		lines = append(lines, fmt.Sprintf("- **%s** (%d%% confidence)", cause, conf))
		if ev, ok := hm["evidence"].([]any); ok {
			for _, e := range ev {
				lines = append(lines, "  - "+debugStr(e))
			}
		}
	}
	return append(lines, "")
}

func debugRcaActionLines(pack map[string]any) []string {
	acts, ok := pack["suggested_next_actions"].([]any)
	if !ok || len(acts) == 0 {
		return nil
	}
	lines := []string{"## Next actions"}
	for _, a := range acts {
		lines = append(lines, "- `"+debugStr(a)+"`")
	}
	return append(lines, "")
}

func debugRcaSnapshotLines(pack map[string]any) []string {
	snaps, ok := pack["state_snapshot"].([]any)
	if !ok || len(snaps) == 0 {
		return nil
	}
	lines := []string{"## Deep-dive URIs"}
	for _, r := range snaps {
		rm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		lines = append(lines, "- `"+debugStr(rm["uri"])+"`")
	}
	return append(lines, "")
}

func debugStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func debugFloat(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

func newDebugWatchCmd() *cobra.Command {
	var (
		since    string
		interval int
		maxN     int
	)
	cmd := &cobra.Command{
		Use:   "watch <ssg://...>",
		Short: "Long-poll a URI; print one JSON envelope per hash change until Ctrl-C",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			return debugRunWatch(args, since, interval, maxN)
		},
	}
	f := cmd.Flags()
	f.StringVar(&since, "since", "", "start from a known hash")
	f.IntVar(&interval, "interval", 500, "poll interval ms (default 500, min 100)")
	f.IntVar(&maxN, "max", -1, "stop after N changes (-1=unlimited)")
	return cmd
}

func debugRunWatch(args []string, since string, interval, maxN int) error {
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "ssg debug watch: missing URI.\n"+
			"Usage: ssg debug watch <ssg://...> [--since=<hash>] [--interval=<ms>] [--max=<n>]")
		osExit(1)
	}
	uri := args[0]

	clamped := 500
	if interval >= 100 {
		clamped = interval
	}

	sinceHash := since
	emitted := 0

	ctx, stop := debugMakeWatchCtx()
	defer stop()

	for !debugCtxDone(ctx) {
		var printed bool
		sinceHash, printed = debugWatchPoll(uri, sinceHash)
		if printed {
			emitted++
			if maxN > 0 && emitted >= maxN {
				return nil
			}
		}

		if !debugSleepCtx(ctx, time.Duration(clamped)*time.Millisecond) {
			return nil
		}
	}
	return nil
}

func debugCtxDone(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

func debugEnvChange(env map[string]any) (string, bool) {
	unchanged, _ := env["unchanged"].(bool)
	hash, hashOK := env["snapshot_hash"].(string)
	return hash, !unchanged && hashOK
}

func debugWatchPoll(uri, sinceHash string) (string, bool) {
	env, err := debugRequest(debugRequestSpec{URI: uri, Since: sinceHash})
	if err != nil {
		debugEmitError(err.Error())
		return sinceHash, false
	}
	hash, changed := debugEnvChange(env)
	if !changed {
		return sinceHash, false
	}
	b, _ := json.Marshal(env)
	fmt.Println(string(b))
	return hash, true
}

func newDebugFollowCmd() *cobra.Command {
	var (
		tool     string
		trace    string
		rule     string
		interval int
	)
	cmd := &cobra.Command{
		Use:   "follow",
		Short: "Stream newly-emitted DebugFrames as JSONL",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			return debugRunFollow(args, tool, trace, rule, interval)
		},
	}
	f := cmd.Flags()
	f.StringVar(&tool, "tool", "", "filter by tool name")
	f.StringVar(&trace, "trace", "", "filter by trace id AND scope URI to ssg://frames/<id>")
	f.StringVar(&rule, "rule", "", "filter by rule_id field on each frame")
	f.IntVar(&interval, "interval", 250, "poll interval ms (default 250, min 100)")
	return cmd
}

func debugRunFollow(args []string, tool, trace, rule string, interval int) error {
	if len(args) > 0 {
		fmt.Fprintln(os.Stderr, "ssg debug follow: no positional args accepted.\n"+
			"Usage: ssg debug follow [--tool=<name>] [--trace=<id>] [--rule=<id>] [--interval=<ms>]")
		osExit(1)
	}

	clamped := 250
	if interval >= 100 {
		clamped = interval
	}

	uri := "ssg://frames/recent"
	if trace != "" {
		uri = "ssg://frames/" + trace
	}

	sinceHash := ""
	ctx, stop := debugMakeWatchCtx()
	defer stop()

	for !debugCtxDone(ctx) {
		sinceHash = debugFollowPoll(uri, sinceHash, tool, rule)

		if !debugSleepCtx(ctx, time.Duration(clamped)*time.Millisecond) {
			return nil
		}
	}
	return nil
}

func debugFollowPoll(uri, sinceHash, tool, rule string) string {
	env, err := debugRequest(debugRequestSpec{URI: uri, Since: sinceHash})
	if err != nil {
		debugEmitError(err.Error())
		return sinceHash
	}
	hash, changed := debugEnvChange(env)
	if !changed {
		return sinceHash
	}
	for _, f := range debugFramesFromEnv(env) {
		if tool != "" && debugStr(f["tool"]) != tool {
			continue
		}
		if rule != "" && debugStr(f["rule_id"]) != rule {
			continue
		}
		b, _ := json.Marshal(f)
		fmt.Println(string(b))
	}
	return hash
}

func debugFramesFromEnv(env map[string]any) []map[string]any {
	data, ok := env["data"].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := data["frames"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, f := range raw {
		if fm, ok := f.(map[string]any); ok {
			out = append(out, fm)
		}
	}
	return out
}

func debugSleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func newDebugAnalyzeSessionsCmd() *cobra.Command {
	var (
		last     string
		project  string
		jsonOut  bool
		writeOut bool
	)
	cmd := &cobra.Command{
		Use:   "analyze-sessions",
		Short: "Debugging-cost analysis of Claude Code conversation history",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			return debugRunAnalyzeSessions(last, project, jsonOut, writeOut)
		},
	}
	f := cmd.Flags()
	f.StringVar(&last, "last", "", "time window: Nd | Nh | ISO datetime (default: all history)")
	f.StringVar(&project, "project", "", "target project dir (default: cwd)")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&writeOut, "write", false, "save .md + .json report to .sigmashake/analysis/")
	return cmd
}

func debugRunAnalyzeSessions(last, project string, jsonOut, writeOut bool) error {
	t0 := time.Now()

	since := debugParseSince(last)
	projectPath := project
	if projectPath == "" {
		projectPath, _ = os.Getwd()
	}
	projectDir := debugResolveProjectDir(projectPath)
	if projectDir == "" {
		fmt.Fprintln(os.Stderr, "ssg debug analyze-sessions: could not resolve project directory")
		osExit(1)
	}

	fmt.Fprintf(os.Stderr, "[ssg] analyzing sessions in %s\n", projectDir)

	extraction := debugExtractSessions(projectDir, since)
	result := debugAnalyzePatterns(extraction.Sessions)

	output := debugAnalysisOutput(result, extraction, t0, projectDir)

	if jsonOut {
		fmt.Println(debugMarshalIndent(output))
		return nil
	}

	md := debugFormatMarkdown(result, projectPath)
	fmt.Println(md)

	if writeOut {
		return debugWriteAnalysis(projectPath, md, output)
	}
	return nil
}

func debugAnalysisOutput(result debugAnalysisResult, extraction debugExtraction, t0 time.Time, projectDir string) map[string]any {
	output := result.toMap()
	output["elapsedMs"] = time.Since(t0).Milliseconds()
	output["projectDir"] = projectDir
	output["filesRead"] = extraction.FilesRead
	if extraction.TimeRange != nil {
		output["timeRange"] = map[string]string{
			"start": extraction.TimeRange.Start,
			"end":   extraction.TimeRange.End,
		}
	} else {
		output["timeRange"] = nil
	}
	return output
}

func debugWriteAnalysis(projectPath, md string, output map[string]any) error {
	analysisDir := filepath.Join(projectPath, ".sigmashake", "analysis")
	if err := os.MkdirAll(analysisDir, 0o755); err != nil {
		return fmt.Errorf("debug analyze-sessions: %w", err)
	}
	dateStr := time.Now().UTC().Format("2006-01-02")
	mdPath := filepath.Join(analysisDir, "sessions-"+dateStr+".md")
	jsonPath := filepath.Join(analysisDir, "sessions-"+dateStr+".json")
	if err := os.WriteFile(mdPath, []byte(md), 0o644); err != nil {
		return fmt.Errorf("debug analyze-sessions: %w", err)
	}
	if err := os.WriteFile(jsonPath, []byte(debugMarshalIndent(output)), 0o644); err != nil {
		return fmt.Errorf("debug analyze-sessions: %w", err)
	}
	fmt.Fprintf(os.Stderr, "[ssg] written: %s\n", mdPath)
	fmt.Fprintf(os.Stderr, "[ssg] written: %s\n", jsonPath)
	return nil
}

var (
	debugReNd = lazyRe(`^\d+d$`)
	debugReNh = lazyRe(`^\d+h$`)
)

func debugParseSince(last string) time.Time {
	if last == "" {
		return time.Time{}
	}
	if debugReNd().MatchString(last) {
		days, _ := strconv.Atoi(strings.TrimSuffix(last, "d"))
		return time.Now().AddDate(0, 0, -days)
	}
	if debugReNh().MatchString(last) {
		hours, _ := strconv.Atoi(strings.TrimSuffix(last, "h"))
		return time.Now().Add(-time.Duration(hours) * time.Hour)
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, last); err == nil {
			return t
		}
	}
	return time.Time{}
}

type debugToolCall struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	InputSummary string `json:"inputSummary"`
	Capability   string `json:"capability"`
}

type debugToolResult struct {
	ToolUseID    string `json:"toolUseId"`
	IsError      bool   `json:"isError"`
	ErrorSnippet string `json:"errorSnippet,omitempty"`
}

type debugEntry struct {
	Type         string
	Timestamp    string
	SessionID    string
	GitBranch    string
	ToolCalls    []debugToolCall
	ToolResults  []debugToolResult
	HasText      bool
	TextLength   int
	InputTokens  int
	OutputTokens int
}

type debugSession struct {
	SessionID     string
	Entries       []debugEntry
	StartTime     string
	EndTime       string
	GitBranch     string
	ToolCallCount int
	ErrorCount    int
	InputTokens   int
	OutputTokens  int
}

type debugTimeRange struct {
	Start string
	End   string
}

type debugExtraction struct {
	Sessions     []debugSession
	ProjectPath  string
	TotalEntries int
	FilesRead    int
	LinesRead    int
	TimeRange    *debugTimeRange
}

func debugResolveProjectDir(projectPath string) string {
	if projectPath == "" {
		projectPath, _ = os.Getwd()
	}
	encoded := config.ClaudeProjectSlug(projectPath)
	claudeProjects := filepath.Join(debugClaudeDataDir(), "projects")
	return filepath.Join(claudeProjects, encoded)
}

func debugClaudeDataDir() string {
	return filepath.Join(debugUserHome(), ".claude")
}

func debugUserHome() string {
	if d := os.Getenv("HOME"); d != "" {
		return d
	}
	if d := os.Getenv("USERPROFILE"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return h
}

func debugSanitizePath(p string) string {
	norm := strings.ReplaceAll(p, "\\", "/")
	home := strings.ReplaceAll(debugUserHome(), "\\", "/")
	relative := norm
	if home != "" {
		a, b := norm, home
		if debugIsWindows() {
			a, b = strings.ToLower(a), strings.ToLower(b)
		}
		if strings.HasPrefix(a, b) {
			relative = "~" + norm[len(home):]
		}
	}
	parts := strings.Split(relative, "/")
	if len(parts) > 3 {
		parts = parts[len(parts)-3:]
	}
	return strings.Join(parts, "/")
}

func debugIsWindows() bool {
	return os.PathSeparator == '\\'
}

func debugTrunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func debugSanitizeToolInput(toolName string, input map[string]any) string {
	name := strings.ToLower(toolName)
	str := func(k string) string { return debugStr(input[k]) }

	switch name {
	case "bash", "shell", "terminal":
		return "command: " + debugTrunc(str("command"), debugInsightsInputSummaryMax)
	case "read", "write", "edit", "multiedit":
		return "file_path: " + debugSanitizePath(str("file_path"))
	case "grep", "glob":
		return debugSanitizeSearchInput(input)
	case "agent":
		return "description: " + debugTrunc(str("description"), 100)
	case "webfetch", "websearch":
		return debugSanitizeWebInput(input)
	}
	return debugSanitizeFallbackInput(input)
}

func debugSanitizeSearchInput(input map[string]any) string {
	pattern := debugTrunc(debugStr(input["pattern"]), 80)
	path := debugStr(input["path"])
	if path != "" {
		return "pattern: " + pattern + " in " + debugSanitizePath(path)
	}
	return "pattern: " + pattern
}

func debugSanitizeWebInput(input map[string]any) string {
	url := debugStr(input["url"])
	query := debugStr(input["query"])
	if url != "" {
		if host := debugURLHost(url); host != "" {
			return "domain: " + host
		}
		return "url: (invalid)"
	}
	if query != "" {
		return "query: " + debugTrunc(query, 80)
	}
	return "(no extractable metadata)"
}

func debugSanitizeFallbackInput(input map[string]any) string {
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		if v, ok := input[k].(string); ok {
			pairs = append(pairs, k+": "+debugTrunc(v, 60))
			if len(pairs) >= 2 {
				break
			}
		}
	}
	if len(pairs) == 0 {
		return "(no extractable metadata)"
	}
	return strings.Join(pairs, ", ")
}

var debugReHost = lazyRe(`^[a-zA-Z][a-zA-Z0-9+.-]*://([^/?#]+)`)

func debugURLHost(raw string) string {
	m := debugReHost().FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	host := m[1]
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	if strings.HasPrefix(host, "[") {
		if end := strings.Index(host, "]"); end >= 0 {
			return host[1:end]
		}
	}
	if colon := strings.Index(host, ":"); colon >= 0 {
		host = host[:colon]
	}
	return host
}

var debugCapabilityKeywords = []struct {
	cap      string
	keywords []string
}{
	{"execute", []string{"bash", "shell", "terminal", "run", "exec", "command"}},
	{"read", []string{"read", "cat", "head", "tail", "view", "open", "notebookread"}},
	{"write", []string{"write", "edit", "multiedit", "notebookedit", "create", "save", "patch", "insert", "delete"}},
	{"search", []string{"glob", "grep", "find", "search", "ripgrep", "rg", "ls"}},
	{"agent", []string{"agent", "spawn", "delegate", "subprocess", "task", "worker"}},
	{"network", []string{"webfetch", "websearch", "fetch", "curl", "http", "request", "api"}},
}

func debugClassifyToolCapability(toolName string) string {
	lower := strings.ToLower(toolName)
	for _, group := range debugCapabilityKeywords {
		for _, kw := range group.keywords {
			if lower == kw || strings.HasPrefix(lower, kw) {
				return group.cap
			}
		}
	}
	return "execute"
}

func debugExtractErrorSnippet(content any) string {
	switch c := content.(type) {
	case string:
		return debugErrorSnippetOfText(c)
	case []any:
		return debugErrorSnippetOfBlocks(c)
	}
	return ""
}

func debugErrorSnippetOfText(c string) string {
	first := c
	if idx := strings.IndexByte(c, '\n'); idx >= 0 {
		first = c[:idx]
	}
	lower := strings.ToLower(first)
	for _, kw := range []string{"error", "failed", "exception", "not found"} {
		if strings.Contains(lower, kw) {
			return debugTrunc(first, 100)
		}
	}
	return ""
}

func debugErrorSnippetOfBlocks(blocks []any) string {
	for _, block := range blocks {
		if bm, ok := block.(map[string]any); ok {
			if t, ok := bm["text"].(string); ok {
				return debugExtractErrorSnippet(t)
			}
		}
	}
	return ""
}

func debugParseLine(raw string) (debugEntry, bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return debugEntry{}, false
	}

	typ := debugStr(obj["type"])
	if typ != "user" && typ != "assistant" {
		return debugEntry{}, false
	}

	msg, ok := obj["message"].(map[string]any)
	if !ok {
		return debugEntry{}, false
	}

	timestamp := debugStr(obj["timestamp"])
	sessionID := debugStr(obj["sessionId"])
	gitBranch := debugStr(obj["gitBranch"])

	inputTokens, outputTokens := 0, 0
	if usage, ok := msg["usage"].(map[string]any); ok {
		inputTokens = int(debugFloat(usage["input_tokens"]))
		outputTokens = int(debugFloat(usage["output_tokens"]))
	}

	entry := debugEntry{
		Type:         typ,
		Timestamp:    timestamp,
		SessionID:    sessionID,
		GitBranch:    gitBranch,
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	}

	content, _ := msg["content"].([]any)
	for _, raw := range content {
		block, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		debugApplyBlock(&entry, block)
	}

	return entry, true
}

func debugApplyBlock(entry *debugEntry, block map[string]any) {
	btype := debugStr(block["type"])
	switch btype {
	case "text":
		if t, ok := block["text"].(string); ok {
			entry.HasText = true
			entry.TextLength += len(t)
		}
	case "tool_use":
		debugApplyToolUse(entry, block)
	case "tool_result":
		debugApplyToolResult(entry, block)
	}
}

func debugApplyToolUse(entry *debugEntry, block map[string]any) {
	id, idOK := block["id"].(string)
	nm, nmOK := block["name"].(string)
	if !idOK || !nmOK {
		return
	}
	in, _ := block["input"].(map[string]any)
	if in == nil {
		in = map[string]any{}
	}
	entry.ToolCalls = append(entry.ToolCalls, debugToolCall{
		ID:           id,
		Name:         nm,
		InputSummary: debugSanitizeToolInput(nm, in),
		Capability:   debugClassifyToolCapability(nm),
	})
}

func debugApplyToolResult(entry *debugEntry, block map[string]any) {
	tuid, ok := block["tool_use_id"].(string)
	if !ok {
		return
	}
	isError, _ := block["is_error"].(bool)
	tr := debugToolResult{ToolUseID: tuid, IsError: isError}
	if isError {
		tr.ErrorSnippet = debugExtractErrorSnippet(block["content"])
	}
	entry.ToolResults = append(entry.ToolResults, tr)
}

func debugGroupIntoSessions(entries []debugEntry) []debugSession {
	bySession, order := debugGroupEntriesBySession(entries)

	sessions := make([]debugSession, 0, len(bySession))
	for _, sessionID := range order {
		sessions = append(sessions, debugBuildSession(sessionID, bySession[sessionID]))
	}

	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].StartTime < sessions[j].StartTime
	})
	return sessions
}

func debugGroupEntriesBySession(entries []debugEntry) (map[string][]debugEntry, []string) {
	bySession := map[string][]debugEntry{}
	var order []string
	for _, e := range entries {
		key := e.SessionID
		if key == "" {
			key = "unknown"
		}
		if _, seen := bySession[key]; !seen {
			order = append(order, key)
		}
		bySession[key] = append(bySession[key], e)
	}
	return bySession, order
}

func debugBuildSession(sessionID string, sessionEntries []debugEntry) debugSession {
	sorted := make([]debugEntry, len(sessionEntries))
	copy(sorted, sessionEntries)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Timestamp < sorted[j].Timestamp
	})

	toolCallCount, errorCount, inTok, outTok := 0, 0, 0, 0
	for _, e := range sorted {
		toolCallCount += len(e.ToolCalls)
		for _, r := range e.ToolResults {
			if r.IsError {
				errorCount++
			}
		}
		inTok += e.InputTokens
		outTok += e.OutputTokens
	}

	start, end, branch := "", "", ""
	if len(sorted) > 0 {
		start = sorted[0].Timestamp
		end = sorted[len(sorted)-1].Timestamp
		branch = sorted[0].GitBranch
	}

	return debugSession{
		SessionID:     sessionID,
		Entries:       sorted,
		StartTime:     start,
		EndTime:       end,
		GitBranch:     branch,
		ToolCallCount: toolCallCount,
		ErrorCount:    errorCount,
		InputTokens:   inTok,
		OutputTokens:  outTok,
	}
}

func debugExtractSessions(projectDir string, since time.Time) debugExtraction {
	empty := debugExtraction{ProjectPath: projectDir}

	withStats, err := debugListSessionFiles(projectDir)
	if err != nil {
		return empty
	}

	var st debugScanState
	for _, fm := range withStats {
		if st.done {
			break
		}
		st.scanFile(fm.path, since)
	}

	sessions := debugGroupIntoSessions(st.entries)

	return debugExtraction{
		Sessions:     sessions,
		ProjectPath:  projectDir,
		TotalEntries: len(st.entries),
		FilesRead:    st.filesRead,
		LinesRead:    st.linesRead,
		TimeRange:    debugSessionsTimeRange(sessions),
	}
}

type debugFileMtime struct {
	path  string
	mtime int64
}

func debugListSessionFiles(projectDir string) ([]debugFileMtime, error) {
	dirEntries, err := os.ReadDir(projectDir)
	if err != nil {
		return nil, err
	}
	var withStats []debugFileMtime
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".jsonl") {
			continue
		}
		fp := filepath.Join(projectDir, de.Name())
		var mt int64
		if info, err := de.Info(); err == nil {
			mt = info.ModTime().UnixMilli()
		}
		withStats = append(withStats, debugFileMtime{path: fp, mtime: mt})
	}
	sort.SliceStable(withStats, func(i, j int) bool {
		return withStats[i].mtime > withStats[j].mtime
	})
	if len(withStats) > debugInsightsMaxFiles {
		withStats = withStats[:debugInsightsMaxFiles]
	}
	return withStats, nil
}

type debugScanState struct {
	entries   []debugEntry
	linesRead int
	filesRead int
	done      bool
}

func (st *debugScanState) scanFile(path string, since time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 256*1024), 16*1024*1024)
	for scanner.Scan() {
		if st.linesRead >= debugInsightsMaxLines {
			st.done = true
			break
		}
		trimmed := strings.TrimSpace(scanner.Text())
		if trimmed == "" {
			continue
		}
		st.linesRead++
		entry, ok := debugParseLine(trimmed)
		if !ok || debugEntryBefore(entry, since) {
			continue
		}
		st.entries = append(st.entries, entry)
	}
	f.Close()
	st.filesRead++
}

func debugEntryBefore(entry debugEntry, since time.Time) bool {
	if since.IsZero() || entry.Timestamp == "" {
		return false
	}
	if ts, err := time.Parse(time.RFC3339Nano, entry.Timestamp); err == nil {
		return ts.Before(since)
	}
	if ts, err := time.Parse(time.RFC3339, entry.Timestamp); err == nil {
		return ts.Before(since)
	}
	return false
}

func debugSessionsTimeRange(sessions []debugSession) *debugTimeRange {
	if len(sessions) == 0 {
		return nil
	}
	start := sessions[0].StartTime
	end := sessions[len(sessions)-1].EndTime
	if start != "" && end != "" {
		return &debugTimeRange{Start: start, End: end}
	}
	return nil
}

const (
	debugRetryWindow       = 6
	debugRetryEditDistance = 20
	debugRetryMinCount     = 2
)

type debugRetryCluster struct {
	ToolName             string `json:"toolName"`
	InputPattern         string `json:"inputPattern"`
	Count                int    `json:"count"`
	SessionID            string `json:"sessionId"`
	EstimatedWastedToken int    `json:"estimatedWastedTokens"`
}

type debugErrorCluster struct {
	Signature      string   `json:"signature"`
	Count          int      `json:"count"`
	SessionIDs     []string `json:"sessionIds"`
	SuggestedProbe string   `json:"suggestedProbe"`
}

type debugTokenByClass struct {
	Execute int `json:"execute"`
	Read    int `json:"read"`
	Write   int `json:"write"`
	Search  int `json:"search"`
	Agent   int `json:"agent"`
	Network int `json:"network"`
	Other   int `json:"other"`
}

type debugPattern struct {
	Category          string   `json:"category"`
	Severity          string   `json:"severity"`
	Description       string   `json:"description"`
	Evidence          []string `json:"evidence"`
	SessionIDs        []string `json:"sessionIds"`
	Frequency         int      `json:"frequency"`
	TotalTokenCost    int      `json:"totalTokenCost"`
	SuggestedProbe    string   `json:"suggestedProbe"`
	ExampleInvocation string   `json:"exampleInvocation"`
}

type debugAnalysisResult struct {
	Patterns          []debugPattern      `json:"patterns"`
	SessionCount      int                 `json:"sessionCount"`
	TotalToolCalls    int                 `json:"totalToolCalls"`
	TotalInputTokens  int                 `json:"totalInputTokens"`
	TotalOutputTokens int                 `json:"totalOutputTokens"`
	TokenByClass      debugTokenByClass   `json:"tokenByClass"`
	TopRetryLoops     []debugRetryCluster `json:"topRetryLoops"`
	ErrorClusters     []debugErrorCluster `json:"errorClusters"`
	AnalysisNote      string              `json:"analysisNote"`
}

func (r debugAnalysisResult) toMap() map[string]any {
	b, _ := json.Marshal(r)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func debugLevenshtein(a, b string, maxDist int) int {
	la, lb := len(a), len(b)
	if abs(la-lb) > maxDist {
		return maxDist + 1
	}
	if a == b {
		return 0
	}
	row := make([]int, lb+1)
	for i := 0; i <= lb; i++ {
		row[i] = i
	}
	for i := 1; i <= la; i++ {
		prev := i
		for j := 1; j <= lb; j++ {
			var val int
			if a[i-1] == b[j-1] {
				val = row[j-1]
			} else {
				val = 1 + min3(prev, row[j], row[j-1])
			}
			row[j-1] = prev
			prev = val
		}
		row[lb] = prev
	}
	return row[lb]
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

func debugDetectRetryLoops(sessions []debugSession) []debugRetryCluster {
	clusters := make([]debugRetryCluster, 0, len(sessions))

	for _, session := range sessions {
		clusters = append(clusters, debugSessionRetryClusters(session)...)
	}

	return debugMergeRetryClusters(clusters)
}

func debugSessionRetryClusters(session debugSession) []debugRetryCluster {
	var clusters []debugRetryCluster
	allCalls := make([]debugToolCall, 0, len(session.Entries))
	for _, e := range session.Entries {
		allCalls = append(allCalls, e.ToolCalls...)
	}
	sessionTokens := session.InputTokens + session.OutputTokens
	var tokensPerCall float64
	if len(allCalls) > 0 {
		tokensPerCall = float64(sessionTokens) / float64(len(allCalls))
	}

	for i := 0; i < len(allCalls); i++ {
		anchor := allCalls[i]
		count := debugRetryWindowCount(allCalls, i)
		if count >= debugRetryMinCount {
			clusters = append(clusters, debugRetryCluster{
				ToolName:             anchor.Name,
				InputPattern:         debugTrunc(anchor.InputSummary, 80),
				Count:                count,
				SessionID:            session.SessionID,
				EstimatedWastedToken: int(math.Round(tokensPerCall * float64(count-1))),
			})
			i += count - 1
		}
	}
	return clusters
}

func debugRetryWindowCount(allCalls []debugToolCall, i int) int {
	anchor := allCalls[i]
	windowEnd := i + debugRetryWindow
	if windowEnd > len(allCalls) {
		windowEnd = len(allCalls)
	}
	count := 1
	for j := i + 1; j < windowEnd; j++ {
		candidate := allCalls[j]
		if candidate.Name != anchor.Name {
			continue
		}
		dist := debugLevenshtein(anchor.InputSummary, candidate.InputSummary, debugRetryEditDistance+1)
		if dist <= debugRetryEditDistance {
			count++
		}
	}
	return count
}

func debugMergeRetryClusters(clusters []debugRetryCluster) []debugRetryCluster {
	merged := map[string]debugRetryCluster{}
	var keyOrder []string
	for _, c := range clusters {
		key := c.ToolName + "::" + debugTrunc(c.InputPattern, 40)
		existing, ok := merged[key]
		if !ok {
			keyOrder = append(keyOrder, key)
			merged[key] = c
		} else if c.Count > existing.Count {
			merged[key] = c
		}
	}
	out := make([]debugRetryCluster, 0, len(merged))
	for _, k := range keyOrder {
		out = append(out, merged[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].EstimatedWastedToken > out[j].EstimatedWastedToken
	})
	return out
}

var (
	debugHookCollisionSignatures = []string{
		"no-stderr-redirect", "no-devnull-redirect", "no-cat-command",
		"no-head-tail-command", "no-destructive-ops",
	}
	debugBlindBuildSignatures = []string{"Script not found", "exit code 1", "tsc error"}
	debugStateSpecSignatures  = []string{"SQLITE_BUSY", "database is locked", "EADDRINUSE", "daemon"}
	debugReWhitespace         = lazyRe(`\s+`)
)

func debugClassifyErrorSignature(snippet string) string {
	s := strings.ToLower(snippet)
	for _, sig := range debugHookCollisionSignatures {
		if strings.Contains(s, strings.ToLower(sig)) {
			return "hook-collision:" + sig
		}
	}
	for _, sig := range debugBlindBuildSignatures {
		if strings.Contains(s, strings.ToLower(sig)) {
			return "blind-build:" + sig
		}
	}
	for _, sig := range debugStateSpecSignatures {
		if strings.Contains(s, strings.ToLower(sig)) {
			return "state-speculation:" + sig
		}
	}
	return "other:" + debugReWhitespace().ReplaceAllString(debugTrunc(snippet, 30), " ")
}

func debugProbeSuggestionForSignature(sig string) string {
	switch {
	case strings.HasPrefix(sig, "hook-collision"):
		return `ssg probe hook --tool=Bash --input='{"command":"<cmd>"}'`
	case strings.HasPrefix(sig, "blind-build"):
		return "ssg probe check --files=<file> --since=HEAD"
	case strings.HasPrefix(sig, "state-speculation"):
		return "ssg probe state --target=sqlite"
	}
	return "ssg probe cwd"
}

func debugDetectErrorClusters(sessions []debugSession) []debugErrorCluster {
	buckets, sigOrder := debugBucketErrorSignatures(sessions)

	var out []debugErrorCluster
	for _, sig := range sigOrder {
		b := buckets[sig]
		if b.count < 2 {
			continue
		}
		ids := b.sessionIDs
		if len(ids) > 5 {
			ids = ids[:5]
		}
		out = append(out, debugErrorCluster{
			Signature:      sig,
			Count:          b.count,
			SessionIDs:     ids,
			SuggestedProbe: debugProbeSuggestionForSignature(sig),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Count > out[j].Count
	})
	return out
}

type debugErrorBucket struct {
	count      int
	sessionIDs []string
	seen       map[string]bool
}

func (b *debugErrorBucket) add(sessionID string) {
	b.count++
	if !b.seen[sessionID] {
		b.seen[sessionID] = true
		b.sessionIDs = append(b.sessionIDs, sessionID)
	}
}

func debugBucketErrorSignatures(sessions []debugSession) (map[string]*debugErrorBucket, []string) {
	buckets := map[string]*debugErrorBucket{}
	var sigOrder []string

	for _, session := range sessions {
		for _, e := range session.Entries {
			for _, r := range e.ToolResults {
				if !r.IsError || r.ErrorSnippet == "" {
					continue
				}
				sig := debugClassifyErrorSignature(r.ErrorSnippet)
				b := buckets[sig]
				if b == nil {
					b = &debugErrorBucket{seen: map[string]bool{}}
					buckets[sig] = b
					sigOrder = append(sigOrder, sig)
				}
				b.add(session.SessionID)
			}
		}
	}
	return buckets, sigOrder
}

func debugComputeTokenByClass(sessions []debugSession) debugTokenByClass {
	totals := map[string]float64{
		"execute": 0, "read": 0, "write": 0, "search": 0, "agent": 0, "network": 0, "other": 0,
	}
	for _, session := range sessions {
		var tokensPerCall float64
		if session.ToolCallCount > 0 {
			tokensPerCall = float64(session.InputTokens+session.OutputTokens) / float64(session.ToolCallCount)
		}
		for _, entry := range session.Entries {
			for _, call := range entry.ToolCalls {
				key := call.Capability
				if _, ok := totals[key]; !ok {
					key = "other"
				}
				totals[key] += tokensPerCall
			}
		}
	}
	return debugTokenByClass{
		Execute: int(math.Round(totals["execute"])),
		Read:    int(math.Round(totals["read"])),
		Write:   int(math.Round(totals["write"])),
		Search:  int(math.Round(totals["search"])),
		Agent:   int(math.Round(totals["agent"])),
		Network: int(math.Round(totals["network"])),
		Other:   int(math.Round(totals["other"])),
	}
}

func debugFilterClustersByPrefix(clusters []debugErrorCluster, prefix string) []debugErrorCluster {
	var out []debugErrorCluster
	for _, c := range clusters {
		if strings.HasPrefix(c.Signature, prefix) {
			out = append(out, c)
		}
	}
	return out
}

func debugBuildPatterns(sessions []debugSession, retryClusters []debugRetryCluster, errorClusters []debugErrorCluster) []debugPattern {
	var patterns []debugPattern

	if p, ok := debugRetryLoopPattern(retryClusters); ok {
		patterns = append(patterns, p)
	}

	for _, spec := range debugClusterPatternSpecs {
		if p, ok := debugClusterPattern(errorClusters, spec); ok {
			patterns = append(patterns, p)
		}
	}

	if p, ok := debugStaleReadPattern(sessions); ok {
		patterns = append(patterns, p)
	}

	if p, ok := debugTokenHeavyPattern(sessions); ok {
		patterns = append(patterns, p)
	}

	return patterns
}

func debugRetryLoopPattern(retryClusters []debugRetryCluster) (debugPattern, bool) {
	var highRetry []debugRetryCluster
	for _, c := range retryClusters {
		if c.Count >= 3 {
			highRetry = append(highRetry, c)
		}
	}
	if len(highRetry) == 0 {
		return debugPattern{}, false
	}
	topCount := highRetry[0].Count
	var evidence []string
	for _, c := range debugRetrySlice(highRetry, 3) {
		evidence = append(evidence, fmt.Sprintf("%s × %d in session %s", c.ToolName, c.Count, debugTrunc(c.SessionID, 8)))
	}
	var sessionIDs []string
	for _, c := range debugRetrySlice(highRetry, 5) {
		sessionIDs = append(sessionIDs, c.SessionID)
	}
	freq, cost := 0, 0
	for _, c := range highRetry {
		freq += c.Count
		cost += c.EstimatedWastedToken
	}
	return debugPattern{
		Category:          "retry-loop",
		Severity:          "high",
		Description:       fmt.Sprintf("Near-miss retry loops detected — same tool, similar input, repeated %dx within a 6-call window", topCount),
		Evidence:          evidence,
		SessionIDs:        sessionIDs,
		Frequency:         freq,
		TotalTokenCost:    cost,
		SuggestedProbe:    `ssg probe hook --tool=<name> --input='{"command":"<cmd>"}'`,
		ExampleInvocation: `ssg probe hook --tool=Bash --input='{"command":"bun test 2>&1"}'`,
	}, true
}

type debugClusterPatternSpec struct {
	prefix      string
	severity    string
	description string
	probe       string
	example     string
}

var debugClusterPatternSpecs = []debugClusterPatternSpec{
	{
		prefix:      "hook-collision",
		severity:    "high",
		description: "Hook rule collisions — Bash commands blocked by PreToolUse rules, repeated retries",
		probe:       `ssg probe hook --tool=Bash --input='{"command":"<cmd>"}'`,
		example:     `ssg probe hook --tool=Bash --input='{"command":"bun test"}'`,
	},
	{
		prefix:      "blind-build",
		severity:    "medium",
		description: "Full build/typecheck cycles on single-file changes",
		probe:       "ssg probe check --files=<file> --since=HEAD",
		example:     "ssg probe check --files=src/cli.ts",
	},
	{
		prefix:      "state-speculation",
		severity:    "medium",
		description: "Daemon/SQLite state errors — guessing state instead of probing",
		probe:       "ssg probe state",
		example:     "ssg probe state --target=daemon",
	},
}

func debugClusterPattern(errorClusters []debugErrorCluster, spec debugClusterPatternSpec) (debugPattern, bool) {
	matched := debugFilterClustersByPrefix(errorClusters, spec.prefix)
	if len(matched) == 0 {
		return debugPattern{}, false
	}
	return debugPattern{
		Category:          spec.prefix,
		Severity:          spec.severity,
		Description:       spec.description,
		Evidence:          debugClusterEvidence(matched, 3),
		SessionIDs:        debugClusterSessionIDs(matched, 5),
		Frequency:         debugClusterFreq(matched),
		TotalTokenCost:    0,
		SuggestedProbe:    spec.probe,
		ExampleInvocation: spec.example,
	}, true
}

func debugStaleReadPattern(sessions []debugSession) (debugPattern, bool) {
	var staleReadSessions []debugSession
	for _, s := range sessions {
		if debugSessionWritesBeforeRead(s) {
			staleReadSessions = append(staleReadSessions, s)
		}
	}
	if len(staleReadSessions) < 3 {
		return debugPattern{}, false
	}
	var evidence, sessionIDs []string
	for _, s := range debugSessionSlice(staleReadSessions, 3) {
		evidence = append(evidence, "session "+debugTrunc(s.SessionID, 8))
	}
	for _, s := range debugSessionSlice(staleReadSessions, 5) {
		sessionIDs = append(sessionIDs, s.SessionID)
	}
	return debugPattern{
		Category:          "stale-read",
		Severity:          "medium",
		Description:       "Write/Edit without prior Read in same session — stale-read risk",
		Evidence:          evidence,
		SessionIDs:        sessionIDs,
		Frequency:         len(staleReadSessions),
		TotalTokenCost:    0,
		SuggestedProbe:    "ssg probe stat <path>",
		ExampleInvocation: "ssg probe stat src/cli.ts",
	}, true
}

func debugSessionWritesBeforeRead(s debugSession) bool {
	toolNames := make([]string, 0, len(s.Entries))
	for _, e := range s.Entries {
		for _, c := range e.ToolCalls {
			toolNames = append(toolNames, c.Name)
		}
	}
	writeIdx := -1
	for i, n := range toolNames {
		if n == "Write" || n == "Edit" {
			writeIdx = i
			break
		}
	}
	if writeIdx < 0 {
		return false
	}
	for _, n := range toolNames[:writeIdx] {
		if n == "Read" {
			return false
		}
	}
	return true
}

func debugTokenHeavyPattern(sessions []debugSession) (debugPattern, bool) {
	var heavy []debugSession
	for _, s := range sessions {
		if s.OutputTokens > 50000 {
			heavy = append(heavy, s)
		}
	}
	if len(heavy) < 2 {
		return debugPattern{}, false
	}
	var evidence, sessionIDs []string
	for _, s := range debugSessionSlice(heavy, 3) {
		evidence = append(evidence, fmt.Sprintf("session %s: %d output tokens", debugTrunc(s.SessionID, 8), s.OutputTokens))
	}
	for _, s := range debugSessionSlice(heavy, 5) {
		sessionIDs = append(sessionIDs, s.SessionID)
	}
	cost := 0
	for _, s := range heavy {
		cost += s.OutputTokens
	}
	return debugPattern{
		Category:          "token-heavy",
		Severity:          "low",
		Description:       "Sessions with >50k output tokens — likely caused by long tool_result dumps or speculative edits",
		Evidence:          evidence,
		SessionIDs:        sessionIDs,
		Frequency:         len(heavy),
		TotalTokenCost:    cost,
		SuggestedProbe:    "ssg probe check --files=<changed-files> --since=HEAD",
		ExampleInvocation: "ssg probe check --files=src/cli.ts,src/engine/db.ts",
	}, true
}

func debugRetrySlice(s []debugRetryCluster, n int) []debugRetryCluster {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func debugSessionSlice(s []debugSession, n int) []debugSession {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func debugClusterEvidence(clusters []debugErrorCluster, n int) []string {
	var out []string
	for _, c := range clusters {
		if len(out) >= n {
			break
		}
		out = append(out, fmt.Sprintf("%s: %d hits", c.Signature, c.Count))
	}
	return out
}

func debugClusterSessionIDs(clusters []debugErrorCluster, limit int) []string {
	var out []string
	for _, c := range clusters {
		//goperf:ignore GP003 appended count is unknown up front; a nil result is kept for no session IDs
		out = append(out, c.SessionIDs...)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func debugClusterFreq(clusters []debugErrorCluster) int {
	freq := 0
	for _, c := range clusters {
		freq += c.Count
	}
	return freq
}

func debugAnalyzePatterns(sessions []debugSession) debugAnalysisResult {
	totalToolCalls, totalIn, totalOut := 0, 0, 0
	for _, s := range sessions {
		totalToolCalls += s.ToolCallCount
		totalIn += s.InputTokens
		totalOut += s.OutputTokens
	}

	retryClusters := debugDetectRetryLoops(sessions)
	errorClusters := debugDetectErrorClusters(sessions)
	tokenByClass := debugComputeTokenByClass(sessions)
	patterns := debugBuildPatterns(sessions, retryClusters, errorClusters)

	analysisNote := debugAnalysisNote(sessions, patterns, totalToolCalls, totalOut)

	if patterns == nil {
		patterns = []debugPattern{}
	}

	return debugAnalysisResult{
		Patterns:          patterns,
		SessionCount:      len(sessions),
		TotalToolCalls:    totalToolCalls,
		TotalInputTokens:  totalIn,
		TotalOutputTokens: totalOut,
		TokenByClass:      tokenByClass,
		TopRetryLoops:     debugTopRetryLoops(retryClusters),
		ErrorClusters:     debugTopErrorClusters(errorClusters),
		AnalysisNote:      analysisNote,
	}
}

func debugAnalysisNote(sessions []debugSession, patterns []debugPattern, totalToolCalls, totalOut int) string {
	if len(sessions) == 0 {
		return "No sessions found in project directory"
	}
	highCount := 0
	for _, p := range patterns {
		if p.Severity == "high" {
			highCount++
		}
	}
	tail := "No high-severity patterns detected."
	if highCount > 0 {
		tail = fmt.Sprintf("%d high-severity pattern(s) detected.", highCount)
	}
	return fmt.Sprintf("Analyzed %d sessions (%d tool calls, %d output tokens). %s",
		len(sessions), totalToolCalls, totalOut, tail)
}

func debugTopRetryLoops(retryClusters []debugRetryCluster) []debugRetryCluster {
	topRetry := retryClusters
	if len(topRetry) > 10 {
		topRetry = topRetry[:10]
	}
	if topRetry == nil {
		topRetry = []debugRetryCluster{}
	}
	return topRetry
}

func debugTopErrorClusters(errorClusters []debugErrorCluster) []debugErrorCluster {
	topErrors := errorClusters
	if len(topErrors) > 10 {
		topErrors = topErrors[:10]
	}
	if topErrors == nil {
		topErrors = []debugErrorCluster{}
	}
	return topErrors
}

func debugLocaleNumber(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.Itoa(n)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	out := strings.Join(parts, ",")
	if neg {
		out = "-" + out
	}
	return out
}

func debugFormatMarkdown(result debugAnalysisResult, projectPath string) string {
	lines := make([]string, 0, len(result.Patterns))
	lines = append(lines,
		"# Debugging Cost Analysis",
		"",
		"**Project:** "+projectPath,
		fmt.Sprintf("**Sessions analyzed:** %d", result.SessionCount),
		fmt.Sprintf("**Total tool calls:** %d", result.TotalToolCalls),
		"**Total output tokens:** "+debugLocaleNumber(result.TotalOutputTokens),
		"",
		result.AnalysisNote,
		"",
		"## Patterns Found",
		"",
	)

	if len(result.Patterns) == 0 {
		lines = append(lines, "No significant debugging patterns detected.")
	} else {
		for _, p := range result.Patterns {
			lines = append(lines, debugMarkdownPatternLines(p)...)
		}
	}

	lines = append(lines, debugMarkdownTokenClassLines(result.TokenByClass)...)
	lines = append(lines, debugMarkdownRetryLines(result.TopRetryLoops)...)
	lines = append(lines, debugMarkdownClusterLines(result.ErrorClusters)...)

	return strings.Join(lines, "\n")
}

func debugMarkdownPatternLines(p debugPattern) []string {
	lines := []string{
		fmt.Sprintf("### %s (%s severity)", p.Category, p.Severity),
		"",
		p.Description,
		"",
		"**Evidence:**",
	}
	for _, e := range p.Evidence {
		lines = append(lines, "- "+e)
	}
	lines = append(lines,
		"",
		"**Suggested probe:** `"+p.SuggestedProbe+"`",
		"**Example:** `"+p.ExampleInvocation+"`",
		fmt.Sprintf("**Frequency:** %d occurrences", p.Frequency),
	)
	if p.TotalTokenCost > 0 {
		lines = append(lines, "**Estimated token waste:** "+debugLocaleNumber(p.TotalTokenCost))
	}
	return append(lines, "")
}

func debugMarkdownTokenClassLines(tbc debugTokenByClass) []string {
	lines := []string{
		"## Token Cost by Tool Class",
		"",
		"| Class | Estimated Tokens |",
		"|-------|-----------------|",
	}
	for _, kv := range []struct {
		cls    string
		tokens int
	}{
		{"execute", tbc.Execute},
		{"read", tbc.Read},
		{"write", tbc.Write},
		{"search", tbc.Search},
		{"agent", tbc.Agent},
		{"network", tbc.Network},
		{"other", tbc.Other},
	} {
		if kv.tokens > 0 {
			lines = append(lines, fmt.Sprintf("| %s | %s |", kv.cls, debugLocaleNumber(kv.tokens)))
		}
	}
	return append(lines, "")
}

func debugMarkdownRetryLines(loops []debugRetryCluster) []string {
	if len(loops) == 0 {
		return nil
	}
	lines := []string{"## Top Retry Loops", ""}
	if len(loops) > 5 {
		loops = loops[:5]
	}
	for _, loop := range loops {
		lines = append(lines, fmt.Sprintf("- **%s** × %d in session `%s` (~%d wasted tokens)",
			loop.ToolName, loop.Count, debugTrunc(loop.SessionID, 8), loop.EstimatedWastedToken))
		lines = append(lines, "  Pattern: `"+loop.InputPattern+"`")
	}
	return append(lines, "")
}

func debugMarkdownClusterLines(clusters []debugErrorCluster) []string {
	if len(clusters) == 0 {
		return nil
	}
	lines := []string{"## Error Signature Clusters", ""}
	if len(clusters) > 8 {
		clusters = clusters[:8]
	}
	for _, cluster := range clusters {
		lines = append(lines, fmt.Sprintf("- **%s** × %d", cluster.Signature, cluster.Count))
		lines = append(lines, "  Probe: `"+cluster.SuggestedProbe+"`")
	}
	return append(lines, "")
}

func newDebugCaptureCmd() *cobra.Command {
	var (
		window   string
		selector string
		fullPage bool
		dpr      float64
		timeout  int
		jsonOut  bool
	)
	cmd := &cobra.Command{
		Use:   "capture",
		Short: "Capture a DOM-to-PNG screenshot of a running desktop window",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			return debugRunCapture(cmd, args, debugCaptureOpts{
				window: window, selector: selector, fullPage: fullPage,
				dpr: dpr, timeout: timeout, jsonOut: jsonOut,
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&window, "window", "", "window to capture: wizard|ade|diagnostics|dashboard (default ade)")
	f.StringVar(&selector, "selector", "", "capture a specific element (CSS selector)")
	f.BoolVar(&fullPage, "full-page", false, "capture full scroll height, not just viewport")
	f.Float64Var(&dpr, "dpr", 0, "device pixel ratio (default window.devicePixelRatio)")
	f.IntVar(&timeout, "timeout", 8000, "wait timeout for desktop response in ms")
	f.BoolVar(&jsonOut, "json", false, "emit full JSON result instead of just the PNG path")
	return cmd
}

type debugCaptureOpts struct {
	window   string
	selector string
	dpr      float64
	timeout  int
	fullPage bool
	jsonOut  bool
}

func debugRunCapture(cmd *cobra.Command, args []string, o debugCaptureOpts) error {
	desktopWindowLabel := debugCaptureWindowLabel(o.window, args)
	debugCaptureCheckSelector(o.selector)

	captureDir := config.Path("capture-requests")
	if err := os.MkdirAll(captureDir, 0o755); err != nil {
		return fmt.Errorf("debug capture: %w", err)
	}

	uuid := debugRandomUUID()
	requestFile := filepath.Join(captureDir, uuid+".json")
	doneFile := filepath.Join(captureDir, uuid+".done.json")

	payload := debugCapturePayload(uuid, desktopWindowLabel, o, cmd.Flags().Changed("dpr"))
	if err := debugWriteRequestFile(requestFile, []byte(debugMarshalIndent(payload))); err != nil {
		return fmt.Errorf("debug capture: %w", err)
	}

	timeoutMs := o.timeout
	if timeoutMs <= 0 {
		timeoutMs = 8000
	}
	response := debugCaptureWait(doneFile, timeoutMs)

	_ = os.Remove(doneFile)
	_ = os.Remove(requestFile)

	debugCaptureReport(response, timeoutMs, o.jsonOut)
	return nil
}

func debugWriteRequestFile(requestFile string, data []byte) error {
	tmpFile := requestFile + ".tmp"
	err := os.WriteFile(tmpFile, data, 0o644)
	if err == nil {
		err = os.Rename(tmpFile, requestFile)
	}
	if err != nil {
		_ = os.Remove(tmpFile)
	}
	return err
}

func debugCaptureWindowLabel(window string, args []string) string {
	win := window
	if win == "" {
		win = "ade"
		if len(args) > 0 {
			win = args[0]
		}
	}

	validWindows := []string{"wizard", "ade", "diagnostics", "dashboard"}
	if !debugStrSliceContains(validWindows, win) {
		fmt.Fprintf(os.Stderr, "ssg debug capture: invalid window '%s'. Valid: %s\n",
			win, strings.Join(validWindows, ", "))
		osExit(1)
	}
	if win == "dashboard" {
		return "main"
	}
	return win
}

func debugCaptureCheckSelector(selector string) {
	if selector != "" && (len(selector) > 500 || debugSelectorInvalid(selector)) {
		fmt.Fprintln(os.Stderr, "ssg debug capture: invalid selector (too long or contains disallowed characters)")
		osExit(1)
	}
}

func debugCapturePayload(uuid, windowLabel string, o debugCaptureOpts, dprSet bool) map[string]any {
	payload := map[string]any{
		"uuid":            uuid,
		"window":          windowLabel,
		"selector":        nil,
		"full_page":       o.fullPage,
		"dpr":             nil,
		"requested_at_ms": time.Now().UnixMilli(),
	}
	if o.selector != "" {
		payload["selector"] = o.selector
	}
	if dprSet && !math.IsInf(o.dpr, 0) && !math.IsNaN(o.dpr) {
		payload["dpr"] = o.dpr
	}
	return payload
}

func debugCaptureWait(doneFile string, timeoutMs int) *debugCaptureResponse {
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		raw, err := os.ReadFile(doneFile)
		if err != nil {
			continue
		}
		var r debugCaptureResponse
		if err := json.Unmarshal(raw, &r); err != nil {
			continue
		}
		return &r
	}
	return nil
}

func debugCaptureReport(response *debugCaptureResponse, timeoutMs int, jsonOut bool) {
	if response == nil {
		fmt.Fprintf(os.Stderr, "ssg debug capture: desktop did not respond within %dms.\n"+
			"Is SigmaShake Desktop running?\n", timeoutMs)
		osExit(1)
	}

	if response.Status != "ok" || response.Result == nil {
		errMsg := response.Error
		if errMsg == "" {
			errMsg = "unknown error"
		}
		fmt.Fprintf(os.Stderr, "ssg debug capture: %s\n", errMsg)
		osExit(1)
	}

	r := response.Result
	if jsonOut {
		fmt.Println(debugMarshalIndent(r))
		return
	}
	fmt.Println(r.PNGPath)
	if len(r.Warnings) > 0 {
		fmt.Fprintf(os.Stderr, "warnings:\n  %s\n", strings.Join(r.Warnings, "\n  "))
	}
}

type debugCaptureResult struct {
	Dir      string   `json:"dir"`
	PNGPath  string   `json:"png_path"`
	SHA256   string   `json:"sha256"`
	Width    int      `json:"width"`
	Height   int      `json:"height"`
	Warnings []string `json:"warnings"`
}

type debugCaptureResponse struct {
	Status string              `json:"status"`
	Result *debugCaptureResult `json:"result,omitempty"`
	Error  string              `json:"error,omitempty"`
}

var debugReSelectorBad = lazyRe(`(?i)[<"']|javascript:`)

func debugSelectorInvalid(selector string) bool {
	return debugReSelectorBad().MatchString(selector)
}

func debugStrSliceContains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func debugRandomUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%016x-%016x", time.Now().UnixNano(), time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
