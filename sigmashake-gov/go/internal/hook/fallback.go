package hook

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentbudget"
	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	gmode "github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var fallbackStreamLive = func() bool {
	return wire.StreamLive(filepath.Join(config.Dir(), wire.StreamLiveFile))
}

func fallbackAgentContext(req *wire.Request) wire.AgentContext {
	c := req.Context()
	c.StreamLive = fallbackStreamLive()
	return c
}

func evalLocalFallback(req *wire.Request, opts EvalOptions) (*wire.EvalResult, bool) {
	res, ok, _ := evalLocalFallbackAudited(req, opts)
	return res, ok
}

func evalLocalFallbackAudited(req *wire.Request, opts EvalOptions) (*wire.EvalResult, bool, bool) {
	start := time.Now()
	ctx, cancel := fallbackContext(opts.evalStart)
	defer cancel()

	database, ruleSourceComplete := fallbackOpenDB(ctx, opts)
	var loadedRules []db.Rule
	if database != nil {
		defer releaseBounded(ctx, database)
		loadedRules, ruleSourceComplete = fallbackListRules(ctx, database, opts, ruleSourceComplete)
	}
	loadedRules, ruleSourceComplete = fallbackSelectRules(opts, loadedRules, ruleSourceComplete)
	loadedRules, ruleSourceComplete = fallbackApplyKernelFloor(loadedRules, ruleSourceComplete, opts)
	if opts.RequireCompleteGovernance && fallbackOptionalSourcesConfigured() {
		ruleSourceComplete = false
	}

	input := req.Input
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}

	mode := gmode.Effective()
	res, rulesReady := fallbackDecide(req, opts, input, mode, loadedRules, ruleSourceComplete)
	res.DegradedKnown = true
	if opts.RequireCompleteGovernance && !rulesReady {
		res.Degraded = true
		res.DegradedReason = wire.ReasonSourceIncomplete
	}
	gmode.Apply(res, mode)
	res.DurationNs = time.Since(start).Nanoseconds()

	res = applyInvisibleCharAsk(opts, req, res)
	audited := false
	if !opts.LocalFinalAuditOwner {
		audited = fallbackRecordAudit(ctx, database, req, input, res)
	}
	return res, true, audited
}

func fallbackRecordAudit(ctx context.Context, database *db.DB, req *wire.Request, input json.RawMessage, res *wire.EvalResult) bool {
	if database == nil {
		return spoolLocalAudit(fallbackRandomUUID(), req, input, res)
	}
	return fallbackWriteAudit(ctx, database, req, input, res)
}

func fallbackOpenDB(ctx context.Context, opts EvalOptions) (database *db.DB, ruleSourceComplete bool) {
	d, err := openBounded(ctx, config.DBPath())
	if err != nil {
		logv(opts, "local fallback db open: %v", err)
		return nil, false
	}
	return d, true
}

func fallbackListRules(ctx context.Context, database *db.DB, opts EvalOptions, complete bool) ([]db.Rule, bool) {
	type listed struct {
		rs  []db.Rule
		err error
	}
	got, done := fallbackStep(ctx, func() listed {
		rs, err := database.ListRules(ctx)
		return listed{rs, err}
	})
	rs, listErr := got.rs, got.err
	if !done {
		listErr = ctx.Err()
	}
	if listErr != nil {
		logv(opts, "local fallback db list rules: %v", listErr)
		return nil, false
	}
	return fallbackDropNonGatingRules(rs), complete
}

func fallbackSelectRules(opts EvalOptions, loadedRules []db.Rule, ruleSourceComplete bool) ([]db.Rule, bool) {
	if opts.RequireCompleteGovernance {
		fileRules, filesComplete := fallbackRulesFromFilesWithState(opts.Verbose)
		ruleSourceComplete = ruleSourceComplete && filesComplete
		loadedRules = fallbackMergeFilePrecedence(loadedRules, fileRules)
	} else if len(loadedRules) == 0 {
		var filesComplete bool
		loadedRules, filesComplete = fallbackRulesFromFilesWithState(opts.Verbose)
		ruleSourceComplete = ruleSourceComplete && filesComplete
	}
	return loadedRules, ruleSourceComplete
}

