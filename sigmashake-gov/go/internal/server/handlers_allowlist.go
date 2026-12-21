package server

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/builtinowned"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

func (r *Router) registerAllowlist() {
	r.mux.HandleFunc("POST /api/allowlist/batch", r.handleAllowlistBatch)
	r.mux.HandleFunc("GET /api/json/allowlist", r.handleJSONAllowlist)
	r.mux.HandleFunc("POST /api/allowlist/revoke", r.handleAllowlistRevoke)
	r.mux.HandleFunc("GET /api/json/allowlist/recent-asks", r.handleAllowlistRecentAsks)
}

const allowlistRecentAsksLimit = "50"

func (r *Router) handleAllowlistRecentAsks(w http.ResponseWriter, req *http.Request) {
	ruleID := req.URL.Query().Get("rule_id")
	if !netallow.IsEgressAskRuleID(ruleID) {
		writeError(w, http.StatusBadRequest, "rule_id must be the id of a network ask rule.")
		return
	}
	fixed := url.Values{}
	fixed.Set("decision", "ask")
	fixed.Set("rule_id", ruleID)
	fixed.Set("limit", allowlistRecentAsksLimit)
	u := *req.URL
	u.RawQuery = fixed.Encode()
	clone := req.Clone(req.Context())
	clone.URL = &u
	r.handleAuditActivity(w, clone)
}

func (r *Router) handleAllowlistRevoke(w http.ResponseWriter, req *http.Request) {
	var body struct {
		RuleID string `json:"ruleId"`
	}
	if err := readJSONBody(req, &body); err != nil || body.RuleID == "" {
		writeError(w, http.StatusBadRequest, "ruleId is required.")
		return
	}
	id := body.RuleID
	if !allowlistIsRevokableID(id) || !r.rulesDeleteIsAllowlistRevoke(req.Context(), id) {
		writeError(w, http.StatusBadRequest, "Only an allowlist rule can be removed here.")
		return
	}
	if owned, err := r.allowlistIsOwnedRule(req.Context(), id); err != nil || owned {
		writeError(w, http.StatusBadRequest, allowlistOwnedRevokeText)
		return
	}
	r.allowlistRevoke(w, req, id)
}

const allowlistOwnedRevokeText = "An owned domain is removed from the dashboard Network tab, not here."

func (r *Router) allowlistIsOwnedRule(ctx context.Context, id string) (bool, error) {
	_, owned, err := r.allowlistOwnedGroups(ctx, id)
	return owned, err
}

func (r *Router) allowlistOwnedGroups(ctx context.Context, id string) (groups string, owned bool, err error) {
	if sqlDB, ok := r.sqlDB(); ok {
		var dbGroups string
		qerr := sqlDB.QueryRowContext(ctx, `SELECT groups FROM rules WHERE id = ?`, id).Scan(&dbGroups)
		if qerr != nil && !errors.Is(qerr, sql.ErrNoRows) {
			return "", false, qerr
		}
		if qerr == nil && allowrule.RuleUsesOwnedOperator(dbGroups) {
			return dbGroups, true, nil
		}
	}
	path := allowlistRuleFile(id)
	content, rerr := os.ReadFile(path)
	if errors.Is(rerr, os.ErrNotExist) {
		return "", false, nil
	}
	if rerr != nil {
		return "", false, rerr
	}
	if !rulesOwnedIDs(rulesScanRules(string(content)))[id] {
		return "", false, nil
	}
	return allowlistFileGroups(string(content), path)[id], true, nil
}

func allowlistBatchNeedsOperator(body allowlistBatchBody) bool {
	if body.ResolvePendingID != "" {
		return true
	}
	for _, e := range body.Entries {
		if e.Override || e.Owned || e.Kind != "domain" {
			return true
		}
	}
	return false
}

const (
	allowlistBlockedText    = "This domain has a block or ask rule. Change it in the dashboard."
	allowlistUnreadableText = "The allowlist rules could not be read. Try again or use the dashboard."
)

