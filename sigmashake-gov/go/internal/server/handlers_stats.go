package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/protection"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
	"github.com/sigmashakeinc/ssg-go/internal/toolresult"
)

const (
	statsDefaultCPULimitPct = 90
	statsDefaultMemLimitMB  = 512

	statsObservAuditMax = 50_000

	statsGraphAgentIDLen       = 8
	statsGraphInputPreviewMax  = 160
	statsGraphMessageMax       = 120
	statsBackfillMaxLimit      = 2000
	statsBackfillDefaultLimit  = 200
	statsSessionsListDefault   = 100
	statsSessionsListMax       = 500
	statsSessionActiveWindowS  = 300
	statsSessionDetailToolTopN = 10
	statsSessionDetailRuleTopN = 10
	statsSessionAuditMaxLimit  = 500
	statsSessionAuditDefLimit  = 200
	statsSessionAuditInputMax  = 64 * 1024
	statsTokenCharsPerToken    = 4
	statsCloseSessionsMaxKeys  = 32

	statsDaemonLogTailLines = 5
	statsNoisyRuleThreshold = 200
	statsPendingOverflow    = 5

	statsUnspecifiedProjectID    = "__unspecified__"
	statsUnspecifiedProjectLabel = "Unspecified"
)

func statsDecisionZero() map[string]int64 {
	return map[string]int64{"block": 0, "allow": 0, "ask": 0, "log": 0, "shadow": 0, "force": 0}
}

func (r *Router) registerStats() {
	r.mux.HandleFunc("GET /api/state/counters", r.handleStateCounters)
	r.mux.HandleFunc("GET /api/state/counters-windows", r.handleStateCountersWindows)
	r.mux.HandleFunc("GET /api/state/runtime", r.handleStateRuntime)
	r.mux.HandleFunc("GET /api/json/daemon-status", r.handleStatsDaemonStatus)
	r.mux.HandleFunc("GET /api/json/mcp-status", r.handleStatsMcpStatus)
	r.mux.HandleFunc("GET /api/json/supervisors", r.handleStatsSupervisors)
	r.mux.HandleFunc("GET /api/json/debug", r.handleStatsDebug)
	r.mux.HandleFunc("GET /api/json/observability", r.handleStatsObservability)
	r.mux.HandleFunc("GET /api/json/wizard-state", r.handleStatsWizardState)
	r.mux.HandleFunc("POST /api/json/wizard-state", r.handleStatsPostWizardState)
	r.mux.HandleFunc("GET /api/json/maintenance", r.handleStatsMaintenance)
	r.mux.HandleFunc("GET /api/json/setup-status", r.handleStatsSetupStatus)
	r.mux.HandleFunc("GET /api/json/protection-state", r.handleStatsProtectionState)
	r.mux.HandleFunc("GET /api/fingerprint", r.handleStatsFingerprint)

	r.mux.HandleFunc("GET /api/json/sessions/list", r.handleStatsSessionsList)
	r.mux.HandleFunc("GET /api/json/sessions/detail", r.handleStatsSessionsDetail)
	r.mux.HandleFunc("GET /api/json/graph/backfill", r.handleStatsGraphBackfill)
	r.mux.HandleFunc("GET /api/json/graph/session-audit", r.handleStatsGraphSessionAudit)
	r.mux.HandleFunc("POST /api/json/graph/close-sessions", r.handleStatsGraphCloseSessions)
	r.mux.HandleFunc("GET /api/json/approvals", r.handleStatsApprovals)
	r.mux.HandleFunc("GET /api/json/limits", r.handleStatsLimitsGet)
	r.mux.HandleFunc("POST /api/json/limits", r.handleStatsLimitsPost)
}

func (r *Router) statsAuditStats(req *http.Request, sinceSec int64) map[string]int64 {
	return r.statsAuditStatsCtx(req.Context(), sinceSec)
}

const statsDecisionCountSQL = "SELECT decision, COUNT(*) AS count FROM audit_log WHERE timestamp >= ? GROUP BY +decision"

func (r *Router) statsAuditStatsCtx(ctx context.Context, sinceSec int64) map[string]int64 {
	return r.statsAuditStatsKeyed(ctx, "stats:"+strconv.FormatInt(sinceSec, 10), sinceSec, true)
}

func (r *Router) statsAuditStatsRecent(ctx context.Context, sinceSec int64) map[string]int64 {
	sinceSec = r.auditSnap.stableSince(sinceSec)
	return r.statsAuditStatsKeyed(ctx, "stats:"+strconv.FormatInt(sinceSec, 10), sinceSec, false)
}

func (r *Router) statsReadDB(ctx context.Context) *sql.DB {
	if ctx.Done() == nil {
		return r.db.ReadSQL()
	}
	return r.auditReadDB(ctx)
}

func (r *Router) statsAuditStatsKeyed(ctx context.Context, key string, sinceSec int64, strict bool) map[string]int64 {
	if r.db == nil || r.db.SQLDB() == nil {
		return statsDecisionZero()
	}
	got := auditSnapDo(&r.auditSnap, key, strict, func() (map[string]int64, bool) {
		out := statsDecisionZero()
		rows, err := r.statsReadDB(ctx).QueryContext(ctx, statsDecisionCountSQL, sinceSec)
		if err != nil {
			return out, false
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var decision string
			var count int64
			if err := rows.Scan(&decision, &count); err != nil {
				continue
			}
			out[decision] = count
		}
		return out, rows.Err() == nil
	})
	return maps.Clone(got)
}

func statsParseIntDefault(v string, def int) int {
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n == 0 {
		return def
	}
	return n
}

func statsClampInt(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func statsAgentIDFromSessionID(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	stripped := strings.ReplaceAll(sessionID, "-", "")
	if len(stripped) > statsGraphAgentIDLen {
		return stripped[:statsGraphAgentIDLen]
	}
	return stripped
}

func statsMakeSessionKey(client, agentID string) string {
	if agentID == "" {
		agentID = "solo"
	}
	return client + ":" + agentID
}

func statsBuildSessionKey(client, sessionID string) string {
	agentID := "solo"
	if sessionID != "" {
		agentID = statsAgentIDFromSessionID(sessionID)
	}
	return client + ":" + agentID
}

func statsParseSessionKey(key string) (client, agentID string, ok bool) {
	colon := strings.Index(key, ":")
	if colon <= 0 || colon == len(key)-1 {
		return "", "", false
	}
	return key[:colon], key[colon+1:], true
}

func statsEstimateTokens(charLen int) int {
	if charLen <= 0 {
		return 0
	}
	return int(math.Round(float64(charLen) / float64(statsTokenCharsPerToken)))
}

func statsDelegatedModel(tool, rawInput string) string {
	switch strings.ToLower(tool) {
	case "task", "agent", "spawn_subagent":
	default:
		return ""
	}
	if strings.TrimSpace(rawInput) == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err != nil {
		return ""
	}
	raw, ok := obj["model"]
	if !ok {
		return ""
	}
	m, ok := raw.(string)
	if !ok {
		return ""
	}
	m = strings.TrimSpace(m)
	if m == "" || len(m) > 64 {
		return ""
	}
	return m
}

func statsMaskSecrets(s string) string {
	return secretmask.Mask(s)
}

func statsTruncRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func statsNullStrPtr(n sql.NullString) *string {
	if n.Valid {
		v := n.String
		return &v
	}
	return nil
}

func statsNullInt64Ptr(n sql.NullInt64) *int64 {
	if n.Valid {
		v := n.Int64
		return &v
	}
	return nil
}

func statsNullInt64ToIntPtr(n sql.NullInt64) *int {
	if n.Valid {
		v := int(n.Int64)
		return &v
	}
	return nil
}

func (r *Router) handleStateCounters(w http.ResponseWriter, req *http.Request) {
	warnUnsupportedProjectFilter("handleStateCounters", req.URL.Query().Get("project"))
	sinceMsRaw := req.URL.Query().Get("since_ms")
	var sinceSec int64
	if sinceMsRaw != "" {
		if parsed, err := strconv.ParseInt(sinceMsRaw, 10, 64); err == nil && parsed >= 0 {
			sinceSec = parsed / 1000
		} else {
			sinceSec = r.store.ServeSessionStart()
		}
	} else {
		sinceSec = r.store.ServeSessionStart()
	}

	stats := r.statsAuditStats(req, sinceSec)
	body := map[string]any{}
	for k, v := range stats {
		body[k] = v
	}
	body["pending"] = r.store.PendingCount()
	body["since_ms"] = sinceSec * 1000
	body["total"] = stats["allow"] + stats["ask"] + stats["block"] + stats["force"] + stats["log"] + stats["shadow"]
	body["allowed"] = stats["allow"]
	body["denied"] = stats["block"] + stats["force"]
	writeJSON(w, http.StatusOK, body)
}

func (r *Router) handleStateCountersWindows(w http.ResponseWriter, req *http.Request) {
	nowSec := time.Now().Unix()
	launch := r.store.ServeSessionStart()
	windows := []struct {
		key   string
		since int64
	}{
		{"launch", launch},
		{"hour", nowSec - 3600},
		{"day", nowSec - 86400},
		{"week", nowSec - 604800},
		{"all", 0},
	}
	out := map[string]any{}
	for _, win := range windows {
		m := r.statsAuditStatsKeyed(req.Context(), "window:"+win.key, win.since, true)
		var total int64
		obj := map[string]any{}
		for k, v := range m {
			obj[k] = v
			total += v
		}
		obj["total"] = total
		out[win.key] = obj
	}
	out["pending"] = r.store.PendingCount()
	out["since_launch_ms"] = launch * 1000
	out["now_ms"] = nowSec * 1000
	writeJSON(w, http.StatusOK, out)
}

func (r *Router) handleStateRuntime(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.store.DaemonMetrics())
}

func (r *Router) handleStatsDaemonStatus(w http.ResponseWriter, _ *http.Request) {
	var pid *int
	if raw, err := os.ReadFile(config.DaemonPIDPath()); err == nil {
		first := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)[0]
		if n, perr := strconv.Atoi(strings.TrimSpace(first)); perr == nil && n != 0 {
			pid = &n
		}
	}

	status := resolveDaemonStatus(r.store.DaemonStatus())

	logTail := []string{}
	if raw, err := os.ReadFile(auditEvaldLogPath()); err == nil {
		lines := statsNonEmptyLines(string(raw))
		if len(lines) > statsDaemonLogTailLines {
			lines = lines[len(lines)-statsDaemonLogTailLines:]
		}
		logTail = lines
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":      status,
		"pid":         pid,
		"logTail":     logTail,
		"hibernation": nil,
		"configGuard": r.configGuard.HealthMap(),
	})
}

