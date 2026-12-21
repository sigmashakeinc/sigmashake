package cli

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/errlog"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/spf13/cobra"
)

const (
	auditSearchDefaultLimit = 50
	auditSearchMaxLimit     = 200
	auditSearchMaxScanRows  = 2000
	auditSearchOverscanMult = 10

	costDefaultWindowDays  = 7
	costSummaryDefaultLim  = 20
	syncBatchSize          = 500
	syncTimeoutMS          = 10_000
	auditForwardHTTPTimeMS = 30_000
)

var (
	auditValidCapabilities = []string{"execute", "read", "write", "search", "agent", "network"}
	auditValidDecisions    = []string{"allow", "block", "log", "shadow", "ask", "force"}
)

type auditCapEntry struct {
	cap      string
	keywords []string
}

var auditCapabilityKeywords = []auditCapEntry{
	{"execute", []string{"bash", "shell", "terminal", "run", "exec", "command"}},
	{"read", []string{"read", "cat", "head", "tail", "view", "open", "notebookread"}},
	{"write", []string{"write", "edit", "multiedit", "notebookedit", "create", "save", "patch", "insert", "delete"}},
	{"search", []string{"glob", "grep", "find", "search", "ripgrep", "rg", "ls"}},
	{"agent", []string{"agent", "spawn", "delegate", "subprocess", "task", "worker"}},
	{"network", []string{"webfetch", "websearch", "fetch", "curl", "http", "request", "api"}},
}

func auditToolCapability(tool string) string {
	lower := strings.ToLower(tool)
	for _, e := range auditCapabilityKeywords {
		for _, kw := range e.keywords {
			if lower == kw || strings.HasPrefix(lower, kw) {
				return e.cap
			}
		}
	}
	return "execute"
}

var auditCommandFields = []string{
	"command", "CommandLine", "Input", "query", "Query", "Task",
	"Prompt", "description", "Description",
}

var auditPathFields = []string{
	"file_path", "path", "TargetFile", "AbsolutePath", "SearchPath",
	"DirectoryPath", "Url", "url", "ImageName",
}

func auditTruncate(text string, maxLen int) string {
	r := []rune(text)
	if len(r) <= maxLen {
		return text
	}
	if maxLen <= 1 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-1]) + "…"
}

func auditGetFirstString(obj map[string]any, fields []string) (string, bool) {
	for _, f := range fields {
		if v, ok := obj[f]; ok {
			if s, isStr := v.(string); isStr && len(s) > 0 {
				return s, true
			}
		}
	}
	return "", false
}

func auditSummarizeInput(inputJSON string, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 200
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(inputJSON), &parsed); err != nil || parsed == nil {
		return auditTruncate(inputJSON, maxLen)
	}

	pattern := auditSummaryPattern(parsed)
	pathLike, hasPath := auditGetFirstString(parsed, auditPathFields)
	if pattern != "" && hasPath {
		return auditTruncate(pattern+" in "+pathLike, maxLen)
	}

	if commandLike, ok := auditGetFirstString(parsed, auditCommandFields); ok {
		return auditTruncate(commandLike, maxLen)
	}

	if hasPath {
		return auditTruncate(pathLike, maxLen)
	}

	if s, ok := auditSummaryFirstSortedString(parsed); ok {
		return auditTruncate(s, maxLen)
	}

	return auditTruncate(inputJSON, maxLen)
}

func auditSummaryPattern(parsed map[string]any) string {
	p, ok := parsed["pattern"]
	if !ok {
		return ""
	}
	s, _ := p.(string)
	return s
}

func auditSummaryFirstSortedString(parsed map[string]any) (string, bool) {
	keys := make([]string, 0, len(parsed))
	for k := range parsed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if s, isStr := parsed[k].(string); isStr && len(s) > 0 {
			return s, true
		}
	}
	return "", false
}

func auditReadSessionStart(fallbackSeconds int64) int64 {
	if v := os.Getenv("SSG_SESSION_START"); v != "" {
		if ts, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && ts > 0 {
			return ts
		}
	}
	file := filepath.Join(os.TempDir(), "ssg-session-start")
	if data, err := os.ReadFile(file); err == nil {
		if ts, perr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); perr == nil && ts > 0 {
			return ts
		}
	}
	return fallbackSeconds
}

func auditISOTime(tsSec int64) string {
	return time.Unix(tsSec, 0).UTC().Format("2006-01-02T15:04:05.000Z")
}

func auditLocalTime(tsSec int64) string {
	return time.Unix(tsSec, 0).Local().Format("2006-01-02 15:04:05")
}

type auditSearchRow struct {
	ID             string  `json:"id"`
	Tool           string  `json:"tool"`
	Input          string  `json:"input"`
	RuleID         *string `json:"rule_id"`
	Decision       string  `json:"decision"`
	Timestamp      int64   `json:"timestamp"`
	DurationNs     *int64  `json:"duration_ns"`
	RulesEvaluated *int64  `json:"rules_evaluated"`
	Source         *string `json:"source"`
	Client         *string `json:"client"`
	Capability     string  `json:"capability"`
	Summary        string  `json:"summary"`
	Time           string  `json:"time"`
}

type auditSearchOptions struct {
	query      string
	tool       string
	capability string
	decision   string
	ruleID     string
	source     string
	client     string
	since      *int64
	until      *int64
	limit      int
}

func newAuditCmd() *cobra.Command {
	var (
		query, tool, decision, capability string
		ruleID, source, client            string
		since, until                      string
		limit                             int
		jsonOut                           bool
		forFlag, reason                   string
	)
	cmd := &cobra.Command{
		Use:   "audit [search]",
		Short: "Search local audit history (bare with only --for/--reason flips audit mode)",
		Long: "Search local audit history by query, tool, decision, capability, rule,\n" +
			"source, client, and time range. With only --for/--reason and no search\n" +
			"filters, dispatches to the audit governance-mode toggle (ssg audit-mode).",
		RunE: func(c *cobra.Command, args []string) error {
			if auditCmdModeOnly(c, args) {
				return modeFlip("audit", forFlag, reason, jsonOut)
			}

			if err := auditCmdRejectUnknownSub(args); err != nil {
				return err
			}

			opts, err := auditBuildOptions(query, tool, decision, capability, ruleID, source, client, since, until, limit)
			if err != nil {
				return err
			}
			return auditRunSearch(opts, jsonOut)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&query, "query", "", "full-text search")
	fl.StringVar(&tool, "tool", "", "filter by tool name")
	fl.StringVar(&decision, "decision", "", "filter: allow/block/log/shadow/ask/force")
	fl.StringVar(&capability, "capability", "", "filter: execute/read/write/search/agent/network")
	fl.StringVar(&ruleID, "rule-id", "", "filter by rule ID")
	fl.StringVar(&source, "source", "", "filter by source")
	fl.StringVar(&client, "client", "", "filter by client name")
	fl.StringVar(&since, "since", "", "7d, 24h, ISO date, or unix timestamp")
	fl.StringVar(&until, "until", "", "same format as --since")
	fl.IntVar(&limit, "limit", auditSearchDefaultLimit, "result count (max 200)")
	fl.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	fl.StringVar(&forFlag, "for", "", "duration for audit-mode dispatch (30s, 15m, 1h, 2d)")
	fl.StringVar(&reason, "reason", "", "reason note for audit-mode dispatch")
	cmd.AddCommand(newAuditVerifyCmd())
	cmd.AddCommand(newAuditSealCmd())
	cmd.AddCommand(newAuditExportCmd())
	cmd.AddCommand(newAuditVerifyBundleCmd())
	cmd.AddCommand(newAuditKeyCmd())
	return cmd
}

var auditSearchFlagNames = []string{
	"query", "tool", "decision", "capability", "rule-id", "source",
	"client", "since", "until", "limit", "json",
}

func auditCmdModeOnly(c *cobra.Command, args []string) bool {
	f := c.Flags()
	searchFlagSet := false
	for _, name := range auditSearchFlagNames {
		if f.Changed(name) {
			searchFlagSet = true
			break
		}
	}
	explicitSearch := len(args) > 0 && args[0] == "search"
	return (f.Changed("for") || f.Changed("reason")) && !searchFlagSet && !explicitSearch
}

func auditCmdRejectUnknownSub(args []string) error {
	if len(args) > 0 && args[0] != "search" {
		fmt.Fprintf(os.Stderr,
			"ssg audit: unknown subcommand '%s'\n"+
				"Available subcommands:\n"+
				"  ssg audit search [--query=...] [--tool=...] [--decision=...] [--json]\n"+
				"    Search local audit history by query, tool, decision, rule, source, client, and time range\n",
			args[0])
		return fmt.Errorf("audit: unknown subcommand %q", args[0])
	}
	return nil
}

var auditRelativeRe = lazyRe(`(?i)^(\d+)(d|h)$`)

func auditParseTime(raw string) (int64, bool) {
	trimmed := strings.TrimSpace(raw)
	if m := auditRelativeRe().FindStringSubmatch(trimmed); m != nil {
		amount, _ := strconv.ParseInt(m[1], 10, 64)
		unit := strings.ToLower(m[2])
		var seconds int64
		if unit == "d" {
			seconds = amount * 86_400
		} else {
			seconds = amount * 3_600
		}
		return time.Now().Unix() - seconds, true
	}

	if matched, _ := regexp.MatchString(`^\d+$`, trimmed); matched {
		value, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return 0, false
		}
		if value > 1_000_000_000_000 {
			return value / 1000, true
		}
		return value, true
	}

	for _, layout := range []string{
		time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02",
	} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return t.Unix(), true
		}
	}
	return 0, false
}

func auditBuildOptions(query, tool, decision, capability, ruleID, source, client, since, until string, limit int) (auditSearchOptions, error) {
	opts := auditSearchOptions{}

	capability = strings.TrimSpace(capability)
	decision = strings.TrimSpace(decision)
	if err := auditCheckFilterValues(capability, decision, limit); err != nil {
		return opts, err
	}
	if limit > auditSearchMaxLimit {
		limit = auditSearchMaxLimit
	}
	opts.limit = limit

	auditSetTrimmed(&opts.query, query)
	auditSetTrimmed(&opts.tool, tool)
	auditSetTrimmed(&opts.capability, capability)
	auditSetTrimmed(&opts.decision, decision)
	auditSetTrimmed(&opts.ruleID, ruleID)
	auditSetTrimmed(&opts.source, source)
	auditSetTrimmed(&opts.client, client)
	if err := auditSetTimeBound(&opts.since, "since", since); err != nil {
		return opts, err
	}
	if err := auditSetTimeBound(&opts.until, "until", until); err != nil {
		return opts, err
	}
	return opts, nil
}

func auditCheckFilterValues(capability, decision string, limit int) error {
	if capability != "" && !matchesAnyAudit(capability, auditValidCapabilities) {
		return fmt.Errorf("audit: invalid --capability %q. Valid: execute, read, write, search, agent, network", capability)
	}
	if decision != "" && !matchesAnyAudit(decision, auditValidDecisions) {
		return fmt.Errorf("audit: invalid --decision %q. Valid: allow, block, log, shadow, ask, force", decision)
	}
	if limit <= 0 {
		return fmt.Errorf("audit: invalid --limit value %d. Use a positive integer", limit)
	}
	return nil
}

func auditSetTrimmed(dst *string, raw string) {
	if t := strings.TrimSpace(raw); t != "" {
		*dst = t
	}
}

func auditSetTimeBound(dst **int64, flagName, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	v, ok := auditParseTime(trimmed)
	if !ok {
		return fmt.Errorf("audit: invalid --%s value %q. Use formats like: 7d, 24h, ISO date, or unix timestamp", flagName, raw)
	}
	*dst = &v
	return nil
}

func matchesAnyAudit(s string, items []string) bool {
	for _, it := range items {
		if s == it {
			return true
		}
	}
	return false
}