func fallbackApplyKernelFloor(loaded []db.Rule, ruleSourceComplete bool, opts EvalOptions) ([]db.Rule, bool) {
	hadRules := fallbackCountEnabled(loaded) > 0
	floored, err := rulesync.WithKernelFloorKeepEnforcing(loaded)
	if err != nil {
		logv(opts, "local fallback kernel floor: %v", err)
		return loaded, false
	}
	return floored, ruleSourceComplete && hadRules
}

func fallbackOptionalSourcesConfigured() bool {
	globalStoreEnabled, globalConfigComplete := config.GlobalStoreStatus()
	fleetConfigured, fleetDiscoveryComplete := fallbackFleetStatus()
	return !globalConfigComplete || globalStoreEnabled || !fleetDiscoveryComplete || fleetConfigured
}

func fallbackDecide(req *wire.Request, opts EvalOptions, input json.RawMessage, mode string, loadedRules []db.Rule, ruleSourceComplete bool) (res *wire.EvalResult, rulesReady bool) {
	if deny, reason := agentbudget.CheckWrite(req.Tool, input); deny {
		res = &wire.EvalResult{
			Decision:   wire.Block,
			RuleID:     wire.RuleIDGuardAgentBudget,
			Reason:     reason,
			SourceFile: "agent-budget (native guard)",
		}
	}
	if res == nil && mode != gmode.Off {
		res, rulesReady = fallbackEvaluateRulesWithSourceState(loadedRules, req, input, opts.Verbose, ruleSourceComplete)
	}
	if res == nil {
		res = &wire.EvalResult{Decision: wire.Allow}
	}
	return res, rulesReady
}

