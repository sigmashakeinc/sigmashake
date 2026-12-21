package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	rulesAuditDefaultLimit = 25
	rulesAuditMaxLimit     = 200
)

var rulesIDSanitize = lazyRe(`[^a-zA-Z0-9_-]`)

var rulesRuleOpenName = lazyRe(`^rule\s+([a-zA-Z0-9_-]+)\s*\{$`)

var rulesEnabledLine = lazyRe(`^enabled\s+(true|false)$`)

var rulesDecisionLine = lazyRe(
	`^(\s*)(DENY|ALLOW|LOG|SHADOW|ASK|FORCE)\s+(execution|read|write|edit|search|agent|network|any)$`)

var rulesPriorityLine = lazyRe(`^priority\s+(\d+)$`)

const rulesScanDefaultPriority = 50

var rulesMessageLine = lazyRe(`^\s*MESSAGE\s+"(.+)"$`)

var rulesPromptLine = lazyRe(`^\s*PROMPT\s`)

var rulesCommentLine = lazyRe(`(?m)^\s*#[^\n]*\n?`)

var rulesDecisionToDSL = map[string]string{
	"allow":  "ALLOW",
	"block":  "DENY",
	"deny":   "DENY",
	"log":    "LOG",
	"shadow": "SHADOW",
	"ask":    "ASK",
	"force":  "FORCE",
}

func rulesValidDecision(d string) bool {
	switch d {
	case "allow", "block", "log", "shadow", "ask", "force":
		return true
	}
	return false
}

var rulesDecisionVerb = map[string]string{
	"block":  "blocks",
	"ask":    "asks before allowing",
	"allow":  "allows",
	"log":    "records (and allows)",
	"shadow": "silently records (and allows)",
	"force":  "forces a substitution on",
}

var rulesTargetPhrase = map[string]string{
	"execution": "shell commands",
	"read":      "file reads",
	"write":     "file writes",
	"edit":      "file edits",
	"search":    "searches (Glob/Grep)",
	"agent":     "subagent spawns",
	"network":   "network calls (fetch/curl)",
	"any":       "any tool call",
}

func (r *Router) registerRules() {
	r.mux.HandleFunc("GET /api/json/rules", r.handleJSONRules)
	r.mux.HandleFunc("GET /api/json/rules-by-project", r.handleJSONRulesByProject)
	r.mux.HandleFunc("GET /api/json/rules-stats", r.handleJSONRulesStats)
	r.mux.HandleFunc("GET /api/json/rules-performance", r.handleJSONRulesPerformance)
	r.mux.HandleFunc("GET /api/json/rule-audit", r.handleJSONRuleAudit)
	r.mux.HandleFunc("GET /api/json/rule-explain", r.handleJSONRuleExplain)

	r.mux.HandleFunc("GET /api/json/rule-write-enforcement", r.handleGetRuleWriteEnforcement)
	r.mux.HandleFunc("POST /api/json/rule-write-enforcement", r.handlePostRuleWriteEnforcement)

	r.mux.HandleFunc("POST /api/rules/toggle", r.handleRuleToggle)
	r.mux.HandleFunc("POST /api/rules/set-enabled", r.handleRuleSetEnabled)
	r.mux.HandleFunc("POST /api/rules/update-decision", r.rulesUpdateDecisionTamperGate(r.handleRuleUpdateDecision))
	r.mux.HandleFunc("POST /api/rules/delete", r.rulesDeleteTamperGate(r.handleRuleDelete))

	r.mux.HandleFunc("POST /api/rules/bulk-set-enabled", rulesBulkSetEnabledTamperGate(r.handleRulesBulkSetEnabled))
	r.mux.HandleFunc("POST /api/rules/bulk-update-decision", r.rulesBulkUpdateDecisionTamperGate(r.handleRulesBulkUpdateDecision))
	r.mux.HandleFunc("POST /api/rules/bulk-delete", rulesBulkDeleteTamperGate(r.handleRulesBulkDelete))

	r.mux.HandleFunc("POST /api/rules/disable-all", r.handleRulesDisableAll)
	r.mux.HandleFunc("POST /api/rules/enable-all", r.handleRulesEnableAll)
	r.mux.HandleFunc("POST /api/rules/uninstall-all", r.handleRulesUninstallAll)
	r.mux.HandleFunc("POST /api/rules/sync-to-db", r.handleRulesSyncToDB)
	r.mux.HandleFunc("POST /api/rules/force-reload", r.handleRulesForceReload)
	r.mux.HandleFunc("POST /api/rules/reset-db", r.handleRulesResetDB)

	r.mux.HandleFunc("GET /api/json/rules-dir", r.handleJSONRulesDirGet)
	r.mux.HandleFunc("POST /api/json/rules-dir", r.handleJSONRulesDirPost)

	r.mux.HandleFunc("POST /api/save-rule", r.handleSaveRule)
	r.mux.HandleFunc("POST /api/rules/upsert-block", r.handleRuleUpsertBlock)
	r.mux.HandleFunc("POST /api/test-rule", r.handleTestRule)

	r.mux.HandleFunc("POST /api/rules/customize", r.rulesCustomizeTamperGate(r.handlePostCustomizeRule))

	r.mux.HandleFunc("GET /api/rules/inbox", r.handleRulesInboxList)
	r.mux.HandleFunc("GET /api/rules/inbox/{id}/thread", r.handleRulesInboxThread)
	r.mux.HandleFunc("GET /api/rules/inbox/auto", r.handleRulesInboxAutoGet)
	r.mux.HandleFunc("PUT /api/rules/inbox/auto", r.handleRulesInboxAutoPut)
	r.mux.HandleFunc("GET /api/rules/inbox/value", r.handleRulesInboxValue)
	r.mux.HandleFunc("POST /api/rules/inbox/{id}/hold", r.handleRulesInboxHold)
	r.mux.HandleFunc("POST /api/rules/inbox/{id}/install", r.handleRulesInboxInstall)
	r.mux.HandleFunc("POST /api/rules/inbox/{id}/dismiss", r.handleRulesInboxDismiss)
	r.mux.HandleFunc("POST /api/rules/inbox/{id}/undo", r.handleRulesInboxUndo)
	r.mux.HandleFunc("POST /api/rules/inbox/{id}/restore", r.handleRulesInboxRestore)
	r.mux.HandleFunc("POST /api/rules/inbox/{id}/read", r.handleRulesInboxRead)
	r.mux.HandleFunc("POST /api/rules/inbox/{id}/unread", r.handleRulesInboxUnread)
	r.mux.HandleFunc("POST /api/rules/inbox/batch/read", r.handleRulesInboxBatchRead)
	r.mux.HandleFunc("POST /api/rules/inbox/batch/dismiss", r.handleRulesInboxBatchDismiss)
	r.mux.HandleFunc("POST /api/rules/inbox/batch/undismiss", r.handleRulesInboxBatchUndismiss)
	r.mux.HandleFunc("POST /api/rules/inbox/batch/install", r.handleRulesInboxBatchInstall)
	r.mux.HandleFunc("POST /api/rules/inbox/batch/undo", r.handleRulesInboxBatchUndo)
	r.mux.HandleFunc("POST /api/rules/inbox/batch/archive", r.handleRulesInboxBatchArchive)
	r.mux.HandleFunc("POST /api/rules/inbox/batch/unarchive", r.handleRulesInboxBatchUnarchive)
}

type rulesObject struct { //goperf:ignore GP001 wire key order
	ID               string          `json:"id"`
	Priority         int             `json:"priority"`
	Severity         string          `json:"severity"`
	Decision         string          `json:"decision"`
	Target           string          `json:"target"`
	Groups           json.RawMessage `json:"groups"`
	Message          string          `json:"message"`
	Prompt           *string         `json:"prompt"`
	Substitute       *string         `json:"substitute"`
	Context          *string         `json:"context"`
	Enabled          bool            `json:"enabled"`
	SourceFile       *string         `json:"source_file"`
	ExceptionsJSON   json.RawMessage `json:"exceptions_json"`
	Category         string          `json:"category"`
	Tags             json.RawMessage `json:"tags"`
	CategoryInferred bool            `json:"categoryInferred"`
}

func (r *Router) handleJSONRules(w http.ResponseWriter, req *http.Request) {
	scope, bad := resolveUpsertScope(req.URL.Query().Get("scope"))
	if bad != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": bad})
		return
	}
	view, badView := resolveRulesView(req.URL.Query().Get("view"))
	if badView != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": badView})
		return
	}
	dir := r.rulesDir()
	if scope == "user" {
		dir = config.Path("rules")
	}

	body, err := r.rulesPayloadBytes(req.Context(), dir, view)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func handleJSONRulesIndex(dir string, rows []db.Rule) map[string][]db.Rule {
	byFile := map[string][]db.Rule{}
	for _, row := range rows {
		rel := rulesRelSourceFile(dir, row.SourceFile)
		if rel == "" {
			continue
		}
		byFile[rel] = append(byFile[rel], row)
	}
	return byFile
}

func rulesObjectFromParsed(pr rules.ParsedRule) rulesObject {
	o := rulesObject{
		ID:         pr.ID,
		Priority:   pr.Priority,
		Severity:   pr.Severity,
		Decision:   pr.Decision,
		Target:     pr.Target,
		Groups:     rulesGroupsRaw(pr),
		Message:    pr.Message,
		Enabled:    pr.Enabled,
		SourceFile: strPtr(pr.SourceFile),
	}
	if pr.Prompt != "" {
		v := pr.Prompt
		o.Prompt = &v
	}
	if pr.Substitute != "" {
		v := pr.Substitute
		o.Substitute = &v
	}
	if pr.Context != "" {
		v := pr.Context
		o.Context = &v
	}
	o.ExceptionsJSON = json.RawMessage("null")
	if len(pr.Tags) > 0 {
		if tagsJSON, err := rules.MarshalStringArray(pr.Tags); err == nil {
			o.Tags = json.RawMessage(tagsJSON)
		} else {
			o.Tags = json.RawMessage("null")
		}
	} else {
		o.Tags = json.RawMessage("null")
	}
	var catPtr *string
	if pr.Category != "" {
		catPtr = &pr.Category
	}
	o.Category = rulesEffectiveCategory(rulesCategorizable{
		id:         pr.ID,
		target:     pr.Target,
		decision:   pr.Decision,
		category:   catPtr,
		sourceFile: pr.SourceFile,
	}, pr.SourceFile)
	o.CategoryInferred = catPtr == nil
	return o
}

func rulesGroupsRaw(pr rules.ParsedRule) json.RawMessage {
	s, err := pr.GroupsJSON()
	if err != nil || strings.TrimSpace(s) == "" {
		return json.RawMessage("[]")
	}
	return json.RawMessage(s)
}

func rulesObjectFromDB(row db.Rule) rulesObject {
	o := rulesObject{
		ID:             row.ID,
		Priority:       row.Priority,
		Severity:       row.Severity,
		Decision:       row.Decision,
		Target:         row.Target,
		Groups:         rulesRawJSONOrArray(row.Groups),
		Message:        row.Message,
		Prompt:         row.Prompt,
		Substitute:     row.Substitute,
		Context:        row.Context,
		Enabled:        row.Enabled != 0,
		SourceFile:     row.SourceFile,
		ExceptionsJSON: rulesRawJSONOrNull(row.ExceptionsJSON),
		Tags:           rulesRawJSONOrNull(row.Tags),
	}
	var sf string
	if row.SourceFile != nil {
		sf = *row.SourceFile
	}
	o.Category = rulesEffectiveCategory(rulesCategorizable{
		id:         row.ID,
		target:     row.Target,
		decision:   row.Decision,
		category:   row.Category,
		sourceFile: sf,
	}, sf)
	o.CategoryInferred = row.Category == nil
	return o
}

type rulesCategorizable struct {
	id         string
	target     string
	decision   string
	category   *string
	sourceFile string
}

func rulesInferCategory(r rulesCategorizable, filename string) string {
	return rules.InferCategory(r.toRule(), filename)
}

func rulesEffectiveCategory(r rulesCategorizable, filename string) string {
	return rules.EffectiveCategory(r.toRule(), filename)
}

func (r rulesCategorizable) toRule() rules.CategoryRule {
	return rules.CategoryRule{ID: r.id, Target: r.target, Category: r.category, SourceFile: r.sourceFile}
}

func (r *Router) handleJSONRulesStats(w http.ResponseWriter, req *http.Request) {
	windowParam := strings.ToLower(req.URL.Query().Get("window"))
	if windowParam == "" {
		windowParam = "30d"
	}
	sinceSec := rulesStatsSince(windowParam, time.Now().Unix())

	stats := map[string]map[string]any{}
	installed := rulesInstalledCountsFromDir(r.rulesDir())
	response := map[string]any{
		"window":        windowParam,
		"sinceSec":      sinceSec,
		"stats":         stats,
		"totalRules":    installed.total,
		"activeRules":   installed.active,
		"disabledRules": installed.disabled,
		"invalidFiles":  installed.invalidFiles,
	}

	sqlDB, ok := r.rulesReadDB(req.Context())
	if !ok {
		writeJSON(w, http.StatusOK, response)
		return
	}

	got := auditSnapDo(&r.auditSnap, "rules-stats:"+windowParam, true,
		func() (rulesStatsResult, bool) {
			res := rulesStatsQuery(req.Context(), sqlDB, sinceSec)
			return res, res.err == nil
		})
	if got.err != nil {
		rulesStatsWriteError(w, got.err)
		return
	}
	response["stats"] = got.stats
	writeJSON(w, http.StatusOK, response)
}

func rulesStatsSince(windowParam string, now int64) int64 {
	switch windowParam {
	case "today":
		return rulesStartOfDay()
	case "7d":
		return now - 7*24*3600
	case "all":
		return 0
	default:
		return now - 30*24*3600
	}
}

func rulesStatsWriteError(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error": err.Error(),
		"stats": map[string]any{},
	})
}

type rulesStatsResult struct {
	stats map[string]map[string]any
	err   error
}

func rulesStatsQuery(ctx context.Context, sqlDB *sql.DB, sinceSec int64) rulesStatsResult {
	stats := map[string]map[string]any{}
	if err := rulesStatsLoadHits(ctx, sqlDB, sinceSec, stats); err != nil {
		return rulesStatsResult{err: err}
	}
	if err := rulesStatsLoadBlockAsk(ctx, sqlDB, sinceSec, stats); err != nil {
		return rulesStatsResult{err: err}
	}
	return rulesStatsResult{stats: stats}
}