func auditSearchQuery(database *db.DB, opts auditSearchOptions) ([]auditSearchRow, error) {
	limit, scanLimit := auditSearchLimits(opts)
	query, params := auditSearchBuildSQL(opts, scanLimit)

	rows, err := database.SQLDB().QueryContext(context.Background(), query, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	queryNeedle := strings.ToLower(strings.TrimSpace(opts.query))
	out := make([]auditSearchRow, 0, limit)
	for rows.Next() {
		r, err := auditSearchScanRow(rows)
		if err != nil {
			return nil, err
		}
		if !auditSearchRowMatches(r, opts, queryNeedle) {
			continue
		}
		out = append(out, r)
		if len(out) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func auditSearchLimits(opts auditSearchOptions) (limit, scanLimit int) {
	limit = opts.limit
	if limit < 1 {
		limit = auditSearchDefaultLimit
	}
	if limit > auditSearchMaxLimit {
		limit = auditSearchMaxLimit
	}
	scanLimit = limit * auditSearchOverscanMult
	if scanLimit < limit {
		scanLimit = limit
	}
	if scanLimit > auditSearchMaxScanRows {
		scanLimit = auditSearchMaxScanRows
	}
	return limit, scanLimit
}

func auditSearchBuildSQL(opts auditSearchOptions, scanLimit int) (string, []any) {
	query := "SELECT id, tool, input, rule_id, decision, timestamp, " +
		"COALESCE(duration_ns, duration_ms * 1000000) as duration_ns, rules_evaluated, source, client " +
		"FROM audit_log WHERE 1=1"
	var params []any
	for _, f := range []struct{ val, clause string }{
		{opts.ruleID, " AND rule_id = ?"},
		{opts.decision, " AND decision = ?"},
		{opts.tool, " AND tool = ?"},
		{opts.source, " AND source = ?"},
		{opts.client, " AND client = ?"},
	} {
		if f.val != "" {
			query += f.clause
			params = append(params, f.val)
		}
	}
	if opts.since != nil {
		query += " AND timestamp >= ?"
		params = append(params, *opts.since)
	}
	if opts.until != nil {
		query += " AND timestamp <= ?"
		params = append(params, *opts.until)
	}
	query += " ORDER BY timestamp DESC, rowid DESC LIMIT ?"
	params = append(params, scanLimit)
	return query, params
}

func auditSearchScanRow(rows *sql.Rows) (auditSearchRow, error) {
	var (
		id, tool, input, decision string
		ruleID, source, client    sql.NullString
		ts                        int64
		durationNs, rulesEval     sql.NullInt64
	)
	if err := rows.Scan(&id, &tool, &input, &ruleID, &decision, &ts, &durationNs, &rulesEval, &source, &client); err != nil {
		return auditSearchRow{}, err
	}
	r := auditSearchRow{
		ID:             id,
		Tool:           tool,
		Input:          input,
		Decision:       decision,
		Timestamp:      ts,
		Capability:     auditToolCapability(tool),
		Summary:        auditSummarizeInput(input, 200),
		Time:           auditISOTime(ts),
		RuleID:         auditNullStringPtr(ruleID),
		Source:         auditNullStringPtr(source),
		Client:         auditNullStringPtr(client),
		DurationNs:     auditNullInt64Ptr(durationNs),
		RulesEvaluated: auditNullInt64Ptr(rulesEval),
	}
	return r, nil
}

func auditNullStringPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func auditNullInt64Ptr(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func auditSearchRowMatches(r auditSearchRow, opts auditSearchOptions, queryNeedle string) bool {
	if opts.capability != "" && r.Capability != opts.capability {
		return false
	}
	if queryNeedle != "" && !strings.Contains(auditBuildSearchText(r), queryNeedle) {
		return false
	}
	return true
}

func auditBuildSearchText(r auditSearchRow) string {
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	parts := []string{
		r.Tool, r.Capability, r.Summary, r.Decision,
		deref(r.RuleID), deref(r.Source), deref(r.Client), r.Input,
	}
	return strings.ToLower(strings.Join(parts, "\n"))
}

func auditRunSearch(opts auditSearchOptions, jsonOut bool) error {
	database, err := db.OpenReadOnly(config.DBPath())
	if err != nil {
		return fmt.Errorf("audit: failed to open audit database: %w", err)
	}
	defer database.Close()

	rows, err := auditSearchQuery(database, opts)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}

	if jsonOut {
		auditSearchPrintJSON(rows, opts)
		return nil
	}
	auditSearchPrintHuman(rows)
	return nil
}

func auditSearchPrintJSON(rows []auditSearchRow, opts auditSearchOptions) {
	payload := map[string]any{
		"rows": rows,
		"meta": map[string]any{
			"returned":  len(rows),
			"limit":     opts.limit,
			"truncated": len(rows) == opts.limit,
		},
	}
	b, _ := json.MarshalIndent(payload, "", "  ")
	fmt.Println(string(b))
}

func auditSearchPrintHuman(rows []auditSearchRow) {
	if len(rows) == 0 {
		fmt.Print("\nNo audit rows matched the current filters.\n\n")
		return
	}
	fmt.Print("\nAudit Search\n\n")
	for i, r := range rows {
		fmt.Printf("  %d. [%s] %s\n", i+1, r.Decision, r.Summary)
		fmt.Printf("     Tool: %s  |  Capability: %s  |  Time: %s\n", r.Tool, r.Capability, auditLocalTime(r.Timestamp))
		if extra := auditSearchRowExtra(r); len(extra) > 0 {
			fmt.Printf("     %s\n", strings.Join(extra, "  |  "))
		}
		fmt.Println()
	}
}

func auditSearchRowExtra(r auditSearchRow) []string {
	var extra []string
	for _, e := range []struct {
		label string
		val   *string
	}{{"Rule", r.RuleID}, {"Source", r.Source}, {"Client", r.Client}} {
		if e.val != nil && *e.val != "" {
			extra = append(extra, e.label+": "+*e.val)
		}
	}
	return extra
}

const auditVerifyBatchSize = 1000

//goperf:ignore GP001 wire key order
type auditVerifyResult struct {
	Rows                  int      `json:"rows"`
	SignedValid           int      `json:"signed_valid"`
	SignedInvalid         int      `json:"signed_invalid"`
	Unsigned              int      `json:"unsigned"`
	DeletionLogEntries    int      `json:"deletion_log_entries"`
	DeletionLogMostRecent *string  `json:"deletion_log_most_recent"`
	KeysConfigured        bool     `json:"keys_configured"`
	PubkeyFingerprint     *string  `json:"pubkey_fingerprint"`
	InvalidRowIDs         []string `json:"invalid_row_ids"`

	ChainedRows         int64            `json:"chained_rows"`
	ContentMismatch     int64            `json:"content_mismatch"`
	ContentUnverifiable int64            `json:"content_unverifiable"`
	ChainBreaks         int64            `json:"chain_breaks"`
	GapsRecorded        int64            `json:"gaps_recorded"`
	GapsUnrecorded      int64            `json:"gaps_unrecorded"`
	HeadSeq             int64            `json:"head_seq"`
	HeadMovedUnsigned   auditVerifyMoved `json:"head_moved_unsigned"`
	HeadResurrected     bool             `json:"head_resurrected"`
	HeadMismatch        bool             `json:"head_mismatch"`
	TipSeq              int64            `json:"tip_seq"`
	TipHash             string           `json:"tip_hash"`
	TipMismatch         bool             `json:"tip_mismatch"`
	TipMissing          bool             `json:"tip_missing"`
	RowsBeyondTip       bool             `json:"rows_beyond_tip"`
	TipLost             int64            `json:"tip_lost"`
	StateSig            string           `json:"state_sig"`
	UnknownKey          bool             `json:"unknown_key"`
	Unsealed            int64            `json:"unsealed"`
	UnsealedOldestAgeS  int64            `json:"unsealed_oldest_age_s"`
}

type auditVerifyMoved struct {
	Recorded   int64 `json:"recorded"`
	Unrecorded int64 `json:"unrecorded"`
}

const auditVerifyStrictUnsealedAgeS = 600

type auditVerifyOpts struct {
	strict     bool
	publicKeys []string
}

func auditVerifyApplyChain(r *auditVerifyResult, rows db.RowsReport, st db.StateReport) {
	r.ChainedRows = rows.Rows
	r.ContentMismatch, r.ContentUnverifiable, r.ChainBreaks = rows.ContentMismatch, rows.ContentUnverifiable, rows.ChainBreaks
	r.GapsRecorded, r.GapsUnrecorded = rows.GapsRecorded, rows.GapsUnrecorded
	r.StateSig = "none"
	if !st.Active {
		return
	}
	r.StateSig = st.Sig
	r.UnknownKey = st.Sig == db.StateSigUnknownKey
	r.HeadSeq, r.TipSeq, r.TipHash, r.TipLost = st.HeadSeq, st.TipSeq, st.TipHash, st.TipLost
	r.HeadMovedUnsigned = auditVerifyMoved{
		Recorded:   st.HeadMovedRecorded + st.HeadUnsignedRecorded,
		Unrecorded: st.HeadMovedUnrecorded + st.HeadUnsignedUnrecorded,
	}
	r.HeadResurrected = st.Head == db.HeadResurrected
	r.HeadMismatch = st.Head == db.HeadMismatch
	r.TipMismatch = st.Tip == db.TipMismatch
	r.TipMissing = st.Tip == db.TipMissing
	r.RowsBeyondTip = st.Tip == db.TipRowsBeyond
	r.Unsealed, r.UnsealedOldestAgeS = st.Unsealed, st.OldestUnsealedAgeSec
}

func auditVerifyChainFailures(r auditVerifyResult, strict bool) []string {
	var out []string
	add := func(bad bool, msg string) {
		if bad {
			out = append(out, msg)
		}
	}
	add(r.ContentMismatch > 0, fmt.Sprintf("%d row(s) differ from their sealed hash", r.ContentMismatch))
	add(r.ChainBreaks > 0, fmt.Sprintf("%d chain break(s)", r.ChainBreaks))
	add(r.GapsUnrecorded > 0, fmt.Sprintf("%d unrecorded gap(s)", r.GapsUnrecorded))
	add(r.HeadMovedUnsigned.Unrecorded > 0, fmt.Sprintf("%d row(s) before the first sealed row were removed with no record of the delete", r.HeadMovedUnsigned.Unrecorded))
	add(r.HeadResurrected, "rows exist that the signed head says are gone")
	add(r.HeadMismatch, "the first sealed row does not link to the signed head")
	add(r.TipMismatch, "the last sealed row differs from the signed tip")
	add(r.TipMissing, "the signed tip row is missing")
	add(r.RowsBeyondTip, "sealed rows exist past the signed tip")
	add(r.StateSig == db.StateSigInvalid || r.StateSig == db.StateSigMissing, "the signed chain state is "+r.StateSig)
	add(r.UnknownKey, "no public key for the seal key of the chain state (use --public-key)")
	if strict {
		add(r.GapsRecorded > 0, fmt.Sprintf("%d recorded gap(s)", r.GapsRecorded))
		add(r.HeadMovedUnsigned.Recorded > 0, fmt.Sprintf("%d recorded row(s) before the first sealed row were deleted outside a signed prune", r.HeadMovedUnsigned.Recorded))
		add(r.Unsealed > 0 && r.UnsealedOldestAgeS > auditVerifyStrictUnsealedAgeS, "an unsealed row is older than 10 minutes")
	}
	return out
}

func auditVerifyPublicKeys(files []string) (map[string]ed25519.PublicKey, error) {
	pubs := map[string]ed25519.PublicKey{}
	if p, err := auditcrypt.ReadPublic(auditKeyManager().Path); err == nil {
		for k, v := range p.SealKeys {
			pubs[k] = v
		}
	}
	for _, f := range files {
		p, err := auditcrypt.ReadPublic(f)
		if err != nil {
			return nil, fmt.Errorf("audit verify: --public-key %s: %w", f, err)
		}
		for k, v := range p.SealKeys {
			pubs[k] = v
		}
	}
	return pubs, nil
}

func auditVerifyChain(ctx context.Context, database *db.DB, files []string) (db.RowsReport, db.StateReport, error) {
	pubs, err := auditVerifyPublicKeys(files)
	if err != nil {
		return db.RowsReport{}, db.StateReport{}, err
	}
	rows, err := database.VerifyChainRows(ctx)
	if err != nil {
		if strings.Contains(err.Error(), "no such column") || strings.Contains(err.Error(), "no such table") {
			active, aerr := db.AuditChainActive(ctx, database.ReadSQLCtx(ctx))
			if aerr != nil {
				return db.RowsReport{}, db.StateReport{}, fmt.Errorf("audit verify: chain state: %w", aerr)
			}
			if !active {
				return db.RowsReport{}, db.StateReport{}, nil
			}
			return db.RowsReport{}, db.StateReport{}, fmt.Errorf("audit verify: chain rows: the chain state exists but the chain data is unreadable: %w", err)
		}
		return db.RowsReport{}, db.StateReport{}, fmt.Errorf("audit verify: chain rows: %w", err)
	}
	st, err := database.VerifyChainState(ctx, rows, pubs)
	if err != nil {
		return db.RowsReport{}, db.StateReport{}, fmt.Errorf("audit verify: chain state: %w", err)
	}
	return rows, st, nil
}

func auditVerifyCanonical(id, tool, input string, ruleID sql.NullString, decision string, timestamp int64) string {
	ruleIDStr := ""
	if ruleID.Valid {
		ruleIDStr = ruleID.String
	}
	return id + "|" + tool + "|" + input + "|" + ruleIDStr + "|" + decision + "|" + strconv.FormatInt(timestamp, 10)
}

func auditVerifyLoadPubKey() (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(keysPublicPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("load public key: %w", err)
	}
	parsed, err := x509.ParsePKIXPublicKey(raw)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("signing.pub is not an Ed25519 key")
	}
	return pub, nil
}

func auditVerifyPubkeyFingerprint() *string {
	raw, err := os.ReadFile(keysPublicPath())
	if err != nil {
		return nil
	}
	s := hex.EncodeToString(raw)
	if len(s) > 16 {
		s = s[:16] + "…"
	}
	return &s
}

func auditVerifyReadDeletionLog() (count int, mostRecent *string) {
	path := auditVerifyDeletionLogPath()
	f, err := os.Open(path)
	if err != nil {
		return 0, nil
	}
	defer f.Close()

	var latest string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		count++
		var rec struct {
			Ts string `json:"ts"`
		}
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Ts > latest {
			latest = rec.Ts
		}
	}
	if latest != "" {
		mostRecent = &latest
	}
	return count, mostRecent
}

func auditVerifyDeletionLogPath() string {
	base := os.Getenv("SIGMASHAKE_TEST_DIR")
	if base == "" {
		base = os.Getenv("HOME")
	}
	if base == "" {
		base = os.Getenv("USERPROFILE")
	}
	if base == "" {
		if u, err := user.Current(); err == nil {
			base = u.HomeDir
		}
	}
	return filepath.Join(base, ".sigmashake", "audit-deletions.log")
}

func auditRunVerify(dbPathArg string, jsonOut bool) error {
	return auditRunVerifyOpts(dbPathArg, jsonOut, auditVerifyOpts{})
}

func auditRunVerifyOpts(dbPathArg string, jsonOut bool, opts auditVerifyOpts) error {
	dbPath := auditVerifyResolveDBPath(dbPathArg)

	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		auditVerifyReportMissingDB(dbPath, jsonOut)
		return errHubExit
	}

	pubKey, err := auditVerifyLoadPubKey()
	if err != nil {
		return fmt.Errorf("audit verify: %w", err)
	}
	keysConfigured := pubKey != nil

	database, err := db.OpenReadOnly(dbPath)
	if err != nil {
		return fmt.Errorf("audit verify: failed to open database: %w", err)
	}
	defer database.Close()

	tally, err := auditVerifyScanRows(database, pubKey)
	if err != nil {
		return err
	}
	result := auditVerifyAssembleResult(tally, keysConfigured)

	chainRows, chainState, err := auditVerifyChain(context.Background(), database, opts.publicKeys)
	if err != nil {
		return err
	}
	auditVerifyApplyChain(&result, chainRows, chainState)
	failures := auditVerifyChainFailures(result, opts.strict)

	if jsonOut {
		b, _ := json.MarshalIndent(result, "", "  ")
		fmt.Println(string(b))
	} else {
		auditVerifyPrintHuman(result, dbPath)
		if len(failures) > 0 {
			fmt.Println("  CHAIN: FAIL")
			for _, f := range failures {
				fmt.Println("    - " + f)
			}
			fmt.Println()
		}
	}

	if tally.signedInvalid > 0 || len(failures) > 0 {
		return errHubExit
	}
	return nil
}