func statsNonEmptyLines(s string) []string {
	parts := strings.Split(s, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (r *Router) handleStatsMcpStatus(w http.ResponseWriter, req *http.Request) {
	var recent, total int64
	if r.db != nil && r.db.SQLDB() != nil {
		sqlDB := r.db.SQLDB()
		ctx := req.Context()
		fiveMinAgo := time.Now().Unix() - 300
		_ = sqlDB.QueryRowContext(ctx, db.AuditMCPRecentCountSQL, fiveMinAgo).Scan(&recent)
		_ = sqlDB.QueryRowContext(ctx, db.AuditMCPTotalCountSQL).Scan(&total)
	}
	status := "inactive"
	if recent > 0 {
		status = "active"
	} else if total > 0 {
		status = "configured"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      status,
		"recentCount": recent,
		"totalCount":  total,
	})
}

func (r *Router) handleStatsSupervisors(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"supervisors": []any{}})
}

func (r *Router) handleStatsDebug(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	uri := q.Get("uri")
	if uri == "" {
		if q.Get("list") == "1" {
			writeJSON(w, http.StatusOK, map[string]any{"uris": []any{}})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing ?uri parameter"})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error": "debug uri resolution not ported in Go port",
		"uri":   uri,
	})
}

func (r *Router) handleStatsObservability(w http.ResponseWriter, req *http.Request) {
	result := map[string]any{}
	dbPath := config.DBPath()

	if r.db != nil && r.db.SQLDB() != nil {
		sqlDB := r.db.SQLDB()
		ctx := req.Context()
		result["db"] = statsObservDB(ctx, sqlDB, dbPath)
		result["audit"] = statsObservAudit(ctx, sqlDB)
		result["rules"] = r.statsObservRules(ctx, sqlDB)
	} else {
		result["db"] = map[string]any{"path": dbPath, "error": "database unavailable"}
	}

	result["process"] = map[string]any{
		"pid":             os.Getpid(),
		"uptime_ms":       time.Since(startTime).Milliseconds(),
		"memory_rss_mb":   statsRSSMB(),
		"runtime":         "go",
		"runtime_version": runtime.Version(),
		"bun_version":     "unknown",
		"node_version":    "go/" + runtime.Version(),
		"platform":        runtime.GOOS,
		"arch":            runtime.GOARCH,
	}

	flightPath := auditEvaldLogPath()
	var flightSize int64
	if fi, err := os.Stat(flightPath); err == nil {
		flightSize = fi.Size()
	}
	result["flight_recorder"] = map[string]any{
		"path":            flightPath,
		"file_size_bytes": flightSize,
		"approx_entries":  int64(math.Round(float64(flightSize) / 200)),
	}

	if resolveDaemonStatus(r.store.DaemonStatus()) == "running" {
		result["daemon"] = "connected"
	} else {
		result["daemon"] = "disconnected"
	}

	writeJSON(w, http.StatusOK, result)
}

func statsObservDB(ctx context.Context, sqlDB *sql.DB, dbPath string) map[string]any {
	journalMode := statsPragmaStr(ctx, sqlDB, "journal_mode")
	synchronous := statsPragmaInt(ctx, sqlDB, "synchronous", -1)
	cacheSize := statsPragmaInt(ctx, sqlDB, "cache_size", 0)
	pageSize := statsPragmaInt(ctx, sqlDB, "page_size", 4096)
	pageCount := statsPragmaInt(ctx, sqlDB, "page_count", 0)

	var walCheckpoint any
	var busy, log, ckpt int64
	if err := sqlDB.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &log, &ckpt); err == nil {
		walCheckpoint = map[string]any{"busy": busy, "log": log, "checkpointed": ckpt}
	}

	tables := make([]map[string]any, 0, 3)
	for _, name := range []string{"rules", "audit_log", "pending_approvals"} {
		var cnt int64 = -1
		_ = sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) AS cnt FROM "+name).Scan(&cnt)
		tables = append(tables, map[string]any{"name": name, "row_count": cnt})
	}

	var fileSize int64
	if fi, err := os.Stat(dbPath); err == nil {
		fileSize = fi.Size()
	}

	return map[string]any{
		"path":            dbPath,
		"file_size_bytes": fileSize,
		"journal_mode":    journalMode,
		"synchronous":     statsSyncLabel(synchronous),
		"cache_size_kb":   int64(math.Abs(float64(cacheSize))),
		"page_size":       pageSize,
		"page_count":      pageCount,
		"allocated_bytes": pageSize * pageCount,
		"wal_checkpoint":  walCheckpoint,
		"tables":          tables,
	}
}

func statsPragmaStr(ctx context.Context, sqlDB *sql.DB, name string) string {
	var v string
	_ = sqlDB.QueryRowContext(ctx, "PRAGMA "+name).Scan(&v)
	if v == "" {
		return "unknown"
	}
	return v
}

func statsPragmaInt(ctx context.Context, sqlDB *sql.DB, name string, def int64) int64 {
	var v int64
	if err := sqlDB.QueryRowContext(ctx, "PRAGMA "+name).Scan(&v); err != nil {
		return def
	}
	return v
}

func statsSyncLabel(synchronous int64) string {
	switch synchronous {
	case 0:
		return "OFF"
	case 1:
		return "NORMAL"
	case 2:
		return "FULL"
	case 3:
		return "EXTRA"
	}
	return strconv.FormatInt(synchronous, 10)
}

func statsObservAudit(ctx context.Context, sqlDB *sql.DB) map[string]any {
	var auditCount int64
	_ = sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&auditCount)
	var oldest, newest sql.NullInt64
	_ = sqlDB.QueryRowContext(ctx, "SELECT MIN(timestamp) FROM audit_log").Scan(&oldest)
	_ = sqlDB.QueryRowContext(ctx, "SELECT MAX(timestamp) FROM audit_log").Scan(&newest)
	util := math.Round(float64(auditCount)/float64(statsObservAuditMax)*100*10) / 10
	return map[string]any{
		"total_rows":       auditCount,
		"max_rows":         statsObservAuditMax,
		"utilization_pct":  util,
		"oldest_timestamp": statsNullInt64Ptr(oldest),
		"newest_timestamp": statsNullInt64Ptr(newest),
	}
}

func (r *Router) statsObservRules(ctx context.Context, sqlDB *sql.DB) map[string]any {
	dbRuleIDs, dbEnabledCount := statsObservDBRuleIDs(ctx, sqlDB)

	rulesDir := r.store.RulesDir()
	fileRuleIDs, fileCount := statsObservFileRuleIDs(rulesDir)

	onlyInFiles := statsIDsNotIn(fileRuleIDs, dbRuleIDs)
	onlyInDB := statsIDsNotIn(dbRuleIDs, fileRuleIDs)

	return map[string]any{
		"file_count":       fileCount,
		"file_rule_count":  len(fileRuleIDs),
		"db_rule_count":    len(dbRuleIDs),
		"db_enabled_count": dbEnabledCount,
		"drift_detected":   len(onlyInFiles) > 0 || len(onlyInDB) > 0,
		"drift_details": map[string]any{
			"only_in_files": onlyInFiles,
			"only_in_db":    onlyInDB,
		},
		"rules_dir":      rulesDir,
		"last_reload_at": nil,
	}
}

func statsObservDBRuleIDs(ctx context.Context, sqlDB *sql.DB) ([]string, int64) {
	dbRuleIDs := []string{}
	var dbEnabledCount int64
	if rr, err := sqlDB.QueryContext(ctx, "SELECT id, enabled FROM rules"); err == nil {
		for rr.Next() {
			var id string
			var enabled int
			if err := rr.Scan(&id, &enabled); err != nil {
				continue
			}
			dbRuleIDs = append(dbRuleIDs, id)
			if enabled != 0 {
				dbEnabledCount++
			}
		}
		_ = rr.Close()
	}
	return dbRuleIDs, dbEnabledCount
}

func statsObservFileRuleIDs(rulesDir string) ([]string, int) {
	fileRuleIDs := []string{}
	fileCount := 0
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		return fileRuleIDs, fileCount
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		fileCount++
		full := filepath.Join(rulesDir, e.Name())
		body, rerr := os.ReadFile(full)
		if rerr != nil {
			continue
		}
		parsed, perr := rules.ParseRulesText(string(body), e.Name())
		if perr != nil {
			continue
		}
		for _, pr := range parsed {
			//goperf:ignore GP003 the rule count of a file is known only after the parse
			fileRuleIDs = append(fileRuleIDs, pr.ID)
		}
	}
	return fileRuleIDs, fileCount
}

func statsIDsNotIn(ids, other []string) []string {
	otherSet := map[string]bool{}
	for _, id := range other {
		otherSet[id] = true
	}
	out := []string{}
	for _, id := range ids {
		if !otherSet[id] {
			out = append(out, id)
		}
	}
	return out
}

func statsRSSMB() float64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return math.Round(float64(m.Sys)/1_048_576*100) / 100
}

func statsWizardStateFromMap(data map[string]any) map[string]any {
	var profile any
	if s, ok := data["profile"].(string); ok {
		profile = s
	}
	var authCompleted any
	if b, ok := data["authCompleted"].(bool); ok {
		authCompleted = b
	}
	dataHome, _ := data["dataHome"].(string)
	return map[string]any{
		"profile":        profile,
		"authCompleted":  authCompleted,
		"setupCompleted": data["setupCompleted"] == true,
		"dataHome":       dataHome,
	}
}

func wizardStateWriteAtomic(data map[string]any) error {
	p := config.Path("wizard.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (r *Router) handleStatsWizardState(w http.ResponseWriter, _ *http.Request) {
	def := statsWizardStateFromMap(map[string]any{})
	raw, err := os.ReadFile(config.Path("wizard.json"))
	if err != nil {
		writeJSON(w, http.StatusOK, def)
		return
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil || data == nil {
		writeJSON(w, http.StatusOK, def)
		return
	}
	writeJSON(w, http.StatusOK, statsWizardStateFromMap(data))
}

func (r *Router) handleStatsPostWizardState(w http.ResponseWriter, req *http.Request) {
	var patch map[string]any
	if err := json.NewDecoder(req.Body).Decode(&patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON"})
		return
	}
	if patch == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Body must be a JSON object"})
		return
	}

	merged := statsWizardMergePatch(statsWizardLoadExisting(), patch)

	if err := wizardStateWriteAtomic(merged); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "Failed to persist wizard state: " + err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, statsWizardStateFromMap(merged))
}

func statsWizardLoadExisting() map[string]any {
	existing := map[string]any{}
	if raw, err := os.ReadFile(config.Path("wizard.json")); err == nil {
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil && parsed != nil {
			existing = parsed
		}
	}
	return existing
}

func statsWizardMergePatch(existing, patch map[string]any) map[string]any {
	merged := make(map[string]any, len(existing))
	for k, v := range existing {
		merged[k] = v
	}
	knownFields := []string{
		"profile", "authCompleted", "setupCompleted", "dataHome",
	}
	for _, field := range knownFields {
		if v, present := patch[field]; present {
			merged[field] = v
		}
	}
	return merged
}

type statsMaintNotification struct {
	ID       string         `json:"id"`
	Severity string         `json:"severity"`
	Title    string         `json:"title"`
	Detail   string         `json:"detail"`
	Action   map[string]any `json:"action,omitempty"`
	Link     map[string]any `json:"link,omitempty"`
}

