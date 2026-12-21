package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const warnUnsupportedProjectFilterThrottle = 5 * time.Second

var lastUnsupportedProjectFilterWarnAt atomic.Int64

func warnUnsupportedProjectFilter(handler, project string) {
	if project == "" || project == "all" {
		return
	}
	now := time.Now().UnixNano()
	last := lastUnsupportedProjectFilterWarnAt.Load()
	if now-last < int64(warnUnsupportedProjectFilterThrottle) {
		return
	}
	if !lastUnsupportedProjectFilterWarnAt.CompareAndSwap(last, now) {
		return
	}
	fmt.Fprintf(os.Stderr,
		"[ssg] %s: ?project=%q is not applied — the Go daemon has no session-projects "+
			"table yet, so results are unscoped (all projects). See go/MIGRATION.md.\n",
		handler, project)
}

const (
	auditDefaultMaxRows         = 50_000
	auditDefaultAbsoluteMaxRows = 500_000
	auditDefaultMinRetentionHrs = 24

	auditTailDefaultLimit = 50
	auditTailMaxLimit     = 200

	auditActivityDefaultLimit = 50
	auditActivityMaxLimit     = 1000

	auditInsightsDefaultLimit = 10
	auditInsightsMaxLimit     = 50
	auditInsightsDefaultWin   = "7d"

	auditBlockedWindowSec = 3600 * 8
	auditBlockedLimit     = 50

	auditEvaldLogTailLines = 200
)

const auditUnseenCountCap = 50

const auditUnseenCountSQL = `SELECT COUNT(*) FROM (
	SELECT 1 FROM audit_log INDEXED BY idx_audit_ts_decision
	WHERE timestamp > ? AND decision = 'block' AND tool NOT LIKE ? ESCAPE ?
	LIMIT ?)`

const auditUnseenCountFallbackSQL = `SELECT COUNT(*) FROM (
	SELECT 1 FROM audit_log
	WHERE timestamp > ? AND decision = 'block' AND tool NOT LIKE ? ESCAPE ?
	LIMIT ?)`

var auditSinkTypes = []string{"http-json", "splunk-hec", "datadog", "file-jsonl"}

type auditClampRange struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

var (
	auditLimitMaxRows         = auditClampRange{Min: 100, Max: 100_000_000}
	auditLimitAbsoluteMaxRows = auditClampRange{Min: 1_000, Max: 100_000_000}
	auditLimitMinRetention    = auditClampRange{Min: 0, Max: 24 * 365 * 10}
	auditLimitMaxBytes        = auditClampRange{Min: 1_000_000, Max: 100 * 1024 * 1024 * 1024}
)

func (r *Router) registerAudit() {
	r.mux.HandleFunc("GET /api/state/activity", r.handleAuditActivity)
	r.mux.HandleFunc("GET /api/state/activity/unseen-count", r.handleAuditUnseenCount)
	r.mux.HandleFunc("GET /api/state/activity-tail", r.handleAuditActivityTail)
	r.mux.HandleFunc("GET /api/state/activity-degraded", r.handleAuditActivityDegraded)
	r.mux.HandleFunc("GET /api/json/audit-config", r.handleAuditConfigGet)
	r.mux.HandleFunc("POST /api/json/audit-config", r.handleAuditConfigPost)
	r.mux.HandleFunc("GET /api/json/audit-sinks", r.handleAuditSinksGet)
	r.mux.HandleFunc("POST /api/json/audit-sinks", r.handleAuditSinksPost)
	r.mux.HandleFunc("DELETE /api/json/audit-sinks", r.handleAuditSinksDelete)
	r.mux.HandleFunc("POST /api/json/audit-sinks/test", r.handleAuditSinksTest)
	r.mux.HandleFunc("POST /api/json/audit/prune", r.handleAuditPrune)
	r.mux.HandleFunc("GET /api/json/audit/top-rules", r.handleAuditTopRules)
	r.mux.HandleFunc("GET /api/json/audit/top-blocks", r.handleAuditTopBlocks)
	r.mux.HandleFunc("GET /api/json/anomalies", r.handleAnomalies)
	r.mux.HandleFunc("GET /api/audit/export", r.handleAuditExport)
	r.mux.HandleFunc("GET /api/json/blocked", r.handleAuditBlocked)
	r.mux.HandleFunc("GET /api/json/evald-log", r.handleAuditEvaldLog)
}

func (r *Router) auditReadDB(ctx context.Context) *sql.DB {
	if r.db == nil {
		return nil
	}
	return r.db.ReadSQLCtx(ctx)
}

type auditRow struct {
	ID              string  `json:"id"`
	Tool            string  `json:"tool"`
	Input           string  `json:"input"`
	RuleID          *string `json:"rule_id"`
	Decision        string  `json:"decision"`
	Timestamp       int64   `json:"timestamp"`
	DurationNS      *int64  `json:"duration_ns"`
	RulesEvaluated  *int64  `json:"rules_evaluated"`
	Source          *string `json:"source"`
	Client          *string `json:"client"`
	SessionID       *string `json:"session_id"`
	UserID          *string `json:"user_id"`
	ClientIP        *string `json:"client_ip"`
	RuleSource      *string `json:"rule_source"`
	RuleSourceFile  *string `json:"rule_source_file"`
	ShadowedRuleIDs *string `json:"shadowed_rule_ids"`
	AdapterVersion  *string `json:"adapter_version"`
	SourceFile      *string `json:"source_file"`
}

func (r *Router) handleAuditActivity(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	envelope := q.Get("envelope") == "1"
	warnUnsupportedProjectFilter("handleAuditActivity", q.Get("project"))

	limit := auditClampInt(q.Get("limit"), auditActivityDefaultLimit, 1, auditActivityMaxLimit)
	offset := auditClampInt(q.Get("offset"), 0, 0, math.MaxInt32)

	where, args := auditActivityFilters(q)
	if status, msg := applyAuditWindowFilters(q, &where, &args); status != 0 {
		writeError(w, status, msg)
		return
	}
	whereClause := strings.Join(where, " AND ")

	if r.db == nil {
		r.auditActivityRespond(w, req, envelope, []auditRow{}, 0, limit, offset)
		return
	}
	sqlDB := r.auditReadDB(req.Context())
	if sqlDB == nil {
		r.auditActivityRespond(w, req, envelope, []auditRow{}, 0, limit, offset)
		return
	}

	ctx := req.Context()

	var total int64
	if err := sqlDB.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM audit_log WHERE "+whereClause, args...,
	).Scan(&total); err != nil {
		r.auditActivityRespond(w, req, envelope, []auditRow{}, 0, limit, offset)
		return
	}

	out, err := auditActivityQueryRows(ctx, sqlDB, whereClause, args, limit, offset)
	if err != nil {
		r.auditActivityRespond(w, req, envelope, []auditRow{}, total, limit, offset)
		return
	}

	auditAttachSourceFiles(out, rulesFileMap(r.rulesDir()))

	r.auditActivityRespond(w, req, envelope, out, total, limit, offset)
}

var auditActivityEqColumns = []string{"rule_id", "decision", "tool", "source", "client", "session_id", "client_ip"}