func auditVerifyResolveDBPath(dbPathArg string) string {
	dbPath := dbPathArg
	if dbPath == "" {
		if v := os.Getenv("SSG_DB_PATH"); v != "" {
			dbPath = v
		} else {
			dbPath = config.DBPath()
		}
	}
	return dbPath
}

func auditVerifyReportMissingDB(dbPath string, jsonOut bool) {
	msg := "Audit database not found: " + dbPath
	if jsonOut {
		b, _ := json.Marshal(map[string]string{"error": msg})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintln(os.Stderr, msg)
	fmt.Fprintln(os.Stderr, `Run "ssg init" to initialize SigmaShake.`)
}

type auditVerifyTally struct {
	totalRows     int
	signedValid   int
	signedInvalid int
	unsigned      int
	invalidRowIDs []string
}

func (t *auditVerifyTally) markInvalid(id string) {
	t.signedInvalid++
	t.invalidRowIDs = append(t.invalidRowIDs, id)
}

func (t *auditVerifyTally) addRow(pubKey ed25519.PublicKey, id, tool, input string, ruleID sql.NullString, decision string, timestamp int64, signature sql.NullString) {
	if !signature.Valid || signature.String == "" {
		t.unsigned++
		return
	}
	if pubKey == nil {
		t.unsigned++
		return
	}
	canon := auditVerifyCanonical(id, tool, input, ruleID, decision, timestamp)
	sigBytes, herr := hex.DecodeString(signature.String)
	if herr != nil || len(sigBytes) != ed25519.SignatureSize {
		t.markInvalid(id)
		return
	}
	if ed25519.Verify(pubKey, []byte(canon), sigBytes) {
		t.signedValid++
		return
	}
	t.markInvalid(id)
}

func auditVerifyScanRows(database *db.DB, pubKey ed25519.PublicKey) (auditVerifyTally, error) {
	var t auditVerifyTally
	lastRowid := int64(0)
	for {
		batchCount, err := auditVerifyScanBatch(database, pubKey, &lastRowid, &t)
		if err != nil {
			return t, err
		}
		if batchCount < auditVerifyBatchSize {
			break
		}
	}
	return t, nil
}

func auditVerifyScanBatch(database *db.DB, pubKey ed25519.PublicKey, lastRowid *int64, t *auditVerifyTally) (int, error) {
	rows, qerr := database.SQLDB().QueryContext(context.Background(),
		`SELECT rowid, id, tool, input, rule_id, decision, timestamp, signature
				 FROM audit_log
				 WHERE rowid > ?
				 ORDER BY rowid ASC
				 LIMIT ?`,
		*lastRowid, auditVerifyBatchSize)
	if qerr != nil {
		return 0, fmt.Errorf("audit verify: query: %w", qerr)
	}

	batchCount := 0
	for rows.Next() {
		var (
			rowid     int64
			id, tool  string
			input     string
			ruleID    sql.NullString
			decision  string
			timestamp int64
			signature sql.NullString
		)
		if serr := rows.Scan(&rowid, &id, &tool, &input, &ruleID, &decision, &timestamp, &signature); serr != nil {
			rows.Close()
			return 0, fmt.Errorf("audit verify: scan: %w", serr)
		}
		batchCount++
		t.totalRows++
		*lastRowid = rowid
		t.addRow(pubKey, id, tool, input, ruleID, decision, timestamp, signature)
	}
	rows.Close()
	if rerr := rows.Err(); rerr != nil {
		return 0, fmt.Errorf("audit verify: rows: %w", rerr)
	}
	return batchCount, nil
}

func auditVerifyAssembleResult(t auditVerifyTally, keysConfigured bool) auditVerifyResult {
	deletionCount, deletionMostRecent := auditVerifyReadDeletionLog()

	var fingerprintPtr *string
	if keysConfigured {
		fingerprintPtr = auditVerifyPubkeyFingerprint()
	}

	result := auditVerifyResult{
		Rows:                  t.totalRows,
		SignedValid:           t.signedValid,
		SignedInvalid:         t.signedInvalid,
		Unsigned:              t.unsigned,
		DeletionLogEntries:    deletionCount,
		DeletionLogMostRecent: deletionMostRecent,
		KeysConfigured:        keysConfigured,
		PubkeyFingerprint:     fingerprintPtr,
		InvalidRowIDs:         t.invalidRowIDs,
	}
	if result.InvalidRowIDs == nil {
		result.InvalidRowIDs = []string{}
	}
	return result
}

func auditVerifyPrintHuman(r auditVerifyResult, dbPath string) {
	fmt.Println()
	fmt.Println("ssg audit verify")
	fmt.Println()
	fmt.Printf("  Database       : %s\n", dbPath)
	if r.KeysConfigured {
		fmt.Println("  Keys configured: yes")
	} else {
		fmt.Println("  Keys configured: no -- rows written before \"ssg keys generate\" are unsigned")
	}
	if r.PubkeyFingerprint != nil {
		fmt.Printf("  Public key     : %s\n", *r.PubkeyFingerprint)
	}
	fmt.Println()
	fmt.Printf("  Total rows     : %d\n", r.Rows)
	fmt.Printf("  Signed valid   : %d\n", r.SignedValid)
	if r.SignedInvalid > 0 {
		fmt.Printf("  Signed INVALID : %d  <-- row content was modified after signing\n", r.SignedInvalid)
	} else {
		fmt.Printf("  Signed INVALID : %d\n", r.SignedInvalid)
	}
	fmt.Printf("  Unsigned       : %d\n", r.Unsigned)
	fmt.Println()
	plural := "ies"
	if r.DeletionLogEntries == 1 {
		plural = "y"
	}
	fmt.Printf("  Deletion log   : %d entr%s\n", r.DeletionLogEntries, plural)
	if r.DeletionLogMostRecent != nil {
		fmt.Printf("  Most recent    : %s\n", *r.DeletionLogMostRecent)
	}
	fmt.Println()
	auditVerifyPrintChain(r)
	fmt.Println("  Guarantee boundary:")
	fmt.Println("    Per-row Ed25519 signatures make tampering with a row's content detectable")
	fmt.Println("    on signed rows. Rows written before keys were configured (or before")
	fmt.Println("    v0.13.0) are unsigned -- unsigned rows are expected and are not failures.")
	fmt.Println("    Deletion of whole rows is tracked by the deletion log (above), not")
	fmt.Println("    cryptographically prevented.")
	fmt.Println()
	auditVerifyPrintVerdict(r)
	fmt.Println()
}

func auditVerifyPrintChain(r auditVerifyResult) {
	if r.ChainedRows == 0 && (r.StateSig == "" || r.StateSig == "none") {
		return
	}
	fmt.Printf("  Chained rows   : %d (signed state: %s)\n", r.ChainedRows, r.StateSig)
	fmt.Printf("  Tip            : seq %d  hash %s\n", r.TipSeq, r.TipHash)
	fmt.Printf("  Content issues : %d mismatch, %d unverifiable, %d chain break(s)\n", r.ContentMismatch, r.ContentUnverifiable, r.ChainBreaks)
	fmt.Printf("  Gaps           : %d recorded, %d unrecorded\n", r.GapsRecorded, r.GapsUnrecorded)
	fmt.Printf("  Unsealed       : %d\n", r.Unsealed)
	if r.TipLost > 0 {
		fmt.Printf("  Tip lost       : %d (acknowledged by an operator)\n", r.TipLost)
	}
	fmt.Println()
}

func auditVerifyPrintVerdict(r auditVerifyResult) {
	if r.SignedInvalid > 0 {
		fmt.Printf("  RESULT: FAIL -- %d row(s) have invalid signatures.\n", r.SignedInvalid)
		auditVerifyPrintInvalidIDs(r.InvalidRowIDs)
	} else if r.SignedValid > 0 {
		fmt.Println("  RESULT: OK -- all signed rows verified.")
	} else {
		fmt.Println("  RESULT: OK -- no signed rows to verify (no keys configured or no signed rows yet).")
	}
}

func auditVerifyPrintInvalidIDs(ids []string) {
	show := ids
	if len(show) > 10 {
		show = show[:10]
	}
	if len(show) > 0 {
		suffix := ""
		if len(ids) > 10 {
			suffix = " ..."
		}
		fmt.Printf("  Invalid row IDs: %s%s\n", strings.Join(show, ", "), suffix)
	}
}

func newAuditVerifyCmd() *cobra.Command {
	var (
		jsonOut bool
		dbPath  string
		strict  bool
		pubKeys []string
	)
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify Ed25519 signatures on all audit log rows",
		Long: "Verify Ed25519 signatures on every row in the local audit log.\n\n" +
			"For each row:\n" +
			"  signed+valid   : signature matches the local public key\n" +
			"  signed+INVALID : signature present but verification failed (content was tampered)\n" +
			"  unsigned       : no signature (pre-key or pre-v0.13.0 row; expected, not a failure)\n\n" +
			"Exit code: 1 if any signed rows have invalid signatures.\n" +
			"Unsigned rows are NOT failures.\n\n" +
			"Sealed rows (the audit hash chain) are checked too: row content against its sealed\n" +
			"hash, the links between rows, gaps, and the signed chain state. Exit code 1 also on a\n" +
			"content mismatch, chain break, unrecorded gap, unsigned head move, tip mismatch or\n" +
			"missing tip, a bad chain state signature, or a seal key with no public key.\n" +
			"--strict also fails on recorded gaps, recorded head moves and an unsealed row older\n" +
			"than 10 minutes. Record tip_seq and tip_hash off the box: a rollback to an earlier\n" +
			"saved state cannot be seen locally.\n\n" +
			"Verify yourself (offline, no network required):\n" +
			"  ssg audit verify --json\n" +
			"  tcpdump -i any -n 'port 443 or port 80' &  # observe zero egress\n" +
			"  ssg audit verify",
		RunE: func(_ *cobra.Command, _ []string) error {
			return auditRunVerifyOpts(dbPath, jsonOut, auditVerifyOpts{strict: strict, publicKeys: pubKeys})
		},
	}
	f := cmd.Flags()
	f.BoolVar(&strict, "strict", false, "also fail on recorded gaps, recorded head moves and an unsealed row older than 10 minutes")
	f.StringArrayVar(&pubKeys, "public-key", nil, "audit keyring file whose public seal keys verify the chain state (repeatable, for offline use)")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.StringVar(&dbPath, "db", "", "path to audit SQLite database (default: ~/.sigmashake/rules.db)")
	return cmd
}

type auditBlockedJSON struct {
	Decision  string  `json:"decision"`
	Tool      string  `json:"tool"`
	Command   string  `json:"command"`
	RuleID    *string `json:"rule_id"`
	Timestamp int64   `json:"timestamp"`
	Time      string  `json:"time"`
	SessionID string  `json:"session_id,omitempty"`
	Reason    string  `json:"reason,omitempty"`
	Source    string  `json:"source,omitempty"`
	Family    string  `json:"family,omitempty"`
}

const auditBlockedDefaultLimit = 100

const auditBlockedInputMax = 200

func auditBlockedInputMaxFor(full bool) int {
	if full {
		return math.MaxInt
	}
	return auditBlockedInputMax
}

func newBlockedCmd() *cobra.Command {
	var (
		showAll bool
		jsonOut bool
		full    bool
		limit   int
	)
	cmd := &cobra.Command{
		Use:   "blocked",
		Short: "Show blocked/forced commands from this session",
		Long: "Show blocked/forced commands from this session.\n\n" +
			"Each command is cut at 200 characters. Use --full to print the whole stored\n" +
			"command. The store keeps the command with secrets already masked, and --full\n" +
			"never shows more than the store holds.",
		RunE: func(_ *cobra.Command, _ []string) error {
			if limit < 0 {
				return fmt.Errorf("blocked: --limit must be 0 (no cap) or a positive number, got %d", limit)
			}
			return auditRunBlockedLimit(showAll, jsonOut, limit, full)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&showAll, "all", false, "show all-time blocked commands (not just this session)")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&full, "full", false, "print the whole stored (masked) command, not the first 200 characters")
	f.IntVar(&limit, "limit", auditBlockedDefaultLimit, "max rows to show, newest first (0 = no cap)")
	return cmd
}

func auditRunBlocked(showAll, jsonOut bool) error {
	return auditRunBlockedLimit(showAll, jsonOut, auditBlockedDefaultLimit, false)
}

func auditHasColumn(database *db.DB, col string) bool {
	rows, err := database.SQLDB().Query(`PRAGMA table_info(audit_log)`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false
		}
		if name == col {
			return true
		}
	}
	return false
}

func auditRunBlockedLimit(showAll, jsonOut bool, limit int, full bool) error {
	since, scope := auditBlockedWindow(showAll)

	database, err := db.OpenReadOnly(config.DBPath())
	if err != nil {
		return fmt.Errorf("blocked: failed to read blocked commands: %w", err)
	}
	defer database.Close()

	rows, err := auditBlockedOpenRows(database, since, limit)
	if err != nil {
		return err
	}
	defer rows.Close()

	collected, err := auditBlockedCollect(rows)
	if err != nil {
		return err
	}

	if jsonOut {
		auditBlockedPrintJSON(collected, auditBlockedInputMaxFor(full))
		return nil
	}
	auditBlockedPrintHuman(collected, scope, auditBlockedInputMaxFor(full))
	return nil
}

type auditBlockedRow struct {
	tool, input, decision string
	ruleID, sessionID     sql.NullString
	reason                sql.NullString
	timestamp             int64
}

func auditBlockedWindow(showAll bool) (int64, string) {
	if showAll {
		return 0, "all time"
	}
	return auditReadSessionStart(time.Now().Unix() - 3600), "this session"
}