func (r *Router) allowlistTerminalRefusal(ctx context.Context, body allowlistBatchBody) (int, string) {
	blocks, err := rulesScanFile(filepath.Join(config.Path("rules"), allowlistFileName))
	if err != nil {
		return http.StatusServiceUnavailable, allowlistUnreadableText
	}
	ids, err := r.allowlistBatchGuardedIDs(ctx, body, blocks)
	if err != nil {
		return http.StatusServiceUnavailable, allowlistUnreadableText
	}
	nonAllow := rulesNonAllowIDs(blocks)
	fileAllow := func(id string) (bool, error) { return !nonAllow[id], nil }
	for _, id := range ids {
		ok, err := r.allowlistRuleStateWith(ctx, id, fileAllow)
		if err != nil {
			return http.StatusServiceUnavailable, allowlistUnreadableText
		}
		if !ok {
			return http.StatusForbidden, allowlistBlockedText
		}
	}
	return 0, ""
}

func (r *Router) allowlistBatchGuardedIDs(ctx context.Context, body allowlistBatchBody, blocks []rulesOnDiskRule) ([]string, error) {
	var ids, stored []string
	loaded := false
	for _, e := range body.Entries {
		own, slug := allowlistGuardedIDs(e)
		ids = append(ids, own...)
		if slug == "" {
			continue
		}
		if !loaded {
			var err error
			if stored, err = r.allowlistStoredIDs(ctx, blocks); err != nil {
				return nil, err
			}
			loaded = true
		}
		ids = append(ids, allowlistSubdomainIDs(stored, slug)...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func allowlistGuardedIDs(e allowlistEntry) (ids []string, slug string) {
	id, err := allowrule.EntryRuleID(e.input(0))
	if err != nil {
		return nil, ""
	}
	p, _ := allowrule.ParseDomainInput(e.Value)
	ids = append([]string{id}, allowlistParentWildcardIDs(p.Base)...)
	slug, wildcard := strings.CutPrefix(id, "allow-domain-wild-")
	if !wildcard {
		return ids, ""
	}
	return append(ids, "allow-domain-"+slug), slug
}

func allowlistParentWildcardIDs(base string) []string {
	var ids []string
	for labels := strings.Split(base, "."); len(labels) >= 2; labels = labels[1:] {
		p := allowrule.DomainPattern{Wildcard: true, Base: strings.Join(labels, ".")}
		ids = append(ids, allowrule.RuleIDForDomain(p))
	}
	return ids
}

func (r *Router) allowlistStoredIDs(ctx context.Context, blocks []rulesOnDiskRule) ([]string, error) {
	ids, err := r.allowlistDBRuleIDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range blocks {
		ids = append(ids, b.ruleID)
	}
	return ids, nil
}

func allowlistSubdomainIDs(stored []string, slug string) []string {
	var subs []string
	for _, id := range stored {
		if allowlistIsSubdomainID(id, slug) {
			subs = append(subs, id)
		}
	}
	return subs
}

func allowlistIsSubdomainID(id, slug string) bool {
	return strings.HasPrefix(id, "allow-domain-") && strings.HasSuffix(id, "-"+slug)
}

func (r *Router) allowlistDBRuleIDs(ctx context.Context) ([]string, error) {
	if r.db == nil {
		return nil, nil
	}
	rows, err := r.db.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids, nil
}

func (r *Router) allowlistBatchRefusal(ctx context.Context, p browserPluginPrincipal, body allowlistBatchBody) (int, string) {
	terminal := p.Scope == browserPluginScopeTerminal
	if terminal && allowlistBatchNeedsOperator(body) {
		return http.StatusForbidden, "The terminal can add plain domain entries only."
	}
	if len(body.Entries) == 0 {
		return http.StatusBadRequest, "entries must be a non-empty array."
	}
	if len(body.Entries) > 100 {
		return http.StatusBadRequest, "entries exceeds the maximum of 100 per batch."
	}
	if terminal {
		return r.allowlistTerminalRefusal(ctx, body)
	}
	return 0, ""
}

type allowlistEntry struct {
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Manager  string `json:"manager"`
	Wildcard bool   `json:"wildcard"`
	Override bool   `json:"override"`
	Owned    bool   `json:"owned"`
}

func (e allowlistEntry) input(minPriority int) allowrule.EntryInput {
	return allowrule.EntryInput{
		Kind:        e.Kind,
		Value:       e.Value,
		Manager:     e.Manager,
		Wildcard:    e.Wildcard,
		Override:    e.Override,
		MinPriority: minPriority,
		Owned:       e.Owned,
	}
}

type allowlistBatchBody struct {
	Entries          []allowlistEntry `json:"entries"`
	ResolvePendingID string           `json:"resolve_pending_id"`
}

type allowlistResult struct {
	Entry    allowlistEntry `json:"entry"`
	RuleID   string         `json:"ruleId"`
	Status   string         `json:"status"`
	Error    string         `json:"error,omitempty"`
	Synced   bool           `json:"synced"`
	Rules    []string       `json:"rules,omitempty"`
	Warning  string         `json:"warning,omitempty"`
	Priority int            `json:"priority"`
	Outranks string         `json:"outranks,omitempty"`
}

const allowlistMaxPriority = allowrule.PriorityMax

type allowlistAsk struct {
	ruleID   string
	priority int
	known    bool
}

type allowlistPriorityPlan struct {
	priority int
	outranks string
	warning  string
	refusal  string
}

func (r *Router) handleAllowlistBatch(w http.ResponseWriter, req *http.Request) {
	var body allowlistBatchBody
	if err := readJSONBody(req, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "Invalid JSON body.",
		})
		return
	}
	dir, ok := r.allowlistBatchGate(w, req, body)
	if !ok {
		return
	}
	allowlistFile := filepath.Join(dir, "allowlist.rules")

	ask := r.allowlistAskOfPending(req.Context(), body.ResolvePendingID)

	results := make([]allowlistResult, 0, len(body.Entries))
	committed := 0

	for _, entry := range body.Entries {
		plan := r.allowlistPlanEntry(req.Context(), entry, ask)
		res := r.allowlistCommitEntry(req.Context(), entry, allowlistFile, plan)
		results = append(results, res)
		if res.Status == "created" || res.Status == "updated" {
			committed++
		}
	}

	resolved := false
	if body.ResolvePendingID != "" && committed > 0 {
		id := body.ResolvePendingID
		if p, ok := r.store.ClaimPending(id); ok {
			r.approvalsResolve(req.Context(), id, p, "allow", "dashboard:allowlist-batch")
			resolved = true
		}
	}

	r.hub.Broadcast("rules-changed", nil)

	writeJSON(w, http.StatusOK, map[string]any{
		"results":  results,
		"resolved": resolved,
	})
}

func (r *Router) allowlistBatchGate(w http.ResponseWriter, req *http.Request, body allowlistBatchBody) (string, bool) {
	dir, ok := allowlistEnsureRulesDir(w)
	if !ok {
		return "", false
	}
	plugin, _ := gatePluginFromContext(req)
	if status, msg := r.allowlistBatchRefusal(req.Context(), plugin, body); status != 0 {
		writeError(w, status, msg)
		return "", false
	}
	if r.allowlistOwnedDenied(w, req, body.Entries) {
		return "", false
	}
	return dir, true
}

func allowlistEnsureRulesDir(w http.ResponseWriter) (string, bool) {
	dir := config.Path("rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "could not create rules dir: " + err.Error(),
		})
		return "", false
	}
	return dir, true
}