func rulesStatsLoadHits(ctx context.Context, sqlDB *sql.DB, sinceSec int64, stats map[string]map[string]any) error {
	rows, err := sqlDB.QueryContext(ctx, db.AuditRulesStatsHitsSQL, sinceSec)
	if err != nil {
		return err
	}
	for rows.Next() {
		var ruleID string
		var hits int64
		var lastSeen sql.NullInt64
		var avgNS sql.NullFloat64
		if err := rows.Scan(&ruleID, &hits, &lastSeen, &avgNS); err != nil {
			continue
		}
		stats[ruleID] = map[string]any{
			"hits":             hits,
			"lastSeen":         lastSeen.Int64,
			"avgDurationMs":    rulesRoundMs(avgNS),
			"lastBlockAskSeen": int64(0),
		}
	}
	_ = rows.Close()
	return nil
}

func rulesStatsLoadBlockAsk(ctx context.Context, sqlDB *sql.DB, sinceSec int64, stats map[string]map[string]any) error {
	baRows, err := sqlDB.QueryContext(ctx, db.AuditRulesStatsBlockAskSQL, sinceSec)
	if err != nil {
		return err
	}
	for baRows.Next() {
		var ruleID string
		var lastBA sql.NullInt64
		if err := baRows.Scan(&ruleID, &lastBA); err != nil {
			continue
		}
		if existing, ok := stats[ruleID]; ok {
			existing["lastBlockAskSeen"] = lastBA.Int64
		} else {
			stats[ruleID] = map[string]any{
				"hits":             int64(0),
				"lastSeen":         lastBA.Int64,
				"avgDurationMs":    float64(0),
				"lastBlockAskSeen": lastBA.Int64,
			}
		}
	}
	_ = baRows.Close()
	return nil
}

type rulesInstalledCounts struct {
	total        int
	active       int
	disabled     int
	invalidFiles int
}

func rulesInstalledCountsUncached(dir string) rulesInstalledCounts {
	var counts rulesInstalledCounts
	for _, relative := range rulesScanFiles(dir) {
		fullPath := filepath.Join(dir, relative)
		content, err := os.ReadFile(fullPath)
		if err != nil {
			counts.invalidFiles++
			continue
		}
		parsed, err := rules.ParseRulesTextStrict(string(content), fullPath)
		if err != nil {
			counts.invalidFiles++
			continue
		}
		for _, rule := range parsed {
			if rule.Ambient {
				continue
			}
			counts.total++
			if rule.Enabled {
				counts.active++
			} else {
				counts.disabled++
			}
		}
	}
	return counts
}

func (r *Router) handleJSONRulesPerformance(w http.ResponseWriter, req *http.Request) {
	all := rulesListAllOnDisk(r.rulesDir())
	total := len(all)
	active := 0
	for _, ru := range all {
		if ru.enabled {
			active++
		}
	}

	var perf rulesPerfStats
	if sqlDB, ok := r.rulesReadDB(req.Context()); ok {
		sinceSec := rulesStartOfDay()
		perf = auditSnapDo(&r.auditSnap, "rules-perf:"+strconv.FormatInt(sinceSec, 10), true,
			func() (rulesPerfStats, bool) {
				got, ok := rulesPerfQuery(req.Context(), sqlDB, sinceSec)
				return got, ok && req.Context().Err() == nil
			})
	}

	perRuleMs := float64(0)
	if active > 0 {
		perRuleMs = math.Round((perf.avgEvalMs/float64(active))*1000) / 1000
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"totalRules":    total,
		"activeRules":   active,
		"disabledRules": total - active,
		"avgEvalMs":     perf.avgEvalMs,
		"p95EvalMs":     perf.p95EvalMs,
		"perRuleMs":     perRuleMs,
		"evalsToday":    perf.evalsToday,
		"evalsAllTime":  perf.evalsAllTime,
	})
}

type rulesPerfStats struct {
	avgEvalMs, p95EvalMs     float64
	evalsToday, evalsAllTime int64
}

func rulesPerfQuery(ctx context.Context, sqlDB *sql.DB, sinceSec int64) (out rulesPerfStats, ok bool) {
	ok = true
	var avgNS sql.NullFloat64
	var cnt sql.NullInt64
	if err := sqlDB.QueryRowContext(ctx, db.AuditRulesPerfAvgSQL, sinceSec).Scan(&avgNS, &cnt); err == nil {
		out.avgEvalMs = rulesRoundMs(avgNS)
		out.evalsToday = cnt.Int64
	} else {
		ok = false
	}

	var p95OK bool
	out.p95EvalMs, p95OK = rulesPerfP95(ctx, sqlDB, sinceSec)
	ok = ok && p95OK

	var totalCnt sql.NullInt64
	if err := sqlDB.QueryRowContext(ctx, db.AuditRulesPerfTotalSQL).Scan(&totalCnt); err == nil {
		out.evalsAllTime = totalCnt.Int64
	} else {
		ok = false
	}
	return out, ok
}

func rulesPerfP95(ctx context.Context, sqlDB *sql.DB, sinceSec int64) (p95 float64, ok bool) {
	rows, err := sqlDB.QueryContext(ctx, db.AuditRulesPerfP95SQL, sinceSec)
	if err != nil {
		return 0, false
	}
	var samples []float64
	for rows.Next() {
		var d sql.NullFloat64
		if err := rows.Scan(&d); err != nil {
			continue
		}
		if d.Valid && d.Float64 > 0 {
			samples = append(samples, d.Float64)
		}
	}
	loopErr := rows.Err()
	_ = rows.Close()
	if len(samples) == 0 {
		return 0, loopErr == nil
	}
	sort.Float64s(samples)
	idx := min(int(math.Floor(float64(len(samples))*0.95)), len(samples)-1)
	return math.Round((samples[idx]/1e6)*100) / 100, loopErr == nil
}

func (r *Router) handleJSONRuleAudit(w http.ResponseWriter, req *http.Request) {
	ruleID := rulesQueryRuleID(req)
	if ruleID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_ruleId"})
		return
	}

	limit := rulesAuditLimit(req)

	sqlDB, ok := r.sqlDB()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"ruleId": ruleID,
			"total":  0,
			"rows":   []any{},
		})
		return
	}

	ctx := req.Context()

	var total int64
	if err := sqlDB.QueryRowContext(ctx,
		`SELECT COUNT(*) AS cnt FROM audit_log
		 WHERE 1=1 AND rule_id = ? AND tool NOT LIKE '\_\_%' ESCAPE '\'`,
		ruleID).Scan(&total); err != nil {
		rulesAuditWriteError(w, err)
		return
	}

	rows, err := sqlDB.QueryContext(ctx,
		`SELECT id, tool, input, rule_id, decision, timestamp,
		        COALESCE(duration_ns, duration_ms * 1000000) AS duration_ns,
		        rules_evaluated, source, client, rule_source, rule_source_file,
		        shadowed_rule_ids, adapter_version
		 FROM audit_log
		 WHERE 1=1 AND rule_id = ? AND tool NOT LIKE '\_\_%' ESCAPE '\'
		 ORDER BY timestamp DESC, rowid DESC LIMIT ? OFFSET 0`,
		ruleID, limit)
	if err != nil {
		rulesAuditWriteError(w, err)
		return
	}
	defer rows.Close()

	out := make([]map[string]any, 0, limit)
	for rows.Next() {
		if row, ok := rulesAuditScanRow(rows); ok {
			out = append(out, row)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ruleId": ruleID,
		"total":  total,
		"rows":   out,
	})
}

func rulesQueryRuleID(req *http.Request) string {
	rawID := req.URL.Query().Get("ruleId")
	if len(rawID) > 200 {
		rawID = rawID[:200]
	}
	return rulesIDSanitize().ReplaceAllString(rawID, "")
}

func rulesAuditLimit(req *http.Request) int {
	limit := rulesAuditDefaultLimit
	if raw := req.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n != 0 {
			limit = n
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > rulesAuditMaxLimit {
		limit = rulesAuditMaxLimit
	}
	return limit
}

func rulesAuditWriteError(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error": err.Error(),
		"rows":  []any{},
	})
}

func rulesAuditScanRow(rows *sql.Rows) (map[string]any, bool) {
	var (
		id, tool, decision        string
		input                     sql.NullString
		ruleIDCol                 sql.NullString
		timestamp                 int64
		durationNS                sql.NullInt64
		rulesEvaluated            sql.NullInt64
		source, client            sql.NullString
		ruleSource, ruleSourceFil sql.NullString
		shadowedIDs, adapterVer   sql.NullString
	)
	if err := rows.Scan(&id, &tool, &input, &ruleIDCol, &decision, &timestamp,
		&durationNS, &rulesEvaluated, &source, &client,
		&ruleSource, &ruleSourceFil, &shadowedIDs, &adapterVer); err != nil {
		return nil, false
	}
	return map[string]any{
		"id":                id,
		"tool":              tool,
		"input":             rulesNullStr(input),
		"rule_id":           rulesNullStr(ruleIDCol),
		"decision":          decision,
		"timestamp":         timestamp,
		"duration_ns":       rulesNullInt(durationNS),
		"rules_evaluated":   rulesNullInt(rulesEvaluated),
		"source":            rulesNullStr(source),
		"client":            rulesNullStr(client),
		"rule_source":       rulesNullStr(ruleSource),
		"rule_source_file":  rulesNullStr(ruleSourceFil),
		"shadowed_rule_ids": rulesNullStr(shadowedIDs),
		"adapter_version":   rulesNullStr(adapterVer),
	}, true
}

func (r *Router) handleJSONRuleExplain(w http.ResponseWriter, req *http.Request) {
	ruleID := rulesQueryRuleID(req)
	if ruleID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_ruleId"})
		return
	}

	row, found := r.rulesFindByID(req.Context(), ruleID)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown_rule"})
		return
	}

	file := handleJSONRuleExplainFile(r.rulesDir(), row, ruleID)

	conditions := rulesConditionsFromGroups(row.Groups)
	verb := rulesDecisionVerb[row.Decision]
	if verb == "" {
		verb = row.Decision
	}
	target := rulesTargetPhrase[row.Target]
	if target == "" {
		target = row.Target
	}
	headline := "Affects " + target
	if verb != "" {
		headline = strings.ToUpper(verb[:1]) + verb[1:] + " " + target
	}

	headline, summary, hints, branches := handleJSONRuleExplainText(row, headline, handleJSONRuleExplainSummary(verb, target, conditions))

	var promptOut any
	if row.Prompt != nil {
		promptOut = *row.Prompt
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"ruleId":     row.ID,
		"file":       file,
		"enabled":    row.Enabled != 0,
		"decision":   row.Decision,
		"target":     row.Target,
		"severity":   row.Severity,
		"message":    row.Message,
		"prompt":     promptOut,
		"headline":   headline,
		"summary":    summary,
		"conditions": conditions,
		"hints":      hints,
		"branches":   branches,
	})
}

func handleJSONRuleExplainFile(dir string, row db.Rule, ruleID string) any {
	var file any
	if rel := rulesRelSourceFile(dir, row.SourceFile); rel != "" {
		file = rel
	} else if fm := rulesFileMap(dir); fm != nil {
		if rel, ok := fm[ruleID]; ok {
			file = rel
		}
	}
	return file
}

func handleJSONRuleExplainSummary(verb, target string, conditions []string) string {
	switch {
	case len(conditions) == 0:
		return "This rule " + verb + " every " + target + " unconditionally."
	case len(conditions) == 1:
		return "This rule " + verb + " " + target + " when " + conditions[0] + "."
	default:
		return "This rule " + verb + " " + target + " when any of these match: " +
			strings.Join(conditions, "; OR ") + "."
	}
}

func handleJSONRuleExplainText(row db.Rule, headline, summary string) (string, string, []string, []rulesExplainBranch) {
	hints := []string{}
	branches := rulesBranchesFromGroups(row.Groups)
	if len(branches) > 0 {
		hints = append(hints, rulesBranchHints(branches)...)
		return "Decides by branch", rulesBranchesText(branches), append(hints, handleJSONRuleExplainHints(row)...), branches
	}
	if row.Decision == "ask" {
		hints = append(hints, "You will be prompted each time this matches.")
	}
	if row.Decision == "block" {
		hints = append(hints, "The tool call is rejected before it runs.")
	}
	return headline, summary, append(hints, handleJSONRuleExplainHints(row)...), []rulesExplainBranch{}
}

func handleJSONRuleExplainHints(row db.Rule) []string {
	var hints []string
	if row.Severity == "error" {
		hints = append(hints, "Marked as an error-level rule.")
	}
	if row.Enabled == 0 {
		hints = append(hints, "Currently OFF — does not affect tool calls.")
	}
	if row.Prompt != nil && *row.Prompt != "" {
		hints = append(hints, `Prompt: "`+*row.Prompt+`"`)
	}
	return hints
}

func (r *Router) handleGetRuleWriteEnforcement(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"enforced": rulesReadWriteEnforcement(),
	})
}

func (r *Router) handlePostRuleWriteEnforcement(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Enforced *bool `json:"enforced"`
	}
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if body.Enforced == nil {
		writeError(w, http.StatusBadRequest, "enforced must be a boolean")
		return
	}
	if !*body.Enforced && !rulesAllowTamperToggleOrRemoteConfirmed(req) {
		writeError(w, http.StatusForbidden,
			"DENY: agents cannot disable rule-write enforcement. Use ssg_apply_rule (MCP) to author rules while protection stays on.")
		return
	}
	if env := os.Getenv("SSG_RULE_WRITE_ENFORCEMENT"); isRemoteListenerRequest(req) &&
		(env == "0" || env == "1") && (env == "1") != *body.Enforced {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "env_override", "code": "env_override", "enforced": env == "1",
		})
		return
	}
	if err := rulesWriteWriteEnforcement(*body.Enforced); err != nil {
		writeError(w, http.StatusInternalServerError,
			"Failed to persist rule_write_enforcement: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enforced": rulesReadWriteEnforcement()})
}

func rulesAllowTamperToggleOrRemoteConfirmed(req *http.Request) bool {
	return rulesAllowHumanTamperToggle(req) || remoteWeakeningConfirmed(req)
}