func auditBlockedOpenRows(database *db.DB, since int64, limit int) (*sql.Rows, error) {
	sessionExpr := "NULL"
	if auditHasColumn(database, "session_id") {
		sessionExpr = "session_id"
	}
	reasonExpr := "NULL"
	if auditHasColumn(database, "reason") {
		reasonExpr = "reason"
	}
	query := `SELECT tool, input, rule_id, decision, timestamp, ` + sessionExpr + `, ` + reasonExpr + `
			 FROM audit_log
			 WHERE decision IN ('block', 'force') AND timestamp >= ?
			 ORDER BY timestamp DESC, rowid DESC`
	args := []any{since}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := database.SQLDB().QueryContext(context.Background(), query, args...)
	if err != nil {
		return nil, fmt.Errorf("blocked: %w", err)
	}
	return rows, nil
}

func auditBlockedCollect(rows *sql.Rows) ([]auditBlockedRow, error) {
	var collected []auditBlockedRow
	for rows.Next() {
		var b auditBlockedRow
		if err := rows.Scan(&b.tool, &b.input, &b.ruleID, &b.decision, &b.timestamp, &b.sessionID, &b.reason); err != nil {
			return nil, fmt.Errorf("blocked: %w", err)
		}
		collected = append(collected, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("blocked: %w", err)
	}
	return collected, nil
}

func auditBlockedPrintJSON(collected []auditBlockedRow, inputMax int) {
	out := make([]auditBlockedJSON, 0, len(collected))
	for _, b := range collected {
		j := auditBlockedJSON{
			Decision:  b.decision,
			Tool:      b.tool,
			Command:   auditSummarizeInput(b.input, inputMax),
			Timestamp: b.timestamp,
			Time:      auditISOTime(b.timestamp),
		}
		if b.ruleID.Valid {
			v := b.ruleID.String
			j.RuleID = &v
		}
		if b.sessionID.Valid {
			j.SessionID = b.sessionID.String
		}
		auditBlockedAttribute(&j, b)
		out = append(out, j)
	}
	bs, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(bs))
}

func auditBlockedAttribute(j *auditBlockedJSON, b auditBlockedRow) {
	if b.reason.Valid {
		j.Reason = db.PrepareAuditReason(b.reason.String)
	}
	if fam := goengine.HardBlockFamily(b.ruleID.String, j.Reason); fam != "" {
		j.Source = "hardblock"
		j.Family = fam
	}
}

func auditBlockedPrintHuman(collected []auditBlockedRow, scope string, inputMax int) {
	if len(collected) == 0 {
		fmt.Printf("\nNo blocked commands (%s).\n\n", scope)
		return
	}
	fmt.Printf("\nBlocked Commands (%s)\n\n", scope)
	for i, b := range collected {
		cmdStr := auditSummarizeInput(b.input, inputMax)
		fmt.Printf("  %d. [%s] %s\n", i+1, b.decision, cmdStr)
		if b.ruleID.Valid && b.ruleID.String != "" {
			fmt.Printf("     Rule: %s\n", b.ruleID.String)
		}
		fmt.Printf("     Tool: %s  |  Time: %s\n", b.tool, auditLocalTime(b.timestamp))
		fmt.Println()
	}
	plural := "s"
	if len(collected) == 1 {
		plural = ""
	}
	fmt.Printf("%d blocked command%s. Run manually if needed.\n\n", len(collected), plural)
}

func newCostCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cost",
		Short: "Local spend ledger + budget (per-tool USD attribution)",
		Long: "ssg cost — local spend ledger + budget\n\n" +
			"Usage:\n" +
			"  ssg cost summary [--by=client|tool|capability|decision] [--since=Nd] [--json]\n" +
			"  ssg cost budget [--json]",
		RunE: unknownSubcommandRunE,
	}
	cmd.AddCommand(newCostSummaryCmd(), newCostBudgetCmd())
	return cmd
}

func newCostSummaryCmd() *cobra.Command {
	var (
		by      string
		since   string
		limit   int
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "summary",
		Short: "Summarize spend by dimension (client|tool|capability|decision)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return auditRunCostSummary(by, since, limit, jsonOut)
		},
	}
	f := cmd.Flags()
	f.StringVar(&by, "by", "tool", "dimension: client|tool|capability|decision")
	f.StringVar(&since, "since", "", "window, e.g. 7d (default 7d)")
	f.IntVar(&limit, "limit", costSummaryDefaultLim, "max rows")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newCostBudgetCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "budget",
		Short: "Show budget config + spend snapshot vs configured limits",
		RunE: func(_ *cobra.Command, _ []string) error {
			return auditRunCostBudget(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

var auditSummaryDimensions = []string{"client", "tool", "capability", "decision"}

func auditIsSummaryDimension(s string) bool { return matchesAnyAudit(s, auditSummaryDimensions) }

var auditSinceDaysRe = lazyRe(`^(\d+)d$`)

func auditParseSince(raw string) (int64, string) {
	days := costDefaultWindowDays
	raw = strings.TrimSpace(raw)
	if raw != "" {
		if m := auditSinceDaysRe().FindStringSubmatch(raw); m != nil {
			if d, err := strconv.Atoi(m[1]); err == nil {
				days = d
			}
		} else if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			days = n
		}
	}
	sinceTs := time.Now().Unix() - int64(days)*86_400
	return sinceTs, fmt.Sprintf("%dd", days)
}

func auditFmtUSD(n float64) string {
	if n >= 100 {
		return fmt.Sprintf("$%.2f", n)
	}
	if n >= 1 {
		return fmt.Sprintf("$%.3f", n)
	}
	return fmt.Sprintf("$%.4f", n)
}

func auditFmtCap(n *float64) string {
	if n == nil {
		return "   —"
	}
	return auditFmtUSD(*n)
}

type auditSummaryRow struct {
	Key   string  `json:"key"`
	Count int64   `json:"count"`
	USD   float64 `json:"usd"`
}

func auditRunCostSummary(by, since string, limit int, jsonOut bool) error {
	dimension, err := auditCostResolveDimension(by)
	if err != nil {
		return err
	}
	if limit <= 0 {
		limit = costSummaryDefaultLim
	}
	sinceTs, label := auditParseSince(since)

	database, err := db.Open(config.DBPath())
	if err != nil {
		auditCostReportDBUnavailable(err, jsonOut)
		return nil
	}
	defer database.Close()

	if err := database.EnsureCostLedger(context.Background()); err != nil {
		return fmt.Errorf("cost: %w", err)
	}

	summaryRows, err := auditCostSummaryRows(database, dimension, sinceTs, limit)
	if err != nil {
		return err
	}

	totalCount, totalUSD, err := auditCostTotalsSince(database, sinceTs)
	if err != nil {
		return err
	}

	if jsonOut {
		payload := map[string]any{
			"window":    label,
			"since_ts":  sinceTs,
			"dimension": dimension,
			"total":     map[string]any{"count": totalCount, "usd": totalUSD},
			"rows":      auditEnsureRows(summaryRows),
		}
		b, _ := json.Marshal(payload)
		fmt.Println(string(b))
		return nil
	}

	auditPrintSummaryPretty(dimension, label, summaryRows, totalUSD, totalCount)
	return nil
}

func auditCostResolveDimension(by string) (string, error) {
	dimension := strings.TrimSpace(by)
	if dimension == "" {
		dimension = "tool"
	}
	if !auditIsSummaryDimension(dimension) {
		return "", fmt.Errorf("cost: invalid --by value '%s'. expected one of: client, tool, capability, decision", dimension)
	}
	return dimension, nil
}

func auditCostReportDBUnavailable(err error, jsonOut bool) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"error": fmt.Sprintf("Database unavailable: %v", err)})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintf(os.Stderr, "Database unavailable: %v\n", err)
	fmt.Println("Run \"ssg init\" to initialize SigmaShake.")
}

func auditCostSummaryRows(database *db.DB, dimension string, sinceTs int64, limit int) ([]auditSummaryRow, error) {
	rows, err := database.SQLDB().QueryContext(context.Background(),
		fmt.Sprintf(`SELECT COALESCE(%s, '(none)') as key, COUNT(*) as cnt, SUM(usd) as usd
			 FROM cost_ledger WHERE ts >= ? GROUP BY key ORDER BY usd DESC LIMIT ?`, dimension),
		sinceTs, limit)
	if err != nil {
		return nil, fmt.Errorf("cost: %w", err)
	}
	var summaryRows []auditSummaryRow
	for rows.Next() {
		var key string
		var cnt int64
		var usd sql.NullFloat64
		if scanErr := rows.Scan(&key, &cnt, &usd); scanErr != nil {
			rows.Close()
			return nil, fmt.Errorf("cost: %w", scanErr)
		}
		summaryRows = append(summaryRows, auditSummaryRow{Key: key, Count: cnt, USD: usd.Float64})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cost: %w", err)
	}
	return summaryRows, nil
}

func auditCostTotalsSince(database *db.DB, sinceTs int64) (int64, float64, error) {
	var totalCount int64
	var totalUSD float64
	row := database.SQLDB().QueryRowContext(context.Background(),
		`SELECT COUNT(*) as cnt, COALESCE(SUM(usd), 0) as usd FROM cost_ledger WHERE ts >= ?`, sinceTs)
	if scanErr := row.Scan(&totalCount, &totalUSD); scanErr != nil {
		return 0, 0, fmt.Errorf("cost: %w", scanErr)
	}
	return totalCount, totalUSD, nil
}

func auditEnsureRows(r []auditSummaryRow) []auditSummaryRow {
	if r == nil {
		return []auditSummaryRow{}
	}
	return r
}

func auditPrintSummaryPretty(dimension, windowLabel string, rows []auditSummaryRow, totalUSD float64, totalCount int64) {
	fmt.Println()
	fmt.Printf("ssg Cost Summary  —  by %s  ·  last %s\n", dimension, windowLabel)
	fmt.Println()
	if len(rows) == 0 {
		fmt.Println("  (no cost rows yet — run a few evals first)")
		fmt.Println()
		return
	}
	keyWidth := len(dimension)
	for _, r := range rows {
		if len(r.Key) > keyWidth {
			keyWidth = len(r.Key)
		}
	}
	fmt.Printf("  %s   %8s   %10s\n", padRight(dimension, keyWidth), "evals", "usd")
	fmt.Printf("  %s   %s   %s\n", strings.Repeat("-", keyWidth), strings.Repeat("-", 8), strings.Repeat("-", 10))
	for _, r := range rows {
		fmt.Printf("  %s   %8s   %10s\n", padRight(r.Key, keyWidth), auditCommaInt(r.Count), auditFmtUSD(r.USD))
	}
	fmt.Printf("  %s   %s   %s\n", strings.Repeat("-", keyWidth), strings.Repeat("-", 8), strings.Repeat("-", 10))
	fmt.Printf("  %s   %8s   %10s\n", padRight("total", keyWidth), auditCommaInt(totalCount), auditFmtUSD(totalUSD))
	fmt.Println()
}

func auditCommaInt(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if neg {
		out = "-" + out
	}
	return out
}

type auditBudgetCaps struct {
	SessionUsd *float64 `json:"sessionUsd"`
	DailyUsd   *float64 `json:"dailyUsd"`
	WeeklyUsd  *float64 `json:"weeklyUsd"`
	MonthlyUsd *float64 `json:"monthlyUsd"`
}

type auditBudgetConfig struct {
	Mode      string                     `json:"mode"`
	WarnAtPct float64                    `json:"warnAtPct"`
	Global    auditBudgetCaps            `json:"global"`
	PerClient map[string]auditBudgetCaps `json:"perClient"`
	UpdatedAt int64                      `json:"updatedAt"`
}

type auditBudgetSpend struct {
	SessionUsd float64 `json:"sessionUsd"`
	DailyUsd   float64 `json:"dailyUsd"`
	WeeklyUsd  float64 `json:"weeklyUsd"`
	MonthlyUsd float64 `json:"monthlyUsd"`
}

type auditScopeSnapshot struct {
	Scope  string           `json:"scope"`
	Client *string          `json:"client"`
	Caps   auditBudgetCaps  `json:"caps"`
	Spend  auditBudgetSpend `json:"spend"`
}

type auditBudgetSnapshot struct {
	Mode        string               `json:"mode"`
	WarnAtPct   float64              `json:"warnAtPct"`
	GeneratedAt int64                `json:"generatedAt"`
	Global      auditScopeSnapshot   `json:"global"`
	Clients     []auditScopeSnapshot `json:"clients"`
}

var auditBudgetModes = []string{"off", "monitor", "warn", "enforce"}
var auditClientIDRe = lazyRe(`^[a-zA-Z0-9._:-]{1,64}$`)

func auditCoerceCap(v any) *float64 {
	if v == nil {
		return nil
	}
	var n float64
	switch t := v.(type) {
	case float64:
		n = t
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return nil
		}
		n = f
	case string:
		if t == "" {
			return nil
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return nil
		}
		n = f
	default:
		return nil
	}
	if n <= 0 {
		return nil
	}
	if n > 1_000_000_000 {
		n = 1_000_000_000
	}
	return &n
}

func auditCoerceCaps(raw any) auditBudgetCaps {
	o, _ := raw.(map[string]any)
	return auditBudgetCaps{
		SessionUsd: auditCoerceCap(o["sessionUsd"]),
		DailyUsd:   auditCoerceCap(o["dailyUsd"]),
		WeeklyUsd:  auditCoerceCap(o["weeklyUsd"]),
		MonthlyUsd: auditCoerceCap(o["monthlyUsd"]),
	}
}

func auditCapsEmpty(c auditBudgetCaps) bool {
	return c.SessionUsd == nil && c.DailyUsd == nil && c.WeeklyUsd == nil && c.MonthlyUsd == nil
}

func auditDefaultBudgetConfig() auditBudgetConfig {
	return auditBudgetConfig{
		Mode:      "off",
		WarnAtPct: 0.8,
		Global:    auditBudgetCaps{},
		PerClient: map[string]auditBudgetCaps{},
		UpdatedAt: 0,
	}
}