func auditActivityFilters(q url.Values) ([]string, []any) {
	where := []string{"1=1"}
	var args []any
	for _, col := range auditActivityEqColumns {
		if v := q.Get(col); v != "" {
			where = append(where, col+" = ?")
			args = append(args, v)
		}
	}
	if before, ok := auditBeforeFilter(q); ok {
		where = append(where, "timestamp < ?")
		args = append(args, before)
	}
	if q.Get("include_internal") != "1" {
		where = append(where, "tool NOT LIKE ? ESCAPE ?")
		args = append(args, `\_\_%`, `\`)
	}
	return where, args
}

func auditBeforeFilter(q url.Values) (int64, bool) {
	if !q.Has("before") {
		return 0, false
	}
	v := strings.TrimSpace(q.Get("before"))
	if v == "" {
		return 0, true
	}
	pf, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(pf) || math.IsInf(pf, 0) {
		return 0, false
	}
	return int64(math.Floor(pf)), true
}

func auditActivityQueryRows(ctx context.Context, sqlDB *sql.DB, whereClause string, args []any, limit, offset int) ([]auditRow, error) {
	rowArgs := append(append([]any{}, args...), limit, offset)
	rows, err := sqlDB.QueryContext(ctx,
		`SELECT id, tool, input, rule_id, decision, timestamp,
		        COALESCE(duration_ns, duration_ms * 1000000) AS duration_ns,
		        rules_evaluated, source, client, session_id, user_id, client_ip,
		        rule_source, rule_source_file,
		        shadowed_rule_ids, adapter_version
		 FROM audit_log WHERE `+whereClause+`
		 ORDER BY timestamp DESC, rowid DESC LIMIT ? OFFSET ?`, rowArgs...)
	if err != nil {
		return nil, err
	}

	out := make([]auditRow, 0, 16)
	for rows.Next() {
		var a auditRow
		if err := rows.Scan(
			&a.ID, &a.Tool, &a.Input, &a.RuleID, &a.Decision, &a.Timestamp,
			&a.DurationNS, &a.RulesEvaluated, &a.Source, &a.Client,
			&a.SessionID, &a.UserID, &a.ClientIP,
			&a.RuleSource, &a.RuleSourceFile, &a.ShadowedRuleIDs, &a.AdapterVersion,
		); err != nil {
			continue
		}
		out = append(out, a)
	}
	_ = rows.Close()
	return out, nil
}

func auditAttachSourceFiles(out []auditRow, ruleFileMap map[string]string) {
	for i := range out {
		if out[i].RuleID != nil && *out[i].RuleID != "" {
			if base, ok := ruleFileMap[*out[i].RuleID]; ok && base != "" {
				b := base
				out[i].SourceFile = &b
			}
		}
	}
}

const auditWindowMaxMs = int64(31 * 24 * 3600 * 1000)

func applyAuditWindowFilters(q url.Values, where *[]string, args *[]any) (int, string) {
	if ruleAlias := q.Get("rule"); ruleAlias != "" && q.Get("rule_id") == "" {
		*where = append(*where, "rule_id = ?")
		*args = append(*args, ruleAlias)
	}
	sinceMs, untilMs, winErr := auditParseRange(q.Get("since"), q.Get("until"))
	if winErr != "" {
		return http.StatusBadRequest, winErr
	}
	if sinceMs != nil {
		*where = append(*where, "timestamp >= ?")
		*args = append(*args, *sinceMs/1000)
	}
	if untilMs != nil {
		*where = append(*where, "timestamp < ?")
		*args = append(*args, auditCeilSeconds(*untilMs))
	}
	return 0, ""
}

func auditParseEpochMs(name, raw string) (*int64, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ""
	}
	bad := name + " must be a non-negative integer (epoch milliseconds)"
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return nil, bad
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, bad
	}
	return &n, ""
}

func auditCeilSeconds(ms int64) int64 {
	sec := ms / 1000
	if ms%1000 != 0 {
		sec++
	}
	return sec
}

func auditCheckRange(since, until *int64) string {
	if since == nil || until == nil {
		return ""
	}
	if *until < *since {
		return "until must not be less than since"
	}
	if *until-*since > auditWindowMaxMs {
		return "range between since and until must not exceed 31 days"
	}
	return ""
}

func auditParseRange(sinceRaw, untilRaw string) (since, until *int64, errMsg string) {
	since, errMsg = auditParseEpochMs("since", sinceRaw)
	if errMsg != "" {
		return nil, nil, errMsg
	}
	until, errMsg = auditParseEpochMs("until", untilRaw)
	if errMsg != "" {
		return nil, nil, errMsg
	}
	if errMsg = auditCheckRange(since, until); errMsg != "" {
		return nil, nil, errMsg
	}
	return since, until, ""
}

func (r *Router) auditActivityRespond(w http.ResponseWriter, req *http.Request, envelope bool, rows []auditRow, total int64, limit, offset int) {
	if rows == nil {
		rows = []auditRow{}
	}
	if !envelope {
		writeJSONConditional(w, req, rows, nil)
		return
	}
	var nextOffset any
	next := offset + len(rows)
	if int64(next) < total {
		nextOffset = next
	}
	writeJSONConditional(w, req, map[string]any{
		"rows":       rows,
		"total":      total,
		"limit":      limit,
		"offset":     offset,
		"nextOffset": nextOffset,
	}, nil)
}

const auditUnseenSinceMax = 32503680000

func (r *Router) handleAuditUnseenCount(w http.ResponseWriter, req *http.Request) {
	sinceSec, ok := auditUnseenParseSince(req.URL.Query().Get("since"))
	if !ok {
		writeError(w, http.StatusBadRequest, "since must be epoch seconds, 0 to year 3000")
		return
	}
	var count int64
	var err error
	if r.db != nil && r.db.SQLDB() != nil {
		rd := r.auditReadDB(req.Context())
		count, err = auditUnseenCountRun(req.Context(), rd, auditUnseenCountSQL, sinceSec)
		if err != nil {
			count, err = auditUnseenCountRun(req.Context(), rd, auditUnseenCountFallbackSQL, sinceSec)
		}
		if err != nil {
			count = 0
		}
	}
	writeJSONConditional(w, req, map[string]any{"count": count}, nil)
}

func auditUnseenParseSince(raw string) (int64, bool) {
	since, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(since) || since < 0 || since > auditUnseenSinceMax {
		return 0, false
	}
	return int64(math.Floor(since)), true
}

func auditUnseenCountRun(ctx context.Context, sqlDB *sql.DB, query string, sinceSec int64) (int64, error) {
	var n int64
	err := sqlDB.QueryRowContext(ctx, query, sinceSec, `\_\_%`, `\`, auditUnseenCountCap).Scan(&n)
	return n, err
}

type auditTailRow struct {
	Rowid      int64   `json:"rowid"`
	ID         string  `json:"id"`
	Tool       string  `json:"tool"`
	Input      *string `json:"input"`
	Decision   string  `json:"decision"`
	RuleID     *string `json:"rule_id"`
	Timestamp  int64   `json:"timestamp"`
	DurationNS int64   `json:"duration_ns"`
	Client     *string `json:"client"`
}

type auditTailRedactedRow struct {
	Rowid     int64   `json:"rowid"`
	ID        string  `json:"id"`
	Tool      string  `json:"tool"`
	Decision  string  `json:"decision"`
	RuleID    *string `json:"rule_id"`
	Timestamp int64   `json:"timestamp"`
}

func (r *Router) auditTailRedactFor(req *http.Request) bool {
	p, ok := gatePluginFromContext(req)
	if !ok {
		return false
	}
	return !pluginGrantAllowsAPI(p.ID, http.MethodGet, "/api/state/activity-tail")
}

func (r *Router) handleAuditActivityTail(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	after := auditClampInt64(q.Get("after"), 0, 0, math.MaxInt64)
	limit := auditClampInt(q.Get("limit"), auditTailDefaultLimit, 1, auditTailMaxLimit)

	sqlDB := r.auditReadDB(req.Context())
	if sqlDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"rows": []auditTailRow{}, "maxId": after})
		return
	}
	rows, err := sqlDB.QueryContext(req.Context(),
		`SELECT rowid AS rowid, id, tool, input, decision, rule_id, timestamp,
		        COALESCE(duration_ns, 0) AS duration_ns, client
		 FROM audit_log
		 WHERE rowid > ?
		 ORDER BY rowid DESC
		 LIMIT ?`, after, limit)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"rows": []auditTailRow{}, "maxId": after})
		return
	}
	defer func() { _ = rows.Close() }()

	redact := r.auditTailRedactFor(req)
	out := make([]any, 0, limit)
	maxID := after
	for rows.Next() {
		var t auditTailRow
		if err := rows.Scan(&t.Rowid, &t.ID, &t.Tool, &t.Input, &t.Decision,
			&t.RuleID, &t.Timestamp, &t.DurationNS, &t.Client); err != nil {
			continue
		}
		if t.Rowid > maxID {
			maxID = t.Rowid
		}
		if redact {
			out = append(out, auditTailRedactedRow{
				Rowid: t.Rowid, ID: t.ID, Tool: t.Tool, Decision: t.Decision,
				RuleID: t.RuleID, Timestamp: t.Timestamp,
			})
			continue
		}
		out = append(out, t)
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": out, "maxId": maxID})
}

func (r *Router) handleAuditActivityDegraded(w http.ResponseWriter, req *http.Request) {
	path := config.Path("audit-degraded.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"degraded": false})
		return
	}
	var parsed struct {
		Since  *float64 `json:"since"`
		Reason *string  `json:"reason"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		writeJSON(w, http.StatusOK, map[string]any{"degraded": false})
		return
	}
	since := float64(time.Now().UnixMilli())
	if parsed.Since != nil {
		since = *parsed.Since
	}
	reason := "audit-worker degraded"
	if parsed.Reason != nil {
		reason = *parsed.Reason
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"degraded": true,
		"since":    since,
		"reason":   reason,
	})
}

type auditConfig struct {
	MaxRows           int64   `json:"maxRows"`
	AbsoluteMaxRows   int64   `json:"absoluteMaxRows"`
	MinRetentionHours float64 `json:"minRetentionHours"`
	MaxBytes          *int64  `json:"maxBytes"`
}

func auditDefaultConfig() auditConfig {
	return auditConfig{
		MaxRows:           auditDefaultMaxRows,
		AbsoluteMaxRows:   auditDefaultAbsoluteMaxRows,
		MinRetentionHours: auditDefaultMinRetentionHrs,
		MaxBytes:          nil,
	}
}