func (r *Router) handleStatsMaintenance(w http.ResponseWriter, req *http.Request) {
	notifications := []statsMaintNotification{}

	if n, ok := r.statsMaintAuditNotification(req.Context()); ok {
		notifications = append(notifications, n)
	}

	switch resolveDaemonStatus(r.store.DaemonStatus()) {
	case "stopped", "error", "starting":
		notifications = append(notifications, statsMaintNotification{
			ID:       "daemon-disconnected",
			Severity: "critical",
			Title:    "Daemon is not running",
			Detail:   "Your AI agents are not being checked right now. Open a terminal and run `ssg daemon` to restart it.",
			Link:     map[string]any{"label": "View daemon health", "href": "/monitor"},
		})
	case "degraded":
		notifications = append(notifications, statsMaintNotification{
			ID:       "daemon-degraded",
			Severity: "warning",
			Title:    "Daemon is degraded",
			Detail:   "The daemon is online but reporting trouble. Check its logs for connection or slow-tier errors.",
			Link:     map[string]any{"label": "View daemon health", "href": "/monitor"},
		})
	}

	pendingCount := r.store.PendingCount()
	if pendingCount >= statsPendingOverflow {
		plural := "s"
		if pendingCount == 1 {
			plural = ""
		}
		notifications = append(notifications, statsMaintNotification{
			ID:       "pending-overflow",
			Severity: "info",
			Title:    strconv.Itoa(pendingCount) + " approval" + plural + " waiting on you",
			Detail:   "Your AI agents are paused waiting for your decision. Review and approve or deny so they can keep working.",
			Link:     map[string]any{"label": "Review approvals", "href": "/approvals"},
		})
	}

	if n, ok := r.statsMaintNoisyRuleNotification(req.Context()); ok {
		notifications = append(notifications, n)
	}

	rank := map[string]int{"critical": 0, "warning": 1, "info": 2}
	sort.SliceStable(notifications, func(i, j int) bool {
		return rank[notifications[i].Severity] < rank[notifications[j].Severity]
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"notifications": notifications,
		"generated_at":  time.Now().UnixMilli(),
	})
}

func (r *Router) statsMaintAuditNotification(ctx context.Context) (statsMaintNotification, bool) {
	if r.db == nil || r.db.SQLDB() == nil {
		return statsMaintNotification{}, false
	}
	var auditCount int64
	_ = r.db.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&auditCount)
	maxRows := int64(auditDefaultMaxRows)
	if cfg := auditLoadConfig(); cfg.MaxRows > 0 {
		maxRows = cfg.MaxRows
	}
	if auditCount <= maxRows {
		return statsMaintNotification{}, false
	}
	return statsMaintNotification{
		ID:       "audit-over-limit",
		Severity: "warning",
		Title:    "Audit log over its size limit",
		Detail: "The audit log has " + auditGroupThousands(auditCount) + " rows, above your limit of " +
			auditGroupThousands(maxRows) + ". Open Audit → Storage budget to trim it.",
		Link: map[string]any{"label": "Open audit log", "href": "/audit"},
	}, true
}

func (r *Router) statsMaintNoisyRuleNotification(ctx context.Context) (statsMaintNotification, bool) {
	if r.db == nil || r.db.SQLDB() == nil {
		return statsMaintNotification{}, false
	}
	sinceSec := time.Now().Add(-24 * time.Hour).Unix()
	var ruleID string
	var cnt int64
	err := r.db.SQLDB().QueryRowContext(ctx, db.AuditNoisyRuleSQL, sinceSec).Scan(&ruleID, &cnt)
	if err != nil || cnt < statsNoisyRuleThreshold {
		return statsMaintNotification{}, false
	}
	return statsMaintNotification{
		ID:       "noisy-rule:" + ruleID,
		Severity: "info",
		Title:    "A rule is firing a lot",
		Detail: "\"" + ruleID + "\" fired " + auditGroupThousands(cnt) +
			" times in the last 24 hours. If that's expected you can ignore this — otherwise tighten its condition or switch it to log-only.",
		Link: map[string]any{"label": "Open rule", "href": "/rules?highlight=" + ruleID},
	}, true
}

func (r *Router) handleStatsProtectionState(w http.ResponseWriter, req *http.Request) {
	report := r.statsProtectionReport(req)
	writeJSON(w, http.StatusOK, struct {
		protection.Report
		GeneratedAt int64 `json:"generated_at"`
	}{
		Report:      report,
		GeneratedAt: time.Now().UnixMilli(),
	})
}

func (r *Router) statsProtectionReport(req *http.Request) protection.Report {
	return protection.Evaluate(r.statsProtectionSignals(req))
}

func (r *Router) statsProtectionSignals(req *http.Request) protection.Signals {
	daemonStatus := resolveDaemonStatus(r.store.DaemonStatus())
	activeAdapter, adapterHealthy := statsProtectionActiveAdapter()
	rulesTotal := r.statsProtectionRulesTotal()
	maintenanceCritical, maintenanceWarning := r.statsProtectionMaintenanceCounts(req.Context(), daemonStatus)

	return protection.Signals{
		DaemonStatus:        daemonStatus,
		DashboardAlive:      true,
		Mode:                evalModeReadState().Mode,
		ActiveAdapter:       activeAdapter,
		AdapterHealthy:      adapterHealthy,
		RulesTotal:          rulesTotal,
		PendingApprovals:    r.store.PendingCount(),
		SetupOverall:        r.statsProtectionSetupOverall(req.Context(), daemonStatus, rulesTotal),
		MaintenanceCritical: maintenanceCritical,
		MaintenanceWarning:  maintenanceWarning,
	}
}

func statsProtectionActiveAdapter() (string, bool) {
	active := config.DetectClient()
	if active == "" {
		return "", false
	}
	for _, adapter := range buildAdapterList(active, config.ReadActiveClientPin()) {
		id, _ := adapter["id"].(string)
		if id != active {
			continue
		}
		healthy, _ := adapter["healthy"].(bool)
		isActive, _ := adapter["active"].(bool)
		return active, isActive && healthy
	}
	return active, false
}

func (r *Router) statsProtectionRulesTotal() int {
	localRulesDir := r.store.RulesDir()
	if localRulesDir == "" {
		localRulesDir = config.Path("rules")
	}
	globalRulesDir := config.Path("rules")
	localRules := statsCountRules(localRulesDir)
	if localRulesDir == globalRulesDir {
		return localRules
	}
	return localRules + statsCountRules(globalRulesDir)
}

func (r *Router) statsProtectionSetupOverall(ctx context.Context, daemonStatus string, rulesTotal int) string {
	cwd, _ := os.Getwd()
	wiring := config.CheckHookWiring(cwd)
	warn := !(wiring.Global || wiring.Project || wiring.ProjectLocal) ||
		rulesTotal == 0
	daemonWarn, daemonFail := statsSetupDaemonLevel(daemonStatus)
	dbWarn, dbFail := r.statsSetupDBLevel(ctx)
	warn = warn || daemonWarn || dbWarn

	if daemonFail || dbFail {
		return "fail"
	}
	if warn {
		return "warn"
	}
	return "ok"
}

func statsSetupDaemonLevel(daemonStatus string) (warn, fail bool) {
	switch daemonStatus {
	case "running":
		return false, false
	case "degraded":
		return true, false
	}
	return false, true
}

func (r *Router) statsSetupDBLevel(ctx context.Context) (warn, fail bool) {
	if r.db == nil || r.db.SQLDB() == nil {
		return true, false
	}
	var dbRuleCount int64
	if err := r.db.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM rules").Scan(&dbRuleCount); err != nil {
		return false, true
	}
	return dbRuleCount == 0, false
}

func (r *Router) statsProtectionMaintenanceCounts(ctx context.Context, daemonStatus string) (int, int) {
	critical := 0
	warning := 0
	switch daemonStatus {
	case "stopped", "error", "starting":
		critical++
	case "degraded":
		warning++
	}

	if r.db != nil && r.db.SQLDB() != nil {
		var auditCount int64
		_ = r.db.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&auditCount)
		maxRows := int64(auditDefaultMaxRows)
		if cfg := auditLoadConfig(); cfg.MaxRows > 0 {
			maxRows = cfg.MaxRows
		}
		if auditCount > maxRows {
			warning++
		}
	}
	return critical, warning
}

type statsSetupCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

func (r *Router) handleStatsSetupStatus(w http.ResponseWriter, req *http.Request) {
	checks := []statsSetupCheck{}
	home := config.Home()
	cwd, _ := os.Getwd()

	initFiles, initCheck := statsSetupInitCheck(cwd, home)
	checks = append(checks, initCheck)

	checks = append(checks, statsSetupHookCheck(cwd))

	daemonPID, daemonAlive := statsPidAlive(config.DaemonPIDPath())
	checks = append(checks, statsSetupDaemonCheck(daemonPID, daemonAlive))

	dashboardPID, dashboardAlive := statsDashboardAlive()
	checks = append(checks, statsSetupDashboardCheck(dashboardPID, dashboardAlive))

	checks = append(checks, statsVoiceRelayCheck(req.Context()))

	rl := r.statsSetupRules()
	checks = append(checks, rl.localCheck, rl.globalCheck)

	dbs := r.statsSetupDB(req.Context())
	checks = append(checks, dbs.check)

	mcp := r.statsSetupMCP(req.Context())
	checks = append(checks, mcp.check)

	writeJSON(w, http.StatusOK, map[string]any{
		"version":      r.version,
		"generated_at": time.Now().UnixMilli(),
		"summary":      statsSetupSummary(checks),
		"cwd":          cwd,
		"home":         home,
		"credentials":  map[string]any{"hosts_file": statsProbeFile(config.Path("hosts.toml"))},
		"daemon": map[string]any{
			"pid":           daemonPID,
			"alive":         daemonAlive,
			"socket_path":   config.DaemonSocketPath(),
			"socket_exists": daemonAlive,
			"pid_path":      config.DaemonPIDPath(),
		},
		"dashboard": map[string]any{
			"pid":      dashboardPID,
			"alive":    dashboardAlive,
			"pid_path": config.ServePidPath(),
		},
		"native": map[string]any{"available": false},
		"db": map[string]any{
			"path": config.DBPath(), "rules": dbs.ruleCount, "audit_rows": dbs.auditCount, "status": dbs.status,
			"audit_max_rows": auditLoadConfig().AbsoluteMaxRows,
		},
		"mcp": map[string]any{"status": mcp.status, "recent_5min": mcp.recent, "total": mcp.total},
		"rules": map[string]any{
			"local_dir": rl.localDir, "local_count": rl.localCount,
			"global_dir": rl.globalDir, "global_count": rl.globalCount,
		},
		"init_files":     initFiles,
		"flight_log_dir": config.Dir(),
		"adapters":       statsBuildAdapterSetupList(cwd),
		"active_adapter": statsActiveAdapterOrNil(),
		"hub": map[string]any{
			"pins_file": statsProbeFile(config.Path("hub-pins.json")),
			"installs":  []any{}, "in_sync": 0, "drift": 0,
		},
		"checks": checks,
	})
}