func rulesAllowHumanTamperToggle(req *http.Request) bool {
	if req == nil {
		return false
	}
	if isRemoteListenerRequest(req) {
		return false
	}
	if rulesRequestLooksLikeAgent(req) {
		return false
	}
	if req.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return true
	}
	if req.Header.Get("X-SSG-Human-Confirm") == "1" {
		return true
	}
	if origin := req.Header.Get("Origin"); origin != "" {
		if strings.HasPrefix(origin, "http://127.0.0.1:") ||
			strings.HasPrefix(origin, "http://localhost:") {
			return true
		}
	}
	return tamperTestBypass()
}

var tamperTestBypass = func() bool { return testing.Testing() }

func rulesTamperDenied(w http.ResponseWriter, req *http.Request, what string) bool {
	if rulesAllowHumanTamperToggle(req) {
		return false
	}
	writeError(w, http.StatusForbidden,
		"DENY: agents cannot "+what+". A human must use the dashboard.")
	return true
}

func rulesSetEnabledTamperDenied(w http.ResponseWriter, req *http.Request) bool {
	if isRemoteListenerRequest(req) {
		return false
	}
	return rulesTamperDenied(w, req, "disable a rule")
}

func rulesIsSelfProtectionFile(rulesDir, fullPath string) bool {
	if strings.EqualFold(filepath.Base(fullPath), sleepModeSelfPreservationFilename) {
		return true
	}
	a, errA := os.Stat(fullPath)
	b, errB := os.Stat(selfProtFilePath(rulesDir))
	return errA == nil && errB == nil && os.SameFile(a, b)
}

func (r *Router) rulesIDProtected(dir, id string) bool {
	if rulesync.IsKernelID(id) {
		return true
	}
	if raw, err := os.ReadFile(selfProtFilePath(dir)); err == nil {
		if _, found := rulesScanRuleEnabled(string(raw), id); found {
			return true
		}
	}
	if sqlDB, ok := r.sqlDB(); ok {
		var src sql.NullString
		if sqlDB.QueryRow(`SELECT source_file FROM rules WHERE id = ?`, id).Scan(&src) == nil &&
			src.Valid && src.String != "" && rulesIsSelfProtectionFile(dir, src.String) {
			return true
		}
	}
	return false
}

func rulesDecisionRank(dslKeyword string) int {
	switch dslKeyword {
	case "DENY", "FORCE":
		return 3
	case "ASK":
		return 2
	case "ALLOW", "LOG", "SHADOW":
		return 1
	}
	return 0
}

func rulesCurrentDecisionKeyword(file, ruleID string) string {
	content, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	lines, _ := custSplitLines(string(content))
	for i, line := range lines {
		if m := custRuleOpen().FindStringSubmatch(strings.TrimSpace(line)); m != nil && m[1] == ruleID {
			return rulesFirstDecisionInBlock(lines[i+1:])
		}
	}
	return ""
}

func rulesFirstDecisionInBlock(lines []string) string {
	depth := 1
	for _, line := range lines {
		switch strings.TrimSpace(line) {
		case "{":
			depth++
		case "}":
			depth--
			if depth == 0 {
				return ""
			}
		}
		if m := custDecisionLine().FindStringSubmatch(line); m != nil {
			return m[2]
		}
	}
	return ""
}

func (r *Router) rulesCustomizeDecisionWeakens(body map[string]any) bool {
	raw, present := body["decision"]
	if !present || raw == nil {
		return false
	}
	dec, _ := raw.(string)
	ruleID, _ := body["ruleId"].(string)
	ruleID = custIDSanitize().ReplaceAllString(ruleID, "")
	file := ""
	if ruleID != "" {
		file = custFindRuleFile(r.rulesDir(), ruleID)
	}
	if file == "" {
		return false
	}
	return rulesDecisionWeakensIn(file, ruleID, dec)
}

func rulesDecisionWeakensIn(file, ruleID, decision string) bool {
	if _, err := os.Stat(file); err != nil {
		return false
	}
	newRank := rulesDecisionRank(rulesDecisionToDSL[decision])
	curRank := rulesDecisionRank(rulesCurrentDecisionKeyword(file, ruleID))
	if curRank == 0 {
		curRank = 3
	}
	return newRank < curRank
}

func rulesCustomizeWeakens(body map[string]any) bool {
	if body["delete"] == true || body["enabled"] == false {
		return true
	}
	if arr, ok := body["addExceptions"].([]any); ok && len(arr) > 0 {
		return true
	}
	return false
}

func (r *Router) rulesCustomizeTamperGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(req.Body, maxJSONBody))
		_ = req.Body.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_json")
			return
		}
		req.Body = io.NopCloser(bytes.NewReader(raw))
		var body map[string]any
		if json.NewDecoder(bytes.NewReader(raw)).Decode(&body) != nil {
			writeError(w, http.StatusBadRequest, "bad_json")
			return
		}
		if (rulesCustomizeWeakens(body) || r.rulesCustomizeDecisionWeakens(body)) &&
			rulesTamperDenied(w, req, "weaken a rule (disable, delete, add exceptions or lower the decision)") {
			return
		}
		next(w, req)
	}
}

func rulesGateReadBody(w http.ResponseWriter, req *http.Request) ([]byte, bool) {
	raw, err := io.ReadAll(io.LimitReader(req.Body, maxJSONBody))
	_ = req.Body.Close()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return nil, false
	}
	rulesGateRestoreBody(req, raw)
	return raw, true
}

func rulesGateRestoreBody(req *http.Request, raw []byte) {
	req.Body = io.NopCloser(bytes.NewReader(raw))
	req.Form, req.PostForm = nil, nil
}

func rulesGateDecodeJSON(w http.ResponseWriter, req *http.Request, v any) bool {
	raw, ok := rulesGateReadBody(w, req)
	if !ok {
		return false
	}
	if json.NewDecoder(bytes.NewReader(raw)).Decode(v) != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return false
	}
	return true
}

func (r *Router) rulesUpdateDecisionTamperGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		raw, ok := rulesGateReadBody(w, req)
		if !ok {
			return
		}
		ruleIDRaw, fileRaw, decision, parsed := rulesReadIDFileDecision(req)
		rulesGateRestoreBody(req, raw)
		if !parsed {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if decision == "deny" {
			decision = "block"
		}
		ruleID := rulesIDSanitize().ReplaceAllString(ruleIDRaw, "")
		if fullPath := rulesSafePath(r.rulesDir(), fileRaw); fullPath != "" && ruleID != "" &&
			rulesDecisionWeakensIn(fullPath, ruleID, decision) &&
			rulesTamperDenied(w, req, "weaken a rule (lower the decision)") {
			return
		}
		next(w, req)
	}
}

func (r *Router) rulesDeleteTamperGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			File   *string `json:"file"`
			RuleID *string `json:"ruleId"`
		}
		raw, ok := rulesGateReadBody(w, req)
		if !ok {
			return
		}
		if json.NewDecoder(bytes.NewReader(raw)).Decode(&body) != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if body.File == nil && body.RuleID != nil &&
			r.rulesDeleteIsAllowlistRevoke(req.Context(), rulesIDSanitize().ReplaceAllString(*body.RuleID, "")) {
			next(w, req)
			return
		}
		if rulesTamperDenied(w, req, "delete a rule") {
			return
		}
		next(w, req)
	}
}

func (r *Router) rulesDeleteIsAllowlistRevoke(ctx context.Context, id string) bool {
	ids, _, err := r.ownedSetOf(ctx, id)
	if err != nil {
		return false
	}
	for _, member := range ids {
		if ok, serr := r.allowlistRuleState(ctx, member); serr != nil || !ok {
			return false
		}
	}
	return true
}

func (r *Router) allowlistRuleState(ctx context.Context, id string) (allowOK bool, err error) {
	return r.allowlistRuleStateWith(ctx, id, rulesGlobalBlockAllowState)
}

func (r *Router) allowlistRuleStateWith(ctx context.Context, id string, fileAllow func(id string) (bool, error)) (bool, error) {
	if !allowlistIsRuleID(id) {
		return false, nil
	}
	ok, err := r.rulesDBRowAllowState(ctx, id)
	if err != nil || !ok {
		return false, err
	}
	return fileAllow(id)
}

func (r *Router) rulesDBRowAllowState(ctx context.Context, id string) (bool, error) {
	sqlDB, ok := r.sqlDB()
	if !ok {
		return true, nil
	}
	var decision string
	var source sql.NullString
	err := sqlDB.QueryRowContext(ctx, `SELECT decision, source_file FROM rules WHERE id = ?`, id).
		Scan(&decision, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return allowlistDBRowIsAllow(id, decision, source.String), nil
}

func allowlistDBRowIsAllow(id, decision, source string) bool {
	return strings.EqualFold(decision, "allow") &&
		(source == "" || filepath.Base(source) == filepath.Base(allowlistRuleFile(id)))
}

func rulesGlobalBlockAllowState(id string) (bool, error) {
	blocks, err := rulesScanFile(allowlistRuleFile(id))
	if err != nil {
		return false, err
	}
	return !rulesNonAllowIDs(blocks)[id], nil
}

func rulesScanFile(path string) ([]rulesOnDiskRule, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return rulesScanRules(string(content)), nil
}

func rulesNonAllowIDs(blocks []rulesOnDiskRule) map[string]bool {
	set := make(map[string]bool)
	for _, sr := range blocks {
		if !strings.EqualFold(sr.decision, "allow") {
			set[sr.ruleID] = true
		}
	}
	return set
}

func rulesOwnedIDs(blocks []rulesOnDiskRule) map[string]bool {
	set := make(map[string]bool)
	for _, sr := range blocks {
		if sr.owned {
			set[sr.ruleID] = true
		}
	}
	return set
}

const allowlistFileName = "allowlist.rules"

func rulesBulkDeleteTamperGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Targets []map[string]any `json:"targets"`
		}
		if !rulesGateDecodeJSON(w, req, &body) {
			return
		}
		if rulesTamperDenied(w, req, "delete rules") {
			return
		}
		next(w, req)
	}
}

type rulesBulkEnabledBody struct {
	Targets []map[string]any `json:"targets"`
	Enabled *bool            `json:"enabled"`
}

type rulesBulkDecisionBody struct {
	Targets  []map[string]any `json:"targets"`
	Decision *string          `json:"decision"`
}

func rulesBulkSetEnabledTamperGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var body rulesBulkEnabledBody
		if !rulesGateDecodeJSON(w, req, &body) {
			return
		}
		if body.Enabled != nil && !*body.Enabled &&
			rulesTamperDenied(w, req, "disable rules") {
			return
		}
		next(w, req)
	}
}

func (r *Router) rulesBulkUpdateDecisionTamperGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var body rulesBulkDecisionBody
		if !rulesGateDecodeJSON(w, req, &body) {
			return
		}
		if body.Decision != nil && r.rulesBulkDecisionWeakens(body) &&
			rulesTamperDenied(w, req, "weaken rules (lower the decision)") {
			return
		}
		next(w, req)
	}
}

func (r *Router) rulesBulkDecisionWeakens(body rulesBulkDecisionBody) bool {
	decision := *body.Decision
	if decision == "deny" {
		decision = "block"
	}
	targets, ok := rulesParseBulkTargets(body.Targets)
	if !ok {
		return false
	}
	dir := r.rulesDir()
	for _, t := range targets {
		if file := rulesResolveRuleFile(dir, t.ruleID, t.file); file != "" &&
			rulesDecisionWeakensIn(filepath.Join(dir, file), t.ruleID, decision) {
			return true
		}
	}
	return false
}

func rulesRequestLooksLikeAgent(req *http.Request) bool {
	if req == nil {
		return false
	}
	client := strings.ToLower(strings.TrimSpace(req.Header.Get("X-SSG-Client")))
	actor := strings.ToLower(strings.TrimSpace(req.Header.Get("X-SSG-Actor")))
	for _, v := range []string{client, actor} {
		switch v {
		case "agent", "grok-bot", "grok", "claude-code", "cursor", "copilot",
			"opencode", "antigravity", "agy", "codex", "generic":
			return true
		}
	}
	if req.Header.Get("X-SSG-Agent") == "1" {
		return true
	}
	return false
}

func (r *Router) handleRuleToggle(w http.ResponseWriter, req *http.Request) {
	ruleIDRaw, fileRaw, ok := rulesReadIDFile(req)
	if !ok {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	ruleID := rulesIDSanitize().ReplaceAllString(ruleIDRaw, "")
	if r.rulesIDDenied(w, req, ruleID) {
		return
	}
	dir := r.rulesDir()
	fullPath := rulesSafePath(dir, fileRaw)
	if fullPath == "" {
		http.Error(w, "Invalid file path", http.StatusBadRequest)
		return
	}
	file := rulesRel(dir, fullPath)

	content, err := rulesReadFile(dir, fullPath)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}

	cur, found := rulesScanRuleEnabled(string(content), ruleID)
	if !found {
		rulesMissingAnswer(w, string(content), ruleID, false, "Rule not found")
		return
	}
	newEnabled := !cur
	if !newEnabled && rulesTamperDenied(w, req, "disable a rule") {
		return
	}

	if err := rulesSetEnabledChecked(dir, fullPath, ruleID, newEnabled); err != nil {
		rulesFailEdit(w, err, false, "Failed to update file")
		return
	}

	r.rulesDBSetEnabled(req.Context(), ruleID, newEnabled)

	r.hub.Broadcast("rules-changed", nil)

	if strings.Contains(req.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, map[string]any{
			"rule": rulesMinimalRuleObject(ruleID, newEnabled, file),
			"file": file,
		})
		return
	}
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(rulesToggleFragment(ruleID, newEnabled, file)))
}

func (r *Router) handleRuleSetEnabled(w http.ResponseWriter, req *http.Request) {
	in, ok := r.rulesReadSetEnabledBody(w, req)
	if !ok {
		return
	}
	ruleID, targetEnabled := in.ruleID, in.enabled
	if !targetEnabled && rulesSetEnabledTamperDenied(w, req) {
		return
	}

	dir := r.rulesDir()
	fullPath, ok := r.rulesResolveSetEnabledFile(w, dir, in)
	if !ok {
		return
	}
	file := rulesRel(dir, fullPath)

	if r.handleRuleSetEnabledRemoteDenied(w, req, dir, fullPath, ruleID, targetEnabled) {
		return
	}

	cur, ok := handleRuleSetEnabledCurrent(w, dir, fullPath, ruleID)
	if !ok {
		return
	}

	changed := cur != targetEnabled
	if changed && !r.handleRuleSetEnabledApply(w, req, dir, fullPath, ruleID, targetEnabled) {
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"changed": changed,
		"rule":    rulesMinimalRuleObject(ruleID, targetEnabled, file),
		"file":    file,
	})
}