func auditConfigPath() string { return config.Path("audit-config.json") }

func auditClampF(n, lo, hi float64) float64 {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func auditValidateConfig(raw map[string]any) auditConfig {
	merged := auditDefaultConfig()
	if v, ok := auditNumber(raw["maxRows"]); ok {
		merged.MaxRows = int64(auditClampF(math.Floor(v), auditLimitMaxRows.Min, auditLimitMaxRows.Max))
	}
	if v, ok := auditNumber(raw["absoluteMaxRows"]); ok {
		merged.AbsoluteMaxRows = int64(auditClampF(math.Floor(v), auditLimitAbsoluteMaxRows.Min, auditLimitAbsoluteMaxRows.Max))
	}
	if v, ok := auditNumber(raw["minRetentionHours"]); ok {
		merged.MinRetentionHours = auditClampF(v, auditLimitMinRetention.Min, auditLimitMinRetention.Max)
	}
	if mb, present := raw["maxBytes"]; present {
		if mb == nil {
			merged.MaxBytes = nil
		} else if v, ok := auditNumber(mb); ok {
			clamped := int64(auditClampF(math.Floor(v), auditLimitMaxBytes.Min, auditLimitMaxBytes.Max))
			merged.MaxBytes = &clamped
		}
	}
	if merged.AbsoluteMaxRows < merged.MaxRows {
		merged.AbsoluteMaxRows = merged.MaxRows
	}
	return merged
}

func auditLoadConfig() auditConfig {
	cfg := auditDefaultConfig()
	if raw, err := os.ReadFile(auditConfigPath()); err == nil {
		var obj map[string]any
		if json.Unmarshal(raw, &obj) == nil && obj != nil {
			cfg = auditValidateConfig(obj)
		}
	}
	return cfg
}

func auditSaveConfig(cfg auditConfig) error {
	path := auditConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if werr := os.WriteFile(path, b, 0o644); werr != nil {
		return werr
	}
	return nil
}

func (r *Router) handleAuditConfigGet(w http.ResponseWriter, req *http.Request) {
	cfg := auditLoadConfig()

	var rows int64
	var bytes *int64
	var oldest, newest *int64

	if r.db != nil {
		if sqlDB := r.auditReadDB(req.Context()); sqlDB != nil {
			rows, bytes, oldest, newest = auditConfigUsage(req.Context(), sqlDB)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"config":   cfg,
		"defaults": auditDefaultConfig(),
		"usage": map[string]any{
			"rows":               rows,
			"bytes":              bytes,
			"oldestTimestampSec": oldest,
			"newestTimestampSec": newest,
		},
		"limits": map[string]any{
			"maxRows":           auditLimitMaxRows,
			"absoluteMaxRows":   auditLimitAbsoluteMaxRows,
			"minRetentionHours": auditLimitMinRetention,
			"maxBytes":          auditLimitMaxBytes,
		},
	})
}

func auditConfigUsage(ctx context.Context, sqlDB *sql.DB) (rows int64, bytes, oldest, newest *int64) {
	_ = sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&rows)
	var lo, hi sql.NullInt64
	if err := sqlDB.QueryRowContext(ctx,
		"SELECT MIN(timestamp) AS lo, MAX(timestamp) AS hi FROM audit_log").Scan(&lo, &hi); err == nil {
		oldest = statsNullInt64Ptr(lo)
		newest = statsNullInt64Ptr(hi)
	}
	var b sql.NullInt64
	if err := sqlDB.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(payload + ovfl_payload), 0) AS bytes FROM dbstat WHERE name = 'audit_log' OR name LIKE 'idx_audit_%' OR name = 'sqlite_autoindex_audit_log_1'").Scan(&b); err == nil && b.Valid {
		bytes = statsNullInt64Ptr(b)
	}
	return rows, bytes, oldest, newest
}

func (r *Router) handleAuditConfigPost(w http.ResponseWriter, req *http.Request) {
	var body any
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	obj, ok := body.(map[string]any)
	if !ok {
		writeError(w, http.StatusBadRequest, "Body must be an object")
		return
	}

	current := auditLoadConfig()
	merged := map[string]any{
		"maxRows":           current.MaxRows,
		"absoluteMaxRows":   current.AbsoluteMaxRows,
		"minRetentionHours": current.MinRetentionHours,
	}
	if current.MaxBytes != nil {
		merged["maxBytes"] = *current.MaxBytes
	} else {
		merged["maxBytes"] = nil
	}
	for k, v := range obj {
		merged[k] = v
	}

	validated := auditValidateConfig(merged)
	if err := auditSaveConfig(validated); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  "persist failed",
			"detail": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": validated})
}

type auditSinkCursor struct {
	SinkID       string  `json:"sink_id"`
	LastRowid    int64   `json:"last_rowid"`
	LastSentAt   int64   `json:"last_sent_at"`
	LastStatus   *string `json:"last_status"`
	LastError    *string `json:"last_error"`
	DroppedCount int64   `json:"dropped_count"`
}

type auditRoleStreamStatus struct {
	auditSinkCursor
	Off       bool   `json:"off"`
	OffReason string `json:"off_reason,omitempty"`
}

func auditLogSinksPath() string { return config.Path("log-sinks.json") }

type auditLogSinksFile struct {
	Version int               `json:"version"`
	Sinks   []json.RawMessage `json:"sinks"`
}

func auditLoadSinksFile() auditLogSinksFile {
	out := auditLogSinksFile{Version: 1, Sinks: []json.RawMessage{}}
	raw, err := os.ReadFile(auditLogSinksPath())
	if err != nil {
		return out
	}
	var parsed auditLogSinksFile
	if json.Unmarshal(raw, &parsed) != nil {
		return out
	}
	normalized := make([]json.RawMessage, 0, len(parsed.Sinks))
	for _, s := range parsed.Sinks {
		if n, ok := auditNormalizeSink(s); ok {
			normalized = append(normalized, n)
		}
	}
	out.Sinks = normalized
	return out
}

func auditSaveSinksFile(f auditLogSinksFile) error {
	f.Version = 1
	if f.Sinks == nil {
		f.Sinks = []json.RawMessage{}
	}
	path := auditLogSinksPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o644)
}

func auditSinkID(raw json.RawMessage) string {
	var s struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &s)
	return s.ID
}

func (r *Router) handleAuditSinksGet(w http.ResponseWriter, req *http.Request) {
	file := auditLoadSinksFile()

	status := make([]auditSinkCursor, 0, len(file.Sinks))
	for _, raw := range file.Sinks {
		id := auditSinkID(raw)
		status = append(status, r.auditGetSinkCursor(req, id))
	}
	roleStatus := make([]auditRoleStreamStatus, 0, len(file.Sinks))
	for _, st := range rbacRoleStreams(file) {
		roleStatus = append(roleStatus, auditRoleStreamStatus{
			auditSinkCursor: r.auditGetSinkCursor(req, st.CursorKey),
			Off:             st.Blocked != "",
			OffReason:       st.Blocked,
		})
	}

	sinks := make([]json.RawMessage, 0, len(file.Sinks))
	sinks = append(sinks, file.Sinks...)

	writeJSON(w, http.StatusOK, map[string]any{
		"sinks":            sinks,
		"status":           status,
		"roleStatus":       roleStatus,
		"starterTemplates": auditStarterTemplates(),
		"sinkTypes":        auditSinkTypes,
	})
}