func statsSetupInitCheck(cwd, home string) ([]map[string]any, statsSetupCheck) {
	initBase := cwd
	if os.Getenv("SSG_DESKTOP") != "" {
		initBase = home
	}
	initFiles := []map[string]any{
		statsProbeFile(filepath.Join(initBase, ".sigmashake", "config.toml")),
		statsProbeFile(filepath.Join(initBase, ".sigmashake", "rules")),
		statsProbeFile(filepath.Join(initBase, ".sigmashake", "presets")),
		statsProbeFile(filepath.Join(initBase, ".sigmashake", "rules", "security.rules")),
		statsProbeFile(filepath.Join(initBase, ".sigmashake", "presets", "minimal.rules")),
		statsProbeFile(filepath.Join(initBase, ".sigmashake", "presets", "strict.rules")),
	}
	initPresent := 0
	for _, f := range initFiles {
		if exists, _ := f["exists"].(bool); exists {
			initPresent++
		}
	}
	initCheck := statsSetupCheck{
		Name:   "Init files",
		Status: "fail",
		Detail: strconv.Itoa(initPresent) + "/" + strconv.Itoa(len(initFiles)) + " project files present",
	}
	if initPresent >= 4 {
		initCheck.Status = "ok"
	} else if initPresent > 0 {
		initCheck.Status = "warn"
	}
	if initPresent < len(initFiles) {
		initCheck.Fix = "Run: ssg init"
	}
	return initFiles, initCheck
}

func statsSetupHookCheck(cwd string) statsSetupCheck {
	wiring := config.CheckHookWiring(cwd)
	switch {
	case wiring.Global:
		return statsSetupCheck{
			Name:   "Governance hook",
			Status: "ok",
			Detail: "Wired globally — Claude Code is governed in every directory, wherever you launch it",
		}
	case wiring.Project || wiring.ProjectLocal:
		file := wiring.ProjectFile
		if wiring.ProjectLocal && !wiring.Project && wiring.ProjectLocalFile != "" {
			file = wiring.ProjectLocalFile
		}
		return statsSetupCheck{
			Name:   "Governance hook",
			Status: "warn",
			Detail: "Wired for this project only (" + file + ")",
			Fix:    "Run `ssg init` (without --project-only) to govern every directory",
		}
	}
	return statsSetupCheck{
		Name:   "Governance hook",
		Status: "warn",
		Detail: "No SSG PreToolUse hook found — tool calls may not be governed in this directory",
		Fix:    "Run: ssg doctor --fix   (or: ssg init)",
	}
}

func statsSetupPidCheck(name string, pid *int, alive bool, skipDetail, okDetail, staleFix string) statsSetupCheck {
	status := "skip"
	detail := skipDetail
	switch {
	case alive:
		status = "ok"
		detail = okDetail
	case pid != nil:
		status = "warn"
		detail = "PID file exists but process not running (stale)"
	}
	c := statsSetupCheck{Name: name, Status: status, Detail: detail}
	if pid != nil && !alive {
		c.Fix = staleFix
	}
	return c
}

func statsSetupDaemonCheck(pid *int, alive bool) statsSetupCheck {
	return statsSetupPidCheck("Daemon (evald)", pid, alive,
		"Not running (direct eval works without daemon)",
		"PID "+statsPidStr(pid)+", socket active",
		"Run: ssg daemon   (or: ssg serve, which starts it)")
}

func statsSetupDashboardCheck(pid *int, alive bool) statsSetupCheck {
	return statsSetupPidCheck("Dashboard", pid, alive,
		"Not running",
		"PID "+statsPidStr(pid)+" → http://localhost:5599",
		"Run: ssg serve")
}

type statsSetupRulesInfo struct {
	localDir, globalDir     string
	localCount, globalCount int
	localCheck, globalCheck statsSetupCheck
}

func (r *Router) statsSetupRules() statsSetupRulesInfo {
	localRulesDir := r.store.RulesDir()
	if localRulesDir == "" {
		localRulesDir = config.Path("rules")
	}
	globalRulesDir := config.Path("rules")
	localRules := statsCountRules(localRulesDir)
	globalRules := statsCountRules(globalRulesDir)
	lc := statsSetupCheck{
		Name:   "Rules (local)",
		Status: "warn",
		Detail: strconv.Itoa(localRules) + " .rules file" + statsPlural(localRules) + " in " + localRulesDir,
	}
	if localRules > 0 {
		lc.Status = "ok"
	} else {
		lc.Fix = "Run: ssg init"
	}
	gc := statsSetupCheck{
		Name:   "Rules (global)",
		Status: "skip",
		Detail: strconv.Itoa(globalRules) + " .rules file" + statsPlural(globalRules) + " in " + globalRulesDir,
	}
	if globalRules > 0 {
		gc.Status = "ok"
	} else {
		gc.Fix = "Run: ssg hub pull <ruleset-id>"
	}
	return statsSetupRulesInfo{
		localDir: localRulesDir, globalDir: globalRulesDir,
		localCount: localRules, globalCount: globalRules,
		localCheck: lc, globalCheck: gc,
	}
}

type statsSetupDBInfo struct {
	ruleCount, auditCount int64
	status                string
	check                 statsSetupCheck
}

func (r *Router) statsSetupDB(ctx context.Context) statsSetupDBInfo {
	var dbRuleCount, dbAuditCount int64
	dbStatus := "warn"
	dbDetail := "Database not initialized"
	if r.db != nil && r.db.SQLDB() != nil {
		sqlDB := r.db.SQLDB()
		_ = sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM rules").Scan(&dbRuleCount)
		_ = sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&dbAuditCount)
		if dbRuleCount > 0 {
			dbStatus = "ok"
		}
		dbDetail = strconv.FormatInt(dbRuleCount, 10) + " rule" + statsPlural(int(dbRuleCount)) + ", " +
			auditGroupThousands(dbAuditCount) + " audit row" + statsPlural(int(dbAuditCount)) + " (" + config.DBPath() + ")"
	}
	dbc := statsSetupCheck{Name: "SQLite DB", Status: dbStatus, Detail: dbDetail}
	if dbStatus == "warn" {
		if r.db == nil || r.db.SQLDB() == nil {
			dbc.Fix = "Run: ssg init"
		} else {
			dbc.Fix = "Run: ssg rule sync"
		}
	}
	return statsSetupDBInfo{ruleCount: dbRuleCount, auditCount: dbAuditCount, status: dbStatus, check: dbc}
}

type statsSetupMCPInfo struct {
	status        string
	recent, total int64
	check         statsSetupCheck
}

func (r *Router) statsSetupMCP(ctx context.Context) statsSetupMCPInfo {
	mcpStatus := "inactive"
	var mcpRecent, mcpTotal int64
	if r.db != nil && r.db.SQLDB() != nil {
		sqlDB := r.db.SQLDB()
		fiveMinAgo := time.Now().Unix() - 300
		_ = sqlDB.QueryRowContext(ctx, db.AuditMCPRecentCountSQL, fiveMinAgo).Scan(&mcpRecent)
		_ = sqlDB.QueryRowContext(ctx, db.AuditMCPTotalCountSQL).Scan(&mcpTotal)
		if mcpRecent > 0 {
			mcpStatus = "active"
		} else if mcpTotal > 0 {
			mcpStatus = "configured"
		}
	}
	mcpCheck := statsSetupCheck{Name: "MCP server", Status: "skip", Detail: "No MCP traffic recorded"}
	switch mcpStatus {
	case "active":
		mcpCheck.Status = "ok"
		mcpCheck.Detail = "Active — " + strconv.FormatInt(mcpRecent, 10) + " call" + statsPlural(int(mcpRecent)) +
			" in last 5 min, " + auditGroupThousands(mcpTotal) + " all-time"
	case "configured":
		mcpCheck.Status = "ok"
		mcpCheck.Detail = "Configured — " + auditGroupThousands(mcpTotal) + " historical call" + statsPlural(int(mcpTotal)) + ", none recent"
	}
	return statsSetupMCPInfo{status: mcpStatus, recent: mcpRecent, total: mcpTotal, check: mcpCheck}
}

func statsSetupSummary(checks []statsSetupCheck) map[string]any {
	var okN, warnN, failN, skipN int
	for _, c := range checks {
		switch c.Status {
		case "ok":
			okN++
		case "warn":
			warnN++
		case "fail":
			failN++
		case "skip":
			skipN++
		}
	}
	overall := "ok"
	if failN > 0 {
		overall = "fail"
	} else if warnN > 0 {
		overall = "warn"
	}
	return map[string]any{
		"ok": okN, "warn": warnN, "fail": failN, "skip": skipN, "overall": overall,
	}
}

const (
	evalsTodayFreshFor = 5 * time.Second
	evalsTodayMaxStale = 30 * time.Second
)

var evalsTodayNow = time.Now

type evalsTodayCache struct {
	mu         sync.Mutex
	val        int64
	midnight   int64
	at         time.Time
	have       bool
	refreshing bool
}

var evalsTodayCaches sync.Map

func evalsTodayQuery(ctx context.Context, sqlDB *sql.DB, midnight int64) (int64, bool) {
	var cnt int64
	err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log WHERE timestamp >= ?", midnight).Scan(&cnt)
	return cnt, err == nil
}

func (r *Router) statsEvalsToday(req *http.Request) int64 {
	if r.db == nil || r.db.SQLDB() == nil {
		return 0
	}
	sqlDB := r.db.SQLDB()
	now := evalsTodayNow()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()

	v, _ := evalsTodayCaches.LoadOrStore(sqlDB, &evalsTodayCache{})
	c := v.(*evalsTodayCache)
	c.mu.Lock()
	defer c.mu.Unlock()
	if val, usable := c.usable(now, midnight, sqlDB); usable {
		return val
	}
	cnt, ok := evalsTodayQuery(req.Context(), sqlDB, midnight)
	if !ok {
		if c.have && c.midnight == midnight {
			return c.val
		}
		return 0
	}
	c.val, c.midnight, c.at, c.have = cnt, midnight, evalsTodayNow(), true
	return cnt
}

func (c *evalsTodayCache) usable(now time.Time, midnight int64, sqlDB *sql.DB) (int64, bool) {
	if !c.have || c.midnight != midnight {
		return 0, false
	}
	age := now.Sub(c.at)
	if age < evalsTodayFreshFor {
		return c.val, true
	}
	if age >= evalsTodayMaxStale {
		return 0, false
	}
	if !c.refreshing {
		c.refreshing = true
		go c.refresh(sqlDB, midnight)
	}
	return c.val, true
}

func (c *evalsTodayCache) refresh(sqlDB *sql.DB, midnight int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cnt, ok := evalsTodayQuery(ctx, sqlDB, midnight)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshing = false
	if ok {
		c.val, c.midnight, c.at = cnt, midnight, evalsTodayNow()
	}
}

func statsActiveAdapterOrNil() any {
	if active := config.DetectClient(); active != "" {
		return active
	}
	return nil
}