func (r *Router) handleRuleSetEnabledRemoteDenied(w http.ResponseWriter, req *http.Request, dir, fullPath, ruleID string, targetEnabled bool) bool {
	if targetEnabled || !isRemoteListenerRequest(req) {
		return false
	}
	if !rulesIsSelfProtectionFile(dir, fullPath) && !r.rulesIDProtected(dir, ruleID) {
		return false
	}
	return rulesTamperDenied(w, req, "disable a self-protection rule")
}

func handleRuleSetEnabledCurrent(w http.ResponseWriter, dir, fullPath, ruleID string) (bool, bool) {
	content, err := rulesReadFile(dir, fullPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "file_not_found")
		return false, false
	}

	cur, found := rulesScanRuleEnabled(string(content), ruleID)
	if !found {
		rulesMissingAnswer(w, string(content), ruleID, true, "rule_not_found")
		return false, false
	}
	return cur, true
}

func (r *Router) handleRuleSetEnabledApply(w http.ResponseWriter, req *http.Request, dir, fullPath, ruleID string, enabled bool) bool {
	if err := rulesSetEnabledChecked(dir, fullPath, ruleID, enabled); err != nil {
		rulesFailEdit(w, err, true, "write_failed")
		return false
	}
	r.rulesDBSetEnabled(req.Context(), ruleID, enabled)
	r.hub.Broadcast("rules-changed", nil)
	return true
}

type rulesSetEnabledInput struct {
	ruleID  string
	enabled bool
	file    string
}

func (r *Router) rulesReadSetEnabledBody(w http.ResponseWriter, req *http.Request) (rulesSetEnabledInput, bool) {
	var body struct {
		RuleID  *string `json:"ruleId"`
		Enabled *bool   `json:"enabled"`
		File    *string `json:"file"`
	}
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return rulesSetEnabledInput{}, false
	}
	if body.RuleID == nil {
		writeError(w, http.StatusBadRequest, "missing_ruleId")
		return rulesSetEnabledInput{}, false
	}
	ruleID := rulesIDSanitize().ReplaceAllString(*body.RuleID, "")
	if ruleID == "" {
		writeError(w, http.StatusBadRequest, "bad_ruleId")
		return rulesSetEnabledInput{}, false
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "missing_enabled")
		return rulesSetEnabledInput{}, false
	}
	if r.rulesOwnedDenied(w, req, ruleID) {
		return rulesSetEnabledInput{}, false
	}
	in := rulesSetEnabledInput{ruleID: ruleID, enabled: *body.Enabled}
	if body.File != nil {
		in.file = *body.File
	}
	return in, true
}

func (r *Router) rulesResolveSetEnabledFile(w http.ResponseWriter, dir string, in rulesSetEnabledInput) (string, bool) {
	relFile := in.file
	if relFile != "" {
		fullPath := rulesSafePath(dir, relFile)
		if fullPath == "" {
			writeError(w, http.StatusBadRequest, "bad_file")
			return "", false
		}
		relFile = rulesRel(dir, fullPath)
	} else {
		rel, ok := rulesFileMap(dir)[in.ruleID]
		if !ok {
			writeError(w, http.StatusNotFound, "unknown_rule")
			return "", false
		}
		relFile = rel
	}
	fullPath := rulesSafePath(dir, relFile)
	if fullPath == "" {
		writeError(w, http.StatusBadRequest, "bad_file")
		return "", false
	}
	return fullPath, true
}

type rulesDecisionEdit struct {
	dir, fullPath, file, ruleID, decision string
}

func (r *Router) rulesDecisionEditOf(w http.ResponseWriter, req *http.Request) (rulesDecisionEdit, bool) {
	ruleIDRaw, fileRaw, decisionRaw, ok := rulesReadIDFileDecision(req)
	if !ok {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return rulesDecisionEdit{}, false
	}
	ruleID := rulesIDSanitize().ReplaceAllString(ruleIDRaw, "")
	if r.rulesIDDenied(w, req, ruleID) {
		return rulesDecisionEdit{}, false
	}
	dir := r.rulesDir()
	fullPath := rulesSafePath(dir, fileRaw)
	if fullPath == "" {
		http.Error(w, "Invalid file path", http.StatusBadRequest)
		return rulesDecisionEdit{}, false
	}
	normalised := rulesNormaliseDecision(decisionRaw)
	if !rulesValidDecision(normalised) {
		writeError(w, http.StatusBadRequest, "Unknown decision: "+decisionRaw)
		return rulesDecisionEdit{}, false
	}
	if _, err := os.Stat(fullPath); err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return rulesDecisionEdit{}, false
	}
	return rulesDecisionEdit{dir: dir, fullPath: fullPath, file: rulesRel(dir, fullPath), ruleID: ruleID, decision: normalised}, true
}

func rulesAllowNeedsHuman(w http.ResponseWriter, req *http.Request, decision string) bool {
	if decision != "allow" || rulesAllowHumanTamperToggle(req) {
		return false
	}
	writeError(w, http.StatusForbidden, "DENY: agents cannot set ALLOW on a rule. A human must use the dashboard.")
	return true
}

func (r *Router) rulesDecisionApply(ctx context.Context, dir, file, ruleID, decision string) (bool, string) {
	rows, dbErr := r.rulesDBSetDecisionRows(ctx, ruleID, decision)
	if dbErr == nil && rows == 0 {
		rows, dbErr = r.rulesDecisionLoadRow(ctx, dir, file, ruleID, decision)
	}
	return rulesDecisionSyncOutcome(ruleID, rows, dbErr)
}

func (r *Router) handleRuleUpdateDecision(w http.ResponseWriter, req *http.Request) {
	in, ok := r.rulesDecisionEditOf(w, req)
	if !ok {
		return
	}
	if rulesAllowNeedsHuman(w, req, in.decision) {
		return
	}
	if why := rulesDecisionRefusal(in.fullPath, in.ruleID, in.decision); why != "" {
		writeError(w, http.StatusBadRequest, why)
		return
	}

	if err := rulesSetDecisionUnder(in.dir, in.fullPath, in.ruleID, in.decision); err != nil {
		rulesFailEdit(w, err, true, "Error: "+err.Error())
		return
	}

	synced, warning := r.rulesDecisionApply(req.Context(), in.dir, in.file, in.ruleID, in.decision)
	r.hub.Broadcast("rules-changed", nil)

	out := map[string]any{
		"ok":       true,
		"ruleId":   in.ruleID,
		"decision": in.decision,
		"file":     in.file,
		"synced":   synced,
	}
	if warning != "" {
		out["warning"] = warning
	}
	writeJSON(w, http.StatusOK, out)
}

func rulesDecisionRefusal(fullPath, ruleID, decision string) string {
	sealed := rulesync.IsKernelID(ruleID) || wire.IsBuiltinBlockID(ruleID)
	if !sealed && decision != "allow" {
		return ""
	}
	unlock, err := allowrule.LockFilesTimeout(allowrule.LockWait)
	if err != nil {
		return "decision not changed: the rules files are locked (" + err.Error() + ")"
	}
	defer unlock()
	fileRows, err := rulesync.LoadRulesFile(fullPath)
	if err != nil {
		return "decision not changed: the rule file does not parse (" + err.Error() + ")"
	}
	row := db.Rule{ID: ruleID, Enabled: 1}
	for _, fr := range fileRows {
		if fr.ID == ruleID {
			row = fr
			break
		}
	}
	row.Decision = decision
	if !sealed {
		row.Decision = "block"
	}
	why := rulesync.RejectReason(row)
	if why == "" {
		return ""
	}
	return "decision not changed: " + why
}

func (r *Router) rulesDecisionLoadRow(ctx context.Context, dir, file, ruleID, decision string) (int64, error) {
	if _, ok := r.sqlDB(); !ok || rulesync.TouchesFleetRootResolved(dir) {
		return 0, nil
	}
	fullPath := filepath.Join(dir, file)
	own, err := rulesDecisionOwnRows(fullPath, file, ruleID)
	if err != nil {
		return 0, err
	}
	if decision == "allow" {
		return r.rulesDecisionLoadAllow(ctx, own[0], decision)
	}
	return r.rulesDecisionLoadInstalled(ctx, fullPath, own, ruleID, decision)
}

func rulesDecisionOwnRows(fullPath, file, ruleID string) ([]db.Rule, error) {
	fileRows, err := rulesync.LoadRulesFile(fullPath)
	if err != nil {
		return nil, fmt.Errorf("the file does not parse: %w", err)
	}
	var own []db.Rule
	for _, row := range fileRows {
		if row.ID == ruleID {
			own = append(own, row)
		}
	}
	if len(own) == 0 {
		return nil, errString("the rule loader skipped " + ruleID + " in " + file)
	}
	return own, nil
}

func (r *Router) rulesDecisionLoadAllow(ctx context.Context, row db.Rule, decision string) (int64, error) {
	row.Decision = "block"
	if why := rulesync.RejectReason(row); why != "" {
		return 0, errString(why)
	}
	row.Decision = decision
	if err := r.db.UpsertRule(ctx, row); err != nil {
		return 0, err
	}
	return 1, nil
}

func (r *Router) rulesDecisionLoadInstalled(ctx context.Context, fullPath string, own []db.Rule, ruleID, decision string) (int64, error) {
	notLoaded, err := rulesInstallFileRows(ctx, r.db, fullPath, own, false)
	if err != nil {
		return 0, err
	}
	if len(notLoaded) > 0 {
		return 0, (&rulesNotLoadedError{ids: notLoaded})
	}
	return r.rulesDBSetDecisionRows(ctx, ruleID, decision)
}

func rulesDecisionSyncOutcome(ruleID string, rows int64, dbErr error) (bool, string) {
	const tail = " The change is not active until the rules are synced."
	if dbErr != nil {
		return false, "The rule file changed for " + ruleID + ", but the daemon database did not (" + dbErr.Error() + ")." + tail
	}
	if rows == 0 {
		return false, "The rule file changed for " + ruleID + ", but the daemon database has no row for it." + tail
	}
	return true, ""
}

func (r *Router) handleRuleDelete(w http.ResponseWriter, req *http.Request) {
	var body struct {
		File   *string `json:"file"`
		RuleID *string `json:"ruleId"`
		Scope  string  `json:"scope"`
	}
	if err := readJSONBody(req, &body); err != nil {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	scope, badScope := resolveUpsertScope(body.Scope)
	if badScope != "" {
		http.Error(w, badScope, http.StatusBadRequest)
		return
	}
	if body.File == nil {
		r.ruleDeleteByID(w, req, body.RuleID)
		return
	}
	dir, fullPath, ok := r.ruleDeletePath(w, scope, *body.File)
	if !ok {
		return
	}
	unlock, ok := ruleDeleteLock(w)
	if !ok {
		return
	}
	defer unlock()
	if _, err := os.Stat(fullPath); err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}

	ruleID := ruleDeleteID(body.RuleID)
	if r.ruleDeleteOwnedDenied(w, req, ruleID) {
		return
	}

	if !r.ruleDeleteFromFile(w, req, dir, scope, fullPath, ruleID) {
		return
	}

	r.ruleDeleteFinish(w, req, ruleID)
}

func (r *Router) ruleDeletePath(w http.ResponseWriter, scope, file string) (string, string, bool) {
	dir := r.rulesDir()
	if scope == "user" {
		dir = config.Path("rules")
		if strings.ContainsAny(file, `/\`) {
			http.Error(w, "Invalid file path", http.StatusBadRequest)
			return "", "", false
		}
	}
	fullPath := rulesSafePath(dir, file)
	if fullPath == "" {
		http.Error(w, "Invalid file path", http.StatusBadRequest)
		return "", "", false
	}
	return dir, fullPath, true
}

func ruleDeleteLock(w http.ResponseWriter) (func(), bool) {
	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		http.Error(w, "The rules file is locked by another process, try again", http.StatusServiceUnavailable)
		return nil, false
	}
	return unlock, true
}

func ruleDeleteID(rawID *string) string {
	if rawID == nil {
		return ""
	}
	return rulesIDSanitize().ReplaceAllString(*rawID, "")
}

func (r *Router) ruleDeleteOwnedDenied(w http.ResponseWriter, req *http.Request, ruleID string) bool {
	return ruleID != "" && r.rulesOwnedDenied(w, req, ruleID)
}

func (r *Router) ruleDeleteFinish(w http.ResponseWriter, req *http.Request, ruleID string) {
	if ruleID != "" {
		_ = r.deleteRuleRow(req.Context(), ruleID)
	}

	r.hub.Broadcast("rules-changed", nil)

	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<div class="rules-deleted" data-ok="1"></div>`))
}

func (r *Router) ruleDeleteByID(w http.ResponseWriter, req *http.Request, rawID *string) {
	if rawID != nil {
		if id := rulesIDSanitize().ReplaceAllString(*rawID, ""); allowlistIsRuleID(id) {
			ids, _, err := r.ownedSetOf(req.Context(), id)
			if errors.Is(err, errOwnedSetUnknown) {
				writeError(w, http.StatusBadRequest, allowlistOwnedRevokeText)
				return
			}
			if err != nil {
				writeError(w, http.StatusServiceUnavailable, allowlistUnreadableText)
				return
			}
			r.allowlistRevoke(w, req, ids...)
			return
		}
	}
	http.Error(w, "Bad Request", http.StatusBadRequest)
}

func (r *Router) deleteRuleRow(ctx context.Context, ruleID string) error {
	if sqlDB, ok := r.sqlDB(); ok {
		_, err := sqlDB.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, ruleID)
		return err
	}
	return nil
}

func (r *Router) ruleDeleteFromFile(w http.ResponseWriter, req *http.Request, dir, scope, fullPath, ruleID string) bool {
	if ruleID == "" {
		if err := rulesRemoveFile(dir, fullPath); err != nil {
			http.Error(w, "Failed to delete file", http.StatusInternalServerError)
			return false
		}
		return true
	}
	return r.ruleDeleteBlockFromFile(w, req, dir, scope, fullPath, ruleID)
}