func (r *Router) auditGetSinkCursor(req *http.Request, sinkID string) auditSinkCursor {
	zero := auditSinkCursor{SinkID: sinkID}
	if r.db == nil {
		return zero
	}
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return zero
	}
	ctx := req.Context()
	_, _ = sqlDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS audit_sink_cursor (
	  sink_id TEXT PRIMARY KEY,
	  last_rowid INTEGER NOT NULL DEFAULT 0,
	  last_sent_at INTEGER NOT NULL DEFAULT 0,
	  last_status TEXT,
	  last_error TEXT,
	  dropped_count INTEGER NOT NULL DEFAULT 0
	)`)
	var c auditSinkCursor
	err := sqlDB.QueryRowContext(ctx,
		`SELECT sink_id, last_rowid, last_sent_at, last_status, last_error, dropped_count
		 FROM audit_sink_cursor WHERE sink_id = ?`, sinkID).
		Scan(&c.SinkID, &c.LastRowid, &c.LastSentAt, &c.LastStatus, &c.LastError, &c.DroppedCount)
	if err != nil {
		return zero
	}
	return c
}

func (r *Router) handleAuditSinksPost(w http.ResponseWriter, req *http.Request) {
	raw, sink, errMsg := auditDecodeSink(req)
	if errMsg == auditSinkErrInvalidJSON {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if errMsg == auditSinkErrInvalid {
		writeError(w, http.StatusBadRequest, "Invalid sink: missing id, name, or unknown type")
		return
	}
	if strings.Contains(sink.ID, "#") {
		writeError(w, http.StatusBadRequest, "Invalid sink: id must not contain '#'")
		return
	}
	if secErr := auditSinkSecurityError(sink); secErr != "" {
		writeError(w, http.StatusBadRequest, secErr)
		return
	}

	normalized, ok := auditNormalizeSink(raw)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid sink: missing id, name, or unknown type")
		return
	}

	file := auditLoadSinksFile()
	idx := -1
	for i, s := range file.Sinks {
		if auditSinkID(s) == sink.ID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		file.Sinks[idx] = normalized
	} else {
		file.Sinks = append(file.Sinks, normalized)
	}
	if err := auditSaveSinksFile(file); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  "persist failed",
			"detail": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sinks": file.Sinks})
}

func (r *Router) handleAuditSinksDelete(w http.ResponseWriter, req *http.Request) {
	id := req.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing id")
		return
	}
	file := auditLoadSinksFile()
	next := make([]json.RawMessage, 0, len(file.Sinks))
	for _, s := range file.Sinks {
		if auditSinkID(s) != id {
			next = append(next, s)
		}
	}
	removed := len(next) < len(file.Sinks)
	file.Sinks = next
	if err := auditSaveSinksFile(file); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  "delete failed",
			"detail": err.Error(),
		})
		return
	}
	if !removed {
		writeJSON(w, http.StatusOK, map[string]any{"sinks": file.Sinks})
		return
	}
	if err := r.resetRemovedSinkCursors(req.Context(), id, file.Sinks); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":  "sink removed, cursor reset failed",
			"detail": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sinks": file.Sinks})
}

func (r *Router) resetRemovedSinkCursors(ctx context.Context, id string, remaining []json.RawMessage) error {
	if r.db == nil {
		return nil
	}
	ids := make([]string, len(remaining))
	for i, raw := range remaining {
		ids[i] = auditSinkID(raw)
	}
	return r.db.ResetCursorsOfRemovedSink(ctx, id, ids)
}

func (r *Router) handleAuditSinksTest(w http.ResponseWriter, req *http.Request) {
	sink, nsink, ok := auditSinkTestPrepare(w, req)
	if !ok {
		return
	}
	rendered, result := auditSinkTestDispatch(req.Context(), sink, nsink)

	if result.Error == "" && !result.OK && result.Status == 0 {
		result.Error = "dispatch produced no result"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"result":   result.toMap(),
		"rendered": rendered,
	})
}

func auditSinkTestPrepare(w http.ResponseWriter, req *http.Request) (auditSink, map[string]any, bool) {
	raw, sink, errMsg := auditDecodeSink(req)
	if errMsg == auditSinkErrInvalidJSON {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return sink, nil, false
	}
	if errMsg == auditSinkErrInvalid {
		writeError(w, http.StatusBadRequest, "Invalid sink")
		return sink, nil, false
	}
	if strings.Contains(sink.ID, "#") {
		writeError(w, http.StatusBadRequest, "Invalid sink: id must not contain '#'")
		return sink, nil, false
	}
	if secErr := auditSinkSecurityError(sink); secErr != "" {
		writeError(w, http.StatusBadRequest, secErr)
		return sink, nil, false
	}

	normalized, ok := auditNormalizeSink(raw)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid sink")
		return sink, nil, false
	}
	var nsink map[string]any
	if json.Unmarshal(normalized, &nsink) != nil {
		writeError(w, http.StatusBadRequest, "Invalid sink")
		return sink, nil, false
	}
	return sink, nsink, true
}

func auditSinkTestDispatch(ctx context.Context, sink auditSink, nsink map[string]any) (any, auditDispatchResult) {
	nowSec := time.Now().Unix()
	sampleRow := auditSinkSampleRow{
		Rowid:      0,
		ID:         "test-" + strconv.FormatInt(time.Now().UnixMilli(), 36),
		Tool:       "Bash",
		Input:      auditStrPtr(`{"command":"ssg audit-forward test"}`),
		RuleID:     nil,
		Decision:   "allow",
		Timestamp:  nowSec,
		DurationNS: auditI64Ptr(1_234_567),
		Source:     auditStrPtr("cli"),
		Client:     auditStrPtr("claude-code"),
		SessionID:  auditStrPtr("test-session"),
		UserID:     nil,
	}

	var rendered any
	var result auditDispatchResult
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				result = auditDispatchResult{OK: false, Status: 0, Error: auditPanicMsg(rec)}
			}
		}()
		rendered = auditRenderPayload(nsink, sampleRow)
		result = auditDispatchBatch(ctx, sink, nsink, []any{rendered})
	}()
	return rendered, result
}

func auditStrPtr(s string) *string { return &s }
func auditI64Ptr(n int64) *int64   { return &n }

func auditPanicMsg(rec any) string {
	if err, ok := rec.(error); ok {
		return err.Error()
	}
	if s, ok := rec.(string); ok {
		return s
	}
	return "dispatch error"
}

type auditSink struct {
	ID       string
	Name     string
	Type     string
	Endpoint string
	Path     string
	Region   string
}

const (
	auditSinkErrNone        = ""
	auditSinkErrInvalidJSON = "invalid-json"
	auditSinkErrInvalid     = "invalid-sink"
)

func auditDecodeSink(req *http.Request) (json.RawMessage, auditSink, string) {
	var raw json.RawMessage
	if err := readJSONBody(req, &raw); err != nil || len(raw) == 0 {
		return nil, auditSink{}, auditSinkErrInvalidJSON
	}
	var fields struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		Endpoint string `json:"endpoint"`
		Path     string `json:"path"`
		Region   string `json:"region"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, auditSink{}, auditSinkErrInvalid
	}
	id := strings.TrimSpace(fields.ID)
	name := fields.Name
	if name == "" {
		name = id
	}
	if id == "" || !auditIsSinkType(fields.Type) {
		return nil, auditSink{}, auditSinkErrInvalid
	}
	return raw, auditSink{
		ID:       id,
		Name:     name,
		Type:     fields.Type,
		Endpoint: fields.Endpoint,
		Path:     fields.Path,
		Region:   fields.Region,
	}, auditSinkErrNone
}

func auditIsSinkType(t string) bool {
	for _, st := range auditSinkTypes {
		if st == t {
			return true
		}
	}
	return false
}

var auditDefaultBatch = struct{ maxEvents, maxBytes, intervalMs int64 }{
	maxEvents:  100,
	maxBytes:   1_000_000,
	intervalMs: 30_000,
}

var auditDefaultRetry = struct{ maxAttempts, baseMs, maxMs int64 }{
	maxAttempts: 5,
	baseMs:      1_000,
	maxMs:       60_000,
}

type auditSinkBatchNorm struct {
	MaxEvents  int64 `json:"maxEvents"`
	MaxBytes   int64 `json:"maxBytes"`
	IntervalMs int64 `json:"intervalMs"`
}
type auditSinkRetryNorm struct {
	MaxAttempts int64 `json:"maxAttempts"`
	BaseMs      int64 `json:"baseMs"`
	MaxMs       int64 `json:"maxMs"`
}

func auditSinkPickInt(v any, fallback, lo, hi int64) int64 {
	f, ok := auditNumber(v)
	if !ok {
		return fallback
	}
	n := int64(math.Floor(f))
	if n < lo {
		n = lo
	}
	if n > hi {
		n = hi
	}
	return n
}

func auditSinkPickString(v any, fallback string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fallback
}

func auditValidateAuth(raw any) map[string]any {
	r, ok := raw.(map[string]any)
	if !ok {
		return map[string]any{"type": "none"}
	}
	switch r["type"] {
	case "bearer":
		return map[string]any{"type": "bearer", "token": auditSinkPickString(r["token"], "")}
	case "basic":
		return map[string]any{
			"type":     "basic",
			"username": auditSinkPickString(r["username"], ""),
			"password": auditSinkPickString(r["password"], ""),
		}
	case "header":
		return map[string]any{
			"type":  "header",
			"name":  auditSinkPickString(r["name"], ""),
			"value": auditSinkPickString(r["value"], ""),
		}
	default:
		return map[string]any{"type": "none"}
	}
}

func auditValidateFilter(raw any) map[string]any {
	out := map[string]any{}
	r, ok := raw.(map[string]any)
	if !ok {
		return out
	}
	for _, key := range []string{"decisions", "tools", "clients"} {
		if arr, ok := r[key].([]any); ok {
			strs := make([]string, 0, len(arr))
			for _, v := range arr {
				if s, ok := v.(string); ok {
					strs = append(strs, s)
				}
			}
			out[key] = strs
		}
	}
	if _, ok := auditNumber(r["maxAgeSeconds"]); ok {
		out["maxAgeSeconds"] = auditSinkPickInt(r["maxAgeSeconds"], 0, 0, math.MaxInt64)
	}
	return out
}