func auditSanitizeBudgetConfig(raw map[string]any) auditBudgetConfig {
	cfg := auditDefaultBudgetConfig()
	if raw == nil {
		return cfg
	}
	if m, ok := raw["mode"].(string); ok && matchesAnyAudit(m, auditBudgetModes) {
		cfg.Mode = m
	}
	if f, isF := raw["warnAtPct"].(float64); isF && f > 0 && f <= 1 {
		cfg.WarnAtPct = f
	}
	cfg.Global = auditCoerceCaps(raw["global"])
	cfg.PerClient = auditSanitizePerClientCaps(raw["perClient"])
	if u, ok := raw["updatedAt"].(float64); ok {
		cfg.UpdatedAt = int64(u)
	}
	return cfg
}

func auditSanitizePerClientCaps(raw any) map[string]auditBudgetCaps {
	perClient := map[string]auditBudgetCaps{}
	per, ok := raw.(map[string]any)
	if !ok {
		return perClient
	}
	for key, val := range per {
		if !auditClientIDRe().MatchString(key) {
			continue
		}
		caps := auditCoerceCaps(val)
		if !auditCapsEmpty(caps) {
			perClient[key] = caps
		}
	}
	return perClient
}

func auditReadBudgetConfig() auditBudgetConfig {
	path := config.Path("budget.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return auditDefaultBudgetConfig()
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return auditDefaultBudgetConfig()
	}
	return auditSanitizeBudgetConfig(raw)
}

func auditStartOfMonthSec(now time.Time) int64 {
	d := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	return d.Unix()
}

func auditStartOfDaySec(now time.Time) int64 {
	d := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return d.Unix()
}

func auditWindowStartSec(window string, now time.Time) int64 {
	switch window {
	case "daily":
		return auditStartOfDaySec(now)
	case "weekly":
		return now.Unix() - 7*86_400
	case "monthly":
		return auditStartOfMonthSec(now)
	default:
		return 0
	}
}

func auditUsdSince(database *db.DB, sinceTs int64, client string) float64 {
	var usd float64
	if client != "" {
		row := database.SQLDB().QueryRowContext(context.Background(),
			`SELECT COALESCE(SUM(usd), 0) FROM cost_ledger WHERE ts >= ? AND client = ?`, sinceTs, client)
		_ = row.Scan(&usd)
		return usd
	}
	row := database.SQLDB().QueryRowContext(context.Background(),
		`SELECT COALESCE(SUM(usd), 0) FROM cost_ledger WHERE ts >= ?`, sinceTs)
	_ = row.Scan(&usd)
	return usd
}

func auditClientsSince(database *db.DB, sinceTs int64) []string {
	rows, err := database.SQLDB().QueryContext(context.Background(),
		`SELECT DISTINCT COALESCE(client, '(unknown)') as client FROM cost_ledger WHERE ts >= ? ORDER BY client`, sinceTs)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil {
			out = append(out, c)
		}
	}
	return out
}

func auditComputeScopeSpend(database *db.DB, client string, now time.Time) auditBudgetSpend {
	return auditBudgetSpend{
		SessionUsd: 0,
		DailyUsd:   auditUsdSince(database, auditWindowStartSec("daily", now), client),
		WeeklyUsd:  auditUsdSince(database, auditWindowStartSec("weekly", now), client),
		MonthlyUsd: auditUsdSince(database, auditWindowStartSec("monthly", now), client),
	}
}

func auditComputeBudgetSnapshot(database *db.DB, cfg auditBudgetConfig, now time.Time, clientList []string) auditBudgetSnapshot {
	global := auditScopeSnapshot{
		Scope:  "global",
		Client: nil,
		Caps:   cfg.Global,
		Spend:  auditComputeScopeSpend(database, "", now),
	}

	seen := map[string]bool{}
	var order []string
	cfgKeys := make([]string, 0, len(cfg.PerClient))
	for c := range cfg.PerClient {
		cfgKeys = append(cfgKeys, c)
	}
	sort.Strings(cfgKeys)
	for _, c := range cfgKeys {
		if !seen[c] {
			seen[c] = true
			order = append(order, c)
		}
	}
	for _, c := range clientList {
		if c != "" && c != "(unknown)" && !seen[c] {
			seen[c] = true
			order = append(order, c)
		}
	}

	clients := make([]auditScopeSnapshot, 0, len(order))
	for _, c := range order {
		caps, ok := cfg.PerClient[c]
		if !ok {
			caps = auditBudgetCaps{}
		}
		cc := c
		clients = append(clients, auditScopeSnapshot{
			Scope:  "client",
			Client: &cc,
			Caps:   caps,
			Spend:  auditComputeScopeSpend(database, c, now),
		})
	}

	return auditBudgetSnapshot{
		Mode:        cfg.Mode,
		WarnAtPct:   cfg.WarnAtPct,
		GeneratedAt: now.UnixMilli(),
		Global:      global,
		Clients:     clients,
	}
}

func auditRunCostBudget(jsonOut bool) error {
	cfg := auditReadBudgetConfig()

	database, err := db.Open(config.DBPath())
	if err != nil {
		auditCostBudgetReportDBUnavailable(cfg, err, jsonOut)
		return nil
	}
	defer database.Close()

	if err := database.EnsureCostLedger(context.Background()); err != nil {
		return fmt.Errorf("cost: %w", err)
	}

	now := time.Now()
	clients := auditClientsSince(database, auditStartOfMonthSec(now))
	snapshot := auditComputeBudgetSnapshot(database, cfg, now, clients)

	if jsonOut {
		b, _ := json.Marshal(map[string]any{"config": cfg, "snapshot": snapshot})
		fmt.Println(string(b))
		return nil
	}

	auditCostBudgetPrintHeader(cfg)
	auditCostBudgetPrintScopes(snapshot)
	return nil
}

func auditCostBudgetReportDBUnavailable(cfg auditBudgetConfig, err error, jsonOut bool) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"config": cfg, "snapshot": nil, "error": err.Error()})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintf(os.Stderr, "Database unavailable: %v\n", err)
}

func auditCostBudgetPrintHeader(cfg auditBudgetConfig) {
	fmt.Println()
	fmt.Printf("ssg Spend Limits  —  mode: %s  ·  warn at %d%%\n", cfg.Mode, int(cfg.WarnAtPct*100+0.5))
	if cfg.Mode == "off" {
		fmt.Println("  (enforcement is OFF — spend is shown for reference only. Enable a mode")
		fmt.Println("   on the Spending Limits dashboard page or via POST /api/json/budget.)")
	}
	fmt.Println()
}

func auditCostBudgetScopeLabel(s auditScopeSnapshot) string {
	if s.Client != nil {
		return *s.Client
	}
	return "global"
}

func auditCostBudgetPrintScopes(snapshot auditBudgetSnapshot) {
	scopes := append([]auditScopeSnapshot{snapshot.Global}, snapshot.Clients...)
	nameW := 6
	for _, s := range scopes {
		if label := auditCostBudgetScopeLabel(s); len(label) > nameW {
			nameW = len(label)
		}
	}
	cell := func(spend float64, capUSD *float64) string {
		return auditFmtUSD(spend) + " / " + auditFmtCap(capUSD)
	}
	fmt.Printf("  %s   %-18s   %-18s   %-18s\n", padRight("scope", nameW), "today", "last 7 days", "this month")
	fmt.Printf("  %s   %s   %s   %s\n", strings.Repeat("-", nameW), strings.Repeat("-", 18), strings.Repeat("-", 18), strings.Repeat("-", 18))
	for _, s := range scopes {
		fmt.Printf("  %s   %-18s   %-18s   %-18s\n",
			padRight(auditCostBudgetScopeLabel(s), nameW),
			cell(s.Spend.DailyUsd, s.Caps.DailyUsd),
			cell(s.Spend.WeeklyUsd, s.Caps.WeeklyUsd),
			cell(s.Spend.MonthlyUsd, s.Caps.MonthlyUsd))
	}
	fmt.Println()
}

func auditMachineID() string {
	host, _ := os.Hostname()
	username := ""
	if u, err := user.Current(); err == nil {
		username = u.Username
	}
	sum := sha256.Sum256([]byte(host + ":" + username))
	return hex.EncodeToString(sum[:])[:16]
}