func (r *Router) ruleDeleteBlockFromFile(w http.ResponseWriter, req *http.Request, dir, scope, fullPath, ruleID string) bool {
	content, err := rulesReadFile(dir, fullPath)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return false
	}
	updated := rulesRemoveRuleBlock(string(content), ruleID)
	if updated == string(content) {
		rulesDeleteMissing(w, string(content), ruleID)
		return false
	}
	if err := rulesCheckDelete(fullPath, []string{ruleID}, string(content), updated); err != nil {
		rulesFailEdit(w, err, false, "")
		return false
	}
	if scope == "user" {
		if err := r.deleteRuleRow(req.Context(), ruleID); err != nil {
			http.Error(w, "Failed to delete the rule from the database", http.StatusInternalServerError)
			return false
		}
	}
	trimmed := strings.TrimSpace(rulesCommentLine().ReplaceAllString(updated, ""))
	if trimmed == "" {
		if err := rulesRemoveFile(dir, fullPath); err != nil {
			http.Error(w, "Failed to delete file", http.StatusInternalServerError)
			return false
		}
	} else {
		if err := rulesWriteFile(dir, fullPath, []byte(updated)); err != nil {
			http.Error(w, "Parse error after removal", http.StatusInternalServerError)
			return false
		}
	}
	return true
}

type rulesBulkTarget struct {
	ruleID string
	file   string
}

func rulesParseBulkTargets(raw []map[string]any) ([]rulesBulkTarget, bool) {
	if raw == nil {
		return nil, false
	}
	out := make([]rulesBulkTarget, 0, len(raw))
	for _, entry := range raw {
		idVal, ok := entry["ruleId"].(string)
		if !ok {
			return nil, false
		}
		ruleID := rulesIDSanitize().ReplaceAllString(idVal, "")
		if ruleID == "" {
			return nil, false
		}
		t := rulesBulkTarget{ruleID: ruleID}
		if fv, ok := entry["file"].(string); ok && fv != "" {
			t.file = fv
		}
		out = append(out, t)
	}
	return out, true
}

func rulesResolveRuleFile(dir, ruleID, hint string) string {
	if hint != "" {
		fullPath := rulesSafePath(dir, hint)
		if fullPath == "" {
			return ""
		}
		return rulesRel(dir, fullPath)
	}
	fm := rulesFileMap(dir)
	return fm[ruleID]
}

func (r *Router) handleRulesBulkSetEnabled(w http.ResponseWriter, req *http.Request) {
	var body rulesBulkEnabledBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "missing_enabled")
		return
	}
	targets, ok := rulesParseBulkTargets(body.Targets)
	if !ok || len(targets) == 0 {
		writeError(w, http.StatusBadRequest, "missing_targets")
		return
	}
	enabled := *body.Enabled
	dir := r.rulesDir()

	changed, skipped := 0, 0
	errs := []map[string]any{}
	for _, t := range targets {
		file, bad := r.rulesBulkTargetFile(req.Context(), dir, t)
		if bad != nil {
			skipped++
			errs = append(errs, bad)
			continue
		}
		if err := r.rulesEnableOne(req.Context(), dir, rulesSafePath(dir, file), t.ruleID, enabled); err != nil {
			skipped++
			errs = append(errs, map[string]any{"ruleId": t.ruleID, "error": err.Error()})
			continue
		}
		changed++
	}

	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "changed": changed, "skipped": skipped, "errors": errs,
	})
}

func rulesNormaliseDecision(raw string) string {
	if raw == "deny" {
		return "block"
	}
	return raw
}

func rulesBulkDecisionInput(w http.ResponseWriter, req *http.Request) (string, []rulesBulkTarget, bool) {
	var body rulesBulkDecisionBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return "", nil, false
	}
	if body.Decision == nil {
		writeError(w, http.StatusBadRequest, "missing_decision")
		return "", nil, false
	}
	normalised := rulesNormaliseDecision(*body.Decision)
	if !rulesValidDecision(normalised) {
		writeError(w, http.StatusBadRequest, "bad_decision")
		return "", nil, false
	}
	targets, ok := rulesParseBulkTargets(body.Targets)
	if !ok || len(targets) == 0 {
		writeError(w, http.StatusBadRequest, "missing_targets")
		return "", nil, false
	}
	if rulesAllowNeedsHuman(w, req, normalised) {
		return "", nil, false
	}
	return normalised, targets, true
}

type rulesBulkDecisionTally struct {
	changed, skipped int
	errs, warnings   []map[string]any
}

func (t *rulesBulkDecisionTally) skip(entry map[string]any) {
	t.skipped++
	t.errs = append(t.errs, entry)
}

func (r *Router) rulesBulkApplyDecision(ctx context.Context, dir string, t rulesBulkTarget, decision string, tally *rulesBulkDecisionTally) {
	file, bad := r.rulesBulkTargetFile(ctx, dir, t)
	if bad != nil {
		tally.skip(bad)
		return
	}
	fullPath := filepath.Join(dir, file)
	if why := rulesDecisionRefusal(fullPath, t.ruleID, decision); why != "" {
		tally.skip(map[string]any{"ruleId": t.ruleID, "error": why})
		return
	}
	if err := rulesSetDecisionUnder(dir, fullPath, t.ruleID, decision); err != nil {
		tally.skip(map[string]any{"ruleId": t.ruleID, "error": err.Error()})
		return
	}
	if synced, warning := r.rulesDecisionApply(ctx, dir, file, t.ruleID, decision); !synced {
		tally.warnings = append(tally.warnings, map[string]any{"ruleId": t.ruleID, "warning": warning})
		return
	}
	tally.changed++
}

func (r *Router) handleRulesBulkUpdateDecision(w http.ResponseWriter, req *http.Request) {
	normalised, targets, ok := rulesBulkDecisionInput(w, req)
	if !ok {
		return
	}
	dir := r.rulesDir()

	tally := &rulesBulkDecisionTally{errs: []map[string]any{}, warnings: []map[string]any{}}
	for _, t := range targets {
		r.rulesBulkApplyDecision(req.Context(), dir, t, normalised, tally)
	}

	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "decision": normalised, "changed": tally.changed, "skipped": tally.skipped, "errors": tally.errs,
		"warnings": tally.warnings,
	})
}

func (r *Router) handleRulesBulkDelete(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Targets []map[string]any `json:"targets"`
	}
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json")
		return
	}
	targets, ok := rulesParseBulkTargets(body.Targets)
	if !ok || len(targets) == 0 {
		writeError(w, http.StatusBadRequest, "missing_targets")
		return
	}
	dir := r.rulesDir()

	changed, skipped := 0, 0
	errs := []map[string]any{}

	byFile := map[string][]string{}
	fileOrder := []string{}
	for _, t := range targets {
		file, bad := r.rulesBulkTargetFile(req.Context(), dir, t)
		if bad != nil {
			skipped++
			errs = append(errs, bad)
			continue
		}
		if _, seen := byFile[file]; !seen {
			fileOrder = append(fileOrder, file)
		}
		byFile[file] = append(byFile[file], t.ruleID)
	}

	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		writeError(w, http.StatusServiceUnavailable, "rules_file_locked")
		return
	}
	defer unlock()
	tally := &bulkDeleteTally{skipped: skipped}
	for _, file := range fileOrder {
		r.bulkDeleteFile(req.Context(), dir, file, byFile[file], tally)
	}
	changed, skipped = tally.changed, tally.skipped
	errs = append(errs, tally.errs...)

	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "changed": changed, "skipped": skipped, "errors": errs,
	})
}

type bulkDeleteTally struct {
	changed, skipped int
	errs             []map[string]any
}

func (t *bulkDeleteTally) failAll(ids []string, msg string) {
	for _, id := range ids {
		t.skipped++
		t.errs = append(t.errs, map[string]any{"ruleId": id, "error": msg})
	}
}

func (t *bulkDeleteTally) refuseFile(ids []string, before bulkDeleteTally, reason string) {
	t.changed, t.skipped, t.errs = before.changed, before.skipped, before.errs
	t.failAll(ids, reason)
}

func (t *bulkDeleteTally) failWrite(cut []string, werr error) {
	t.changed -= len(cut)
	t.failAll(cut, "write_failed: "+werr.Error())
}

func (t *bulkDeleteTally) removeBlocks(text string, ids []string) (string, []string) {
	var cut []string
	for _, id := range ids {
		next := rulesRemoveRuleBlock(text, id)
		if next == text {
			t.skipped++
			t.errs = append(t.errs, map[string]any{"ruleId": id, "error": rulesMissingReason(text, id)})
			continue
		}
		t.changed++
		cut = append(cut, id)
		text = next
	}
	return text, cut
}

func (r *Router) bulkDeleteFile(ctx context.Context, dir, file string, ids []string, tally *bulkDeleteTally) {
	fullPath := rulesSafePath(dir, file)
	if fullPath == "" {
		tally.failAll(ids, "bad_file")
		return
	}
	contentBytes, err := rulesReadFile(dir, fullPath)
	if err != nil {
		tally.failAll(ids, "file_not_found")
		return
	}
	before := *tally
	updated, cut := tally.removeBlocks(string(contentBytes), ids)
	if err := rulesCheckDelete(fullPath, ids, string(contentBytes), updated); err != nil {
		tally.refuseFile(ids, before, err.Error())
		return
	}
	trimmed := strings.TrimSpace(rulesCommentLine().ReplaceAllString(updated, ""))
	var werr error
	if trimmed == "" {
		werr = rulesRemoveFile(dir, fullPath)
	} else {
		werr = rulesWriteFile(dir, fullPath, []byte(updated))
	}
	if werr != nil {
		tally.failWrite(cut, werr)
		return
	}
	r.bulkDeleteRows(ctx, updated, fullPath, ids)
}

func (r *Router) bulkDeleteRows(ctx context.Context, content, name string, ids []string) {
	sqlDB, ok := r.sqlDB()
	if !ok {
		return
	}
	for _, id := range ids {
		if rulesUnclosedLoads(content, name, id) {
			continue
		}
		_, _ = sqlDB.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, id)
	}
}

func (r *Router) handleRulesDisableAll(w http.ResponseWriter, req *http.Request) {
	if rulesTamperDenied(w, req, "disable all rules") {
		return
	}
	r.rulesMasterSetEnabled(req.Context(), w, false)
}

func (r *Router) handleRulesEnableAll(w http.ResponseWriter, req *http.Request) {
	r.rulesMasterSetEnabled(req.Context(), w, true)
}

func (r *Router) rulesEnableOne(ctx context.Context, dir, fullPath, ruleID string, enabled bool) error {
	if fullPath == "" {
		return errString("bad_file")
	}
	if err := rulesSetEnabledChecked(dir, fullPath, ruleID, enabled); err != nil {
		return err
	}
	r.rulesDBSetEnabled(ctx, ruleID, enabled)
	return nil
}

func (r *Router) rulesMasterSetEnabled(ctx context.Context, w http.ResponseWriter, target bool) {
	dir := r.rulesDir()
	all := rulesListAllOnDisk(dir)
	changed := 0
	errs := []map[string]any{}
	for _, ru := range all {
		if ru.enabled == target {
			continue
		}
		if err := r.rulesEnableOne(ctx, dir, filepath.Join(dir, ru.file), ru.ruleID, target); err != nil {
			errs = append(errs, map[string]any{"ruleId": ru.ruleID, "file": ru.file, "error": err.Error()})
			continue
		}
		changed++
	}
	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "total": len(all), "changed": changed, "errors": errs,
	})
}

func (r *Router) handleRulesUninstallAll(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	_ = readJSONBody(req, &body)
	if body.Confirm != "UNINSTALL_ALL_RULES" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "confirm_required",
			"hint":  `POST {"confirm":"UNINSTALL_ALL_RULES"} to proceed`,
		})
		return
	}

	dir := r.rulesDir()
	files := rulesScanFiles(dir)
	removed := []string{}
	errs := []map[string]any{}
	for _, file := range files {
		full := filepath.Join(dir, file)
		if err := rulesRemoveFile(dir, full); err != nil {
			errs = append(errs, map[string]any{"file": file, "error": err.Error()})
		} else {
			removed = append(removed, file)
		}
	}

	if sqlDB, ok := r.sqlDB(); ok {
		_, _ = sqlDB.ExecContext(req.Context(), `DELETE FROM rules`)
	}

	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"removedCount": len(removed),
		"removed":      removed,
		"errors":       errs,
	})
}

func (r *Router) handleRulesSyncToDB(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	if r.db == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok":    false,
			"error": "DB upsert failed: database unavailable",
		})
		return
	}

	dir := r.rulesDir()
	if rulesync.TouchesFleetRootResolved(dir) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": rulesDirStoredFleetMsg})
		return
	}
	result, err := rulesync.Reconcile(r.db, rulesSyncScope(dir))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok":    false,
			"error": "DB upsert failed: " + err.Error(),
		})
		return
	}

	r.hub.Broadcast("rules-changed", nil)

	pruned := result.Pruned
	if pruned == nil {
		pruned = []string{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                   true,
		"synced":               result.Upserted,
		"pruned_count":         len(pruned),
		"pruned":               pruned,
		"skipped":              len(result.Rejected),
		"errors":               result.Rejected,
		"warnings":             result.Warnings,
		"last_applied_unix_ms": result.AppliedUnixMs,
		"message": "Applied " + strconv.Itoa(result.Upserted) +
			" rules from files to SQLite." + rulesSyncPrunedMessage(pruned),
	})
}

func rulesSyncScope(dir string) []string {
	if pol := rulesync.PolicyUserRulesDir(); pol != "" && pol != dir {
		return []string{pol, dir}
	}
	return []string{dir}
}

func rulesSyncPrunedMessage(pruned []string) string {
	if len(pruned) == 0 {
		return ""
	}
	sample := pruned
	ellipsis := ""
	if len(sample) > 5 {
		sample = sample[:5]
		ellipsis = "…"
	}
	return " Pruned " + strconv.Itoa(len(pruned)) + " orphan(s): " +
		strings.Join(sample, ", ") + ellipsis + "."
}