func auditValidatePayload(raw any, typ string) map[string]any {
	def := auditStarterTemplates()[typ]
	r, ok := raw.(map[string]any)
	if !ok {
		return map[string]any{"template": def}
	}
	out := map[string]any{}
	if t, present := r["template"]; present {
		out["template"] = t
	} else {
		out["template"] = def
	}
	if ct, ok := r["contentType"].(string); ok {
		out["contentType"] = ct
	}
	if ex, ok := r["extra"].(map[string]any); ok {
		out["extra"] = ex
	}
	return out
}

func auditNormalizeSink(raw json.RawMessage) (json.RawMessage, bool) {
	var r map[string]any
	if json.Unmarshal(raw, &r) != nil || r == nil {
		return nil, false
	}
	id := strings.TrimSpace(auditSinkPickString(r["id"], ""))
	name := auditSinkPickString(r["name"], id)
	typ := auditSinkPickString(r["type"], "")
	if id == "" || !auditIsSinkType(typ) {
		return nil, false
	}

	batchRaw, _ := r["batch"].(map[string]any)
	retryRaw, _ := r["retry"].(map[string]any)

	batch := auditSinkBatchNorm{
		MaxEvents:  auditSinkPickInt(batchRaw["maxEvents"], auditDefaultBatch.maxEvents, 1, 10_000),
		MaxBytes:   auditSinkPickInt(batchRaw["maxBytes"], auditDefaultBatch.maxBytes, 1_024, 100_000_000),
		IntervalMs: auditSinkPickInt(batchRaw["intervalMs"], auditDefaultBatch.intervalMs, 1_000, 24*60*60*1_000),
	}
	retry := auditSinkRetryNorm{
		MaxAttempts: auditSinkPickInt(retryRaw["maxAttempts"], auditDefaultRetry.maxAttempts, 1, 100),
		BaseMs:      auditSinkPickInt(retryRaw["baseMs"], auditDefaultRetry.baseMs, 100, 60_000),
		MaxMs:       auditSinkPickInt(retryRaw["maxMs"], auditDefaultRetry.maxMs, 1_000, 24*60*60*1_000),
	}

	enabled := true
	if b, ok := r["enabled"].(bool); ok && !b {
		enabled = false
	}

	fields := []auditSinkField{
		{"id", id},
		{"name", name},
		{"type", typ},
		{"enabled", enabled},
		{"auth", auditValidateAuth(r["auth"])},
		{"batch", batch},
		{"retry", retry},
		{"filter", auditValidateFilter(r["filter"])},
		{"payload", auditValidatePayload(r["payload"], typ)},
	}
	for _, key := range []string{"endpoint", "path", "region"} {
		if s, ok := r[key].(string); ok {
			fields = append(fields, auditSinkField{key, s})
		}
	}
	return auditMarshalSinkFields(fields), true
}

type auditSinkField struct {
	k string
	v any
}

func auditMarshalSinkFields(fields []auditSinkField) json.RawMessage {
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(f.k)
		vb, err := json.Marshal(f.v)
		if err != nil {
			vb = []byte("null")
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return json.RawMessage(b.String())
}

var auditMetadataHostnames = map[string]bool{
	"metadata.google.internal": true,
	"metadata":                 true,
}

func auditSinkSecurityError(s auditSink) string {
	if s.Type == "file-jsonl" {
		return auditResolveSinkFilePathError(s.Path)
	}
	endpoint := s.Endpoint
	if endpoint == "" {
		if s.Type == "datadog" {
			return ""
		}
		return "sink endpoint required"
	}
	u, err := auditParseURL(endpoint)
	if err != nil {
		clip := endpoint
		if len(clip) > 80 {
			clip = clip[:80]
		}
		return "invalid endpoint URL: " + clip
	}
	if u.scheme != "http" && u.scheme != "https" {
		return "endpoint must be http(s), got '" + u.scheme + ":'"
	}
	if auditIsBlockedSinkHost(u.host) {
		return "endpoint host '" + u.host + "' is blocked (link-local / cloud-metadata)"
	}
	return ""
}

func auditPathLooksAbsolute(p string) bool {
	return filepath.IsAbs(p) || strings.HasPrefix(p, "/")
}

func auditResolveSinkFilePathError(p string) string {
	if p == "" {
		return "file-jsonl sink missing path"
	}
	if strings.ContainsRune(p, '\x00') {
		return "invalid path"
	}
	root := auditSinkDirRoot()
	rootAbs, _ := filepath.Abs(root)
	var target string
	if auditPathLooksAbsolute(p) {
		target, _ = filepath.Abs(p)
	} else {
		target, _ = filepath.Abs(filepath.Join(rootAbs, p))
	}
	if !config.PathInsideRoot(rootAbs, target) {
		return "file-jsonl path must be inside " + rootAbs
	}
	return ""
}

func auditSinkDirRoot() string {
	if d := os.Getenv("SSG_AUDIT_SINK_DIR"); d != "" {
		return d
	}
	return config.Path("audit-sinks")
}

type auditURL struct {
	scheme string
	host   string
}

func auditParseURL(endpoint string) (auditURL, error) {
	i := strings.Index(endpoint, "://")
	if i <= 0 {
		return auditURL{}, errAuditBadURL
	}
	scheme := strings.ToLower(endpoint[:i])
	authority := auditURLAuthority(endpoint[i+3:])
	if authority == "" {
		return auditURL{}, errAuditBadURL
	}
	host := auditAuthorityHost(authority)
	if host == "" {
		return auditURL{}, errAuditBadURL
	}
	return auditURL{scheme: scheme, host: host}, nil
}

func auditURLAuthority(rest string) string {
	end := len(rest)
	for j, c := range rest {
		if c == '/' || c == '?' || c == '#' {
			end = j
			break
		}
	}
	return rest[:end]
}

func auditAuthorityHost(authority string) string {
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		authority = authority[at+1:]
	}
	host := authority
	if strings.HasPrefix(host, "[") {
		if rb := strings.Index(host, "]"); rb >= 0 {
			host = host[1:rb]
		}
	} else if c := strings.LastIndex(host, ":"); c >= 0 {
		if auditAllDigits(host[c+1:]) {
			host = host[:c]
		}
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

var errAuditBadURL = auditErr("invalid url")

type auditErr string

func (e auditErr) Error() string { return string(e) }

func auditAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func auditIsBlockedSinkHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(hostname, "["), "]"))
	return auditMetadataHostnames[h] || auditIsLinkLocalV4(h) || auditIsLinkLocalV6(h) || h == "fd00:ec2::254"
}

func auditIsLinkLocalV4(h string) bool {
	if !strings.HasPrefix(h, "169.254.") {
		return false
	}
	rest := strings.Split(h, ".")
	return len(rest) == 4 && auditAllDigits(rest[2]) && auditAllDigits(rest[3]) &&
		auditAllDigits(rest[0]) && auditAllDigits(rest[1])
}

func auditIsLinkLocalV6(h string) bool {
	if len(h) < 5 || !strings.HasPrefix(h, "fe") {
		return false
	}
	return strings.IndexByte("89ab", h[2]) >= 0 && h[3] >= '0' && h[3] <= 'f' && h[4] == ':'
}

func auditStarterTemplates() map[string]any {
	httpEvent := map[string]any{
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
	datadogEvent := map[string]any{
		"id":          "{{id}}",
		"tool":        "{{tool}}",
		"decision":    "{{decision}}",
		"rule_id":     "{{rule_id}}",
		"input":       "{{input}}",
		"duration_ns": "{{duration_ns}}",
		"client":      "{{client}}",
		"session_id":  "{{session_id}}",
	}
	return map[string]any{
		"http-json": map[string]any{
			"ts":     "{{__ts_iso}}",
			"host":   "{{__host}}",
			"source": "ssg",
			"event":  httpEvent,
		},
		"splunk-hec": map[string]any{
			"time":       "{{__ts_epoch}}",
			"host":       "{{__host}}",
			"source":     "ssg",
			"sourcetype": "_json",
			"event":      splunkEvent,
		},
		"datadog": map[string]any{
			"ddsource":  "ssg",
			"ddtags":    "env:dev,service:ssg",
			"hostname":  "{{__host}}",
			"service":   "ssg",
			"message":   "{{tool}} → {{decision}}",
			"ssg_event": datadogEvent,
		},
		"file-jsonl": map[string]any{
			"ts":          "{{__ts_iso}}",
			"tool":        "{{tool}}",
			"decision":    "{{decision}}",
			"rule_id":     "{{rule_id}}",
			"input":       "{{input}}",
			"duration_ns": "{{duration_ns}}",
			"client":      "{{client}}",
			"session_id":  "{{session_id}}",
		},
	}
}

var auditSinkHost = func() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}()