func (r *Router) allowlistCommitEntry(ctx context.Context, entry allowlistEntry, filePath string, plan allowlistPriorityPlan) allowlistResult {
	if plan.refusal != "" {
		return allowlistResult{Entry: entry, Status: "error", Error: plan.refusal}
	}
	minPriority := plan.priority
	if entry.Owned {
		minPriority = 0
	}
	input := entry.input(minPriority)

	var tally allowlistSyncTally
	syncer := func(ruleID, decision, target, message, sourceFile, block string, _ bool) {
		tally.add(r.allowlistSyncRuleToDBAt(ctx, ruleID, decision, target, message, sourceFile, block, plan.priority))
	}

	er := allowrule.CommitEntryWith(input, filePath, syncer, allowrule.DBStoredDomain(ctx, r.db))

	res := allowlistResult{
		Entry:  entry,
		RuleID: er.RuleID,
		Status: er.Status,
		Error:  er.Error,
		Rules:  allowlistOwnedRuleIDs(er),
	}

	if allowlistRefuseConditionless(&res, tally.err) {
		return res
	}

	if res.Status == "created" || res.Status == "updated" {
		allowlistReportSync(&res, plan, filePath, tally.synced(), tally.err)
	}

	return res
}

type allowlistSyncTally struct {
	runs   int
	failed bool
	err    error
}