func (r *Router) handleRulesForceReload(w http.ResponseWriter, req *http.Request) {
	reply := dialDaemonCmd("reload_rules")
	reloaded, _ := reply["reloaded"].(bool)
	r.hub.Broadcast("rules-changed", nil)
	message := "Rules reloaded — the daemon engine holds the current rules"
	if !reloaded {
		message = "Rules cache invalidated — daemon will reload on next eval"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"daemon_reloaded": reloaded,
		"message":         message,
	})
}

func (r *Router) handleSaveRule(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Filename *string `json:"filename"`
		Content  *string `json:"content"`
	}
	if err := readJSONBody(req, &body); err != nil {
		rulesWriteHTMLError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	if body.Filename == nil || body.Content == nil {
		rulesWriteHTMLError(w, http.StatusBadRequest, "Missing filename or content.")
		return
	}

	filename := rulesSafeFilename(*body.Filename)
	if filename == "" {
		rulesWriteHTMLError(w, http.StatusBadRequest,
			"Invalid filename — must end in .rules and not contain path segments.")
		return
	}

	content := strings.ReplaceAll(*body.Content, `\n`, "\n")
	content = strings.ReplaceAll(content, `\'`, "'")

	payload := content + "\n"
	if errs, _, _ := rulechain.Diagnose(payload, filename); len(errs) > 0 {
		rulesWriteHTMLError(w, http.StatusBadRequest, "Not saved. "+rulesInvalidText(errs))
		return
	}

	dir := r.rulesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		rulesWriteHTMLErrorBody(w, "Write failed: "+err.Error())
		return
	}
	fullPath := filepath.Join(dir, filename)
	if werr := rulesWriteFileLocked(dir, fullPath, []byte(payload)); werr != nil {
		rulesWriteHTMLErrorBody(w, "Write failed: "+werr.Error())
		return
	}
	syncErr := r.rulesSyncSavedFile(req.Context(), fullPath)
	r.hub.Broadcast("rules-changed", nil)

	w.Header().Set("Content-Type", "text/html")
	setRulesNotLoadedHeaders(w, syncErr)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<span class="badge allow" style="font-size:0.82rem">Saved to ` +
		rulesHTMLEscape(fullPath) + `</span>`))
	if syncErr != nil {
		log.Printf("[rules] saved %s but did not load all rules: %v", fullPath, syncErr)
		_, _ = w.Write([]byte(` <span class="badge ask" style="font-size:0.82rem">Not all rules loaded: ` +
			rulesHTMLEscape(syncErr.Error()) + `</span>`))
	}
}

func setRulesNotLoadedHeaders(w http.ResponseWriter, loadErr error) {
	if loadErr == nil {
		return
	}
	w.Header().Set("X-Rules-Loaded", "partial")
	var nl *rulesNotLoadedError
	if errors.As(loadErr, &nl) {
		w.Header().Set("X-Rules-Not-Loaded", strings.Join(nl.ids, ","))
	}
}

func (r *Router) rulesSyncSavedFile(ctx context.Context, fullPath string) error {
	if _, ok := r.sqlDB(); !ok {
		return nil
	}
	rows, err := rulesync.LoadRulesFile(fullPath)
	if err != nil {
		return fmt.Errorf("the file does not parse: %w", err)
	}
	notLoaded, err := rulesInstallFileRows(ctx, r.db, fullPath, rows, true)
	if err != nil {
		return err
	}
	if len(notLoaded) > 0 {
		return &rulesNotLoadedError{ids: notLoaded}
	}
	return nil
}

type rulesNotLoadedError struct{ ids []string }

func (e *rulesNotLoadedError) Error() string {
	return "a fleet rule or a file that loads later owns the id: " + strings.Join(e.ids, ", ")
}

var rulesInstallBeforeWriteHook func()

func rulesInstallFileRows(ctx context.Context, database *db.DB, fullPath string, fileRows []db.Rule, pruneStale bool) (notLoaded []string, err error) {
	sqlDB := database.SQLDB()
	if sqlDB == nil {
		return nil, fmt.Errorf("no database")
	}
	if rulesInstallBeforeWriteHook != nil {
		rulesInstallBeforeWriteHook()
	}
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	existing, err := rulesInstallLockAndList(ctx, tx)
	if err != nil {
		return nil, err
	}
	sel := rulesInstallSelect(existing, fullPath, fileRows)
	plan := rulesync.PlanReconcile(existing, sel.candidates, []string{filepath.Dir(fullPath)},
		rulesync.PlanOptions{NoPrune: true})
	upserts := sel.selectUpserts(plan.Upserts)
	if err := rulesInstallPrune(ctx, tx, existing, sel.keep, fullPath, pruneStale); err != nil {
		return nil, err
	}
	if err := rulesInstallUpsert(ctx, tx, upserts); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return sel.notLoaded, nil
}

func rulesInstallLockAndList(ctx context.Context, tx *sql.Tx) ([]db.Rule, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM rules WHERE 0`); err != nil {
		return nil, fmt.Errorf("lock the rules table: %w", err)
	}
	return db.ListRulesTx(ctx, tx)
}

type rulesInstallPlan struct {
	keep       map[string]bool
	candidates []db.Rule
	want       map[string]bool
	skipped    map[string]bool
	notLoaded  []string
}

func rulesInstallSelect(existing []db.Rule, fullPath string, fileRows []db.Rule) *rulesInstallPlan {
	owner := make(map[string]string, len(existing))
	for _, row := range existing {
		if row.SourceFile != nil {
			owner[row.ID] = *row.SourceFile
		}
	}
	loadDirs := rulesync.LoadDirsWithServeDir(filepath.Dir(fullPath))
	sel := &rulesInstallPlan{
		keep:    make(map[string]bool, len(fileRows)),
		want:    map[string]bool{},
		skipped: map[string]bool{},
	}
	for _, row := range fileRows {
		sel.keep[row.ID] = true
		if rulesync.IsKernelID(row.ID) || rulesync.RejectReason(row) != "" {
			continue
		}
		if src := owner[row.ID]; src != "" && !rulesync.SavedFileWinsIn(src, fullPath, loadDirs) {
			if !sel.skipped[row.ID] {
				sel.notLoaded = append(sel.notLoaded, row.ID)
			}
			sel.skipped[row.ID] = true
			continue
		}
		sel.candidates = append(sel.candidates, row)
		sel.want[row.ID] = true
	}
	return sel
}

func (sel *rulesInstallPlan) selectUpserts(planUpserts []db.Rule) []db.Rule {
	applied := map[string]bool{}
	var upserts []db.Rule
	for _, row := range planUpserts {
		if sel.want[row.ID] {
			upserts = append(upserts, row)
			applied[row.ID] = true
		}
	}
	for _, row := range sel.candidates {
		if !applied[row.ID] && !sel.skipped[row.ID] {
			sel.skipped[row.ID] = true
			sel.notLoaded = append(sel.notLoaded, row.ID)
		}
	}
	return upserts
}