type auditSinkSampleRow struct {
	Rowid      int64
	ID         string
	Tool       string
	Input      *string
	RuleID     *string
	Decision   string
	Timestamp  int64
	DurationNS *int64
	Source     *string
	Client     *string
	SessionID  *string
	UserID     *string
}

func auditSyntheticContext(sinkID string, row auditSinkSampleRow) map[string]string {
	tsSec := row.Timestamp
	tsMs := tsSec * 1000
	iso := time.UnixMilli(tsMs).UTC().Format("2006-01-02T15:04:05.000Z07:00")
	return map[string]string{
		"__ts_epoch": strconv.FormatInt(tsSec, 10),
		"__ts_iso":   iso,
		"__ts_ms":    strconv.FormatInt(tsMs, 10),
		"__host":     auditSinkHost,
		"__sink_id":  sinkID,
	}
}

func auditValueForKey(key string, row auditSinkSampleRow, synth map[string]string) any {
	if v, ok := synth[key]; ok {
		return v
	}
	switch key {
	case "id":
		return row.ID
	case "tool":
		return row.Tool
	case "decision":
		return row.Decision
	case "timestamp":
		return row.Timestamp
	case "duration_ns":
		return auditNullableI64(row.DurationNS)
	}
	return auditNullableColumn(key, row)
}

func auditNullableColumn(key string, row auditSinkSampleRow) any {
	switch key {
	case "input":
		return auditNullableStr(row.Input)
	case "rule_id":
		return auditNullableStr(row.RuleID)
	case "source":
		return auditNullableStr(row.Source)
	case "client":
		return auditNullableStr(row.Client)
	case "session_id":
		return auditNullableStr(row.SessionID)
	case "user_id":
		return auditNullableStr(row.UserID)
	}
	return nil
}

func auditNullableStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}
func auditNullableI64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func auditRenderString(template string, row auditSinkSampleRow, synth map[string]string) any {
	if key, ok := auditSoleKey(template); ok {
		return auditValueForKey(key, row, synth)
	}
	var b strings.Builder
	i := 0
	for i < len(template) {
		open := strings.Index(template[i:], "{{")
		if open < 0 {
			b.WriteString(template[i:])
			break
		}
		open += i
		close := strings.Index(template[open+2:], "}}")
		if close < 0 {
			b.WriteString(template[i:])
			break
		}
		close += open + 2
		key := template[open+2 : close]
		if auditIsPlaceholderKey(key) {
			b.WriteString(template[i:open])
			v := auditValueForKey(key, row, synth)
			if v != nil {
				b.WriteString(auditStringifyScalar(v))
			}
			i = close + 2
		} else {
			b.WriteString(template[i : open+2])
			i = open + 2
		}
	}
	return b.String()
}

func auditSoleKey(template string) (string, bool) {
	if len(template) < 5 || !strings.HasPrefix(template, "{{") || !strings.HasSuffix(template, "}}") {
		return "", false
	}
	inner := template[2 : len(template)-2]
	if !auditIsPlaceholderKey(inner) {
		return "", false
	}
	return inner, true
}

func auditIsPlaceholderKey(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func auditStringifyScalar(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case int64:
		return strconv.FormatInt(n, 10)
	case int:
		return strconv.Itoa(n)
	case float64:
		if n == math.Trunc(n) && !math.IsInf(n, 0) {
			return strconv.FormatInt(int64(n), 10)
		}
		return strconv.FormatFloat(n, 'g', -1, 64)
	case bool:
		if n {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func auditRenderTree(node any, row auditSinkSampleRow, synth map[string]string) any {
	switch n := node.(type) {
	case string:
		return auditRenderString(n, row, synth)
	case []any:
		out := make([]any, len(n))
		for i, v := range n {
			out[i] = auditRenderTree(v, row, synth)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(n))
		for k, v := range n {
			out[k] = auditRenderTree(v, row, synth)
		}
		return out
	default:
		return node
	}
}

func auditRenderPayload(nsink map[string]any, row auditSinkSampleRow) any {
	sinkID, _ := nsink["id"].(string)
	synth := auditSyntheticContext(sinkID, row)

	payload, _ := nsink["payload"].(map[string]any)
	rendered := auditRenderTree(auditPayloadTemplate(payload), row, synth)
	return auditMergePayloadExtra(payload, rendered)
}

func auditPayloadTemplate(payload map[string]any) any {
	if t, ok := payload["template"]; ok && t != nil {
		return t
	}
	return map[string]any{}
}

func auditMergePayloadExtra(payload map[string]any, rendered any) any {
	extra, ok := payload["extra"].(map[string]any)
	if !ok {
		return rendered
	}
	robj, ok := rendered.(map[string]any)
	if !ok {
		return rendered
	}
	merged := make(map[string]any, len(extra)+len(robj))
	for k, v := range extra {
		merged[k] = v
	}
	for k, v := range robj {
		merged[k] = v
	}
	return merged
}

type auditDispatchResult struct {
	OK     bool
	Status int
	Error  string
}

func (d auditDispatchResult) toMap() map[string]any {
	m := map[string]any{"ok": d.OK, "status": d.Status}
	if d.Error != "" {
		m["error"] = d.Error
	}
	return m
}

func (r *Router) registerAuditDispatchAnchor() {}

func auditDispatchBatch(ctx context.Context, sink auditSink, nsink map[string]any, rendered []any) auditDispatchResult {
	if len(rendered) == 0 {
		return auditDispatchResult{OK: true, Status: 204}
	}

	if secErr := auditSinkSecurityError(sink); secErr != "" {
		return auditDispatchResult{OK: false, Status: 0, Error: secErr}
	}

	if sink.Type == "file-jsonl" {
		return auditDispatchFile(sink, rendered)
	}

	if sink.Endpoint == "" {
		return auditDispatchResult{OK: false, Status: 0, Error: "sink missing endpoint"}
	}
	return auditDispatchHTTP(ctx, sink, nsink, rendered)
}

func auditDispatchFile(sink auditSink, rendered []any) auditDispatchResult {
	target, perr := auditResolveSinkFilePath(sink.Path)
	if perr != "" {
		return auditDispatchResult{OK: false, Status: 0, Error: perr}
	}
	var b strings.Builder
	for i, rec := range rendered {
		if i > 0 {
			b.WriteByte('\n')
		}
		jb, err := json.Marshal(rec)
		if err != nil {
			jb = []byte("null")
		}
		b.Write(jb)
	}
	b.WriteByte('\n')
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return auditDispatchResult{OK: false, Status: 0, Error: err.Error()}
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return auditDispatchResult{OK: false, Status: 0, Error: err.Error()}
	}
	_, werr := f.WriteString(b.String())
	_ = f.Close()
	if werr != nil {
		return auditDispatchResult{OK: false, Status: 0, Error: werr.Error()}
	}
	return auditDispatchResult{OK: true, Status: 200}
}

func auditDispatchBody(sinkType string, rendered []any) string {
	switch sinkType {
	case "splunk-hec":
		var b strings.Builder
		for i, rec := range rendered {
			if i > 0 {
				b.WriteByte('\n')
			}
			jb, _ := json.Marshal(rec)
			b.Write(jb)
		}
		return b.String()
	case "datadog":
		jb, _ := json.Marshal(rendered)
		return string(jb)
	}
	if len(rendered) == 1 {
		jb, _ := json.Marshal(rendered[0])
		return string(jb)
	}
	jb, _ := json.Marshal(rendered)
	return string(jb)
}

func auditDispatchContentType(nsink map[string]any) string {
	if payload, ok := nsink["payload"].(map[string]any); ok {
		if ct, ok := payload["contentType"].(string); ok && ct != "" {
			return ct
		}
	}
	return "application/json"
}

func auditDispatchHTTP(ctx context.Context, sink auditSink, nsink map[string]any, rendered []any) auditDispatchResult {
	body := auditDispatchBody(sink.Type, rendered)

	headers := map[string]string{
		"content-type": auditDispatchContentType(nsink),
		"user-agent":   "sigmashake-ssg-forwarder",
	}
	auditApplyAuth(headers, nsink["auth"], sink.Type)

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, sink.Endpoint, strings.NewReader(body))
	if err != nil {
		return auditDispatchResult{OK: false, Status: 0, Error: err.Error()}
	}
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}

	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: auditSinkTransport(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return auditDispatchResult{OK: false, Status: 0, Error: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	return auditDispatchClassify(resp)
}

func auditDispatchClassify(resp *http.Response) auditDispatchResult {
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := resp.Header.Get("Location")
		if loc == "" {
			loc = "?"
		}
		return auditDispatchResult{OK: false, Status: resp.StatusCode,
			Error: "refusing to follow redirect to '" + loc + "'"}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return auditDispatchResult{OK: true, Status: resp.StatusCode}
	}
	detail := ""
	if b, err := io.ReadAll(io.LimitReader(resp.Body, 512)); err == nil {
		detail = string(b)
	}
	msg := "HTTP " + strconv.Itoa(resp.StatusCode)
	if detail != "" {
		msg += ": " + detail
	}
	return auditDispatchResult{OK: false, Status: resp.StatusCode, Error: msg}
}

func auditApplyAuth(headers map[string]string, authRaw any, sinkType string) {
	auth, ok := authRaw.(map[string]any)
	if !ok {
		return
	}
	switch auth["type"] {
	case "bearer":
		token, _ := auth["token"].(string)
		switch sinkType {
		case "splunk-hec":
			headers["Authorization"] = "Splunk " + token
		case "datadog":
			headers["DD-API-KEY"] = token
		default:
			headers["Authorization"] = "Bearer " + token
		}
	case "basic":
		username, _ := auth["username"].(string)
		password, _ := auth["password"].(string)
		encoded := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
		headers["Authorization"] = "Basic " + encoded
	case "header":
		name, _ := auth["name"].(string)
		value, _ := auth["value"].(string)
		if name != "" {
			headers[name] = value
		}
	case "none":
	}
}

func auditResolveSinkFilePath(p string) (string, string) {
	if p == "" {
		return "", "file-jsonl sink missing path"
	}
	if strings.ContainsRune(p, '\x00') {
		return "", "invalid path"
	}
	root := auditSinkDirRoot()
	rootAbs, _ := filepath.Abs(root)
	var target string
	if auditPathLooksAbsolute(p) {
		target, _ = filepath.Abs(p)
	} else {
		target, _ = filepath.Abs(filepath.Join(rootAbs, p))
	}
	if !config.PathInsideRoot(rootAbs, target) {
		return "", "file-jsonl path must be inside " + rootAbs
	}
	return target, ""
}

func (r *Router) handleAuditPrune(w http.ResponseWriter, req *http.Request) {
	cfg := auditLoadConfig()
	target := int64(math.Floor(float64(cfg.MaxRows) / 2))
	if target < 100 {
		target = 100
	}

	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"pruned_count":    0,
			"remaining_count": 0,
			"message":         "Audit log is already within the target size.",
		})
		return
	}
	sqlDB := r.db.SQLDB()
	ctx := req.Context()

	if db.CurrentAuditSigner() == nil {
		active, err := db.AuditChainActive(ctx, sqlDB)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if active {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"ok":    false,
				"error": "audit chain is active and the seal key is not loaded; deletion refused",
			})
			return
		}
	}

	var total int64
	if err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&total); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	if total <= target {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"pruned_count":    0,
			"remaining_count": total,
			"message":         "Audit log is already within the target size.",
		})
		return
	}

	toDelete := total - target
	minRetentionMs := int64(math.Floor(cfg.MinRetentionHours * 60 * 60 * 1000))
	var execErr error
	if minRetentionMs > 0 {
		cutoffSec := (time.Now().UnixMilli() - minRetentionMs) / 1000
		_, execErr = db.DeleteAuditPrefix(ctx, sqlDB, &cutoffSec, toDelete)
	} else {
		_, execErr = db.DeleteAuditPrefix(ctx, sqlDB, nil, toDelete)
	}
	if execErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": execErr.Error()})
		return
	}

	var remaining int64
	if err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&remaining); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	pruned := total - remaining

	auditRecordDeletion("pruneAuditLogTo", pruned,
		"target="+strconv.FormatInt(target, 10)+" retentionMs="+strconv.FormatInt(minRetentionMs, 10))

	r.auditSnap.invalidate()
	r.hub.Broadcast("activity-updated", nil)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"pruned_count":    pruned,
		"remaining_count": remaining,
		"message":         auditPruneMessage(pruned, remaining),
	})
}