func fallbackDropNonGatingRules(rows []db.Rule) []db.Rule {
	out := make([]db.Rule, 0, len(rows))
	for _, r := range rows {
		if !fallbackRuleHasConditions(r.Groups) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func fallbackRuleHasConditions(groupsJSON string) bool {
	trimmed := strings.TrimSpace(groupsJSON)
	if trimmed == "" || trimmed == "[]" {
		return false
	}
	var groups []struct {
		Conditions []json.RawMessage `json:"conditions"`
	}
	if err := json.Unmarshal([]byte(trimmed), &groups); err != nil {
		return true
	}
	for _, g := range groups {
		if len(g.Conditions) > 0 {
			return true
		}
	}
	return false
}

func fallbackMergeFilePrecedence(dbRules, fileRules []db.Rule) []db.Rule {
	fileIDs := make(map[string]struct{}, len(fileRules))
	for _, rule := range fileRules {
		fileIDs[rule.ID] = struct{}{}
	}
	waivers := fallbackDBWaivers(dbRules)
	merged := make([]db.Rule, 0, len(fileRules)+len(dbRules))
	for _, rule := range fileRules {
		merged = append(merged, fallbackInheritWaiver(rule, waivers))
	}
	for _, rule := range dbRules {
		if _, shadowed := fileIDs[rule.ID]; !shadowed {
			merged = append(merged, rule)
		}
	}
	return merged
}

func fallbackDBWaivers(dbRules []db.Rule) map[string]*string {
	waivers := make(map[string]*string, len(dbRules))
	for _, rule := range dbRules {
		if rule.ExceptionsJSON != nil && strings.TrimSpace(*rule.ExceptionsJSON) != "" {
			waivers[rule.ID] = rule.ExceptionsJSON
		}
	}
	return waivers
}

func fallbackInheritWaiver(rule db.Rule, waivers map[string]*string) db.Rule {
	if rule.ExceptionsJSON == nil || strings.TrimSpace(*rule.ExceptionsJSON) == "" {
		if w, ok := waivers[rule.ID]; ok {
			rule.ExceptionsJSON = w
		}
	}
	return rule
}

func fallbackEvaluateRules(ruleset []db.Rule, req *wire.Request, input json.RawMessage, verbose bool) *wire.EvalResult {
	res, _ := fallbackEvaluateRulesWithState(ruleset, req, input, verbose)
	return res
}

func fallbackEvaluateRulesWithState(ruleset []db.Rule, req *wire.Request, input json.RawMessage, verbose bool) (*wire.EvalResult, bool) {
	return fallbackEvaluateRulesWithSourceState(ruleset, req, input, verbose, true)
}

func fallbackEvaluateRulesWithSourceState(ruleset []db.Rule, req *wire.Request, input json.RawMessage, verbose bool, sourceComplete bool) (*wire.EvalResult, bool) {
	ruleset = guardrails.ApplyToRules(ruleset)
	enabledCount := fallbackCountEnabled(ruleset)
	if enabledCount == 0 {
		return nil, false
	}
	_, _, ruleMeta, _, serErr := serialize.BuildWire(ruleset)
	if serErr != nil {
		ruleMeta = make([]engine.RuleMeta, len(ruleset))
	}
	eng := goengine.NewConfigured()
	report, loadErr := eng.LoadRulesWithReport(ruleset, ruleMeta, serErr == nil)
	if loadErr != nil {
		logv(EvalOptions{Verbose: verbose}, "local fallback load rules: %v", loadErr)
		return nil, false
	}
	rulesReady := fallbackRulesReady(sourceComplete, report, enabledCount)
	resp := eng.Evaluate(goengine.EvalRequest{
		Tool:                 req.Tool,
		Input:                wire.InjectAgentContext(input, fallbackAgentContext(req)),
		PID:                  req.PID,
		RuleWriteEnforcement: config.HookRuleWriteEnforcement(),
		Cwd:                  req.Cwd,
	})
	if !resp.Matched || resp.Result == nil {
		return nil, rulesReady
	}
	return resp.Result, rulesReady
}

func fallbackCountEnabled(ruleset []db.Rule) int {
	enabledCount := 0
	for _, rule := range ruleset {
		if rule.Enabled != 0 {
			enabledCount++
		}
	}
	return enabledCount
}

func fallbackRulesReady(sourceComplete bool, report goengine.RuleLoadReport, enabledCount int) bool {
	return sourceComplete && report.Complete && report.Enabled == enabledCount && report.Accepted == enabledCount
}

func fallbackRulesFromFiles(verbose bool) []db.Rule {
	ruleset, _ := fallbackRulesFromFilesWithState(verbose)
	return ruleset
}

func fallbackRulesFromFilesWithState(verbose bool) ([]db.Rule, bool) {
	projectDir := fallbackDefaultRulesDir()
	var projectRules []db.Rule
	projectComplete := true
	if projectDir != "" {
		projectRules, projectComplete = fallbackLoadGatingDBRulesWithState(projectDir, verbose)
	}

	policyDir := fallbackPolicyUserRulesDir()
	var policyRules []db.Rule
	policyComplete := true
	if policyDir != "" {
		policyRules, policyComplete = fallbackLoadGatingDBRulesWithState(policyDir, verbose)
	}

	merged := fallbackMergeFilePrecedence(policyRules, projectRules)
	return merged, projectComplete && policyComplete
}

func fallbackPolicyUserRulesDir() string {
	return config.Path("policy", "user")
}

func fallbackDefaultRulesDir() string {
	if td := os.Getenv("SIGMASHAKE_TEST_DIR"); td != "" {
		return filepath.Join(td, ".sigmashake", "rules")
	}
	cwd, _ := os.Getwd()
	dir := cwd
	for i := 0; i < 50; i++ {
		candidate := filepath.Join(dir, ".sigmashake", "rules")
		if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return config.Path("rules")
}

func fallbackFleetConfigured() bool {
	configured, _ := fallbackFleetStatus()
	return configured
}

func fallbackFleetStatus() (configured bool, complete bool) {
	complete = true
	for _, name := range []string{"agent.jwt", "fleet-bundle.json"} {
		if _, err := os.Stat(config.Path(name)); err == nil {
			configured = true
		} else if !os.IsNotExist(err) {
			complete = false
		}
	}
	return configured, complete
}

func fallbackLoadGatingDBRules(rulesDir string, verbose bool) []db.Rule {
	ruleset, _ := fallbackLoadGatingDBRulesWithState(rulesDir, verbose)
	return ruleset
}

func fallbackLoadGatingDBRulesWithState(rulesDir string, verbose bool) ([]db.Rule, bool) {
	if rulesDir == "" {
		return nil, true
	}
	if _, err := os.Stat(rulesDir); err != nil {
		return nil, os.IsNotExist(err)
	}

	walk := &fallbackRuleWalk{complete: true, verbose: verbose}
	if walkErr := filepath.WalkDir(rulesDir, walk.visit); walkErr != nil {
		walk.complete = false
	}
	return walk.out, walk.complete
}

type fallbackRuleWalk struct {
	out      []db.Rule
	complete bool
	verbose  bool
}

func (w *fallbackRuleWalk) visit(path string, d fs.DirEntry, werr error) error {
	if werr != nil {
		w.complete = false
		return nil
	}
	if d.IsDir() || !strings.HasSuffix(d.Name(), ".rules") {
		return nil
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		w.complete = false
		return nil
	}
	parsed, bad, whole := rules.ParseLenient(string(data), path, rules.HeaderVersion(string(data)) == 2)
	if len(bad) > 0 {
		w.complete = false
		fallbackReportBadRules(path, bad, whole, w.verbose)
	}
	got, ok := fallbackGatingFileRules(path, parsed, w.verbose)
	if !ok {
		w.complete = false
	}
	w.out = append(w.out, got...)
	return nil
}

func fallbackReportBadRules(path string, bad []*rules.RuleError, whole, verbose bool) {
	if !verbose {
		return
	}
	for i, re := range bad {
		if whole && i == len(bad)-1 {
			fmt.Fprintf(os.Stderr, "Skipped unparseable rule file %s: %s\n", path, rulechain.ErrorText(re))
		} else {
			fmt.Fprintf(os.Stderr, "Skipped rule %q in %s: %s\n", re.RuleID, path, rulechain.ErrorText(re))
		}
	}
}

func fallbackGatingFileRules(path string, parsed []rules.ParsedRule, verbose bool) ([]db.Rule, bool) {
	var out []db.Rule
	complete := true
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		r, derr := fallbackParsedRuleToDBRule(pr)
		if derr != nil {
			complete = false
			if verbose {
				fmt.Fprintf(os.Stderr, "Skipped rule %q in %s: %v\n", pr.ID, path, derr)
			}
			continue
		}
		if reason := rulesync.RejectReason(r); reason != "" {
			if verbose {
				fmt.Fprintf(os.Stderr, "Ignored file rule %q in %s: %s\n", pr.ID, path, reason)
			}
			continue
		}
		out = append(out, r)
	}
	return out, complete
}

func fallbackParsedRuleToDBRule(pr rules.ParsedRule) (db.Rule, error) {
	groupsJSON, err := pr.GroupsJSON()
	if err != nil {
		return db.Rule{}, err
	}
	enabled := 0
	if pr.Enabled {
		enabled = 1
	}
	r := db.Rule{
		ID:       pr.ID,
		Priority: pr.Priority,
		Severity: pr.Severity,
		Decision: pr.Decision,
		Target:   pr.Target,
		Groups:   groupsJSON,
		Message:  pr.Message,
		Enabled:  enabled,
	}
	if pr.Prompt != "" {
		v := pr.Prompt
		r.Prompt = &v
	}
	if pr.Substitute != "" {
		v := pr.Substitute
		r.Substitute = &v
	}
	if pr.Context != "" {
		v := pr.Context
		r.Context = &v
	}
	if pr.SourceFile != "" {
		v := pr.SourceFile
		r.SourceFile = &v
	}
	if pr.Category != "" {
		v := pr.Category
		r.Category = &v
	}
	if len(pr.Tags) > 0 {
		if tagsJSON, terr := rules.MarshalStringArray(pr.Tags); terr == nil {
			r.Tags = &tagsJSON
		}
	}
	return r, nil
}

func fallbackStartOfTodayEpoch() int64 {
	now := time.Now()
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}

func fallbackAuditReason(res *wire.EvalResult) *string {
	if res.Reason == "" {
		return nil
	}
	r := res.Reason
	return &r
}

func fallbackWriteAudit(ctx context.Context, database *db.DB, req *wire.Request, input json.RawMessage, res *wire.EvalResult) bool {
	return fallbackWriteAuditWithSource(ctx, database, req, input, res, "hook-fallback")
}

func fallbackWriteAuditWithSource(ctx context.Context, database *db.DB, req *wire.Request, input json.RawMessage, res *wire.EvalResult, sourceName string) bool {
	source := sourceName
	entry := db.AuditEntry{
		ID:        fallbackRandomUUID(),
		Tool:      req.Tool,
		Input:     string(input),
		Decision:  res.Decision,
		Timestamp: time.Now().Unix(),
		Source:    &source,
		Reason:    fallbackAuditReason(res),
	}
	if res.RuleID != "" {
		rid := res.RuleID
		entry.RuleID = &rid
	}
	if res.DurationNs > 0 {
		dn := res.DurationNs
		entry.DurationNS = &dn
	}
	if req.Client != "" {
		client := req.Client
		entry.Client = &client
	}
	if req.SessionID != "" {
		sessionID := req.SessionID
		entry.SessionID = &sessionID
	}
	if origin := wire.AdapterOrigin(req.Adapter); origin != "" {
		entry.AdapterOrigin = &origin
	}
	if err, done := fallbackStep(ctx, func() error { return database.LogAudit(ctx, entry) }); done && err == nil {
		return true
	}
	return spoolLocalAuditAs(entry.ID, source, req, input, res)
}

func WriteFinalCodexAudit(outcome Evaluation, exitCode int) error {
	if outcome.Request == nil {
		return nil
	}
	result := finalCodexAuditResult(outcome, exitCode)
	if outcome.AuditID == "" {
		return fmt.Errorf("final Codex audit ID is unavailable")
	}
	ctx, cancel := fallbackContext(time.Time{})
	defer cancel()
	database, err := openBounded(ctx, config.DBPath())
	if err != nil {
		return fmt.Errorf("open final Codex audit database: %w", err)
	}
	defer closeBounded(ctx, database)
	input := outcome.Request.Input
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	entry := fallbackAuditEntry(outcome.AuditID, outcome.Request, input, result, "hook-final")
	writeErr, done := fallbackStep(ctx, func() error { return database.LogAudit(ctx, entry) })
	if !done {
		writeErr = fmt.Errorf("the write did not end in time: %w", ctx.Err())
	}
	if writeErr != nil {
		if codexFinalAuditAlreadyPersisted(ctx, database, entry) {
			return nil
		}
		return fmt.Errorf("persist final Codex audit: %w", writeErr)
	}
	return nil
}

func finalCodexAuditResult(outcome Evaluation, exitCode int) *wire.EvalResult {
	result := &wire.EvalResult{Decision: wire.Block}
	if outcome.Result != nil {
		copyResult := *outcome.Result
		result = &copyResult
	} else if exitCode == 0 {
		result.Decision = wire.Allow
	}
	if exitCode != 0 && result.Decision != wire.Block && result.Decision != wire.Force && result.Decision != wire.Ask {
		result.Decision = wire.Block
		result.RuleID = ""
	}
	return result
}

func fallbackAuditEntry(id string, req *wire.Request, input json.RawMessage, res *wire.EvalResult, sourceName string) db.AuditEntry {
	source := sourceName
	adapterVersion := "codex-hook@1"
	entry := db.AuditEntry{
		ID:             id,
		Tool:           req.Tool,
		Input:          string(input),
		Decision:       res.Decision,
		Timestamp:      time.Now().Unix(),
		Source:         &source,
		AdapterVersion: &adapterVersion,
		Reason:         fallbackAuditReason(res),
	}
	if res.RuleID != "" {
		rid := res.RuleID
		entry.RuleID = &rid
	}
	if res.DurationNs > 0 {
		dn := res.DurationNs
		entry.DurationNS = &dn
	}
	if req.Client != "" {
		client := req.Client
		entry.Client = &client
	}
	if req.SessionID != "" {
		sessionID := req.SessionID
		entry.SessionID = &sessionID
	}
	if origin := wire.AdapterOrigin(req.Adapter); origin != "" {
		entry.AdapterOrigin = &origin
	}
	return entry
}

const codexFinalAuditTimestampSlack = 30

type codexAuditRow struct {
	tool, input, ruleID, decision, source, client, sessionID, adapterVersion string
	timestamp                                                                int64
}

func codexFinalAuditRow(ctx context.Context, database *db.DB, id string) (row codexAuditRow, ok bool) {
	type read struct {
		row codexAuditRow
		err error
	}
	got, done := fallbackStep(ctx, func() read {
		var r codexAuditRow
		err := database.SQLDB().QueryRowContext(
			ctx,
			`SELECT tool, input, COALESCE(rule_id, ''), decision, COALESCE(source, ''), COALESCE(client, ''), COALESCE(session_id, ''), COALESCE(adapter_version, ''), timestamp FROM audit_log WHERE id = ?`,
			id,
		).Scan(&r.tool, &r.input, &r.ruleID, &r.decision, &r.source, &r.client, &r.sessionID, &r.adapterVersion, &r.timestamp)
		return read{r, err}
	})
	return got.row, done && got.err == nil
}

func codexFinalAuditAlreadyPersisted(ctx context.Context, database *db.DB, entry db.AuditEntry) bool {
	row, ok := codexFinalAuditRow(ctx, database, entry.ID)
	if !ok {
		return false
	}
	wantRuleID, wantSource, wantClient := fallbackDeref(entry.RuleID), fallbackDeref(entry.Source), fallbackDeref(entry.Client)
	wantSessionID, wantAdapterVersion := fallbackDeref(entry.SessionID), fallbackDeref(entry.AdapterVersion)
	if auditcrypt.IsCiphertext(row.input) {
		if d := row.timestamp - entry.Timestamp; d > codexFinalAuditTimestampSlack || d < -codexFinalAuditTimestampSlack {
			return false
		}
	} else if row.input != db.PrepareAuditInput(entry.Input) {
		return false
	}
	return row.tool == entry.Tool &&
		row.ruleID == wantRuleID && row.decision == entry.Decision && row.source == wantSource &&
		row.client == wantClient && row.sessionID == wantSessionID && row.adapterVersion == wantAdapterVersion
}

func fallbackDeref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

var fallbackRandRead = rand.Read

var fallbackIDCounter atomic.Uint64

func fallbackRandomUUID() string {
	var b [16]byte
	if _, err := fallbackRandRead(b[:]); err != nil {
		binary.BigEndian.PutUint64(b[0:8], uint64(time.Now().UnixNano()))
		binary.BigEndian.PutUint32(b[8:12], uint32(os.Getpid()))
		binary.BigEndian.PutUint32(b[12:16], uint32(fallbackIDCounter.Add(1)))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