func (t *allowlistSyncTally) add(ok bool, err error) {
	t.runs++
	if ok {
		return
	}
	t.failed = true
	if t.err == nil {
		t.err = err
	}
}

func (t *allowlistSyncTally) synced() bool { return t.runs > 0 && !t.failed }

func (r *Router) allowlistPlanEntry(ctx context.Context, entry allowlistEntry, ask *allowlistAsk) allowlistPriorityPlan {
	if entry.Owned {
		return allowlistPriorityPlan{priority: allowrule.PriorityStandard}
	}
	return r.allowlistPlanPriority(ctx, entry, ask)
}

const allowlistOwnedAuthOffText = "DENY: an owned domain needs dashboard auth, and auth is off on this serve. " +
	"Run `ssg dashboard auth on`, restart `ssg serve` (a running serve keeps auth off until it restarts), " +
	"then add the domain from the dashboard Network tab."

func (r *Router) allowlistOwnedDenied(w http.ResponseWriter, req *http.Request, entries []allowlistEntry) bool {
	if !allowlistHasOwned(entries) {
		return false
	}
	if r.ownerToken() == "" {
		writeError(w, http.StatusForbidden, allowlistOwnedAuthOffText)
		return true
	}
	return rulesTamperDenied(w, req, "add an owned domain")
}

func allowlistHasOwned(entries []allowlistEntry) bool {
	for _, e := range entries {
		if e.Owned {
			return true
		}
	}
	return false
}

func allowlistOwnedRuleIDs(er allowrule.EntryResult) []string {
	if len(er.Related) == 0 {
		return nil
	}
	ids := []string{er.RuleID}
	for _, rel := range er.Related {
		ids = append(ids, rel.RuleID)
	}
	return ids
}

func allowlistRefuseConditionless(res *allowlistResult, syncErr error) bool {
	if !errors.Is(syncErr, db.ErrAllowWithoutConditions) {
		return false
	}
	res.Status = "error"
	res.Error = "rule has no conditions and cannot allow anything: " + syncErr.Error()
	return true
}

func (r *Router) allowlistAskOfPending(ctx context.Context, pendingID string) *allowlistAsk {
	if pendingID == "" {
		return nil
	}
	p, ok := r.store.GetPending(pendingID)
	if !ok || p.RuleID == "" {
		return nil
	}
	return r.allowlistAskingRule(ctx, p.RuleID)
}

func allowlistReportSync(res *allowlistResult, plan allowlistPriorityPlan, filePath string, synced bool, syncErr error) {
	res.Priority = plan.priority
	res.Outranks = plan.outranks
	res.Warning = plan.warning
	res.Synced = synced
	if synced {
		return
	}
	detail := "no database handle on this server instance"
	if syncErr != nil {
		detail = syncErr.Error()
	}
	syncWarning := "written to " + filePath + " but not yet active on the running daemon (" + detail + ") — run `ssg rule sync` or restart the daemon"
	if res.Warning != "" {
		syncWarning = res.Warning + " " + syncWarning
	}
	res.Warning = syncWarning
}

func (r *Router) allowlistSyncRuleToDB(ctx context.Context, ruleID, decision, target, message, sourceFile, block string, override bool) (bool, error) {
	return r.allowlistSyncRuleToDBAt(ctx, ruleID, decision, target, message, sourceFile, block, allowlistTierPriority(override))
}

func allowlistTierPriority(override bool) int {
	if override {
		return allowrule.PriorityOverride
	}
	return allowrule.PriorityStandard
}