func auditRecordDeletion(source string, deleted int64, detail string) {
	if deleted <= 0 {
		return
	}
	defer func() { _ = recover() }()

	argv := ""
	if len(os.Args) > 1 {
		end := 3
		if len(os.Args) < end {
			end = len(os.Args)
		}
		argv = strings.Join(os.Args[1:end], " ")
	}

	var detailVal any
	if detail != "" {
		detailVal = detail
	} else {
		detailVal = nil
	}

	type kv struct {
		k string
		v any
	}
	fields := []kv{
		{"ts", time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00")},
		{"pid", os.Getpid()},
		{"argv", argv},
		{"source", source},
		{"deleted", deleted},
		{"detail", detailVal},
		{"stack", "Go:handleAuditPrune <- pruneAuditLogTo"},
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(f.k)
		vb, err := json.Marshal(f.v)
		if err != nil {
			vb = []byte("null")
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	b.WriteByte('\n')

	path := config.Path("audit-deletions.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.WriteString(b.String())
}

func auditPruneMessage(pruned, remaining int64) string {
	return "Trimmed " + auditGroupThousands(pruned) + " oldest entries; " +
		auditGroupThousands(remaining) + " kept."
}

func auditGroupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
		if len(s) > pre {
			b.WriteByte(',')
		}
	}
	for i := pre; i < len(s); i += 3 {
		b.WriteString(s[i : i+3])
		if i+3 < len(s) {
			b.WriteByte(',')
		}
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

type auditTopRuleRow struct {
	RuleID   string `json:"ruleId"`
	Decision string `json:"decision"`
	Count    int64  `json:"count"`
	LastSeen int64  `json:"lastSeen"`
}

type auditTopBlockRow struct {
	Tool     string  `json:"tool"`
	RuleID   *string `json:"ruleId"`
	Count    int64   `json:"count"`
	LastSeen int64   `json:"lastSeen"`
}

func auditParseWindow(v string) string {
	switch v {
	case "today", "7d", "30d":
		return v
	default:
		return auditInsightsDefaultWin
	}
}

func auditWindowSinceSec(window string) int64 {
	now := time.Now()
	switch window {
	case "today":
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return midnight.Unix()
	case "30d":
		return now.Unix() - 30*24*3600
	default:
		return now.Unix() - 7*24*3600
	}
}

func (r *Router) handleAuditTopRules(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	window := auditParseWindow(q.Get("window"))
	limit := auditClampInt(q.Get("limit"), auditInsightsDefaultLimit, 1, auditInsightsMaxLimit)
	sinceSec := auditWindowSinceSec(window)

	rows := []auditTopRuleRow{}
	if sqlDB := r.auditReadDB(req.Context()); sqlDB != nil {
		got := auditSnapDo(&r.auditSnap, "top-rules:"+window+":"+strconv.Itoa(limit), true,
			func() (auditInsight[auditTopRuleRow], bool) {
				rows, err := auditQueryTopRules(req.Context(), sqlDB, sinceSec, limit)
				return auditInsight[auditTopRuleRow]{sinceSec: sinceSec, rows: rows, err: err}, err == nil
			})
		if got.err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": got.err.Error(), "rows": []auditTopRuleRow{}})
			return
		}
		rows, sinceSec = got.rows, got.sinceSec
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"window":   window,
		"sinceSec": sinceSec,
		"limit":    limit,
		"rows":     rows,
	})
}

type auditInsight[T any] struct {
	sinceSec int64
	rows     []T
	err      error
}

func auditQueryTopRules(ctx context.Context, sqlDB *sql.DB, sinceSec int64, limit int) ([]auditTopRuleRow, error) {
	res, err := sqlDB.QueryContext(ctx, db.AuditTopRulesSQL, sinceSec, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Close() }()
	return auditCollectTopRules(res)
}

type auditRowIter interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func auditCollectTopRules(res auditRowIter) ([]auditTopRuleRow, error) {
	rows := []auditTopRuleRow{}
	for res.Next() {
		var row auditTopRuleRow
		if err := res.Scan(&row.RuleID, &row.Decision, &row.Count, &row.LastSeen); err != nil {
			continue
		}
		rows = append(rows, row)
	}
	return rows, res.Err()
}

func auditQueryTopBlocks(ctx context.Context, sqlDB *sql.DB, sinceSec int64, limit int) ([]auditTopBlockRow, error) {
	res, err := sqlDB.QueryContext(ctx,
		`SELECT tool, rule_id, COUNT(*) AS count, MAX(timestamp) AS last_seen
		 FROM audit_log
		 WHERE decision IN ('block', 'ask') AND timestamp >= ?
		 GROUP BY tool, rule_id
		 ORDER BY count DESC, last_seen DESC
		 LIMIT ?`, sinceSec, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Close() }()
	return auditCollectTopBlocks(res)
}

func auditCollectTopBlocks(res auditRowIter) ([]auditTopBlockRow, error) {
	rows := []auditTopBlockRow{}
	for res.Next() {
		var row auditTopBlockRow
		if err := res.Scan(&row.Tool, &row.RuleID, &row.Count, &row.LastSeen); err != nil {
			continue
		}
		rows = append(rows, row)
	}
	return rows, res.Err()
}

func (r *Router) handleAuditTopBlocks(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	window := auditParseWindow(q.Get("window"))
	limit := auditClampInt(q.Get("limit"), auditInsightsDefaultLimit, 1, auditInsightsMaxLimit)
	sinceSec := auditWindowSinceSec(window)

	rows := []auditTopBlockRow{}
	if sqlDB := r.auditReadDB(req.Context()); sqlDB != nil {
		got := auditSnapDo(&r.auditSnap, "top-blocks:"+window+":"+strconv.Itoa(limit), true,
			func() (auditInsight[auditTopBlockRow], bool) {
				rows, err := auditQueryTopBlocks(req.Context(), sqlDB, sinceSec, limit)
				return auditInsight[auditTopBlockRow]{sinceSec: sinceSec, rows: rows, err: err}, err == nil
			})
		if got.err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": got.err.Error(), "rows": []auditTopBlockRow{}})
			return
		}
		rows, sinceSec = got.rows, got.sinceSec
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"window":   window,
		"sinceSec": sinceSec,
		"limit":    limit,
		"rows":     rows,
	})
}