func statsBuildAdapterSetupList(cwd string) []map[string]any {
	home := config.Home()
	active := config.DetectClient()
	pinned := config.ReadActiveClientPin()
	full := buildAdapterList(active, pinned)
	out := make([]map[string]any, 0, len(full))
	for _, a := range full {
		id, _ := a["id"].(string)
		if id == "" || id == "generic" {
			continue
		}
		detected, _ := a["detected"].(bool)
		healthy, _ := a["healthy"].(bool)
		isActive, _ := a["active"].(bool)
		artifacts := statsProbeAdapterArtifacts(id, cwd, home)
		anyWired, anyExists := false, false
		for _, art := range artifacts {
			exists, _ := art["exists"].(bool)
			if !exists {
				continue
			}
			anyExists = true
			if wired, _ := art["ssg_wired"].(bool); wired {
				anyWired = true
			}
		}
		status := statsAdapterSetupStatus(detected, anyExists, anyWired)
		out = append(out, map[string]any{
			"id":        id,
			"detected":  detected,
			"healthy":   healthy,
			"active":    isActive,
			"artifacts": artifacts,
			"status":    status,
		})
	}
	return out
}

func statsAdapterSetupStatus(detected, anyExists, anyWired bool) string {
	if !detected && !anyExists {
		return "skip"
	}
	if anyWired {
		return "ok"
	}
	return "warn"
}

func statsAdapterArtifactPaths(adapterID, cwd, home string) []string {
	switch adapterID {
	case "claude-code":
		return []string{
			filepath.Join(cwd, ".claude", "settings.json"),
			filepath.Join(home, ".claude", "settings.json"),
		}
	case "cursor":
		return []string{
			filepath.Join(cwd, ".cursor", "mcp.json"),
			filepath.Join(cwd, ".cursor", "rules", "ssg-governance.mdc"),
		}
	case "codex":
		return []string{
			filepath.Join(home, ".codex", "config.toml"),
			filepath.Join(home, ".sigmashake", "hooks", "bin", "bash"),
		}
	case "pi":
		return []string{
			filepath.Join(home, ".pi", "mcp.json"),
			filepath.Join(home, ".sigmashake", "hooks", "bin", "bash"),
		}
	case "antigravity":
		return []string{
			filepath.Join(cwd, ".gemini", "settings.json"),
			filepath.Join(home, ".gemini", "antigravity", "settings.json"),
		}
	case "copilot":
		return []string{filepath.Join(cwd, ".github", "copilot", "mcp.json")}
	default:
		return nil
	}
}

var (
	statsAdapterHookCmdRe = lazyRe(`ssg.*hook`)
	statsAdapterBashRe    = lazyRe(`ssg hook eval`)
	statsAdapterWordRe    = lazyRe(`(?i)ssg|sigmashake`)
	statsAdapterMcpKeyRe  = lazyRe(`(?i)ssg`)
)

func statsProbeAdapterArtifacts(adapterID, cwd, home string) []map[string]any {
	paths := statsAdapterArtifactPaths(adapterID, cwd, home)
	out := make([]map[string]any, 0, len(paths))
	for _, p := range paths {
		art := statsProbeFile(p)
		exists, _ := art["exists"].(bool)
		wired := false
		if exists {
			wired = statsSniffSsgWiring(p)
		}
		art["ssg_wired"] = wired
		out = append(out, art)
	}
	return out
}

func statsSniffSsgWiring(path string) bool {
	switch {
	case strings.HasSuffix(path, "settings.json") && strings.Contains(path, ".claude"):
		return statsClaudeSettingsHasSsgHooks(path)
	case strings.HasSuffix(path, "mcp.json"):
		return statsMcpJsonHasSsgEntry(path)
	case strings.HasSuffix(path, ".mdc"):
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		return statsAdapterWordRe().Match(data)
	case strings.HasSuffix(path, "bash"):
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		return statsAdapterBashRe().Match(data)
	case strings.HasSuffix(path, "config.toml"):
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		return statsAdapterWordRe().Match(data)
	default:
		return true
	}
}

func statsClaudeSettingsHasSsgHooks(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return false
	}
	hooks, ok := parsed["hooks"].(map[string]any)
	if !ok {
		return false
	}
	for _, v := range hooks {
		if statsHookListHasSsg(v) {
			return true
		}
	}
	return false
}

func statsHookListHasSsg(v any) bool {
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, entry := range arr {
		if statsHookEntryHasSsg(entry) {
			return true
		}
	}
	return false
}

func statsHookEntryHasSsg(entry any) bool {
	m, ok := entry.(map[string]any)
	if !ok {
		return false
	}
	inner, ok := m["hooks"].([]any)
	if !ok {
		return false
	}
	for _, h := range inner {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		if cmd, _ := hm["command"].(string); cmd != "" && statsAdapterHookCmdRe().MatchString(cmd) {
			return true
		}
	}
	return false
}

func statsMcpJsonHasSsgEntry(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return false
	}
	servers, ok := parsed["mcpServers"].(map[string]any)
	if !ok {
		servers, ok = parsed["mcp"].(map[string]any)
		if !ok {
			return false
		}
	}
	for k := range servers {
		if statsAdapterMcpKeyRe().MatchString(k) {
			return true
		}
	}
	return false
}

func statsProbeFile(path string) map[string]any {
	fi, err := os.Stat(path)
	if err != nil {
		return map[string]any{"path": path, "exists": false}
	}
	return map[string]any{
		"path":        path,
		"exists":      true,
		"size":        fi.Size(),
		"modified_at": fi.ModTime().UnixMilli(),
	}
}

func statsCountRules(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".rules") {
			n++
		}
	}
	return n
}

func statsPlural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func statsPidAlive(pidPath string) (*int, bool) {
	raw, err := os.ReadFile(pidPath)
	if err != nil {
		return nil, false
	}
	first := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)[0]
	pid, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil || pid <= 0 {
		return nil, false
	}
	alive := lifecycle.OwnerStillAlive(pid, "", "")
	return &pid, alive
}

func statsDashboardAlive() (*int, bool) {
	pid, alive := statsPidAlive(config.ServePidPath())
	if alive && pid != nil {
		if rec, ok := statsServeOwnerRecord(); ok && rec.PID == *pid {
			alive = lifecycle.OwnerStillAlive(rec.PID, rec.StartToken, rec.Executable)
		}
	}
	return pid, alive
}

func statsServeOwnerRecord() (config.ServeOwnerRecord, bool) {
	raw, err := os.ReadFile(config.ServeOwnerPath())
	if err != nil {
		return config.ServeOwnerRecord{}, false
	}
	var rec config.ServeOwnerRecord
	if json.Unmarshal(raw, &rec) != nil || rec.PID <= 0 {
		return config.ServeOwnerRecord{}, false
	}
	return rec, true
}

const statsVoiceRelaySetupTimeout = 2 * time.Second

const statsVoiceDocsURL = "https://docs.sigmashake.com/voice/"

var statsVoiceReasonInfoOnly = map[string]bool{
	"upstream_unconfigured": true,
	"probe_failed":          true,
	"runtime_unsupported":   true,
}

func statsVoiceReasonDetail(reason string) (explain, fix string) {
	switch reason {
	case "upstream_unreachable":
		return "the relay could not be reached", "Check network connectivity to the voice relay endpoint"
	case "upstream_unconfigured":
		return "relay has no credential provisioned", "Docs: " + statsVoiceDocsURL + " (server-side — no local command provisions this)"
	case "probe_failed":
		return "the relay returned an unexpected response", "Docs: " + statsVoiceDocsURL + " (transient — retry, or see troubleshooting)"
	case "disabled":
		return "voice is turned off in settings", ""
	case "invalid_configuration":
		return "the configured endpoint is invalid", "Review the Voice settings endpoint"
	case "direct_credentials_missing":
		return "no local NVIDIA credential is configured for direct mode", "Set the configured secret or switch off direct mode"
	case "runtime_unsupported":
		return "voice is not supported on this build/platform", "Docs: " + statsVoiceDocsURL + " (platform limitation — no command changes this)"
	default:
		return "", ""
	}
}

func statsVoiceRelayCheck(parent context.Context) statsSetupCheck {
	ctx, cancel := context.WithTimeout(parent, statsVoiceRelaySetupTimeout)
	defer cancel()
	body, status := voiceStatusPolled(ctx)
	if status != http.StatusOK {
		return statsSetupCheck{
			Name:   "Voice relay",
			Status: "skip",
			Detail: "Status unknown (probe unavailable)",
		}
	}
	available, _ := body["available"].(bool)
	enabled, _ := body["enabled"].(bool)
	if available {
		return statsSetupCheck{Name: "Voice relay", Status: "ok", Detail: "Available"}
	}
	reason, _ := body["unavailableReason"].(string)
	if !enabled || reason == "disabled" {
		return statsSetupCheck{Name: "Voice relay", Status: "skip", Detail: "Disabled"}
	}
	explain, fix := statsVoiceReasonDetail(reason)
	detail := "Unavailable — " + reason
	if explain != "" {
		detail += " (" + explain + ")"
	}
	checkStatus := "warn"
	if statsVoiceReasonInfoOnly[reason] {
		checkStatus = "skip"
	}
	return statsSetupCheck{Name: "Voice relay", Status: checkStatus, Detail: detail, Fix: fix}
}

func statsPidStr(pid *int) string {
	if pid == nil {
		return "?"
	}
	return strconv.Itoa(*pid)
}

type statsApprovalRow struct {
	ID          string  `json:"id"`
	Tool        string  `json:"tool"`
	Input       string  `json:"input"`
	RuleID      string  `json:"rule_id"`
	RuleMessage string  `json:"rule_message"`
	Prompt      *string `json:"prompt"`
	Decision    string  `json:"decision"`
	Source      *string `json:"source"`
	CreatedAt   int64   `json:"created_at"`
	ResolvedAt  *int64  `json:"resolved_at"`
}

func (r *Router) handleStatsApprovals(w http.ResponseWriter, req *http.Request) {
	out := []statsApprovalRow{}
	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	rows, err := r.db.SQLDB().QueryContext(req.Context(),
		`SELECT id, tool, input, rule_id, rule_message, prompt, decision, source, created_at, resolved_at
		 FROM pending_approvals
		 WHERE decision IS NOT NULL
		 ORDER BY resolved_at DESC, created_at DESC
		 LIMIT 50`)
	if err != nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			a          statsApprovalRow
			prompt     sql.NullString
			source     sql.NullString
			resolvedAt sql.NullInt64
		)
		if err := rows.Scan(&a.ID, &a.Tool, &a.Input, &a.RuleID, &a.RuleMessage,
			&prompt, &a.Decision, &source, &a.CreatedAt, &resolvedAt); err != nil {
			continue
		}
		a.Prompt = statsNullStrPtr(prompt)
		a.Source = statsNullStrPtr(source)
		a.ResolvedAt = statsNullInt64Ptr(resolvedAt)
		out = append(out, a)
	}
	writeJSON(w, http.StatusOK, out)
}

type statsLimitsConfig struct {
	CPULimitPct   float64 `json:"cpuLimitPct"`
	MemoryLimitMB float64 `json:"memoryLimitMb"`
	BreachAction  string  `json:"breachAction"`
}