func (r *Router) allowlistSyncRuleToDBAt(ctx context.Context, ruleID, decision, target, message, sourceFile, block string, priority int) (bool, error) {
	if r.db == nil {
		return false, errors.New("no database handle on this server instance")
	}
	rule, err := rulesync.RuleFromBlock(block, sourceFile)
	if err != nil {
		return false, err
	}
	if rule.ID != ruleID {
		return false, fmt.Errorf("rule block id %q does not match %q", rule.ID, ruleID)
	}
	if allowrule.BlockUsesOwnedOperator(block) {
		rule.Priority = max(priority, rule.Priority)
	} else {
		rule.Priority = priority
	}
	rule.Severity = "info"
	rule.Decision = decision
	rule.Target = target
	rule.Message = message
	rule.Enabled = 1
	rule.SourceFile = strPtr(sourceFile)
	upsert := r.db.UpsertRule
	if allowrule.RuleUsesOwnedOperator(rule.Groups) {
		upsert = r.db.UpsertOwnedRule
	}
	if err := upsert(ctx, rule); err != nil {
		return false, err
	}
	return true, nil
}

func (r *Router) allowlistAskingRule(ctx context.Context, ruleID string) *allowlistAsk {
	row, ok := r.rulesFindByID(ctx, ruleID)
	if !ok {
		return &allowlistAsk{ruleID: ruleID}
	}
	return &allowlistAsk{ruleID: ruleID, priority: row.Priority, known: true}
}

func (r *Router) allowlistPlanPriority(ctx context.Context, entry allowlistEntry, ask *allowlistAsk) allowlistPriorityPlan {
	plan := r.allowlistPlanFromAsk(ctx, entry, ask)
	if plan.refusal != "" {
		return plan
	}
	return r.allowlistKeepRaised(ctx, entry, plan)
}

func (r *Router) allowlistKeepRaised(ctx context.Context, entry allowlistEntry, plan allowlistPriorityPlan) allowlistPriorityPlan {
	ruleID, err := allowrule.EntryRuleID(entry.input(0))
	if err != nil {
		return plan
	}
	row, ok := r.rulesFindByID(ctx, ruleID)
	if !ok || row.Priority <= plan.priority {
		return plan
	}
	if !entry.Override && row.Priority >= allowrule.PriorityOverride {
		return plan
	}
	tier := allowlistTierPriority(entry.Override)
	if hidden := r.allowlistEnforcersBetween(ctx, tier, row.Priority); len(hidden) > 0 {
		plan.refusal = fmt.Sprintf("the rule %s has priority %d. That priority would outrank %s. Lower the priority of the rule first",
			ruleID, row.Priority, strings.Join(hidden, ", "))
		return plan
	}
	plan.priority = row.Priority
	return plan
}

func (r *Router) allowlistPlanFromAsk(ctx context.Context, entry allowlistEntry, ask *allowlistAsk) allowlistPriorityPlan {
	tier := allowlistTierPriority(entry.Override)
	plan := allowlistPriorityPlan{priority: tier}
	if ask == nil {
		return plan
	}
	if !ask.known {
		plan.warning = "could not read the priority of the asking rule " + ask.ruleID +
			", so the new rule may not win over it and the call may ask again"
		return plan
	}
	plan.outranks = ask.ruleID
	if tier > ask.priority {
		return plan
	}
	target := ask.priority + 1
	if target > allowlistMaxPriority {
		plan.refusal = fmt.Sprintf("the asking rule %s has priority %d. No allow rule can go above %d. Use Adjust rule to change that rule instead",
			ask.ruleID, ask.priority, allowlistMaxPriority)
		return plan
	}
	if hidden := r.allowlistEnforcersBetween(ctx, tier, target); len(hidden) > 0 {
		plan.refusal = fmt.Sprintf("an allow rule above the asking rule %s (priority %d) would also outrank %s. Use Adjust rule to change %s instead",
			ask.ruleID, ask.priority, strings.Join(hidden, ", "), ask.ruleID)
		return plan
	}
	plan.priority = target
	return plan
}

func (r *Router) allowlistEnforcersBetween(ctx context.Context, low, high int) []string {
	rows, ok := r.rulesListDB(ctx)
	if !ok {
		return nil
	}
	var ids []string
	for _, row := range rows {
		if row.Enabled == 0 || row.Priority <= low || row.Priority > high {
			continue
		}
		if d := strings.ToLower(row.Decision); d == "block" || d == "force" {
			ids = append(ids, fmt.Sprintf("%s (priority %d)", row.ID, row.Priority))
		}
	}
	return ids
}