type auditBlockedRow struct {
	Tool           string  `json:"tool"`
	Input          string  `json:"input"`
	RuleID         *string `json:"rule_id"`
	Decision       string  `json:"decision"`
	Timestamp      int64   `json:"timestamp"`
	DurationNS     *int64  `json:"duration_ns"`
	RulesEvaluated *int64  `json:"rules_evaluated"`
	RepeatCount    int64   `json:"repeat_count"`
	SourceFile     *string `json:"source_file"`
}

type auditRuleStatus struct {
	enabled    bool
	decision   string
	sourceFile *string
}

func (r *Router) handleAuditBlocked(w http.ResponseWriter, req *http.Request) {
	sqlDB := r.auditReadDB(req.Context())
	if sqlDB == nil {
		writeJSON(w, http.StatusOK, []auditBlockedRow{})
		return
	}
	got := auditSnapDo(&r.auditSnap, "blocked", true, func() ([]auditBlockedRow, bool) {
		return r.buildBlockedRows(req.Context(), sqlDB)
	})
	writeJSON(w, http.StatusOK, got)
}

func (r *Router) buildBlockedRows(ctx context.Context, sqlDB *sql.DB) ([]auditBlockedRow, bool) {
	sessionStart := time.Now().Unix() - auditBlockedWindowSec
	rawLimit := auditBlockedLimit * 50
	if rawLimit < 500 {
		rawLimit = 500
	}

	rulesByID := r.auditBlockedRuleStatus(ctx, sqlDB)

	rows, err := sqlDB.QueryContext(ctx,
		`SELECT tool, input, rule_id, decision, timestamp,
		        COALESCE(duration_ns, duration_ms * 1000000) AS duration_ns,
		        rules_evaluated
		 FROM audit_log
		 WHERE decision IN ('block', 'force') AND timestamp >= ?
		 ORDER BY timestamp DESC, rowid DESC LIMIT ?`, sessionStart, rawLimit)
	if err != nil {
		return []auditBlockedRow{}, false
	}
	defer func() { _ = rows.Close() }()

	col := &auditBlockedCollapser{
		rulesByID:     rulesByID,
		collapsed:     make([]auditBlockedRow, 0, auditBlockedLimit),
		byFingerprint: map[string]int{},
	}
	for rows.Next() {
		var raw auditBlockedRaw
		if err := rows.Scan(&raw.tool, &raw.input, &raw.ruleID, &raw.decision, &raw.ts, &raw.durNS, &raw.rulesEval); err != nil {
			continue
		}
		col.add(raw)
	}
	return col.collapsed, rows.Err() == nil
}

func (r *Router) auditBlockedRuleStatus(ctx context.Context, sqlDB *sql.DB) map[string]auditRuleStatus {
	rulesByID := map[string]auditRuleStatus{}
	fileMap, onDisk := rulesFileMapAndOnDisk(r.rulesDir())
	for _, ru := range onDisk {
		var sfp *string
		if base, ok := fileMap[ru.ruleID]; ok && base != "" {
			b := base
			sfp = &b
		}
		if _, seen := rulesByID[ru.ruleID]; !seen {
			rulesByID[ru.ruleID] = auditRuleStatus{enabled: ru.enabled, decision: ru.decision, sourceFile: sfp}
		}
	}
	auditFillRuleStatusFromDB(ctx, sqlDB, rulesByID)
	return rulesByID
}

func auditFillRuleStatusFromDB(ctx context.Context, sqlDB *sql.DB, rulesByID map[string]auditRuleStatus) {
	rr, err := sqlDB.QueryContext(ctx, `SELECT id, enabled, decision, source_file FROM rules`)
	if err != nil {
		return
	}
	for rr.Next() {
		var id, decision string
		var enabled int
		var sf sql.NullString
		if err := rr.Scan(&id, &enabled, &decision, &sf); err != nil {
			continue
		}
		if _, seen := rulesByID[id]; seen {
			continue
		}
		var sfp *string
		if sf.Valid && sf.String != "" {
			base := filepath.Base(sf.String)
			sfp = &base
		}
		rulesByID[id] = auditRuleStatus{enabled: enabled != 0, decision: decision, sourceFile: sfp}
	}
	_ = rr.Close()
}

type auditBlockedRaw struct {
	tool, decision, input string
	ruleID                sql.NullString
	ts                    int64
	durNS                 sql.NullInt64
	rulesEval             sql.NullInt64
}

type auditBlockedCollapser struct {
	rulesByID     map[string]auditRuleStatus
	collapsed     []auditBlockedRow
	byFingerprint map[string]int
}

func (c *auditBlockedCollapser) add(raw auditBlockedRaw) {
	ruleIDPtr := statsNullStrPtr(raw.ruleID)
	if !auditBlockedActionable(ruleIDPtr, c.rulesByID) {
		return
	}

	fingerprint := raw.decision + "\x00"
	if ruleIDPtr != nil {
		fingerprint += *ruleIDPtr
	}
	fingerprint += "\x00" + raw.tool + "\x00" + raw.input

	if idx, ok := c.byFingerprint[fingerprint]; ok {
		c.collapsed[idx].RepeatCount++
		return
	}
	if len(c.collapsed) >= auditBlockedLimit {
		return
	}

	var sf *string
	if ruleIDPtr != nil {
		if st, ok := c.rulesByID[*ruleIDPtr]; ok {
			sf = st.sourceFile
		}
	}
	c.collapsed = append(c.collapsed, auditBlockedRow{
		Tool:           raw.tool,
		Input:          statsMaskSecrets(raw.input),
		RuleID:         ruleIDPtr,
		Decision:       raw.decision,
		Timestamp:      raw.ts,
		DurationNS:     statsNullInt64Ptr(raw.durNS),
		RulesEvaluated: statsNullInt64Ptr(raw.rulesEval),
		RepeatCount:    1,
		SourceFile:     sf,
	})
	c.byFingerprint[fingerprint] = len(c.collapsed) - 1
}

func auditBlockedActionable(ruleID *string, rulesByID map[string]auditRuleStatus) bool {
	if ruleID == nil || *ruleID == "" {
		return true
	}
	st, ok := rulesByID[*ruleID]
	if !ok {
		return false
	}
	return st.enabled && (st.decision == "block" || st.decision == "force")
}

func (r *Router) handleAuditEvaldLog(w http.ResponseWriter, req *http.Request) {
	logPath := auditEvaldLogPath()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{"lines": []string{}, "path": logPath})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": []string{}, "path": "", "error": err.Error()})
		return
	}
	lines := auditNonEmptyLines(string(raw))
	if len(lines) > auditEvaldLogTailLines {
		lines = lines[len(lines)-auditEvaldLogTailLines:]
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "path": logPath})
}

func auditEvaldLogPath() string {
	ns := config.DaemonLogPath()
	if _, err := os.Stat(ns); err == nil {
		return ns
	}
	legacy := config.Path("evald.log")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return ns
}

func auditNonEmptyLines(s string) []string {
	parts := strings.Split(s, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func auditClampInt(v string, def, lo, hi int) int {
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	n := int(math.Floor(f))
	if n == 0 {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func auditClampInt64(v string, def, lo, hi int64) int64 {
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	n := int64(math.Floor(f))
	if n == 0 {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func auditNumber(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int64:
		f = float64(n)
	case int:
		f = float64(n)
	case int32:
		f = float64(n)
	case json.Number:
		parsed, err := n.Float64()
		if err != nil {
			return 0, false
		}
		f = parsed
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}