func statsLoadLimitsConfig() statsLimitsConfig {
	cfg := statsLimitsConfig{
		CPULimitPct:   statsDefaultCPULimitPct,
		MemoryLimitMB: statsDefaultMemLimitMB,
		BreachAction:  "warn",
	}
	if raw, err := os.ReadFile(config.Path("limits.json")); err == nil {
		var stored statsLimitsConfig
		if json.Unmarshal(raw, &stored) == nil {
			cfg = stored
		}
	}
	statsApplyLimitsEnv(&cfg)
	if cfg.BreachAction != "warn" && cfg.BreachAction != "log" {
		cfg.BreachAction = "warn"
	}
	return cfg
}

func statsApplyLimitsEnv(cfg *statsLimitsConfig) {
	if v := os.Getenv("SSG_CPU_LIMIT"); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil && n >= 0 && n <= 100 {
			cfg.CPULimitPct = n
		}
	}
	if v := os.Getenv("SSG_MEMORY_LIMIT"); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 {
			cfg.MemoryLimitMB = n
		}
	}
}

func statsLimitBreaches(cfg statsLimitsConfig, snap *DaemonMetricsSnapshot) (cpu, mem bool) {
	return snap.CPUPct > cfg.CPULimitPct, snap.MemoryRSSMB > cfg.MemoryLimitMB
}

func (r *Router) handleStatsLimitsGet(w http.ResponseWriter, _ *http.Request) {
	cfg := statsLoadLimitsConfig()
	breaches := map[string]any{"cpu": false, "memory": false}
	current := map[string]any{"cpu_pct": nil, "memory_rss_mb": nil}
	if snap := r.store.DaemonMetrics(); snap != nil {
		current["cpu_pct"] = snap.CPUPct
		current["memory_rss_mb"] = snap.MemoryRSSMB
		breaches["cpu"], breaches["memory"] = statsLimitBreaches(cfg, snap)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config":   cfg,
		"breaches": breaches,
		"current":  current,
	})
}

func (r *Router) handleStatsLimitsPost(w http.ResponseWriter, req *http.Request) {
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

	updated := statsLoadLimitsConfig()
	if msg := statsApplyLimitsPatch(&updated, obj); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	if b, err := json.MarshalIndent(updated, "", "  "); err == nil {
		_ = os.MkdirAll(config.Dir(), 0o755)
		_ = os.WriteFile(config.Path("limits.json"), append(b, '\n'), 0o644)
	}

	writeJSON(w, http.StatusOK, map[string]any{"config": updated})
}

func statsApplyLimitsPatch(updated *statsLimitsConfig, obj map[string]any) string {
	if msg := statsPatchCPULimit(updated, obj); msg != "" {
		return msg
	}
	if msg := statsPatchMemoryLimit(updated, obj); msg != "" {
		return msg
	}
	return statsPatchBreachAction(updated, obj)
}

func statsPatchCPULimit(updated *statsLimitsConfig, obj map[string]any) string {
	raw, present := obj["cpu_limit_pct"]
	if !present {
		return ""
	}
	v, num := auditNumber(raw)
	if !num || v < 0 || v > 100 {
		return "cpu_limit_pct must be 0–100"
	}
	updated.CPULimitPct = v
	return ""
}

func statsPatchMemoryLimit(updated *statsLimitsConfig, obj map[string]any) string {
	raw, present := obj["memory_limit_mb"]
	if !present {
		return ""
	}
	v, num := auditNumber(raw)
	if !num || v <= 0 {
		return "memory_limit_mb must be > 0"
	}
	updated.MemoryLimitMB = v
	return ""
}

func statsPatchBreachAction(updated *statsLimitsConfig, obj map[string]any) string {
	raw, present := obj["breach_action"]
	if !present {
		return ""
	}
	s, _ := raw.(string)
	if s != "warn" && s != "log" {
		return `breach_action must be "warn" or "log"`
	}
	updated.BreachAction = s
	return ""
}

func (r *Router) handleStatsFingerprint(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"fingerprint": config.MachineFingerprint()})
}

type statsSessionEntry struct {
	SessionKey   string  `json:"session_key"`
	SessionID    *string `json:"session_id"`
	Client       string  `json:"client"`
	AgentID      string  `json:"agent_id"`
	StartedAt    int64   `json:"started_at"`
	EndedAt      int64   `json:"ended_at"`
	DurationS    int64   `json:"duration_s"`
	Evals        int64   `json:"evals"`
	Allowed      int64   `json:"allowed"`
	Blocked      int64   `json:"blocked"`
	Asked        int64   `json:"asked"`
	Forced       int64   `json:"forced"`
	TopTool      *string `json:"top_tool"`
	TopRule      *string `json:"top_rule"`
	IsActive     bool    `json:"is_active"`
	ProjectID    string  `json:"project_id"`
	ProjectLabel string  `json:"project_label"`
}

func (r *Router) handleStatsSessionsList(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	warnUnsupportedProjectFilter("handleStatsSessionsList", q.Get("project"))
	limit := statsClampInt(statsParseIntDefault(q.Get("limit"), statsSessionsListDefault), 1, statsSessionsListMax)
	offset := statsParseIntDefault(q.Get("offset"), 0)
	if offset < 0 {
		offset = 0
	}

	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusOK, map[string]any{"sessions": []statsSessionEntry{}, "total": 0, "limit": limit, "offset": offset})
		return
	}
	sqlDB := r.db.SQLDB()

	snap, err := getSessionsSnapshot(req.Context(), sqlDB, r.db.ReadSQL())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"sessions": []statsSessionEntry{}, "total": 0, "error": "sessions list failed"})
		return
	}

	total := len(snap.entries)
	lo := offset
	if lo > total {
		lo = total
	}
	hi := lo + limit
	if hi > total {
		hi = total
	}

	nowS := time.Now().Unix()
	page := make([]statsSessionEntry, 0, hi-lo)
	for _, idx := range snap.byEnded[lo:hi] {
		page = append(page, statsSessionEntryFrom(snap.entries[idx], nowS))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": page, "total": total, "limit": limit, "offset": offset,
	})
}

func statsSessionEntryFrom(a sessionsSnapshotEntry, nowS int64) statsSessionEntry {
	sessionID := a.sessionID.String
	isRecent := nowS-a.ended < statsSessionActiveWindowS
	agentID := "solo"
	if sessionID != "" {
		agentID = statsAgentIDFromSessionID(sessionID)
	}
	e := statsSessionEntry{
		SessionKey:   statsBuildSessionKey(a.client, sessionID),
		SessionID:    statsNullStrPtr(a.sessionID),
		Client:       a.client,
		AgentID:      agentID,
		StartedAt:    a.started,
		EndedAt:      a.ended,
		DurationS:    maxInt64(0, a.ended-a.started),
		Evals:        a.evals,
		Allowed:      a.allowed,
		Blocked:      a.blocked,
		Asked:        a.asked,
		Forced:       a.forced,
		IsActive:     !a.closed && isRecent,
		ProjectID:    statsUnspecifiedProjectID,
		ProjectLabel: statsUnspecifiedProjectLabel,
	}
	if a.hasTopTool {
		t := a.topTool
		e.TopTool = &t
	}
	if a.hasTopRule {
		rid := a.topRule
		e.TopRule = &rid
	}
	return e
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (r *Router) handleStatsSessionsDetail(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	sessionKey := q.Get("session_key")
	if sessionKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "session_key required"})
		return
	}
	client, agentID, ok := statsParseSessionKey(sessionKey)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid session_key"})
		return
	}
	auditLimit := statsClampInt(statsParseIntDefault(q.Get("audit_limit"), statsSessionAuditDefLimit), 1, statsSessionAuditMaxLimit)

	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found", "session_key": sessionKey})
		return
	}
	sqlDB := r.db.SQLDB()
	ctx := req.Context()

	whereSQL, baseArgs := statsSessionDetailWhere(client, agentID)

	var (
		sessionID                              sql.NullString
		startedAt, endedAt                     sql.NullInt64
		evals, allowed, blocked, asked, forced int64
	)
	err := sqlDB.QueryRowContext(ctx,
		`SELECT MIN(session_id), MIN(timestamp), MAX(timestamp),
		        SUM(CASE WHEN tool != '__session' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN tool != '__session' AND decision = 'allow' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN tool != '__session' AND decision = 'block' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN tool != '__session' AND decision = 'ask' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN tool != '__session' AND decision = 'force' THEN 1 ELSE 0 END)
		 FROM audit_log a WHERE `+whereSQL, baseArgs...).
		Scan(&sessionID, &startedAt, &endedAt, &evals, &allowed, &blocked, &asked, &forced)
	if err != nil || evals == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found", "session_key": sessionKey})
		return
	}

	toolTop, toolOther := statsSessionToolBreakdown(ctx, sqlDB, whereSQL, baseArgs)
	ruleRows := statsSessionRuleBreakdown(ctx, sqlDB, whereSQL, baseArgs)
	latencyRows := statsSessionLatencyBuckets(ctx, sqlDB, whereSQL, baseArgs)

	auditArgs := append(append([]any{}, baseArgs...), auditLimit)
	auditRows := r.statsSessionAuditRows(ctx, whereSQL, auditArgs)

	isClosed := statsSessionIsClosed(ctx, sqlDB, client, agentID)

	nowS := time.Now().Unix()
	started := int64(0)
	if startedAt.Valid {
		started = startedAt.Int64
	}
	ended := int64(0)
	if endedAt.Valid {
		ended = endedAt.Int64
	}
	isActive := !isClosed && nowS-ended < statsSessionActiveWindowS

	writeJSON(w, http.StatusOK, map[string]any{
		"session_key": sessionKey,
		"summary": map[string]any{
			"session_key": sessionKey,
			"session_id":  statsNullStrPtr(sessionID),
			"client":      client,
			"agent_id":    agentID,
			"started_at":  started,
			"ended_at":    ended,
			"duration_s":  maxInt64(0, ended-started),
			"evals":       evals,
			"allowed":     allowed,
			"blocked":     blocked,
			"asked":       asked,
			"forced":      forced,
			"is_active":   isActive,
		},
		"tools":   map[string]any{"top": toolTop, "other": toolOther},
		"rules":   ruleRows,
		"latency": latencyRows,
		"audit":   auditRows,
	})
}

func statsSessionDetailWhere(client, agentID string) (string, []any) {
	whereSQL := db.AuditSessionWhereSQL(agentID == "solo")
	baseArgs := []any{client}
	if agentID != "solo" {
		baseArgs = append(baseArgs, "-", "", statsGraphAgentIDLen, agentID)
	}
	return whereSQL, baseArgs
}

type statsSessionToolHit struct {
	Tool string `json:"tool"`
	Hits int64  `json:"hits"`
}

func statsSessionToolBreakdown(ctx context.Context, sqlDB *sql.DB, whereSQL string, baseArgs []any) ([]statsSessionToolHit, int64) {
	toolRows := []statsSessionToolHit{}
	if tr, err := sqlDB.QueryContext(ctx,
		`SELECT a.tool, COUNT(*) AS hits FROM audit_log a WHERE `+whereSQL+
			` AND a.tool != '__session' GROUP BY a.tool ORDER BY hits DESC`, baseArgs...); err == nil {
		for tr.Next() {
			var t statsSessionToolHit
			if err := tr.Scan(&t.Tool, &t.Hits); err != nil {
				continue
			}
			toolRows = append(toolRows, t)
		}
		_ = tr.Close()
	}
	toolTop := toolRows
	var toolOther int64
	if len(toolRows) > statsSessionDetailToolTopN {
		toolTop = toolRows[:statsSessionDetailToolTopN]
		for _, t := range toolRows[statsSessionDetailToolTopN:] {
			toolOther += t.Hits
		}
	}
	return toolTop, toolOther
}