func rulesInstallPrune(ctx context.Context, tx *sql.Tx, existing []db.Rule, keep map[string]bool, fullPath string, pruneStale bool) error {
	if !pruneStale {
		return nil
	}
	for _, row := range existing {
		if row.SourceFile == nil || *row.SourceFile != fullPath || keep[row.ID] || rulesync.IsKernelID(row.ID) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM rules WHERE id = ? AND source_file = ?`, row.ID, fullPath); err != nil {
			return fmt.Errorf("delete %s: %w", row.ID, err)
		}
	}
	return nil
}

func rulesInstallUpsert(ctx context.Context, tx *sql.Tx, upserts []db.Rule) error {
	for _, row := range upserts {
		if err := db.UpsertRuleTx(ctx, tx, row); err != nil {
			return err
		}
	}
	return nil
}

var rulesBlockHeaderRE = lazyRe(`(?m)^rule[ \t]+([a-zA-Z0-9_-]+)[ \t]*\{`)

func (r *Router) handleTestRule(w http.ResponseWriter, req *http.Request) {
	var body map[string]any
	if err := readJSONBody(req, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":          false,
			"error":       "invalid_request",
			"parsed":      false,
			"errors":      []map[string]any{{"message": "Invalid JSON request body"}},
			"rule_count":  0,
			"result":      nil,
			"trace":       []any{},
			"duration_ns": 0,
		})
		return
	}
	if body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":          false,
			"error":       "invalid_request",
			"parsed":      false,
			"errors":      []map[string]any{{"message": "Request must be a JSON object"}},
			"rule_count":  0,
			"result":      nil,
			"trace":       []any{},
			"duration_ns": 0,
		})
		return
	}

	ruleCount := 0
	if text, ok := body["rule"].(string); ok && strings.TrimSpace(text) != "" {
		errs, _, parsed := rulechain.Diagnose(text, "rule.rules")
		if len(errs) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"ok":          false,
				"error":       "invalid_rule",
				"parsed":      false,
				"errors":      rulesync.InvalidRules(errs, nil),
				"rule_count":  0,
				"result":      nil,
				"trace":       []any{},
				"duration_ns": 0,
			})
			return
		}
		ruleCount = len(parsed)
	}

	testRuleMessage := "Testing a rule against a sample tool call (DSL dry-run) is not yet available " +
		"in the Go runtime; use `ssg probe hook --tool=<name> --input='<json>'` from the CLI instead, " +
		"or `ssg lint` to validate rule syntax."
	writeJSON(w, http.StatusNotImplemented, map[string]any{
		"ok":          false,
		"error":       "not_supported_in_this_build",
		"parsed":      ruleCount > 0,
		"errors":      []map[string]any{{"message": testRuleMessage}},
		"rule_count":  ruleCount,
		"result":      nil,
		"trace":       []any{},
		"duration_ns": 0,
	})
}

func (r *Router) rulesReimportFromDir(dir string) (int, []string) {
	errs := []string{}
	if r.db == nil {
		return 0, errs
	}
	if rulesync.TouchesFleetRootResolved(dir) {
		return 0, append(errs, rulesDirStoredFleetMsg)
	}
	res, err := rulesync.Reconcile(r.db, []string{dir})
	errs = append(errs, res.FileErrors...)
	errs = append(errs, res.Rejected...)
	if err != nil {
		errs = append(errs, "reconcile: "+err.Error())
	}
	return res.Upserted, errs
}

func (r *Router) handleRulesResetDB(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	sqlDB, ok := r.sqlDB()
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database unavailable"})
		return
	}
	if rulesync.TouchesFleetRootResolved(r.rulesDir()) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": rulesDirStoredFleetMsg})
		return
	}
	ctx := req.Context()
	cleared := 0
	_ = sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM rules WHERE LOWER(decision) != 'allow'").Scan(&cleared)

	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM rules WHERE LOWER(decision) != 'allow'"); err != nil {
		_ = tx.Rollback()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_, _ = tx.ExecContext(ctx, "DELETE FROM pending_approvals")
	if err := tx.Commit(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	reimported, errs := r.rulesReimportFromDir(r.rulesDir())
	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": cleared, "reimported": reimported, "errors": errs})
}

func rulesDirSame(a, b string) bool {
	if a == b {
		return true
	}
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}

func (r *Router) handleJSONRulesDirGet(w http.ResponseWriter, _ *http.Request) {
	builtin := resolveServerRulesDir()
	dir := r.rulesDir()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"dir":             dir,
		"builtin_default": builtin,
		"is_custom":       !rulesDirSame(dir, builtin),
	})
}

var rulesDirAfterMkdirHook func()

const rulesDirStagingMsg = "path must not be a rule staging dir, inside one, or a parent of one. Install a staged rule from the rule inbox"

const rulesDirStoredFleetMsg = "the rules dir is the fleet rules root, inside it, or a parent of it; set a different rules dir"

const (
	rulesDirMaxPathBytes    = 4096
	rulesDirMaxPathElements = 256
)

func rulesDirFirstMissing(path string) string {
	first := ""
	for cur := filepath.Clean(path); ; cur = filepath.Dir(cur) {
		if _, err := os.Lstat(cur); err == nil {
			return first
		}
		first = cur
		if filepath.Dir(cur) == cur {
			return first
		}
	}
}

func rulesDirRemoveCreated(path, firstMissing string) {
	if firstMissing == "" {
		return
	}
	var chain []string
	for cur := filepath.Clean(path); ; cur = filepath.Dir(cur) {
		chain = append(chain, cur)
		if cur == firstMissing {
			break
		}
		if filepath.Dir(cur) == cur {
			return
		}
	}
	for _, c := range chain {
		if fi, err := os.Lstat(c); err != nil || !fi.IsDir() {
			return
		}
	}
	for _, c := range chain {
		_ = os.Remove(c)
	}
}

func (r *Router) handleJSONRulesDirPost(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	var body struct {
		Path  string `json:"path"`
		Reset bool   `json:"reset"`
	}
	if err := readJSONBody(req, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid JSON"})
		return
	}

	var target string
	if body.Reset {
		target = resolveServerRulesDir()
	} else {
		var ok bool
		target, ok = r.rulesDirPostTarget(w, body.Path)
		if !ok {
			return
		}
	}

	r.store.SetRulesDir(target)
	_, errs := r.rulesReimportFromDir(target)
	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": target, "errors": errs})
}

const rulesDirPostFleetMsg = "path must not be the fleet rules root, inside it, or a parent of it"

func rulesDirPostFail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func (r *Router) rulesDirPostTarget(w http.ResponseWriter, path string) (string, bool) {
	target := strings.TrimSpace(path)
	if !r.rulesDirPostCheck(w, target) {
		return "", false
	}
	return r.rulesDirPostCreate(w, target)
}

func rulesDirPostPathElements(target string) []string {
	return strings.FieldsFunc(target, func(c rune) bool { return c == '/' || c == '\\' })
}

func (r *Router) rulesDirPostCheck(w http.ResponseWriter, target string) bool {
	if target == "" || !filepath.IsAbs(target) {
		rulesDirPostFail(w, http.StatusBadRequest, "path must be an absolute directory")
		return false
	}
	if len(target) > rulesDirMaxPathBytes || len(rulesDirPostPathElements(target)) > rulesDirMaxPathElements {
		rulesDirPostFail(w, http.StatusBadRequest, "path is too long")
		return false
	}
	for _, el := range rulesDirPostPathElements(target) {
		if el == ".." {
			rulesDirPostFail(w, http.StatusBadRequest, "path must not have a .. element")
			return false
		}
	}
	if rulesync.TouchesFleetRootResolved(target) {
		rulesDirPostFail(w, http.StatusBadRequest, rulesDirPostFleetMsg)
		return false
	}
	if r.rulesDirOverlapsStaging(target) {
		rulesDirPostFail(w, http.StatusBadRequest, rulesDirStagingMsg)
		return false
	}
	return true
}

func (r *Router) rulesDirPostCreate(w http.ResponseWriter, target string) (string, bool) {
	firstMissing := rulesDirFirstMissing(target)
	if err := os.MkdirAll(target, 0o755); err != nil {
		rulesDirRemoveCreated(target, firstMissing)
		rulesDirPostFail(w, http.StatusInternalServerError, "could not create directory: "+err.Error())
		return "", false
	}
	if rulesDirAfterMkdirHook != nil {
		rulesDirAfterMkdirHook()
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		rulesDirRemoveCreated(target, firstMissing)
		rulesDirPostFail(w, http.StatusInternalServerError, "could not resolve directory: "+err.Error())
		return "", false
	}
	if rulesync.TouchesFleetRootResolved(resolved) {
		rulesDirRemoveCreated(target, firstMissing)
		rulesDirPostFail(w, http.StatusBadRequest, rulesDirPostFleetMsg)
		return "", false
	}
	if r.rulesDirOverlapsStaging(resolved) {
		rulesDirRemoveCreated(target, firstMissing)
		rulesDirPostFail(w, http.StatusBadRequest, rulesDirStagingMsg)
		return "", false
	}
	return resolved, true
}

func (r *Router) rulesDir() string {
	if d := r.store.RulesDir(); d != "" {
		return d
	}
	return resolveServerRulesDir()
}

func (r *Router) sqlDB() (*sql.DB, bool) {
	if r.db == nil {
		return nil, false
	}
	d := r.db.SQLDB()
	if d == nil {
		return nil, false
	}
	return d, true
}

func (r *Router) rulesReadDB(ctx context.Context) (*sql.DB, bool) {
	if r.db == nil {
		return nil, false
	}
	d := r.db.ReadSQLCtx(ctx)
	if d == nil {
		return nil, false
	}
	return d, true
}

func (r *Router) rulesListDB(ctx context.Context) ([]db.Rule, bool) {
	if r.db == nil {
		return nil, false
	}
	rows, err := r.db.ListRules(ctx)
	if err != nil {
		return nil, false
	}
	return rows, true
}

func (r *Router) rulesFindByID(ctx context.Context, ruleID string) (db.Rule, bool) {
	if rows, ok := r.rulesListDB(ctx); ok {
		for _, row := range rows {
			if row.ID == ruleID {
				return row, true
			}
		}
	}
	return rulesFindByIDInFiles(r.rulesDir(), ruleID)
}

func rulesFindByIDInFiles(dir, ruleID string) (db.Rule, bool) {
	fm := rulesFileMap(dir)
	rel, ok := fm[ruleID]
	if !ok {
		return db.Rule{}, false
	}
	fullPath := filepath.Join(dir, rel)
	content, err := os.ReadFile(fullPath)
	if err != nil {
		return db.Rule{}, false
	}
	for _, o := range rulesScanFileObjects(string(content), fullPath) {
		if o.ID == ruleID {
			return db.Rule{
				ID:         o.ID,
				Priority:   o.Priority,
				Severity:   o.Severity,
				Decision:   o.Decision,
				Target:     o.Target,
				Groups:     "[]",
				Message:    o.Message,
				Enabled:    boolToInt(o.Enabled),
				SourceFile: strPtr(fullPath),
			}, true
		}
	}
	return db.Rule{}, false
}

func (r *Router) rulesDBSetEnabled(ctx context.Context, ruleID string, enabled bool) {
	sqlDB, ok := r.sqlDB()
	if !ok {
		return
	}
	_, _ = sqlDB.ExecContext(ctx, `UPDATE rules SET enabled = ? WHERE id = ?`,
		boolToInt(enabled), ruleID)
}

func (r *Router) rulesDBSetDecisionRows(ctx context.Context, ruleID, decision string) (int64, error) {
	sqlDB, ok := r.sqlDB()
	if !ok {
		return 0, errString("no database handle on this server instance")
	}
	res, err := sqlDB.ExecContext(ctx, `UPDATE rules SET decision = ? WHERE id = ?`,
		decision, ruleID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

func rulesReadIDFile(req *http.Request) (ruleID, file string, ok bool) {
	ct := req.Header.Get("Content-Type")
	if strings.Contains(ct, "application/x-www-form-urlencoded") {
		if err := req.ParseForm(); err != nil {
			return "", "", false
		}
		return req.FormValue("ruleId"), req.FormValue("file"), true
	}
	var body struct {
		RuleID string `json:"ruleId"`
		File   string `json:"file"`
	}
	if err := readJSONBody(req, &body); err != nil {
		return "", "", false
	}
	if body.RuleID == "" || body.File == "" {
		return "", "", false
	}
	return body.RuleID, body.File, true
}

func rulesReadIDFileDecision(req *http.Request) (ruleID, file, decision string, ok bool) {
	ct := req.Header.Get("Content-Type")
	if strings.Contains(ct, "application/x-www-form-urlencoded") {
		if err := req.ParseForm(); err != nil {
			return "", "", "", false
		}
		return req.FormValue("ruleId"), req.FormValue("file"), req.FormValue("decision"), true
	}
	var body struct {
		RuleID   string `json:"ruleId"`
		File     string `json:"file"`
		Decision string `json:"decision"`
	}
	if err := readJSONBody(req, &body); err != nil {
		return "", "", "", false
	}
	if body.RuleID == "" || body.File == "" || body.Decision == "" {
		return "", "", "", false
	}
	return body.RuleID, body.File, body.Decision, true
}

func rulesSafePath(dir, file string) string {
	full, _ := rulesSafePathErr(dir, file)
	return full
}

var errRulesBadPath = errors.New("invalid rules file path")

func rulesSafePathErr(dir, file string) (string, error) {
	if file == "" {
		return "", errRulesBadPath
	}
	if strings.Contains(file, "..") || strings.Contains(file, `\`) || strings.Contains(file, "\x00") {
		return "", errRulesBadPath
	}
	normalized := strings.TrimLeft(file, "/")
	normalized = rulesCollapseSlash(normalized)
	if !strings.HasSuffix(normalized, ".rules") {
		return "", errRulesBadPath
	}
	root := rulesResolveRoot(dir)
	full := rulesResolveRoot(filepath.Join(root, normalized))
	if full != root && !strings.HasPrefix(full, root+string(filepath.Separator)) {
		return "", errRulesBadPath
	}
	rel := filepath.ToSlash(strings.TrimPrefix(full, root+string(filepath.Separator)))
	if err := rulesCheckNoLink(root, rel); err != nil {
		return "", err
	}
	return full, nil
}

func rulesCheckNoLink(root, rel string) error {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	fi, err := safeStatUnderRoot(resolved, rel)
	switch {
	case err == nil:
		if safeIsLink(fi.Mode()) {
			return errSafeSymlink
		}
		return nil
	case errors.Is(err, errSafeSymlink):
		return errSafeSymlink
	case os.IsNotExist(err), errors.Is(err, syscall.ENOTDIR):
		return nil
	}
	return err
}

var rulesMultiSlash = lazyRe(`/{2,}`)

func rulesCollapseSlash(s string) string { return rulesMultiSlash().ReplaceAllString(s, "/") }

func rulesSafeFilename(filename string) string {
	if filename == "" {
		return ""
	}
	if strings.Contains(filename, "..") || strings.Contains(filename, `\`) ||
		strings.Contains(filename, "\x00") || strings.Contains(filename, "/") {
		return ""
	}
	cleaned := rulesFilenameSanitize().ReplaceAllString(filename, "-")
	if !strings.HasSuffix(cleaned, ".rules") {
		return ""
	}
	if strings.HasPrefix(cleaned, ".") || strings.HasPrefix(cleaned, "-") {
		return ""
	}
	return cleaned
}

var rulesFilenameSanitize = lazyRe(`[^a-zA-Z0-9._-]`)

func rulesResolveRoot(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}

func rulesRel(dir, fullPath string) string {
	root := rulesResolveRoot(dir)
	if rel, err := filepath.Rel(root, fullPath); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(strings.TrimPrefix(fullPath, root+string(filepath.Separator)))
}

func rulesRelSourceFile(dir string, sourceFile *string) string {
	if sourceFile == nil || *sourceFile == "" {
		return ""
	}
	root := rulesResolveRoot(dir)
	abs := rulesResolveRoot(*sourceFile)
	if abs == root || strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return rulesRel(dir, abs)
	}
	return ""
}

func rulesScanFiles(dir string) []string {
	var files []string
	root := rulesResolveRoot(dir)
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".rules") {
			files = append(files, rulesRel(dir, path))
		}
		return nil
	})
	sort.Strings(files)
	if files == nil {
		files = []string{}
	}
	return files
}

type rulesOnDiskRule struct {
	file     string
	ruleID   string
	decision string
	target   string
	message  string
	priority int
	enabled  bool
	owned    bool
}

func rulesListAllOnDiskUncached(dir string) []rulesOnDiskRule {
	out := []rulesOnDiskRule{}
	for _, file := range rulesScanFiles(dir) {
		content, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			continue
		}
		for _, ru := range rulesScanRules(string(content)) {
			ru.file = file
			out = append(out, ru)
		}
	}
	return out
}

func rulesScanRichOnDisk(dir string) []rulesOnDiskRule { return rulesListAllOnDisk(dir) }

func rulesScanRules(content string) []rulesOnDiskRule {
	var out []rulesOnDiskRule
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	var cur *rulesOnDiskRule
	exceptionDepth := 0
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if cur == nil {
			if m := rulesRuleOpenName().FindStringSubmatch(t); m != nil {
				cur = &rulesOnDiskRule{ruleID: m[1], enabled: true, priority: rulesScanDefaultPriority}
			}
			continue
		}
		if strings.HasPrefix(t, "EXCEPTION") && strings.HasSuffix(t, "{") {
			exceptionDepth++
			continue
		}
		if t == "}" && exceptionDepth > 0 {
			exceptionDepth--
			continue
		}
		if t == "}" {
			out = append(out, *cur)
			cur = nil
			continue
		}
		rulesScanBlockLine(cur, t)
	}
	return out
}

func rulesScanBlockLine(cur *rulesOnDiskRule, t string) {
	if strings.HasPrefix(t, "enabled") {
		cur.enabled = !strings.Contains(t, "false")
	}
	if allowrule.BlockUsesOwnedOperator(t) {
		cur.owned = true
	}
	if m := rulesDecisionLine().FindStringSubmatch(t); m != nil {
		cur.decision = rulesDSLToDecision(m[2])
		cur.target = m[3]
	}
	if m := rulesMessageLine().FindStringSubmatch(t); m != nil {
		cur.message = m[1]
	}
	if m := rulesPriorityLine().FindStringSubmatch(t); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			cur.priority = n
		}
	}
}

func rulesScanFileObjects(content, fullPath string) []rulesObject {
	scanned := rulesScanRules(content)
	out := make([]rulesObject, 0, len(scanned))
	for _, sr := range scanned {
		dec := sr.decision
		if dec == "" {
			dec = "log"
		}
		tgt := sr.target
		if tgt == "" {
			tgt = "any"
		}
		cat := rulesEffectiveCategory(rulesCategorizable{
			id:         sr.ruleID,
			target:     tgt,
			decision:   dec,
			category:   nil,
			sourceFile: fullPath,
		}, fullPath)
		out = append(out, rulesObject{
			ID:               sr.ruleID,
			Priority:         sr.priority,
			Severity:         "warning",
			Decision:         dec,
			Target:           tgt,
			Groups:           json.RawMessage("[]"),
			Message:          sr.message,
			Enabled:          sr.enabled,
			SourceFile:       strPtr(fullPath),
			ExceptionsJSON:   nil,
			Tags:             nil,
			Category:         cat,
			CategoryInferred: true,
		})
	}
	return out
}

func rulesScanRuleEnabled(content, ruleID string) (enabled, found bool) {
	for _, ru := range rulesScanRules(content) {
		if ru.ruleID == ruleID {
			return ru.enabled, true
		}
	}
	return false, false
}

func rulesFileMapUncached(dir string) map[string]string {
	m := map[string]string{}
	root := rulesResolveRoot(dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return m
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			continue
		}
		for _, ru := range rulesScanRules(string(content)) {
			m[ru.ruleID] = e.Name()
		}
	}
	return m
}

func rulesSetEnabledInFile(fullPath, ruleID string, enabled bool) bool {
	return rulesSetEnabledUnder(filepath.Dir(fullPath), fullPath, ruleID, enabled)
}

func rulesSetEnabledUnder(dir, fullPath, ruleID string, enabled bool) bool {
	return rulesSetEnabledChecked(dir, fullPath, ruleID, enabled) == nil
}

func rulesSetEnabledChecked(dir, fullPath, ruleID string, enabled bool) error {
	safeID := rulesIDSanitize().ReplaceAllString(ruleID, "")
	if safeID == "" {
		return errString("bad rule id")
	}
	unlock, lockErr := allowrule.LockFiles()
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	raw, err := rulesReadFile(dir, fullPath)
	if err != nil {
		return err
	}
	content := string(raw)
	updated, ok := rulesEnabledText(content, safeID, enabled)
	if !ok {
		return rulesNotFoundError(content, safeID, `Rule "`+safeID+`" not found in `+fullPath)
	}
	want := func(pr rules.ParsedRule) bool { return pr.Enabled == enabled }
	if err := allowrule.CheckRuleEdit(fullPath, safeID, content, updated, want, "enabled "+strconv.FormatBool(enabled)); err != nil {
		return err
	}
	return rulesWriteFile(dir, fullPath, []byte(updated))
}

func rulesEnabledText(content, safeID string, enabled bool) (string, bool) {
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := rulesSplitLines(content)
	blockStart, blockEnd, enabledLine := rulesFindRuleBlock(lines, safeID)
	if blockStart == -1 || blockEnd == -1 {
		return "", false
	}
	enabledStr := "  enabled false"
	if enabled {
		enabledStr = "  enabled true"
	}
	if enabledLine != -1 {
		lines[enabledLine] = enabledStr
		return strings.Join(lines, eol), true
	}
	newLines := make([]string, 0, len(lines)+1)
	newLines = append(newLines, lines[:blockStart+1]...)
	newLines = append(newLines, enabledStr)
	newLines = append(newLines, lines[blockStart+1:]...)
	return strings.Join(newLines, eol), true
}

func rulesCloseTargetRule(ruleBuffer []string, closing, ruleName, dslKeyword, messageLine string, hasPrompt bool) []string {
	if dslKeyword == "ASK" && !hasPrompt {
		promptText := custEscapeValue(`Rule "` + ruleName + `" requires approval. Allow this action?`)
		if messageLine != "" {
			promptText = strings.TrimSuffix(messageLine, ".") + ". Allow this action?"
		}
		ruleBuffer = append(ruleBuffer, `  PROMPT "`+promptText+`"`)
	}
	return append(ruleBuffer, closing)
}

func rulesFindRuleBlock(lines []string, safeID string) (blockStart, blockEnd, enabledLine int) {
	enabledLine = -1
	blockStart = rulesFindRuleStart(lines, safeID)
	if blockStart < 0 {
		return -1, -1, -1
	}
	end, closed := rules.RuleBlockEnd(lines, blockStart)
	if !closed {
		return blockStart, -1, -1
	}
	for i := blockStart + 1; i < end; i++ {
		if rulesEnabledLine().MatchString(strings.TrimSpace(lines[i])) {
			enabledLine = i
		}
	}
	return blockStart, end, enabledLine
}

func rulesFindRuleStart(lines []string, ruleID string) int {
	openRe := regexp.MustCompile(`^rule\s+` + regexp.QuoteMeta(ruleID) + `\s*\{\s*$`)
	for i, l := range lines {
		if openRe.MatchString(strings.TrimSpace(l)) {
			return i
		}
	}
	return -1
}

func rulesWriteFileLocked(dir, path string, data []byte) error {
	unlock, err := allowrule.LockFiles()
	if err != nil {
		return err
	}
	defer unlock()
	return rulesWriteFile(dir, path, data)
}

func rulesSetDecisionInFile(fullPath, ruleName, newDecision string) error {
	return rulesSetDecisionUnder(filepath.Dir(fullPath), fullPath, ruleName, newDecision)
}

func rulesSetDecisionUnder(dir, fullPath, ruleName, newDecision string) error {
	dslKeyword, ok := rulesDecisionToDSL[newDecision]
	if !ok {
		return errString("Unknown decision: " + newDecision)
	}
	unlock, lockErr := allowrule.LockFilesTimeout(allowrule.LockWait)
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	raw, err := rulesReadFile(dir, fullPath)
	if err != nil {
		return err
	}
	content := string(raw)
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	result, foundDecision := rulesRewriteDecision(rulesSplitLines(content), ruleName, dslKeyword)
	if !foundDecision {
		return rulesNotFoundError(content, ruleName, `Rule "`+ruleName+`" not found or has no decision line in `+fullPath)
	}
	updated := strings.Join(result, eol)
	want := func(pr rules.ParsedRule) bool {
		return len(pr.Branches) > 0 || pr.Decision == rulesDSLToDecision(dslKeyword)
	}
	if err := allowrule.CheckRuleEdit(fullPath, ruleName, content, updated, want, "decision "+newDecision); err != nil {
		return err
	}
	return rulesWriteFile(dir, fullPath, []byte(updated))
}

func rulesRewriteDecision(lines []string, ruleName, dslKeyword string) ([]string, bool) {
	result := make([]string, 0, len(lines)+1)
	found := false
	openRe := regexp.MustCompile(`^rule\s+([a-zA-Z0-9_-]+)\s*\{$`)
	for i := 0; i < len(lines); i++ {
		m := openRe.FindStringSubmatch(strings.TrimSpace(lines[i]))
		if m == nil || m[1] != ruleName {
			result = append(result, lines[i])
			continue
		}
		end, closed := rules.RuleBlockEnd(lines, i)
		if !closed {
			result = append(result, lines[i:end+1]...)
			found = false
			i = end
			continue
		}
		var block []string
		block, found = rulesRewriteBlock(lines[i:end+1], ruleName, dslKeyword)
		result = append(result, block...)
		i = end
	}
	return result, found
}

func rulesRewriteBlock(block []string, ruleName, dslKeyword string) ([]string, bool) {
	out := make([]string, 0, len(block)+1)
	out = append(out, block[0])
	found, hasPrompt, messageLine := false, false, ""
	for _, line := range block[1 : len(block)-1] {
		t := strings.TrimSpace(line)
		if rulesPromptLine().MatchString(t) {
			hasPrompt = true
		}
		if m := rulesMessageLine().FindStringSubmatch(t); m != nil {
			messageLine = m[1]
		}
		if m := rulesDecisionLine().FindStringSubmatch(line); m != nil && !found {
			found = true
			line = m[1] + dslKeyword + " " + m[3]
		}
		out = append(out, line)
	}
	closing := block[len(block)-1]
	return rulesCloseTargetRule(out, closing, ruleName, dslKeyword, messageLine, hasPrompt), found
}

func rulesRemoveRuleBlock(source, ruleID string) string {
	lines := strings.Split(source, "\n")
	startLine := rulesFindRuleStart(lines, ruleID)
	if startLine < 0 {
		return source
	}
	endLine, closed := rules.RuleBlockEnd(lines, startLine)
	if !closed {
		return source
	}

	realStart := startLine
	header := rules.HeaderLine(lines)
	for realStart > 0 && realStart-1 != header && strings.HasPrefix(strings.TrimSpace(lines[realStart-1]), "#") {
		realStart--
	}

	kept := make([]string, 0, len(lines))
	kept = append(kept, lines[:realStart]...)
	kept = append(kept, lines[endLine+1:]...)
	result := strings.Join(kept, "\n")
	result = rulesMultiBlank().ReplaceAllString(result, "\n\n")
	result = strings.TrimRight(result, " \t\r\n")
	return result + "\n"
}

var rulesMultiBlank = lazyRe(`\n{3,}`)

func rulesSplitLines(content string) []string {
	return strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
}

func rulesDSLToDecision(keyword string) string {
	switch keyword {
	case "DENY":
		return "block"
	case "ALLOW":
		return "allow"
	case "LOG":
		return "log"
	case "SHADOW":
		return "shadow"
	case "ASK":
		return "ask"
	case "FORCE":
		return "force"
	}
	return strings.ToLower(keyword)
}

func rulesDashboardConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return filepath.Join(rulesSigmashakeHome(), "config.toml")
	}
	abs, err := filepath.Abs(filepath.Join(".sigmashake", "config.toml"))
	if err != nil {
		return filepath.Join(".sigmashake", "config.toml")
	}
	return abs
}

func rulesSigmashakeHome() string {
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		return filepath.Join(d, ".sigmashake")
	}
	if d := os.Getenv("HOME"); d != "" {
		return filepath.Join(d, ".sigmashake")
	}
	if d := os.Getenv("USERPROFILE"); d != "" {
		return filepath.Join(d, ".sigmashake")
	}
	d, _ := os.UserHomeDir()
	return filepath.Join(d, ".sigmashake")
}

func rulesReadWriteEnforcement() bool {
	switch os.Getenv("SSG_RULE_WRITE_ENFORCEMENT") {
	case "0":
		return false
	case "1":
		return true
	}
	enforced := true
	f, err := os.Open(rulesDashboardConfigPath())
	if err != nil {
		return enforced
	}
	defer func() { _ = f.Close() }()

	return rulesScanWriteEnforcement(rulesReadAllLines(f), enforced)
}

func rulesScanWriteEnforcement(lines []string, enforced bool) bool {
	inHook := false
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inHook = line == "[hook]"
			continue
		}
		if !inHook {
			continue
		}
		if key, val, ok := rulesWriteEnforcementKeyValue(line); ok && key == "rule_write_enforcement" {
			enforced = val != "false"
		}
	}
	return enforced
}

func rulesWriteEnforcementKeyValue(line string) (key, val string, ok bool) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:eq])
	val = line[eq+1:]
	if i := strings.IndexByte(val, '#'); i >= 0 {
		val = val[:i]
	}
	return key, strings.TrimSpace(val), true
}

func rulesWriteWriteEnforcement(enforced bool) error {
	configPath := rulesDashboardConfigPath()
	newLine := "rule_write_enforcement = " + rulesBoolStr(enforced)

	existingBytes, err := os.ReadFile(configPath)
	if err != nil {
		if mkErr := os.MkdirAll(filepath.Dir(configPath), 0o755); mkErr != nil {
			return mkErr
		}
		return os.WriteFile(configPath, []byte("[hook]\n"+newLine+"\n"), 0o644)
	}
	existing := string(existingBytes)
	lines := strings.Split(existing, "\n")

	hookStart, hookEnd := rulesWriteEnforcementHookRange(lines)

	if hookStart == -1 {
		base := strings.TrimRight(existing, " \t\r\n")
		block := "[hook]\n" + newLine + "\n"
		out := block
		if base != "" {
			out = base + "\n\n" + block
		}
		return os.WriteFile(configPath, []byte(out), 0o644)
	}

	lines = rulesWriteEnforcementUpsertLine(lines, hookStart, hookEnd, newLine)
	return os.WriteFile(configPath, []byte(strings.Join(lines, "\n")), 0o644)
}

func rulesWriteEnforcementHookRange(lines []string) (hookStart, hookEnd int) {
	hookStart, hookEnd = -1, len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "[hook]" {
			hookStart = i
		} else if hookStart != -1 && i > hookStart && strings.HasPrefix(t, "[") {
			hookEnd = i
			break
		}
	}
	return hookStart, hookEnd
}

func rulesWriteEnforcementUpsertLine(lines []string, hookStart, hookEnd int, newLine string) []string {
	for i := hookStart + 1; i < hookEnd; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "rule_write_enforcement") {
			lines[i] = newLine
			return lines
		}
	}
	newLines := make([]string, 0, len(lines)+1)
	newLines = append(newLines, lines[:hookStart+1]...)
	newLines = append(newLines, newLine)
	newLines = append(newLines, lines[hookStart+1:]...)
	return newLines
}

func rulesReadAllLines(f *os.File) []string {
	b, err := readFileAll(f)
	if err != nil {
		return nil
	}
	return strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
}

var rulesFieldPhrase = map[string]string{
	"command": "the shell command",
	"path":    "the file path",
	"content": "the file contents",
	"tool":    "the tool name",
}

var rulesOpPhrase = map[string]string{
	"CONTAINS":      "contains",
	"GLOB":          "matches the pattern",
	"REGEX":         "matches the regex",
	"STARTS_WITH":   "starts with",
	"ENDS_WITH":     "ends with",
	"EQUALS":        "equals",
	"WORD":          "contains the word",
	"LINE_CONTAINS": "has a line containing",
	"LINE_REGEX":    "has a line matching the regex",
}

func rulesFieldPhraseFor(field string) string {
	if p, ok := rulesFieldPhrase[field]; ok {
		return p
	}
	if strings.HasPrefix(field, "input.") {
		return "the `" + strings.TrimPrefix(field, "input.") + "` argument"
	}
	return "`" + field + "`"
}

func rulesConditionsFromGroups(groups string) []string {
	out := []string{}
	if strings.TrimSpace(groups) == "" {
		return out
	}
	var parsed []struct {
		Conditions []struct {
			Field    string `json:"field"`
			Operator string `json:"operator"`
			Value    string `json:"value"`
			Negate   bool   `json:"negate"`
		} `json:"conditions"`
	}
	if err := json.Unmarshal([]byte(groups), &parsed); err != nil {
		return out
	}
	for _, g := range parsed {
		parts := make([]string, 0, len(g.Conditions))
		for _, c := range g.Conditions {
			neg := ""
			if c.Negate {
				neg = "does NOT "
			}
			op := rulesOpPhrase[c.Operator]
			if op == "" {
				op = c.Operator
			}
			parts = append(parts, rulesFieldPhraseFor(c.Field)+" "+neg+op+` "`+c.Value+`"`)
		}
		if len(parts) > 0 {
			out = append(out, strings.Join(parts, " AND "))
		}
	}
	return out
}

func rulesMinimalRuleObject(ruleID string, enabled bool, file string) map[string]any {
	return map[string]any{
		"id":          ruleID,
		"enabled":     enabled,
		"source_file": file,
	}
}

func rulesToggleFragment(ruleID string, enabled bool, file string) string {
	state := "disabled"
	if enabled {
		state = "enabled"
	}
	return `<div class="rule-row" data-rule-id="` + rulesHTMLEscape(ruleID) +
		`" data-file="` + rulesHTMLEscape(file) + `" data-enabled="` +
		rulesBoolStr(enabled) + `">` + rulesHTMLEscape(ruleID) + ` ` + state + `</div>`
}

func rulesWriteHTMLError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`<span style="color:#ef4444">` + rulesHTMLEscape(msg) + `</span>`))
}

func rulesWriteHTMLErrorBody(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<span style="color:#ef4444">` + rulesHTMLEscape(msg) + `</span>`))
}

func rulesHTMLEscape(s string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#39;",
	).Replace(s)
}

func rulesRoundMs(ns sql.NullFloat64) float64 {
	if !ns.Valid || ns.Float64 == 0 {
		return 0
	}
	return math.Round((ns.Float64/1e6)*100) / 100
}

func rulesStartOfDay() int64 {
	now := time.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return midnight.Unix()
}

func rulesNullStr(v sql.NullString) any {
	if v.Valid {
		return v.String
	}
	return nil
}

func rulesNullInt(v sql.NullInt64) any {
	if v.Valid {
		return v.Int64
	}
	return nil
}

func rulesRawJSONOrArray(s string) json.RawMessage {
	if json.Valid([]byte(s)) && strings.TrimSpace(s) != "" {
		return json.RawMessage(s)
	}
	return json.RawMessage("[]")
}

func rulesRawJSONOrNull(s *string) json.RawMessage {
	if s == nil || strings.TrimSpace(*s) == "" {
		return json.RawMessage("null")
	}
	if json.Valid([]byte(*s)) {
		return json.RawMessage(*s)
	}
	return json.RawMessage("null")
}

func strPtr(s string) *string { return &s }

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func rulesBoolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

type errString string

func (e errString) Error() string { return string(e) }

func readFileAll(f *os.File) ([]byte, error) {
	return os.ReadFile(f.Name())
}