const allowlistIPRulePrefix = "allow-ip-"

const allowlistIPFile = "allowed-ips.rules"

func allowlistIsRuleID(id string) bool {
	return strings.HasPrefix(id, "allow-domain-") ||
		strings.HasPrefix(id, "allow-owned-pipe-shell-") ||
		strings.HasPrefix(id, "allow-pkg-") ||
		strings.HasPrefix(id, allowlistIPRulePrefix)
}

func allowlistIsRevokableID(id string) bool {
	return allowlistIsRuleID(id) && rulesIDSanitize().ReplaceAllString(id, "") == id
}

func allowlistRuleFile(id string) string {
	if strings.HasPrefix(id, allowlistIPRulePrefix) {
		return filepath.Join(config.Path("rules"), allowlistIPFile)
	}
	return filepath.Join(config.Path("rules"), allowlistFileName)
}

func (r *Router) allowlistRevoke(w http.ResponseWriter, req *http.Request, ids ...string) {
	found, err := r.allowlistRevokeLocked(req.Context(), ids)
	switch {
	case errors.Is(err, errAllowlistLocked):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	case errors.Is(err, errAllowlistDB):
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	case err != nil:
		rulesFailEdit(w, err, false, "Failed to update the allowlist file")
		return
	case !found:
		http.Error(w, "Rule not found", http.StatusNotFound)
		return
	}

	r.hub.Broadcast("rules-changed", nil)
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusOK)
	attr := ""
	if len(ids) > 1 {
		attr = ` data-rules="` + strings.Join(ids, ",") + `"`
	}
	_, _ = w.Write([]byte(`<div class="rules-deleted" data-ok="1"` + attr + `></div>`))
}

func (r *Router) allowlistDeleteRows(ctx context.Context, ids []string) (bool, error) {
	sqlDB, ok := r.sqlDB()
	if !ok {
		return false, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	res, err := sqlDB.ExecContext(ctx, `DELETE FROM rules WHERE id IN (`+marks+`)`, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

var (
	errAllowlistLocked = errors.New("The allowlist file is locked by another process, try again")
	errAllowlistDB     = errors.New("Failed to delete the rule from the database")
)

func (r *Router) allowlistRevokeLocked(ctx context.Context, ids []string) (bool, error) {
	unlock, err := allowrule.LockFiles()
	if err != nil {
		return false, errAllowlistLocked
	}
	defer unlock()
	file := allowlistRuleFile(ids[0])
	content, updated := allowlistRemovalText(file, ids)
	if err := allowlistCheckRemoval(file, ids, content, updated); err != nil {
		return false, err
	}
	wrote := updated != content
	if wrote {
		if err := allowrule.WriteFileAtomic(file, []byte(updated), 0o644); err != nil {
			return false, err
		}
	}
	foundRows, err := r.allowlistDeleteRows(ctx, ids)
	if err != nil {
		if wrote {
			if rerr := allowrule.WriteFileAtomic(file, []byte(content), 0o644); rerr != nil {
				fmt.Fprintf(os.Stderr, "allowlist: cannot write back %s after a failed row delete: %v\n", file, rerr)
			}
		}
		return false, errAllowlistDB
	}
	return wrote || foundRows, nil
}

func allowlistRemovalText(file string, ids []string) (content, updated string) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", ""
	}
	content = string(raw)
	updated = content
	for _, id := range ids {
		updated = rulesRemoveRuleBlock(updated, id)
	}
	return content, updated
}

func allowlistCheckRemoval(file string, ids []string, content, updated string) error {
	if err := rulesUnclosedError(content, ids); err != nil {
		return err
	}
	if updated == content {
		return nil
	}
	return rulesCheckDelete(file, ids, content, updated)
}

func (r *Router) handleJSONAllowlist(w http.ResponseWriter, req *http.Request) {
	entries := r.allowlistCollectEntries(req.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"builtin": allowlistBuiltinRows(),
	})
}