type statsSessionRuleHit struct {
	RuleID      string  `json:"rule_id"`
	RuleMessage *string `json:"rule_message"`
	Hits        int64   `json:"hits"`
}

func statsSessionRuleBreakdown(ctx context.Context, sqlDB *sql.DB, whereSQL string, baseArgs []any) []statsSessionRuleHit {
	ruleRows := []statsSessionRuleHit{}
	ruleArgs := append(append([]any{}, baseArgs...), statsSessionDetailRuleTopN)
	if rr, err := sqlDB.QueryContext(ctx, db.AuditSessionRulesSQL(whereSQL), ruleArgs...); err == nil {
		for rr.Next() {
			var rh statsSessionRuleHit
			var msg sql.NullString
			if err := rr.Scan(&rh.RuleID, &msg, &rh.Hits); err != nil {
				continue
			}
			rh.RuleMessage = statsNullStrPtr(msg)
			ruleRows = append(ruleRows, rh)
		}
		_ = rr.Close()
	}
	return ruleRows
}

type statsSessionLatBucket struct {
	Bucket string `json:"bucket"`
	Hits   int64  `json:"hits"`
}

func statsSessionLatencyBuckets(ctx context.Context, sqlDB *sql.DB, whereSQL string, baseArgs []any) []statsSessionLatBucket {
	latencyRows := []statsSessionLatBucket{}
	if lr, err := sqlDB.QueryContext(ctx,
		`SELECT CASE
		   WHEN COALESCE(a.duration_ns, a.duration_ms * 1000000) < 1000000 THEN '<1ms'
		   WHEN COALESCE(a.duration_ns, a.duration_ms * 1000000) < 10000000 THEN '1-10ms'
		   WHEN COALESCE(a.duration_ns, a.duration_ms * 1000000) < 100000000 THEN '10-100ms'
		   WHEN COALESCE(a.duration_ns, a.duration_ms * 1000000) < 1000000000 THEN '100ms-1s'
		   ELSE '>1s' END AS bucket,
		   COUNT(*) AS hits
		 FROM audit_log a WHERE `+whereSQL+` AND a.tool != '__session' GROUP BY bucket`, baseArgs...); err == nil {
		for lr.Next() {
			var b statsSessionLatBucket
			if err := lr.Scan(&b.Bucket, &b.Hits); err != nil {
				continue
			}
			latencyRows = append(latencyRows, b)
		}
		_ = lr.Close()
	}
	return latencyRows
}

func statsSessionIsClosed(ctx context.Context, sqlDB *sql.DB, client, agentID string) bool {
	var n int64
	if agentID == "solo" {
		_ = sqlDB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM audit_log WHERE client = ? AND tool = '__session' AND decision = 'close' AND (session_id IS NULL OR session_id = '')`, client).Scan(&n)
	} else {
		_ = sqlDB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM audit_log WHERE client = ? AND tool = '__session' AND decision = 'close' AND substr(replace(session_id, '-', ''), 1, `+strconv.Itoa(statsGraphAgentIDLen)+`) = ?`, client, agentID).Scan(&n)
	}
	return n > 0
}

type statsSessionAuditRow struct {
	ID             string  `json:"id"`
	TsMs           int64   `json:"ts_ms"`
	Decision       string  `json:"decision"`
	Tool           string  `json:"tool"`
	RuleID         *string `json:"rule_id"`
	Input          string  `json:"input"`
	DurationNS     *int64  `json:"duration_ns"`
	RuleMessage    *string `json:"rule_message"`
	Client         *string `json:"client"`
	SourceFile     *string `json:"source_file"`
	RulesEvaluated *int64  `json:"rules_evaluated"`
}

func (r *Router) statsSessionAuditRows(ctx context.Context, whereSQL string, args []any) []statsSessionAuditRow {
	out := []statsSessionAuditRow{}
	if r.db == nil || r.db.SQLDB() == nil {
		return out
	}
	rows, err := r.db.SQLDB().QueryContext(ctx,
		`SELECT a.id, a.tool, a.input, a.rule_id, a.decision, a.timestamp,
		        COALESCE(a.duration_ns, a.duration_ms * 1000000) AS duration_ns,
		        r.message AS rule_message, a.client AS client,
		        a.rule_source_file AS rule_source_file, a.rules_evaluated AS rules_evaluated
		 FROM audit_log a LEFT JOIN rules r ON a.rule_id = r.id
		 WHERE `+whereSQL+` AND a.tool != '__session'
		 ORDER BY a.timestamp DESC, a.rowid DESC LIMIT ?`, args...)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id, tool, decision string
			input              sql.NullString
			ruleID             sql.NullString
			ts                 int64
			durNS              sql.NullInt64
			ruleMsg            sql.NullString
			client             sql.NullString
			sourceFile         sql.NullString
			rulesEval          sql.NullInt64
		)
		if err := rows.Scan(&id, &tool, &input, &ruleID, &decision, &ts,
			&durNS, &ruleMsg, &client, &sourceFile, &rulesEval); err != nil {
			continue
		}
		capped := statsTruncRunes(input.String, statsSessionAuditInputMax)
		out = append(out, statsSessionAuditRow{
			ID:             id,
			TsMs:           ts * 1000,
			Decision:       decision,
			Tool:           tool,
			RuleID:         statsNullStrPtr(ruleID),
			Input:          statsMaskSecrets(capped),
			DurationNS:     statsNullInt64Ptr(durNS),
			RuleMessage:    statsNullStrPtr(ruleMsg),
			Client:         statsNullStrPtr(client),
			SourceFile:     statsNullStrPtr(sourceFile),
			RulesEvaluated: statsNullInt64Ptr(rulesEval),
		})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (r *Router) handleStatsGraphSessionAudit(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	sessionKey := q.Get("session_key")
	if sessionKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "session_key required"})
		return
	}
	client, agentID, ok := statsParseSessionKey(sessionKey)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid session_key"})
		return
	}
	limit := statsClampInt(statsParseIntDefault(q.Get("limit"), statsSessionAuditDefLimit), 1, statsSessionAuditMaxLimit)

	whereSQL := db.AuditSessionWhereSQL(agentID == "solo")
	args := []any{client}
	if agentID != "solo" {
		args = append(args, "-", "", statsGraphAgentIDLen, agentID)
	}
	args = append(args, limit)

	rows := r.statsSessionAuditRows(req.Context(), whereSQL, args)
	writeJSON(w, http.StatusOK, map[string]any{"session_key": sessionKey, "rows": rows})
}

type statsEvalBurst struct {
	TsMs         int64          `json:"ts_ms"`
	Decision     string         `json:"decision"`
	RuleID       *string        `json:"rule_id"`
	Tool         string         `json:"tool"`
	DurationNS   int64          `json:"duration_ns"`
	Client       string         `json:"client"`
	Counters     map[string]int `json:"counters"`
	InputPreview string         `json:"input_preview"`
	AgentID      string         `json:"agent_id,omitempty"`
	AuditID      string         `json:"audit_id"`
	InputTokens  int            `json:"input_tokens,omitempty"`
	Message      string         `json:"message,omitempty"`
	LinesAdded   *int           `json:"lines_added,omitempty"`
	LinesRemoved *int           `json:"lines_removed,omitempty"`
	Model        string         `json:"model,omitempty"`
	LaunchKind   string         `json:"launch_kind,omitempty"`
}

type statsLifecyclePayload struct {
	Event      string  `json:"event"`
	TsMs       int64   `json:"ts_ms"`
	Client     string  `json:"client"`
	SessionID  *string `json:"session_id"`
	AgentID    string  `json:"agent_id,omitempty"`
	SessionKey string  `json:"session_key"`
}

type statsToolResult struct {
	TsMs       int64  `json:"ts_ms"`
	AuditID    string `json:"audit_id"`
	Client     string `json:"client"`
	AgentID    string `json:"agent_id,omitempty"`
	SessionKey string `json:"session_key"`
	Kind       string `json:"kind"`
	Outcome    string `json:"outcome"`
}

func statsBackfillZeroCounters() map[string]int {
	return map[string]int{"allow": 0, "block": 0, "ask": 0, "log": 0, "force": 0, "shadow": 0, "total": 0}
}

func (r *Router) handleStatsGraphBackfill(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	nowMs := time.Now().UnixMilli()

	until := nowMs
	if v := q.Get("until_ms"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			until = n
		}
	}
	since := until - 60*60*1000
	if v := q.Get("since_ms"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			since = n
		}
	}
	limit := statsClampInt(statsParseIntDefault(q.Get("limit"), statsBackfillDefaultLimit), 1, statsBackfillMaxLimit)
	clientFilter := q.Get("client")

	if since < 0 || until < since {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid since_ms/until_ms"})
		return
	}

	var sqlDB *sql.DB
	if r.db != nil {
		sqlDB = r.db.ReadSQLCtx(req.Context())
	}
	bursts, lifecycle, results, _ := statsQueryGraphActivity(req.Context(), sqlDB, since, until, limit, clientFilter)

	hostname, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"bursts":     bursts,
		"since":      since,
		"until":      until,
		"historical": true,
		"lifecycle":  lifecycle,
		"results":    results,
		"host":       hostname,
		"os":         runtime.GOOS,
		"arch":       runtime.GOARCH,
	})
}

func statsQueryGraphActivity(ctx context.Context, sqlDB *sql.DB, since, until int64, limit int, clientFilter string) ([]statsEvalBurst, []statsLifecyclePayload, []statsToolResult, int) {
	bursts := []statsEvalBurst{}
	lifecycle := []statsLifecyclePayload{}
	if sqlDB == nil {
		return bursts, lifecycle, []statsToolResult{}, 0
	}

	sinceS := since / 1000
	untilS := until / 1000
	args := []any{sinceS, untilS}
	sqlText := statsGraphSelect + `
	 WHERE a.timestamp >= ? AND a.timestamp <= ?`
	if clientFilter != "" {
		sqlText += " AND a.client = ?"
		args = append(args, clientFilter)
	}
	sqlText += " ORDER BY a.timestamp DESC, a.rowid DESC LIMIT ?"
	args = append(args, limit)

	collected := statsScanGraphRows(ctx, sqlDB, sqlText, args...)

	for i, j := 0, len(collected)-1; i < j; i, j = i+1, j-1 {
		collected[i], collected[j] = collected[j], collected[i]
	}

	bursts, lifecycle = statsGraphRowsToActivity(collected)
	return bursts, lifecycle, statsGraphRowsToResults(collected), len(collected)
}