func newAuditSyncCmd() *cobra.Command {
	var (
		dryRun bool
		quiet  bool
		urlArg string
		org    string
	)
	cmd := &cobra.Command{
		Use:   "audit-sync",
		Short: "Push unsynced local audit log entries to a configured audit endpoint",
		RunE: func(_ *cobra.Command, _ []string) error {
			return auditRunSync(dryRun, quiet, urlArg, org)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&dryRun, "dry-run", false, "preview without sending")
	f.BoolVarP(&quiet, "quiet", "q", false, "suppress output")
	f.StringVar(&urlArg, "url", "", "override endpoint")
	f.StringVar(&org, "org", "", "sync under org scope (defaults to $SSG_SYNC_ORG)")
	return cmd
}

type auditSyncEntry struct {
	Timestamp    string  `json:"timestamp"`
	Tool         string  `json:"tool"`
	Capability   string  `json:"capability"`
	Decision     string  `json:"decision"`
	RuleID       *string `json:"rule_id"`
	InputSummary string  `json:"input_summary"`
	Client       string  `json:"client"`
	SSGVersion   string  `json:"ssg_version"`
}

var orgSlugRE = lazyRe(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)

func auditRunSync(dryRun, quiet bool, urlArg, org string) error {
	org = auditSyncResolveOrg(org)

	token := hubReadAuthToken()
	if token == "" {
		return auditSyncNotAuthenticated(quiet)
	}

	endpoint := auditSyncResolveEndpoint(urlArg)
	if endpoint == "" {
		if !quiet {
			fmt.Fprintf(os.Stderr, "audit-sync: %s\n", errHubDiscontinued)
		}
		return fmt.Errorf("audit-sync: %w", errHubDiscontinued)
	}

	database, err := db.Open(config.DBPath())
	if err != nil {
		if !quiet {
			fmt.Fprintf(os.Stderr, "Failed to open audit_log: %v\n", err)
		}
		return fmt.Errorf("audit-sync: %w", err)
	}
	defer database.Close()

	collected, undecryptable, proceed := auditSyncCollectPending(database, quiet)
	if !proceed {
		return nil
	}
	if len(collected) == 0 {
		return auditSyncUndecryptable(undecryptable, quiet)
	}

	auditSyncPrintSyncing(len(collected), endpoint, quiet)

	if dryRun {
		auditSyncPrintDryRun(collected, endpoint, org)
		return auditSyncUndecryptable(undecryptable, quiet)
	}
	if err := auditSyncPost(database, collected, endpoint, token, org, quiet); err != nil {
		return err
	}
	return auditSyncUndecryptable(undecryptable, quiet)
}

type auditSyncRow struct {
	rowid                     int64
	id, tool, input, decision string
	ruleID, client            sql.NullString
	timestamp                 int64
}

func auditSyncResolveOrg(org string) string {
	if org == "" {
		org = strings.TrimSpace(os.Getenv("SSG_SYNC_ORG"))
	}
	if org != "" && !orgSlugRE().MatchString(org) {
		org = ""
	}
	return org
}

func auditSyncNotAuthenticated(quiet bool) error {
	msg := "Not authenticated. Set SSG_API_KEY."
	if !quiet {
		fmt.Fprintln(os.Stderr, msg)
	}
	return fmt.Errorf("audit-sync: %s", msg)
}

func auditSyncResolveEndpoint(urlArg string) string {
	endpoint := urlArg
	if endpoint == "" {
		endpoint = os.Getenv("SSG_AUDIT_SYNC_URL")
	}
	return endpoint
}

func auditSyncReportReadFailure(err error, quiet bool) {
	if !quiet {
		fmt.Fprintf(os.Stderr, "Failed to read audit_log: %v\n", err)
	}
}

func auditSyncCollectPending(database *db.DB, quiet bool) ([]auditSyncRow, int, bool) {
	var collected []auditSyncRow
	undecryptable := 0
	afterTS, afterRowid := int64(math.MinInt64), int64(0)
	for len(collected) < syncBatchSize {
		want := syncBatchSize - len(collected)
		page, err := auditSyncReadPage(database, afterTS, afterRowid, want)
		if err != nil {
			auditSyncReportReadFailure(err, quiet)
			return nil, 0, false
		}
		for _, r := range page {
			if auditcrypt.IsCiphertext(r.input) {
				undecryptable++
			} else {
				collected = append(collected, r)
			}
		}
		if len(page) < want {
			break
		}
		last := page[len(page)-1]
		afterTS, afterRowid = last.timestamp, last.rowid
	}

	if len(collected) == 0 && undecryptable == 0 {
		if !quiet {
			fmt.Println("No pending audit entries to sync.")
		}
		return nil, 0, false
	}
	return collected, undecryptable, true
}

func auditSyncReadPage(database *db.DB, afterTS, afterRowid int64, limit int) ([]auditSyncRow, error) {
	rows, err := database.SQLDB().QueryContext(context.Background(),
		`SELECT rowid, id, tool, input, rule_id, decision, timestamp, client
			 FROM audit_log WHERE synced = 0 AND (timestamp, rowid) > (?, ?)
			 ORDER BY timestamp ASC, rowid ASC LIMIT ?`, afterTS, afterRowid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []auditSyncRow
	for rows.Next() {
		var r auditSyncRow
		if err := rows.Scan(&r.rowid, &r.id, &r.tool, &r.input, &r.ruleID, &r.decision, &r.timestamp, &r.client); err != nil {
			return nil, err
		}
		page = append(page, r)
	}
	return page, rows.Err()
}

func auditSyncUndecryptable(n int, quiet bool) error {
	if n == 0 {
		return nil
	}
	msg := fmt.Sprintf("%d rows could not be decrypted (key unavailable); see `ssg audit key status`", n)
	errlog.Error("audit-sync", "audit_sync_undecryptable", "undecryptable", n)
	if !quiet {
		fmt.Fprintln(os.Stderr, msg)
	}
	return fmt.Errorf("audit-sync: %s", msg)
}

func auditSyncPrintSyncing(count int, endpoint string, quiet bool) {
	if quiet {
		return
	}
	plural := "ies"
	if count == 1 {
		plural = "y"
	}
	fmt.Printf("Syncing %d audit entr%s to %s…\n", count, plural, endpoint)
}

func auditSyncPrintDryRun(collected []auditSyncRow, endpoint, org string) {
	fmt.Printf("[dry-run] Would POST %d entries to %s\n", len(collected), endpoint)
	fmt.Printf("[dry-run] machine_id: %s\n", auditMachineID())
	if org != "" {
		fmt.Printf("[dry-run] org_slug: %s\n", org)
	}
	first := collected[0]
	fmt.Printf("[dry-run] Sample entry: {tool:%s decision:%s timestamp:%d}\n", first.tool, first.decision, first.timestamp)
}

func auditSyncPost(database *db.DB, collected []auditSyncRow, endpoint, token, org string, quiet bool) error {
	entries, ids := auditSyncBuildEntries(collected)
	body := auditSyncPayloadBody(entries, org, quiet)

	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("audit-sync: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "ssg/"+Version)
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: time.Duration(syncTimeoutMS) * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		if !quiet {
			fmt.Fprintf(os.Stderr, "Audit sync error: %v\n", err)
		}
		return fmt.Errorf("audit-sync: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return auditSyncHTTPFailure(resp, quiet)
	}

	var result struct {
		OK       bool `json:"ok"`
		Ingested int  `json:"ingested"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(raw, &result)

	if err := auditSyncMarkSynced(database, ids); err != nil {
		return err
	}

	if !quiet {
		fmt.Printf("✓ Synced %d audit entries.\n", result.Ingested)
	}
	return nil
}

func auditSyncBuildEntries(collected []auditSyncRow) ([]auditSyncEntry, []string) {
	ssgClient := os.Getenv("SSG_CLIENT")
	if ssgClient == "" {
		ssgClient = "unknown"
	}
	entries := make([]auditSyncEntry, 0, len(collected))
	var ids []string
	for _, r := range collected {
		entries = append(entries, auditSyncEntryOf(r, ssgClient))
		//goperf:ignore GP003 nil result is kept for empty input; capacity would make it non-nil
		ids = append(ids, r.id)
	}
	return entries, ids
}

func auditSyncEntryOf(r auditSyncRow, ssgClient string) auditSyncEntry {
	client := ssgClient
	if r.client.Valid && r.client.String != "" {
		client = r.client.String
	}
	summary := r.input
	if len(summary) > 200 {
		summary = summary[:200]
	}
	e := auditSyncEntry{
		Timestamp:    auditISOTime(r.timestamp),
		Tool:         r.tool,
		Capability:   auditToolCapability(r.tool),
		Decision:     r.decision,
		InputSummary: summary,
		Client:       client,
		SSGVersion:   Version,
	}
	if r.ruleID.Valid {
		v := r.ruleID.String
		e.RuleID = &v
	}
	return e
}

func auditSyncPayloadBody(entries []auditSyncEntry, org string, quiet bool) []byte {
	payload := map[string]any{
		"machine_id": auditMachineID(),
		"entries":    entries,
	}
	if org != "" {
		payload["org_slug"] = org
		if !quiet {
			fmt.Printf("  org scope: %s\n", org)
		}
	}
	body, _ := json.Marshal(payload)
	return body
}

func auditSyncHTTPFailure(resp *http.Response, quiet bool) error {
	var errBody struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	_ = json.Unmarshal(raw, &errBody)
	detail := errBody.Error
	if detail == "" {
		detail = "(no message)"
	}
	msg := fmt.Sprintf("Audit sync failed: HTTP %d — %s", resp.StatusCode, detail)
	if !quiet {
		fmt.Fprintln(os.Stderr, msg)
	}
	return fmt.Errorf("audit-sync: %s", msg)
}

func auditSyncMarkSynced(database *db.DB, ids []string) error {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	if _, uerr := database.SQLDB().ExecContext(context.Background(),
		fmt.Sprintf("UPDATE audit_log SET synced = 1 WHERE id IN (%s)", placeholders), args...); uerr != nil {
		return fmt.Errorf("audit-sync: mark synced: %w", uerr)
	}
	return nil
}

var auditSinkTypes = []string{"http-json", "splunk-hec", "datadog", "file-jsonl"}

func auditForwardSinksPath() string { return config.Path("log-sinks.json") }

func auditDeadLetterPath() string { return config.Path("audit-sink-dlq.jsonl") }

func auditSinkDirRoot() string {
	if d := os.Getenv("SSG_AUDIT_SINK_DIR"); d != "" {
		return d
	}
	return config.Path("audit-sinks")
}

type auditAuthConfig struct {
	Type     string `json:"type"`
	Token    string `json:"token,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Name     string `json:"name,omitempty"`
	Value    string `json:"value,omitempty"`
}

type auditSinkBatch struct {
	MaxEvents  int `json:"maxEvents"`
	MaxBytes   int `json:"maxBytes"`
	IntervalMs int `json:"intervalMs"`
}

type auditSinkRetry struct {
	MaxAttempts int `json:"maxAttempts"`
	BaseMs      int `json:"baseMs"`
	MaxMs       int `json:"maxMs"`
}

type auditSinkFilter struct {
	Decisions    []string `json:"decisions,omitempty"`
	Tools        []string `json:"tools,omitempty"`
	Clients      []string `json:"clients,omitempty"`
	MaxAgeSecond *int     `json:"maxAgeSeconds,omitempty"`
}

type auditSinkPayload struct {
	Template    any            `json:"template,omitempty"`
	ContentType string         `json:"contentType,omitempty"`
	Extra       map[string]any `json:"extra,omitempty"`
}

type auditLogSink struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Type     string           `json:"type"`
	Enabled  bool             `json:"enabled"`
	Endpoint string           `json:"endpoint,omitempty"`
	Path     string           `json:"path,omitempty"`
	Auth     auditAuthConfig  `json:"auth"`
	Batch    auditSinkBatch   `json:"batch"`
	Retry    auditSinkRetry   `json:"retry"`
	Filter   auditSinkFilter  `json:"filter"`
	Payload  auditSinkPayload `json:"payload"`
	Region   string           `json:"region,omitempty"`
}

type auditLogSinksFile struct {
	Version int            `json:"version"`
	Sinks   []auditLogSink `json:"sinks"`
}

var auditDefaultBatch = auditSinkBatch{MaxEvents: 100, MaxBytes: 1_000_000, IntervalMs: 30_000}
var auditDefaultRetry = auditSinkRetry{MaxAttempts: 5, BaseMs: 1_000, MaxMs: 60_000}

var auditDatadogEndpointByRegion = map[string]string{
	"us1": "https://http-intake.logs.datadoghq.com/api/v2/logs",
	"us3": "https://http-intake.logs.us3.datadoghq.com/api/v2/logs",
	"us5": "https://http-intake.logs.us5.datadoghq.com/api/v2/logs",
	"eu1": "https://http-intake.logs.datadoghq.eu/api/v2/logs",
	"ap1": "https://http-intake.logs.ap1.datadoghq.com/api/v2/logs",
}

func auditStarterTemplate(sinkType string) any {
	event := map[string]any{
		"id":          "{{id}}",
		"tool":        "{{tool}}",
		"decision":    "{{decision}}",
		"rule_id":     "{{rule_id}}",
		"input":       "{{input}}",
		"duration_ns": "{{duration_ns}}",
		"client":      "{{client}}",
		"session_id":  "{{session_id}}",
	}
	splunkEvent := map[string]any{
		"tool":        "{{tool}}",
		"decision":    "{{decision}}",
		"rule_id":     "{{rule_id}}",
		"input":       "{{input}}",
		"duration_ns": "{{duration_ns}}",
		"client":      "{{client}}",
		"session_id":  "{{session_id}}",
	}
	switch sinkType {
	case "http-json":
		return map[string]any{
			"ts": "{{__ts_iso}}", "host": "{{__host}}", "source": "ssg", "event": event,
		}
	case "splunk-hec":
		return map[string]any{
			"time": "{{__ts_epoch}}", "host": "{{__host}}", "source": "ssg",
			"sourcetype": "_json", "event": splunkEvent,
		}
	case "datadog":
		return map[string]any{
			"ddsource": "ssg", "ddtags": "env:dev,service:ssg", "hostname": "{{__host}}",
			"service": "ssg", "message": "{{tool}} → {{decision}}", "ssg_event": event,
		}
	case "file-jsonl":
		return map[string]any{
			"ts": "{{__ts_iso}}", "tool": "{{tool}}", "decision": "{{decision}}",
			"rule_id": "{{rule_id}}", "input": "{{input}}", "duration_ns": "{{duration_ns}}",
			"client": "{{client}}", "session_id": "{{session_id}}",
		}
	}
	return map[string]any{}
}

func auditMakeStarterSink(id, name, sinkType, endpoint, region string) auditLogSink {
	if name == "" {
		name = id
	}
	if endpoint == "" && sinkType == "datadog" && region != "" {
		endpoint = auditDatadogEndpointByRegion[region]
	}
	sink := auditLogSink{
		ID:      id,
		Name:    name,
		Type:    sinkType,
		Enabled: true,
		Auth:    auditAuthConfig{Type: "none"},
		Batch:   auditDefaultBatch,
		Retry:   auditDefaultRetry,
		Filter:  auditSinkFilter{},
		Payload: auditSinkPayload{Template: auditStarterTemplate(sinkType)},
	}
	if endpoint != "" {
		sink.Endpoint = endpoint
	}
	if sinkType == "file-jsonl" {
		sink.Path = filepath.Join(auditSinkDirRoot(), "audit-export.jsonl")
	}
	if region != "" {
		sink.Region = region
	}
	return sink
}

func auditLoadLogSinks() auditLogSinksFile {
	file := auditLogSinksFile{Version: 1, Sinks: []auditLogSink{}}
	data, err := os.ReadFile(auditForwardSinksPath())
	if err != nil {
		return file
	}
	var raw auditLogSinksFile
	if json.Unmarshal(data, &raw) != nil {
		return file
	}
	if raw.Sinks == nil {
		raw.Sinks = []auditLogSink{}
	}
	raw.Version = 1
	return raw
}

func auditSaveLogSinks(file auditLogSinksFile) error {
	file.Version = 1
	if file.Sinks == nil {
		file.Sinks = []auditLogSink{}
	}
	b, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	path := auditForwardSinksPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicWrite(path, string(b)+"\n")
}

func auditSinkIDError(id string) error {
	if strings.Contains(id, "#") {
		return fmt.Errorf("audit-forward: sink id %q must not contain '#'", id)
	}
	return nil
}

func auditForwardUpsertSink(sink auditLogSink) error {
	file := auditLoadLogSinks()
	idx := -1
	for i := range file.Sinks {
		if file.Sinks[i].ID == sink.ID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		file.Sinks[idx] = sink
	} else {
		file.Sinks = append(file.Sinks, sink)
	}
	return auditSaveLogSinks(file)
}

func auditForwardRemoveSink(id string) error {
	file := auditLoadLogSinks()
	out := file.Sinks[:0]
	for _, s := range file.Sinks {
		if s.ID != id {
			out = append(out, s)
		}
	}
	file.Sinks = out
	return auditSaveLogSinks(file)
}

func auditFindSink(file auditLogSinksFile, id string) *auditLogSink {
	for i := range file.Sinks {
		if file.Sinks[i].ID == id {
			return &file.Sinks[i]
		}
	}
	return nil
}

func newAuditForwardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "audit-forward",
		Short: "Manage centralized-logging forwarders (Splunk HEC, Datadog, HTTP-JSON, file-JSONL)",
		Long: "Usage: ssg audit-forward <command> [...]\n\n" +
			"Commands:\n" +
			"  list                       Show all destinations + cursor state\n" +
			"  add <id> --type=<type>     Add a new destination\n" +
			"                             Types: " + strings.Join(auditSinkTypes, " | ") + "\n" +
			"  remove <id>                Delete a destination\n" +
			"  enable <id> / disable <id> Toggle delivery\n" +
			"  test <id>                  Send a sample event and print the result\n" +
			"  run [--once] [--interval=<sec>]  Run the forwarder loop\n\n" +
			"Config: " + auditForwardSinksPath(),
		RunE: unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newAuditForwardListCmd(),
		newAuditForwardAddCmd(),
		newAuditForwardRemoveCmd(),
		newAuditForwardEnableCmd(),
		newAuditForwardDisableCmd(),
		newAuditForwardTestCmd(),
		newAuditForwardRunCmd(),
	)
	return cmd
}

func auditFmtOrDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func newAuditForwardListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Show all destinations + cursor state",
		RunE: func(_ *cobra.Command, _ []string) error {
			return auditForwardList()
		},
	}
}

func auditForwardList() error {
	file := auditLoadLogSinks()
	if len(file.Sinks) == 0 {
		fmt.Println("No destinations configured.")
		fmt.Printf("Config: %s\n", auditForwardSinksPath())
		return nil
	}
	database, err := db.Open(config.DBPath())
	if err != nil {
		return fmt.Errorf("audit-forward: %w", err)
	}
	defer database.Close()
	if err := database.EnsureSinkCursor(context.Background()); err != nil {
		return fmt.Errorf("audit-forward: %w", err)
	}

	for _, sink := range file.Sinks {
		cursor := auditGetSinkCursor(database, sink.ID)
		onOff := "off"
		if sink.Enabled {
			onOff = "on "
		}
		endpoint := sink.Endpoint
		if endpoint == "" {
			endpoint = sink.Path
		}
		var lines []string
		lines = append(lines, fmt.Sprintf("[%s] %s", onOff, sink.ID))
		lines = append(lines, "  type     : "+sink.Type)
		lines = append(lines, "  endpoint : "+auditFmtOrDash(endpoint))
		lines = append(lines, "  last     : "+auditFmtOrDash(cursor.lastStatus))
		rowidLine := fmt.Sprintf("             rowid=%d", cursor.lastRowid)
		if cursor.lastSentAt != 0 {
			ageSec := time.Now().Unix() - cursor.lastSentAt
			rowidLine += fmt.Sprintf(" (%ds ago)", ageSec)
		}
		lines = append(lines, rowidLine)
		if cursor.lastError != "" {
			lines = append(lines, "  error    : "+cursor.lastError)
		}
		if cursor.droppedCount != 0 {
			lines = append(lines, fmt.Sprintf("  dropped  : %d", cursor.droppedCount))
		}
		lines = append(lines, auditRoleStreamListLines(file.Sinks, sink,
			auditGetSinkCursor(database, sink.ID+auditOperatorAccessCursorSuffix))...)
		fmt.Println(strings.Join(lines, "\n"))
	}
	return nil
}