type allowlistBuiltinWire struct { //goperf:ignore GP001 wire key order
	Domain  string `json:"domain"`
	Owned   bool   `json:"owned"`
	Source  string `json:"source"`
	Enabled bool   `json:"enabled"`
}

func allowlistBuiltinRows() []allowlistBuiltinWire {
	return []allowlistBuiltinWire{{
		Domain:  builtinowned.Domain,
		Owned:   true,
		Source:  "builtin",
		Enabled: config.BuiltinOwnedEnabled(),
	}}
}

type allowlistWireEntry struct { //goperf:ignore GP001 wire key order
	RuleID    string   `json:"ruleId"`
	Kind      string   `json:"kind"`
	Value     string   `json:"value"`
	Manager   string   `json:"manager,omitempty"`
	Wildcard  bool     `json:"wildcard"`
	Override  bool     `json:"override"`
	Display   string   `json:"display"`
	Message   string   `json:"message"`
	Enabled   bool     `json:"enabled"`
	Priority  int      `json:"priority"`
	Decision  string   `json:"decision"`
	Removable bool     `json:"removable"`
	Owned     bool     `json:"owned"`
	Rules     []string `json:"rules,omitempty"`
}

func (r *Router) allowlistCollectEntries(ctx context.Context) []allowlistWireEntry {
	byID := map[string]allowlistWireEntry{}

	rows, dbListed := r.rulesListDB(ctx)
	dbUnreadable := r.db != nil && !dbListed
	dbGroups := map[string]string{}
	for _, row := range rows {
		entry, ok := allowlistEntryFromDBRow(row)
		if !ok {
			continue
		}
		byID[entry.RuleID] = entry
		dbGroups[entry.RuleID] = row.Groups
	}

	file := allowlistReadFile()
	fileGroups := map[string]string{}
	for _, obj := range file.objs {
		fileGroups[obj.ID] = string(obj.Groups)
		if _, exists := byID[obj.ID]; exists {
			continue
		}
		entry := allowlistEntryFromFileObj(obj)
		entry.Removable = entry.Removable && !dbUnreadable
		byID[obj.ID] = entry
	}

	out := make([]allowlistWireEntry, 0, len(byID))
	for id, entry := range byID {
		entry.Removable = entry.Removable && file.removableFor(id)
		groups := dbGroups[id]
		if !allowrule.RuleUsesOwnedOperator(groups) {
			groups = fileGroups[id]
		}
		entry.markOwned(file.owned[id], groups)
		out = append(out, entry)
	}
	slices.SortFunc(out, func(a, b allowlistWireEntry) int {
		return cmp.Or(strings.Compare(a.Display, b.Display), strings.Compare(a.RuleID, b.RuleID))
	})
	return out
}

func (e *allowlistWireEntry) markOwned(fileOwned bool, groups string) {
	e.Owned = e.Owned || fileOwned
	if !e.Owned {
		return
	}
	e.Rules, _ = allowrule.OwnedSetOfRule(e.RuleID, groups)
}

type allowlistFileScan struct {
	readable bool
	nonAllow map[string]bool
	owned    map[string]bool
	objs     []rulesObject
}

func (s allowlistFileScan) removableFor(id string) bool {
	return s.readable && !s.nonAllow[id] && !s.owned[id]
}

func allowlistReadFile() allowlistFileScan {
	globalFile := filepath.Join(config.Path("rules"), allowlistFileName)
	content, err := os.ReadFile(globalFile)
	if err != nil {
		return allowlistFileScan{readable: errors.Is(err, os.ErrNotExist)}
	}
	groupsByID := allowlistFileGroups(string(content), globalFile)
	blocks := rulesScanRules(string(content))
	scan := allowlistFileScan{readable: true, nonAllow: rulesNonAllowIDs(blocks), owned: rulesOwnedIDs(blocks)}
	for _, obj := range rulesScanFileObjects(string(content), globalFile) {
		if !strings.HasPrefix(obj.ID, "allow-domain-") && !strings.HasPrefix(obj.ID, "allow-pkg-") {
			continue
		}
		if gj, ok := groupsByID[obj.ID]; ok {
			obj.Groups = json.RawMessage(gj)
		}
		scan.objs = append(scan.objs, obj)
	}
	return scan
}