func statsGraphRowsToResults(collected []statsGraphRow) []statsToolResult {
	results := []statsToolResult{}
	for _, gr := range collected {
		if gr.tool != "__session" {
			continue
		}
		row, ok := toolresult.Decode(gr.input.String)
		if !ok {
			continue
		}
		clientVal := statsGraphClient(gr)
		agentID := statsAgentIDFromSessionID(gr.sessionID.String)
		results = append(results, statsToolResult{
			TsMs:       gr.ts * 1000,
			AuditID:    gr.id,
			Client:     clientVal,
			AgentID:    agentID,
			SessionKey: statsMakeSessionKey(clientVal, agentID),
			Kind:       row.Kind,
			Outcome:    row.Outcome,
		})
	}
	return results
}

func statsGraphClient(gr statsGraphRow) string {
	if gr.client.Valid && gr.client.String != "" {
		return gr.client.String
	}
	return "generic"
}

func statsLifecycleOf(gr statsGraphRow, clientVal string) (statsLifecyclePayload, bool) {
	if toolresult.IsResultInput(gr.input.String) {
		return statsLifecyclePayload{}, false
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(gr.input.String), &parsed) != nil {
		return statsLifecyclePayload{}, false
	}
	event, ok := parsed["event"].(string)
	if !ok || event == "" || event == toolresult.Event {
		return statsLifecyclePayload{}, false
	}
	agentID := statsAgentIDFromSessionID(gr.sessionID.String)
	return statsLifecyclePayload{
		Event:      event,
		TsMs:       gr.ts * 1000,
		Client:     clientVal,
		SessionID:  statsNullStrPtr(gr.sessionID),
		AgentID:    agentID,
		SessionKey: statsMakeSessionKey(clientVal, agentID),
	}, true
}

const statsGraphSelect = `SELECT a.id, a.tool, a.input, a.rule_id, a.decision, a.timestamp,
	        COALESCE(a.duration_ns, a.duration_ms * 1000000) AS duration_ns,
	        a.client, a.session_id, r.message AS rule_message,
	        a.lines_added, a.lines_removed
	 FROM audit_log a LEFT JOIN rules r ON a.rule_id = r.id`

type statsGraphRow struct {
	id           string
	tool         string
	input        sql.NullString
	ruleID       sql.NullString
	decision     string
	ts           int64
	durNS        sql.NullInt64
	client       sql.NullString
	sessionID    sql.NullString
	ruleMsg      sql.NullString
	linesAdded   sql.NullInt64
	linesRemoved sql.NullInt64
}

func statsScanGraphRows(ctx context.Context, sqlDB *sql.DB, sqlText string, args ...any) []statsGraphRow {
	collected := []statsGraphRow{}
	rows, err := sqlDB.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return collected
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var gr statsGraphRow
		if err := rows.Scan(&gr.id, &gr.tool, &gr.input, &gr.ruleID, &gr.decision,
			&gr.ts, &gr.durNS, &gr.client, &gr.sessionID, &gr.ruleMsg,
			&gr.linesAdded, &gr.linesRemoved); err != nil {
			continue
		}
		collected = append(collected, gr)
	}
	return collected
}

func statsGraphRowsToActivity(collected []statsGraphRow) ([]statsEvalBurst, []statsLifecyclePayload) {
	bursts := []statsEvalBurst{}
	lifecycle := []statsLifecyclePayload{}
	for _, gr := range collected {
		clientVal := statsGraphClient(gr)
		if gr.tool == "__session" {
			if lc, ok := statsLifecycleOf(gr, clientVal); ok {
				lifecycle = append(lifecycle, lc)
			}
			continue
		}

		rawInput := gr.input.String
		snippet := statsTruncRunes(rawInput, statsGraphInputPreviewMax)
		agentID := ""
		if gr.sessionID.Valid && gr.sessionID.String != "" {
			agentID = statsAgentIDFromSessionID(gr.sessionID.String)
		}
		inputTokens := statsEstimateTokens(len([]rune(rawInput)))
		durNS := int64(0)
		if gr.durNS.Valid {
			durNS = gr.durNS.Int64
		}
		b := statsEvalBurst{
			TsMs:         gr.ts * 1000,
			Decision:     statsCoerceDecision(gr.decision),
			RuleID:       statsNullStrPtr(gr.ruleID),
			Tool:         gr.tool,
			DurationNS:   durNS,
			Client:       clientVal,
			Counters:     statsBackfillZeroCounters(),
			InputPreview: statsMaskSecrets(snippet),
			AgentID:      agentID,
			AuditID:      gr.id,
			InputTokens:  inputTokens,
			LinesAdded:   statsNullInt64ToIntPtr(gr.linesAdded),
			LinesRemoved: statsNullInt64ToIntPtr(gr.linesRemoved),
			Model:        statsDelegatedModel(gr.tool, rawInput),
			LaunchKind:   statsLaunchKind(gr.tool, rawInput),
		}
		if gr.ruleMsg.Valid && gr.ruleMsg.String != "" {
			b.Message = statsTruncRunes(gr.ruleMsg.String, statsGraphMessageMax)
		}
		bursts = append(bursts, b)
	}

	return bursts, lifecycle
}

var statsValidDecisions = map[string]bool{
	"allow": true, "block": true, "ask": true, "log": true, "force": true, "shadow": true,
}

func statsCoerceDecision(raw string) string {
	if statsValidDecisions[raw] {
		return raw
	}
	return "allow"
}

func (r *Router) handleStatsGraphCloseSessions(w http.ResponseWriter, req *http.Request) {
	var requestedKeys map[string]struct{}
	var body struct {
		SessionKeys []string `json:"session_keys"`
	}
	if readJSONBody(req, &body) == nil && len(body.SessionKeys) > 0 {
		requestedKeys = map[string]struct{}{}
		for i, k := range body.SessionKeys {
			if i >= statsCloseSessionsMaxKeys {
				break
			}
			requestedKeys[k] = struct{}{}
		}
	}

	if r.db == nil || r.db.SQLDB() == nil {
		fmt.Fprintf(os.Stderr, "graph close-sessions: no database handle\n")
		writeError(w, http.StatusInternalServerError, "close-sessions failed")
		return
	}
	events := []statsLifecyclePayload{}
	sqlDB := r.db.SQLDB()
	ctx := req.Context()
	windowS := time.Now().Unix() - 3600

	active, err := statsLoadActiveSessions(ctx, sqlDB, windowS)
	if err == nil {
		events, err = r.closeActiveSessions(ctx, sqlDB, active, requestedKeys)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "graph close-sessions: %v\n", err)
		writeError(w, http.StatusInternalServerError, "close-sessions failed")
		return
	}

	if len(events) > 0 {
		r.hub.Broadcast("session-lifecycle", map[string]any{"events": events})
	}
	writeJSON(w, http.StatusOK, map[string]any{"closed": len(events), "events": events})
}

type statsActiveSession struct {
	client    sql.NullString
	sessionID sql.NullString
	latestTs  int64
}

func statsLoadActiveSessions(ctx context.Context, sqlDB *sql.DB, windowS int64) ([]statsActiveSession, error) {
	rows, err := sqlDB.QueryContext(ctx,
		`SELECT client, session_id, MAX(timestamp) AS latest_ts FROM audit_log
		 WHERE tool != '__session' AND timestamp >= ? GROUP BY client, session_id`, windowS)
	if err != nil {
		return nil, fmt.Errorf("active-sessions query: %w", err)
	}
	defer rows.Close()
	active := []statsActiveSession{}
	for rows.Next() {
		var a statsActiveSession
		if err := rows.Scan(&a.client, &a.sessionID, &a.latestTs); err != nil {
			return nil, fmt.Errorf("active-sessions scan: %w", err)
		}
		active = append(active, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("active-sessions iterate: %w", err)
	}
	return active, nil
}

func (r *Router) closeActiveSessions(ctx context.Context, sqlDB *sql.DB, active []statsActiveSession, requestedKeys map[string]struct{}) ([]statsLifecyclePayload, error) {
	events := []statsLifecyclePayload{}
	closedSessionIDs, err := statsClosedSessionIDs(ctx, sqlDB, active)
	if err != nil {
		return nil, err
	}

	closeTs := time.Now().UnixMilli() + 50
	seen := map[string]struct{}{}
	for _, a := range active {
		key, agentID, ok := statsCloseCandidate(a, closedSessionIDs, requestedKeys, seen)
		if !ok {
			continue
		}
		seen[key] = struct{}{}

		r.statsWriteCloseRow(ctx, a, key)

		events = append(events, statsLifecyclePayload{
			Event:      "close",
			TsMs:       closeTs,
			Client:     a.client.String,
			SessionID:  statsNullStrPtr(a.sessionID),
			AgentID:    agentID,
			SessionKey: key,
		})
	}
	return events, nil
}

func statsClosedSessionIDs(ctx context.Context, sqlDB *sql.DB, active []statsActiveSession) (map[string]struct{}, error) {
	closedSessionIDs := map[string]struct{}{}
	for _, a := range active {
		if !a.sessionID.Valid || a.sessionID.String == "" {
			continue
		}
		var one int
		err := sqlDB.QueryRowContext(ctx,
			`SELECT 1 FROM audit_log WHERE session_id = ? AND tool = '__session' AND timestamp >= ?
			 AND input NOT LIKE ? LIMIT 1`,
			a.sessionID.String, a.latestTs, toolresult.InputPrefix+"%").Scan(&one)
		switch {
		case err == nil:
			closedSessionIDs[a.sessionID.String] = struct{}{}
		case errors.Is(err, sql.ErrNoRows):
		default:
			return nil, fmt.Errorf("closed-check for %s: %w", a.sessionID.String, err)
		}
	}
	return closedSessionIDs, nil
}

func statsCloseCandidate(a statsActiveSession, closedSessionIDs, requestedKeys, seen map[string]struct{}) (key, agentID string, ok bool) {
	if !a.client.Valid || a.client.String == "" || !a.sessionID.Valid || a.sessionID.String == "" {
		return "", "", false
	}
	if _, closed := closedSessionIDs[a.sessionID.String]; closed {
		return "", "", false
	}
	agentID = statsAgentIDFromSessionID(a.sessionID.String)
	key = statsMakeSessionKey(a.client.String, agentID)
	if requestedKeys != nil {
		if _, want := requestedKeys[key]; !want {
			return "", "", false
		}
	}
	if _, dup := seen[key]; dup {
		return "", "", false
	}
	return key, agentID, true
}

func (r *Router) statsWriteCloseRow(ctx context.Context, a statsActiveSession, key string) {
	zero := int64(0)
	clientVal := a.client.String
	sourceVal := "daemon"
	sessionIDVal := a.sessionID.String
	closeEntry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           "__session",
		Input:          statsMaskSecrets(`{"event":"close","cwd":"dashboard"}`),
		Decision:       "allow",
		Timestamp:      time.Now().Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &sourceVal,
		Client:         &clientVal,
		SessionID:      &sessionIDVal,
	}
	if err := r.db.LogAudit(ctx, closeEntry); err != nil {
		fmt.Fprintf(os.Stderr, "graph close-sessions: persist close row for %s non-fatal: %v\n", key, err)
	}
	snapshotsFor(r.db.SQLDB()).invalidate()
}