type auditForwardAddFlags struct {
	sinkType, endpoint, token string
	pathArg, region, name     string
	disable                   bool
}

func auditForwardAddValidate(id string, fl auditForwardAddFlags) error {
	if !auditRequireAuthForward() {
		return fmt.Errorf("audit-forward: not authenticated. Set SSG_API_KEY.")
	}
	if fl.sinkType == "" || !matchesAnyAudit(fl.sinkType, auditSinkTypes) {
		return fmt.Errorf("audit-forward add requires --type=<%s>", strings.Join(auditSinkTypes, "|"))
	}
	return auditSinkIDError(id)
}

func auditForwardAddBuildSink(id string, fl auditForwardAddFlags) auditLogSink {
	sink := auditMakeStarterSink(id, fl.name, fl.sinkType, fl.endpoint, fl.region)
	if fl.pathArg != "" {
		sink.Path = fl.pathArg
	}
	if fl.token != "" {
		sink.Auth = auditAuthConfig{Type: "bearer", Token: fl.token}
	}
	if fl.disable {
		sink.Enabled = false
	}
	return sink
}

func auditForwardAddRun(id string, fl auditForwardAddFlags) error {
	if err := auditForwardAddValidate(id, fl); err != nil {
		return err
	}
	sink := auditForwardAddBuildSink(id, fl)
	if sink.Type == "file-jsonl" {
		if _, reason := auditResolveSinkFilePath(sink.Path); reason != "" {
			return fmt.Errorf("audit-forward: %s", reason)
		}
	}
	if err := auditForwardUpsertSink(sink); err != nil {
		return fmt.Errorf("audit-forward: %w", err)
	}
	fmt.Printf("Added %s (%s)\n", sink.ID, sink.Type)
	fmt.Printf("Config: %s\n", auditForwardSinksPath())
	fmt.Println("Edit the payload template directly in the JSON file, or use the dashboard.")
	return nil
}

func newAuditForwardAddCmd() *cobra.Command {
	var fl auditForwardAddFlags
	cmd := &cobra.Command{
		Use:   "add <id>",
		Short: "Add a new destination",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return auditForwardAddRun(args[0], fl)
		},
	}
	f := cmd.Flags()
	f.StringVar(&fl.sinkType, "type", "", "sink type: "+strings.Join(auditSinkTypes, "|"))
	f.StringVar(&fl.endpoint, "endpoint", "", "destination URL")
	f.StringVar(&fl.token, "token", "", "bearer token / API key")
	f.StringVar(&fl.pathArg, "path", "", "file-jsonl output path")
	f.StringVar(&fl.region, "region", "", "Datadog region (us1, eu1, …)")
	f.StringVar(&fl.name, "name", "", "display name (defaults to id)")
	f.BoolVar(&fl.disable, "disable", false, "create the sink disabled")
	return cmd
}

func newAuditForwardRemoveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "remove <id>",
		Aliases: []string{"rm", "delete"},
		Short:   "Delete a destination",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if !auditRequireAuthForward() {
				return fmt.Errorf("audit-forward: not authenticated. Set SSG_API_KEY.")
			}
			id := args[0]
			file := auditLoadLogSinks()
			if auditFindSink(file, id) == nil {
				return fmt.Errorf("audit-forward: no destination with id %q", id)
			}
			if err := auditForwardRemoveSinkAndCursors(id); err != nil {
				return fmt.Errorf("audit-forward: %w", err)
			}
			fmt.Printf("Removed %s\n", id)
			return nil
		},
	}
	return cmd
}

func newAuditForwardEnableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "enable <id>",
		Short: "Toggle delivery on",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return auditForwardToggle(args[0], true)
		},
	}
}

func newAuditForwardDisableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "disable <id>",
		Short: "Toggle delivery off",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return auditForwardToggle(args[0], false)
		},
	}
}

func auditForwardToggle(id string, enabled bool) error {
	if !auditRequireAuthForward() {
		return fmt.Errorf("audit-forward: not authenticated. Set SSG_API_KEY.")
	}
	file := auditLoadLogSinks()
	found := auditFindSink(file, id)
	if found == nil {
		return fmt.Errorf("audit-forward: no destination with id %q", id)
	}
	next := *found
	next.Enabled = enabled
	if err := auditForwardUpsertSink(next); err != nil {
		return fmt.Errorf("audit-forward: %w", err)
	}
	if enabled {
		fmt.Printf("Enabled %s\n", id)
	} else {
		fmt.Printf("Disabled %s\n", id)
	}
	return nil
}

func auditRequireAuthForward() bool {
	return hubReadAuthToken() != ""
}

func newAuditForwardTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "test <id>",
		Short: "Send a sample event and print the result",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if !auditRequireAuthForward() {
				return fmt.Errorf("audit-forward: not authenticated. Set SSG_API_KEY.")
			}
			return auditForwardTest(args[0])
		},
	}
}

type auditRowForSink struct {
	rowid      int64
	id         string
	tool       string
	input      *string
	ruleID     *string
	decision   string
	timestamp  int64
	durationNs *int64
	source     *string
	client     *string
	sessionID  *string
	userID     *string
	oa         *db.OperatorAccess
}

func auditForwardTest(id string) error {
	file := auditLoadLogSinks()
	sink := auditFindSink(file, id)
	if sink == nil {
		return fmt.Errorf("audit-forward: no destination with id %q", id)
	}
	cmdInput := `{"command":"ssg audit-forward test"}`
	dur := int64(1_234_567)
	src := "cli"
	cli := "claude-code"
	sess := "test-session"
	sample := auditRowForSink{
		rowid:      0,
		id:         "test-" + strconv.FormatInt(time.Now().UnixMilli(), 36),
		tool:       "Bash",
		input:      &cmdInput,
		ruleID:     nil,
		decision:   "allow",
		timestamp:  time.Now().Unix(),
		durationNs: &dur,
		source:     &src,
		client:     &cli,
		sessionID:  &sess,
		userID:     nil,
	}
	rendered := auditForwardRenderPayload(sink.Payload, sample, *sink)
	fmt.Println("Rendered payload:")
	b, _ := json.MarshalIndent(rendered, "", "  ")
	fmt.Println(string(b))

	result := auditForwardDispatchBatch(*sink, []any{rendered})
	if result.ok {
		fmt.Printf("✓ delivered (HTTP %d)\n", result.status)
		return nil
	}
	errSuffix := ""
	if result.err != "" {
		errSuffix = ": " + result.err
	}
	return fmt.Errorf("audit-forward: ✗ failed (HTTP %d)%s", result.status, errSuffix)
}

func newAuditForwardRunCmd() *cobra.Command {
	var (
		once     bool
		interval int
	)
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the forwarder loop (default: forever)",
		RunE: func(_ *cobra.Command, _ []string) error {
			if !auditRequireAuthForward() {
				return fmt.Errorf("audit-forward: not authenticated. Set SSG_API_KEY.")
			}
			return auditForwardRun(once, interval)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&once, "once", false, "exit after the first tick")
	f.IntVar(&interval, "interval", 30, "tick interval in seconds")
	return cmd
}