func allowlistFileGroups(content, path string) map[string]string {
	groupsByID := map[string]string{}
	parsed, err := rules.ParseRulesText(content, path)
	if err != nil {
		return groupsByID
	}
	for i := range parsed {
		if gj, err := parsed[i].GroupsJSON(); err == nil {
			groupsByID[parsed[i].ID] = gj
		}
	}
	return groupsByID
}

func allowlistEntryFromDBRow(row db.Rule) (allowlistWireEntry, bool) {
	isDomain := strings.HasPrefix(row.ID, "allow-domain-")
	isPkg := strings.HasPrefix(row.ID, "allow-pkg-")
	if !isDomain && !isPkg {
		return allowlistWireEntry{}, false
	}

	entry := allowlistWireEntry{
		RuleID:   row.ID,
		Message:  row.Message,
		Enabled:  row.Enabled != 0,
		Override: row.Priority >= allowrule.PriorityOverride,
		Priority: row.Priority,
		Decision: strings.ToLower(row.Decision),
	}
	source := ""
	if row.SourceFile != nil {
		source = *row.SourceFile
	}
	entry.Owned = allowrule.RuleUsesOwnedOperator(row.Groups)
	entry.Removable = allowlistIsRevokableID(row.ID) && allowlistDBRowIsAllow(row.ID, row.Decision, source) &&
		!entry.Owned

	if isDomain {
		entry.Kind = "domain"
		entry.Value, entry.Display, entry.Wildcard = allowlistDomainFields(row.ID, row.Groups)
	} else {
		entry.Kind = "package"
		idBody := strings.TrimPrefix(row.ID, "allow-pkg-")
		parts := strings.SplitN(idBody, "-", 2)
		if len(parts) == 2 {
			entry.Manager = parts[0]
			entry.Value = slugToHost(parts[1])
		}
		entry.Display = entry.Manager + ":" + entry.Value
	}

	return entry, true
}

func allowlistEntryFromFileObj(obj rulesObject) allowlistWireEntry {
	entry := allowlistWireEntry{
		RuleID:    obj.ID,
		Message:   obj.Message,
		Enabled:   obj.Enabled,
		Override:  obj.Priority >= allowrule.PriorityOverride,
		Priority:  obj.Priority,
		Decision:  strings.ToLower(obj.Decision),
		Removable: allowlistIsRevokableID(obj.ID),
	}
	if strings.HasPrefix(obj.ID, "allow-domain-") {
		entry.Kind = "domain"
		entry.Value, entry.Display, entry.Wildcard = allowlistDomainFields(obj.ID, string(obj.Groups))
	} else {
		entry.Kind = "package"
		idBody := strings.TrimPrefix(obj.ID, "allow-pkg-")
		parts := strings.SplitN(idBody, "-", 2)
		if len(parts) == 2 {
			entry.Manager = parts[0]
			entry.Value = slugToHost(parts[1])
		}
		entry.Display = entry.Manager + ":" + entry.Value
	}
	return entry
}

func allowlistDomainFields(id, groupsJSON string) (value, display string, wildcard bool) {
	if d, ok := allowrule.DomainFromGroups(groupsJSON); ok {
		host, wild := strings.CutPrefix(d, "*.")
		return host, d, wild
	}
	idBody := strings.TrimPrefix(id, "allow-domain-")
	if slug, wild := strings.CutPrefix(idBody, "wild-"); wild {
		host := slugToHost(slug)
		return host, "*." + host, true
	}
	host := slugToHost(idBody)
	return host, host, false
}

func slugToHost(slug string) string {
	knownTLDs := []string{"com", "io", "net", "org", "dev", "co", "uk", "gov", "edu", "app"}
	parts := strings.Split(slug, "-")
	if len(parts) >= 2 {
		last := parts[len(parts)-1]
		for _, tld := range knownTLDs {
			if last == tld {
				host := strings.Join(parts[:len(parts)-1], ".") + "." + last
				return host
			}
		}
	}
	return strings.ReplaceAll(slug, "-", ".")
}