func auditForwardRun(once bool, interval int) error {
	if interval < 1 {
		interval = 1
	}
	database, err := db.Open(config.DBPath())
	if err != nil {
		return fmt.Errorf("audit-forward: %w", err)
	}
	defer database.Close()
	if err := database.EnsureSinkCursor(context.Background()); err != nil {
		return fmt.Errorf("audit-forward: %w", err)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	running := true

	for running {
		auditForwardPrintTick(auditForwardTickAll(database))
		if once {
			break
		}
		running = auditForwardWait(interval, sigCh)
	}
	return nil
}

func auditForwardPrintTick(summary []auditTickSummary) {
	tsIso := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	for _, s := range summary {
		line := fmt.Sprintf("%s [%s] %s forwarded=%d dlq=%d", tsIso, s.id, s.status, s.forwarded, s.deadLettered)
		if s.undecryptable > 0 {
			line += fmt.Sprintf(" undecryptable=%d", s.undecryptable)
		}
		if s.err != "" {
			line += " error=" + s.err
		}
		fmt.Println(line)
	}
}

func auditForwardWait(interval int, sigCh <-chan os.Signal) bool {
	for elapsed := 0; elapsed < interval; elapsed++ {
		select {
		case <-sigCh:
			return false
		case <-time.After(time.Second):
		}
	}
	return true
}

type auditSinkCursor struct {
	sinkID       string
	lastRowid    int64
	lastSentAt   int64
	lastStatus   string
	lastError    string
	droppedCount int64
}

func auditGetSinkCursor(database *db.DB, sinkID string) auditSinkCursor {
	cursor := auditSinkCursor{sinkID: sinkID}
	row := database.SQLDB().QueryRowContext(context.Background(),
		`SELECT sink_id, last_rowid, last_sent_at, last_status, last_error, dropped_count
		 FROM audit_sink_cursor WHERE sink_id = ?`, sinkID)
	var lastStatus, lastError sql.NullString
	if err := row.Scan(&cursor.sinkID, &cursor.lastRowid, &cursor.lastSentAt, &lastStatus, &lastError, &cursor.droppedCount); err != nil {
		return auditSinkCursor{sinkID: sinkID}
	}
	if lastStatus.Valid {
		cursor.lastStatus = lastStatus.String
	}
	if lastError.Valid {
		cursor.lastError = lastError.String
	}
	return cursor
}

func auditSetSinkCursor(database *db.DB, c auditSinkCursor) {
	_, _ = database.SQLDB().ExecContext(context.Background(),
		`INSERT OR REPLACE INTO audit_sink_cursor
		 (sink_id, last_rowid, last_sent_at, last_status, last_error, dropped_count)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		c.sinkID, c.lastRowid, c.lastSentAt, auditNullStr(c.lastStatus), auditNullStr(c.lastError), c.droppedCount)
}

func auditNullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

var auditPlaceholderRe = lazyRe(`\{\{([a-zA-Z0-9_]+)\}\}`)
var auditSolePlaceholderRe = lazyRe(`^\{\{([a-zA-Z0-9_]+)\}\}$`)

func auditSyntheticContext(sink auditLogSink, row auditRowForSink) map[string]string {
	tsSec := row.timestamp
	tsMs := tsSec * 1000
	host, _ := os.Hostname()
	return map[string]string{
		"__ts_epoch": strconv.FormatInt(tsSec, 10),
		"__ts_iso":   auditISOTime(tsSec),
		"__ts_ms":    strconv.FormatInt(tsMs, 10),
		"__host":     host,
		"__sink_id":  sink.ID,
	}
}

func auditValueForKey(key string, row auditRowForSink, synth map[string]string) any {
	if v, ok := synth[key]; ok {
		return v
	}
	switch key {
	case "id":
		return row.id
	case "tool":
		return row.tool
	case "decision":
		return row.decision
	case "timestamp":
		return row.timestamp
	case "duration_ns":
		if row.durationNs == nil {
			return nil
		}
		return *row.durationNs
	}
	return auditOptionalValueForKey(key, row)
}

func auditDerefString(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func auditOptionalValueForKey(key string, row auditRowForSink) any {
	switch key {
	case "input":
		return auditDerefString(row.input)
	case "rule_id":
		return auditDerefString(row.ruleID)
	case "source":
		return auditDerefString(row.source)
	case "client":
		return auditDerefString(row.client)
	case "session_id":
		return auditDerefString(row.sessionID)
	case "user_id":
		return auditDerefString(row.userID)
	default:
		return nil
	}
}

func auditRenderString(template string, row auditRowForSink, synth map[string]string) any {
	if m := auditSolePlaceholderRe().FindStringSubmatch(template); m != nil {
		return auditValueForKey(m[1], row, synth)
	}
	return auditPlaceholderRe().ReplaceAllStringFunc(template, func(match string) string {
		key := match[2 : len(match)-2]
		v := auditValueForKey(key, row, synth)
		if v == nil {
			return ""
		}
		switch t := v.(type) {
		case string:
			return t
		case int64:
			return strconv.FormatInt(t, 10)
		case float64:
			return strconv.FormatFloat(t, 'f', -1, 64)
		default:
			return fmt.Sprintf("%v", t)
		}
	})
}

func auditRenderTree(node any, row auditRowForSink, synth map[string]string) any {
	switch t := node.(type) {
	case string:
		return auditRenderString(t, row, synth)
	case []any:
		out := make([]any, len(t))
		for i, n := range t {
			out[i] = auditRenderTree(n, row, synth)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, v := range t {
			out[k] = auditRenderTree(v, row, synth)
		}
		return out
	default:
		return node
	}
}

func auditForwardRenderPayload(payload auditSinkPayload, row auditRowForSink, sink auditLogSink) any {
	synth := auditSyntheticContext(sink, row)
	var tmpl any = map[string]any{}
	if payload.Template != nil {
		tmpl = payload.Template
	}
	rendered := auditRenderTree(tmpl, row, synth)
	if payload.Extra != nil {
		if m, ok := rendered.(map[string]any); ok {
			out := make(map[string]any, len(m)+len(payload.Extra))
			for k, v := range payload.Extra {
				out[k] = v
			}
			for k, v := range m {
				out[k] = v
			}
			return out
		}
	}
	return rendered
}

var auditMetadataHostnames = map[string]bool{"metadata.google.internal": true, "metadata": true}
var auditIPv4LinkLocalRe = lazyRe(`^169\.254\.\d{1,3}\.\d{1,3}$`)
var auditIPv6LinkLocalRe = lazyRe(`^fe[89ab][0-9a-f]:`)

func auditIsBlockedSinkHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(hostname, "["), "]"))
	if auditMetadataHostnames[h] {
		return true
	}
	if auditIPv4LinkLocalRe().MatchString(h) {
		return true
	}
	if auditIPv6LinkLocalRe().MatchString(h) {
		return true
	}
	if h == "fd00:ec2::254" {
		return true
	}
	return false
}

func auditResolveSinkFilePath(p string) (string, string) {
	if p == "" {
		return "", "file-jsonl sink missing path"
	}
	if strings.ContainsRune(p, '\x00') {
		return "", "invalid path"
	}
	root, _ := filepath.Abs(auditSinkDirRoot())
	var target string
	if filepath.IsAbs(p) {
		target, _ = filepath.Abs(p)
	} else {
		target, _ = filepath.Abs(filepath.Join(root, p))
	}
	if !config.PathInsideRoot(root, target) {
		return "", fmt.Sprintf("file-jsonl path must be inside %s", root)
	}
	return target, ""
}

func auditSinkSecurityError(sink auditLogSink) string {
	if sink.Type == "file-jsonl" {
		_, errReason := auditResolveSinkFilePath(sink.Path)
		return errReason
	}
	endpoint := sink.Endpoint
	if endpoint == "" {
		if sink.Type == "datadog" {
			return ""
		}
		return "sink endpoint required"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		clip := endpoint
		if len(clip) > 80 {
			clip = clip[:80]
		}
		return "invalid endpoint URL: " + clip
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Sprintf("endpoint must be http(s), got '%s:'", u.Scheme)
	}
	if auditIsBlockedSinkHost(u.Hostname()) {
		return fmt.Sprintf("endpoint host '%s' is blocked (link-local / cloud-metadata)", u.Hostname())
	}
	return ""
}

func auditApplyAuth(headers http.Header, auth auditAuthConfig, sink auditLogSink) {
	switch auth.Type {
	case "bearer":
		switch sink.Type {
		case "splunk-hec":
			headers.Set("Authorization", "Splunk "+auth.Token)
		case "datadog":
			headers.Set("DD-API-KEY", auth.Token)
		default:
			headers.Set("Authorization", "Bearer "+auth.Token)
		}
	case "basic":
		raw := auth.Username + ":" + auth.Password
		headers.Set("Authorization", "Basic "+auditBase64(raw))
	case "header":
		headers.Set(auth.Name, auth.Value)
	}
}

func auditBase64(s string) string {
	const tbl = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	data := []byte(s)
	var b strings.Builder
	for i := 0; i < len(data); i += 3 {
		var chunk [3]byte
		n := copy(chunk[:], data[i:])
		b.WriteByte(tbl[chunk[0]>>2])
		b.WriteByte(tbl[((chunk[0]&0x03)<<4)|(chunk[1]>>4)])
		if n > 1 {
			b.WriteByte(tbl[((chunk[1]&0x0f)<<2)|(chunk[2]>>6)])
		} else {
			b.WriteByte('=')
		}
		if n > 2 {
			b.WriteByte(tbl[chunk[2]&0x3f])
		} else {
			b.WriteByte('=')
		}
	}
	return b.String()
}

type auditDispatchResult struct {
	ok     bool
	status int
	err    string
}

func auditForwardDispatchBatch(sink auditLogSink, rendered []any) auditDispatchResult {
	if len(rendered) == 0 {
		return auditDispatchResult{ok: true, status: 204}
	}
	if secErr := auditSinkSecurityError(sink); secErr != "" {
		return auditDispatchResult{ok: false, status: 0, err: secErr}
	}

	if sink.Type == "file-jsonl" {
		return auditForwardDispatchFile(sink, rendered)
	}

	if sink.Endpoint == "" {
		return auditDispatchResult{ok: false, status: 0, err: "sink missing endpoint"}
	}

	contentType := sink.Payload.ContentType
	if contentType == "" {
		contentType = "application/json"
	}

	body := auditForwardBatchBody(sink.Type, rendered)

	req, err := http.NewRequest(http.MethodPost, sink.Endpoint, strings.NewReader(body))
	if err != nil {
		return auditDispatchResult{ok: false, status: 0, err: err.Error()}
	}
	req.Header.Set("content-type", contentType)
	req.Header.Set("user-agent", "sigmashake-ssg-forwarder")
	auditApplyAuth(req.Header, sink.Auth, sink)

	client := &http.Client{
		Timeout: time.Duration(auditForwardHTTPTimeMS) * time.Millisecond,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return auditDispatchResult{ok: false, status: 0, err: err.Error()}
	}
	defer resp.Body.Close()

	return auditForwardClassifyResponse(resp)
}

func auditForwardDispatchFile(sink auditLogSink, rendered []any) auditDispatchResult {
	out, errReason := auditResolveSinkFilePath(sink.Path)
	if errReason != "" {
		return auditDispatchResult{ok: false, status: 0, err: errReason}
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return auditDispatchResult{ok: false, status: 0, err: err.Error()}
	}
	var b strings.Builder
	for _, r := range rendered {
		line, _ := json.Marshal(r)
		b.Write(line)
		b.WriteByte('\n')
	}
	f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return auditDispatchResult{ok: false, status: 0, err: err.Error()}
	}
	defer f.Close()
	if _, err := f.WriteString(b.String()); err != nil {
		return auditDispatchResult{ok: false, status: 0, err: err.Error()}
	}
	return auditDispatchResult{ok: true, status: 200}
}

func auditForwardBatchBody(sinkType string, rendered []any) string {
	switch sinkType {
	case "splunk-hec":
		parts := make([]string, 0, len(rendered))
		for _, r := range rendered {
			line, _ := json.Marshal(r)
			parts = append(parts, string(line))
		}
		return strings.Join(parts, "\n")
	case "datadog":
		b, _ := json.Marshal(rendered)
		return string(b)
	default:
		if len(rendered) == 1 {
			b, _ := json.Marshal(rendered[0])
			return string(b)
		}
		b, _ := json.Marshal(rendered)
		return string(b)
	}
}

func auditForwardClassifyResponse(resp *http.Response) auditDispatchResult {
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := resp.Header.Get("Location")
		if loc == "" {
			loc = "?"
		}
		return auditDispatchResult{ok: false, status: resp.StatusCode, err: "refusing to follow redirect to '" + loc + "'"}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return auditDispatchResult{ok: true, status: resp.StatusCode}
	}
	detailBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	detail := string(detailBytes)
	errMsg := fmt.Sprintf("HTTP %d", resp.StatusCode)
	if detail != "" {
		errMsg += ": " + detail
	}
	return auditDispatchResult{ok: false, status: resp.StatusCode, err: errMsg}
}

func auditPassesFilter(sink auditLogSink, row auditRowForSink, nowSec int64) bool {
	f := sink.Filter
	if len(f.Decisions) > 0 && !matchesAnyAudit(row.decision, f.Decisions) {
		return false
	}
	if row.oa == nil && !auditPassesToolClientFilter(f, row) {
		return false
	}
	return auditPassesAgeFilter(f, row, nowSec)
}

func auditPassesToolClientFilter(f auditSinkFilter, row auditRowForSink) bool {
	if len(f.Tools) > 0 && !matchesAnyAudit(row.tool, f.Tools) {
		return false
	}
	return !(len(f.Clients) > 0 && row.client != nil && !matchesAnyAudit(*row.client, f.Clients))
}

func auditPassesAgeFilter(f auditSinkFilter, row auditRowForSink, nowSec int64) bool {
	if f.MaxAgeSecond != nil && *f.MaxAgeSecond > 0 {
		return nowSec-row.timestamp <= int64(*f.MaxAgeSecond)
	}
	return true
}

type auditTickResult struct {
	forwarded     int
	deadLettered  int
	undecryptable int
	lastRowid     int64
	status        string
	err           string
}

func auditForwardTickSink(database *db.DB, sink auditLogSink) auditTickResult {
	if !sink.Enabled {
		return auditTickResult{status: "idle"}
	}
	_ = database.EnsureSinkCursor(context.Background())
	cursor := auditGetSinkCursor(database, sink.ID)
	limit := sink.Batch.MaxEvents
	if limit <= 0 {
		limit = auditDefaultBatch.MaxEvents
	}

	batch, err := auditForwardReadBatch(database, cursor.lastRowid, limit)
	if err != nil {
		return auditTickResult{status: "error", err: err.Error(), lastRowid: cursor.lastRowid}
	}

	if len(batch) == 0 {
		return auditTickResult{status: "idle", lastRowid: cursor.lastRowid}
	}

	return auditForwardDeliver(database, sink, cursor, batch, func(r auditRowForSink) any {
		return auditForwardRenderPayload(sink.Payload, r, sink)
	})
}

func auditForwardReadBatch(database *db.DB, lastRowid int64, limit int) ([]auditRowForSink, error) {
	rows, err := database.SQLDB().QueryContext(context.Background(),
		`SELECT rowid, id, tool, input, rule_id, decision, timestamp, duration_ns, source, client, session_id, user_id
			 FROM audit_log WHERE rowid > ? AND tool NOT LIKE '\_\_%' ESCAPE '\' ORDER BY rowid ASC LIMIT ?`,
		lastRowid, limit)
	if err != nil {
		return nil, err
	}
	var batch []auditRowForSink
	for rows.Next() {
		r, scanErr := auditForwardScanRow(rows)
		if scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		batch = append(batch, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return batch, nil
}

func auditForwardScanRow(rows *sql.Rows) (auditRowForSink, error) {
	var r auditRowForSink
	var input, ruleID, source, client, sessionID, userID sql.NullString
	var durationNs sql.NullInt64
	if err := rows.Scan(&r.rowid, &r.id, &r.tool, &input, &ruleID, &r.decision, &r.timestamp, &durationNs, &source, &client, &sessionID, &userID); err != nil {
		return r, err
	}
	r.input = auditNullStringPtr(input)
	r.ruleID = auditNullStringPtr(ruleID)
	r.source = auditNullStringPtr(source)
	r.client = auditNullStringPtr(client)
	r.sessionID = auditNullStringPtr(sessionID)
	r.userID = auditNullStringPtr(userID)
	r.durationNs = auditNullInt64Ptr(durationNs)
	return r, nil
}

func auditForwardDeliver(database *db.DB, sink auditLogSink, cursor auditSinkCursor, batch []auditRowForSink, render func(auditRowForSink) any) auditTickResult {
	nowSec := time.Now().Unix()
	var survivors []auditRowForSink
	undecryptable := 0
	for _, r := range batch {
		if r.input != nil && auditcrypt.IsCiphertext(*r.input) {
			undecryptable++
			continue
		}
		if auditPassesFilter(sink, r, nowSec) {
			survivors = append(survivors, r)
		}
	}
	tailRowid := batch[len(batch)-1].rowid
	if undecryptable > 0 {
		cursor.droppedCount += int64(undecryptable)
		errlog.Error("audit-forward", "audit_forward_undecryptable",
			"sink", sink.ID, "undecryptable", undecryptable)
	}

	if len(survivors) == 0 {
		auditSetSinkCursor(database, auditSinkCursor{
			sinkID: cursor.sinkID, lastRowid: tailRowid, lastSentAt: nowSec,
			lastStatus: "filtered", lastError: "", droppedCount: cursor.droppedCount,
		})
		return auditTickResult{lastRowid: tailRowid, status: "ok", undecryptable: undecryptable}
	}

	rendered := make([]any, len(survivors))
	for i, r := range survivors {
		rendered[i] = render(r)
	}

	maxAttempts := sink.Retry.MaxAttempts
	if maxAttempts < 1 {
		maxAttempts = auditDefaultRetry.MaxAttempts
	}
	var last auditDispatchResult
	for attempt := 0; attempt < maxAttempts; attempt++ {
		last = auditForwardDispatchBatch(sink, rendered)
		if last.ok {
			auditSetSinkCursor(database, auditSinkCursor{
				sinkID: cursor.sinkID, lastRowid: tailRowid, lastSentAt: nowSec,
				lastStatus: "ok", lastError: "", droppedCount: cursor.droppedCount,
			})
			return auditTickResult{forwarded: len(survivors), lastRowid: tailRowid, status: "ok", undecryptable: undecryptable}
		}
		if attempt+1 >= maxAttempts {
			break
		}
		delay := sink.Retry.BaseMs * (1 << attempt)
		if delay > sink.Retry.MaxMs {
			delay = sink.Retry.MaxMs
		}
		time.Sleep(time.Duration(delay) * time.Millisecond)
	}

	auditForwardDeadLetter(auditOr(cursor.sinkID, sink.ID), rendered, last.err)
	auditSetSinkCursor(database, auditSinkCursor{
		sinkID: cursor.sinkID, lastRowid: tailRowid, lastSentAt: nowSec,
		lastStatus: "dead-lettered", lastError: auditOr(last.err, "unknown"),
		droppedCount: cursor.droppedCount + int64(len(survivors)),
	})
	return auditTickResult{
		forwarded: 0, deadLettered: len(survivors), lastRowid: tailRowid,
		status: "error", err: auditOr(last.err, "unknown"), undecryptable: undecryptable,
	}
}

func auditOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func auditForwardDeadLetter(sinkID string, rendered []any, errMsg string) {
	dlqPath := auditDeadLetterPath()
	if err := os.MkdirAll(filepath.Dir(dlqPath), 0o755); err != nil {
		return
	}
	var b strings.Builder
	for _, payload := range rendered {
		entry := map[string]any{
			"sink_id": sinkID,
			"ts":      time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
			"error":   auditOr(errMsg, "unknown"),
			"payload": payload,
		}
		line, _ := json.Marshal(entry)
		b.Write(line)
		b.WriteByte('\n')
	}
	f, err := os.OpenFile(dlqPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(b.String())
}

type auditTickSummary struct {
	id            string
	forwarded     int
	deadLettered  int
	undecryptable int
	status        string
	err           string
}

func auditForwardTickAll(database *db.DB) []auditTickSummary {
	file := auditLoadLogSinks()
	var out []auditTickSummary
	for _, sink := range file.Sinks {
		if !sink.Enabled {
			continue
		}
		r := auditForwardTickSink(database, sink)
		out = append(out, auditTickSummary{
			id:            sink.ID,
			forwarded:     r.forwarded,
			deadLettered:  r.deadLettered,
			undecryptable: r.undecryptable,
			status:        r.status,
			err:           r.err,
		})
		out = auditForwardAppendOperatorAccess(out, database, sink, file.Sinks)
	}
	return out
}
