package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	approvalsPendingMaxAgeMs         = 10 * 60 * 1000
	approvalsPendingMaxSize          = 100
	approvalsChannelDefaultTimeoutMs = 60_000
	approvalsInputMaxBytes           = 4096
)

func (r *Router) registerApprovals() {
	r.mux.HandleFunc("POST /api/pending", r.handlePostPending)
	r.mux.HandleFunc("GET /api/pending/{id}/status", r.handlePendingStatus)
	r.mux.HandleFunc("GET /api/pending/{id}/wait", r.handleWaitPending)
	r.mux.HandleFunc("POST /api/decide/{id}", r.handlePostDecide)
	r.mux.HandleFunc("POST /api/autopilot/always-allow/{id}", r.handleAutopilotAlwaysAllow)
	r.mux.HandleFunc("POST /api/autopilot/always-deny/{id}", r.handleAutopilotAlwaysDeny)
	r.mux.HandleFunc("POST /api/autopilot/allow-through", r.handleAutopilotAllowThrough)
	r.mux.HandleFunc("GET /api/autopilot/capabilities", r.handleAutopilotCapabilities)
	r.mux.HandleFunc("GET /api/json/pending", r.handleJSONPending)
}

type approvalsToolCall struct {
	Tool  string         `json:"tool"`
	Input map[string]any `json:"input"`
	PID   *float64       `json:"pid,omitempty"`
}

type approvalsPendingBody struct {
	ToolCall       *approvalsToolCall `json:"toolCall"`
	RuleID         *string            `json:"ruleId"`
	RuleMessage    *string            `json:"ruleMessage"`
	Prompt         *string            `json:"prompt"`
	SessionID      *string            `json:"sessionId"`
	SessionIDAlias *string            `json:"session_id"`
}

func approvalsValidatePendingBody(b *approvalsPendingBody) (*approvalsPendingBody, string) {
	if b == nil {
		return nil, "expected object"
	}
	if b.ToolCall == nil {
		return nil, "toolCall: expected object"
	}
	if len(b.ToolCall.Tool) > 256 {
		return nil, "toolCall.tool: exceeds 256 chars"
	}
	if b.ToolCall.Input == nil {
		return nil, "toolCall.input: expected object"
	}
	return b, ""
}

func (r *Router) handlePostPending(w http.ResponseWriter, req *http.Request) {
	var body approvalsPendingBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	valid, verr := approvalsValidatePendingBody(&body)
	if verr != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "Invalid request body",
			"details": verr,
		})
		return
	}

	r.approvalsEvictStale()

	id := randomUUID()
	now := time.Now().UnixMilli()

	ruleID := ""
	if valid.RuleID != nil {
		ruleID = *valid.RuleID
	}
	ruleMessage := ""
	if valid.RuleMessage != nil {
		ruleMessage = *valid.RuleMessage
	}

	p := &PendingApproval{
		ID:        id,
		Tool:      valid.ToolCall.Tool,
		Input:     valid.ToolCall.Input,
		RuleID:    ruleID,
		Message:   ruleMessage,
		Prompt:    valid.Prompt,
		CreatedAt: now,
	}
	for _, raw := range []*string{valid.SessionID, valid.SessionIDAlias} {
		if raw == nil {
			continue
		}
		if sid, ok := terminal.NormalizeResumeSessionID(strings.TrimSpace(*raw)); ok {
			p.SessionID = sid
			break
		}
	}
	r.store.AddPending(p)
	r.store.CreateDecisionChannel(id)
	r.store.UpdateLastEval()
	r.broadcastPendingChanged()

	r.approvalsInsertPending(req.Context(), p, valid.ToolCall, valid.Prompt)

	go r.notifyPendingSlack(p, valid.ToolCall, valid.Prompt)
	go r.notifyPendingDiscord(p, valid.ToolCall, valid.Prompt)

	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

func (r *Router) handlePendingStatus(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")

	if _, ok := r.store.GetPending(id); ok {
		writeJSON(w, http.StatusOK, map[string]any{"status": "pending"})
		return
	}

	writeJSON(w, http.StatusNotFound, map[string]any{"status": "notfound"})
}

func (r *Router) handleWaitPending(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")

	timeoutMs := approvalsChannelDefaultTimeoutMs
	if raw := req.URL.Query().Get("timeout"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			timeoutMs = n
		}
	}

	ch, ok := r.store.GetDecisionChannel(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"status": "notfound"})
		return
	}

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case dec, recvOK := <-ch:
		r.store.RemoveDecisionChannel(id)
		if !recvOK {
			writeJSON(w, http.StatusOK, map[string]any{"status": "timeout"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "decided",
			"decision": approvalsWireDecision(dec),
		})
	case <-timer.C:
		r.store.RemoveDecisionChannel(id)
		r.approvers.noteUnanswered(time.Now())
		writeJSON(w, http.StatusOK, map[string]any{"status": "timeout"})
	case <-req.Context().Done():
		writeJSON(w, http.StatusOK, map[string]any{"status": "timeout"})
	}
}

func decidedByOf(req *http.Request) string {
	if id, ok := namedPrincipalID(req); ok {
		return id
	}
	return approvalsSanitizeDecidedBy(req.URL.Query().Get("by"))
}

func namedPrincipalID(req *http.Request) (string, bool) {
	p, ok := principalFromContext(req.Context())
	if !ok || p.Source == principalSourceOwner {
		return "", false
	}
	return p.ID, true
}

func (r *Router) handlePostDecide(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")

	raw := req.URL.Query().Get("decision")
	if raw != "allow" && raw != "block" {
		raw = "block"
	}
	decidedBy := decidedByOf(req)
	bridge, marked, bridgeOK := r.bridgeFromRequest(w, req, bridgeDecidePattern)
	if marked && !bridgeOK {
		return
	}

	p, ok := r.store.ClaimPending(id)
	if !ok {
		if marked {
			r.bridgeDenyUnknown(req, bridge, bridgeDecidePattern)
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
		return
	}

	if marked {
		decidedBy = bridge.actor
		r.bridgeAllow(req, bridge, bridgeDecidePattern)
	}
	r.approvalsResolve(req.Context(), id, p, raw, decidedBy)

	tool := p.Tool
	label := "Denied"
	border := "#ef4444"
	if raw == "allow" {
		label = "Approved"
		border = "#22c55e"
	}
	approvalsWriteConfirmFragment(w, label, tool, border, "")
}

func (r *Router) handleAutopilotAlwaysAllow(w http.ResponseWriter, req *http.Request) {
	r.approvalsAutopilotDecide(w, req, "allow")
}

func (r *Router) handleAutopilotAlwaysDeny(w http.ResponseWriter, req *http.Request) {
	r.approvalsAutopilotDecide(w, req, "deny")
}

func autopilotBridgePattern(finalDecision string) string {
	if finalDecision != "allow" {
		return "POST /api/autopilot/always-deny/{id}"
	}
	return "POST /api/autopilot/always-allow/{id}"
}

func autopilotWireDecision(finalDecision string) string {
	if finalDecision == "allow" {
		return "allow"
	}
	return "block"
}

func autopilotDecidedBy(req *http.Request) string {
	if by := decidedByOf(req); by != "" {
		return by
	}
	return "dashboard"
}

func (r *Router) approvalsAutopilotDecide(w http.ResponseWriter, req *http.Request, finalDecision string) {
	id := req.PathValue("id")
	if _, marked, _ := r.bridgeFromRequest(w, req, autopilotBridgePattern(finalDecision)); marked {
		return
	}

	p, ok := r.store.ClaimPending(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
		return
	}

	ctx := context.WithoutCancel(req.Context())
	res := r.approvalsWriteAutopilotRule(ctx, p, finalDecision)
	if res.state == autopilotRuleWritten {
		r.hub.Broadcast("rules-changed", nil)
	}
	r.approvalsResolve(ctx, id, p, autopilotWireDecision(finalDecision), autopilotDecidedBy(req))
	autopilotRespond(w, req, finalDecision, p.Tool, res)
}

func autopilotRespond(w http.ResponseWriter, req *http.Request, finalDecision, tool string, res approvalsRuleWrite) {
	if strings.Contains(req.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "ruleName": res.name, "priority": res.priority,
			"written": res.saved(), "alreadyPresent": res.state == autopilotRuleAlreadyPresent,
		})
		return
	}
	label, border, suffix := autopilotFragmentText(finalDecision, res.state)
	approvalsWriteConfirmFragment(w, label, tool, border, suffix)
}

func autopilotFragmentText(finalDecision string, state autopilotRuleState) (label, border, suffix string) {
	allow := finalDecision == "allow"
	switch state {
	case autopilotRuleNotWritten, autopilotRuleFailed:
		return autopilotOnceText(allow, state)
	case autopilotRuleAlreadyPresent:
		suffix = " — rule already in autopilot.rules"
	default:
		suffix = " — rule saved to autopilot.rules"
	}
	if allow {
		return "Always Allowed", "#22c55e", suffix
	}
	return "Always Denied", "#ef4444", suffix
}

func autopilotOnceText(allow bool, state autopilotRuleState) (label, border, suffix string) {
	suffix = " — no rule saved"
	if state == autopilotRuleFailed {
		suffix = " — no rule saved (write failed)"
	}
	if allow {
		return "Allowed once", "#f59e0b", suffix
	}
	return "Denied once", "#ef4444", suffix
}

func (r *Router) handleAutopilotCapabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"alwaysAllowScope": "exact-v1"})
}

type approvalsAllowThroughBody struct {
	Tool   string          `json:"tool"`
	Input  json.RawMessage `json:"input"`
	RuleID string          `json:"rule_id"`
}

func (r *Router) handleAutopilotAllowThrough(w http.ResponseWriter, req *http.Request) {
	var body approvalsAllowThroughBody
	if err := readJSONBody(req, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}

	tool := strings.TrimSpace(body.Tool)
	if tool == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Missing tool"})
		return
	}

	input := approvalsAllowThroughInput(body.Input)
	targetPriority := r.approvalsAllowThroughPriority(req.Context(), body.RuleID)

	dir := r.store.RulesDir()
	if dir == "" {
		dir = resolveServerRulesDir()
	}
	if dir == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "Could not write allow rule: no rules dir",
		})
		return
	}

	safePriority := targetPriority
	if safePriority < 81 {
		safePriority = 81
	}
	tc := &approvalsToolCall{Tool: tool, Input: input}
	rule := autopilotSynthesizeRule(tc, "allow", safePriority)
	written := autopilotUpsertRule(dir, rule)

	r.hub.Broadcast("rules-changed", nil)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"ruleName": rule.name,
		"written":  written,
		"priority": safePriority,
	})
}

func approvalsAllowThroughInput(raw json.RawMessage) map[string]any {
	input := map[string]any{}
	if len(raw) == 0 {
		return input
	}
	var asString string
	data := raw
	if json.Unmarshal(raw, &asString) == nil {
		data = []byte(asString)
	}
	var parsed map[string]any
	if json.Unmarshal(data, &parsed) == nil && parsed != nil {
		input = parsed
	}
	return input
}

func (r *Router) approvalsAllowThroughPriority(ctx context.Context, ruleID string) int {
	blockerPriority := 0
	maxPriority := approvalsAutopilotBasePriority
	if r.db != nil {
		if rules, err := r.db.ListRules(ctx); err == nil {
			blockerPriority, maxPriority = approvalsAllowThroughScan(rules, ruleID, maxPriority)
		}
	}
	base := maxPriority
	if blockerPriority != 0 {
		base = blockerPriority
	}
	return base + 1
}

func approvalsAllowThroughScan(rules []db.Rule, ruleID string, maxPriority int) (blockerPriority, highest int) {
	highest = maxPriority
	for i := range rules {
		if rules[i].Priority > highest {
			highest = rules[i].Priority
		}
	}
	if b, ok := approvalsFindRule(rules, ruleID); ok {
		blockerPriority = b.Priority
	}
	return blockerPriority, highest
}

func (r *Router) handleJSONPending(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	if q.Get("observe") != "1" {
		r.approvers.notePoll(time.Now())
	}
	limit := 10
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n >= 1 && n <= 200 {
		limit = n
	}
	list := r.store.ListPending()
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].CreatedAt != list[j].CreatedAt {
			return list[i].CreatedAt < list[j].CreatedAt
		}
		return list[i].ID < list[j].ID
	})
	if len(list) > limit {
		list = list[:limit]
	}

	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		input := p.Input
		if input == nil {
			input = map[string]any{}
		}
		out = append(out, map[string]any{
			"id":          p.ID,
			"ruleId":      p.RuleID,
			"ruleMessage": p.Message,
			"prompt":      approvalsPromptValue(p),
			"toolCall": map[string]any{
				"tool":  p.Tool,
				"input": input,
			},
			"createdAt": p.CreatedAt,
		})
	}
	writeJSONConditional(w, req, out, nil)
}

func (r *Router) broadcastPendingChanged() {
	g := r.store.pendingGeneration()
	r.hub.Broadcast("pending-changed", nil)
	r.store.markPendingAnnounced(g)
}

func (r *Router) approvalsResolve(ctx context.Context, id string, p *PendingApproval, wireDecision, decidedBy string) {
	ctx = context.WithoutCancel(ctx)
	r.approvers.noteDecision(time.Now())
	r.store.SendDecision(id, approvalsStoreDecision(wireDecision))

	r.approvalsResolveRow(ctx, id, wireDecision, decidedBy)
	attentionNoteAskResolved(p, wireDecision, decidedBy)

	r.store.RemovePending(id)
	r.store.RemoveDecisionChannel(id)

	r.broadcastPendingChanged()

	go r.notifyResolvedSlack(id, p, wireDecision, decidedBy)
	go r.notifyResolvedDiscord(id, p, wireDecision)
}

func approvalsSanitizeDecidedBy(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for i, ch := range raw {
		if i >= 64 {
			break
		}
		if ch >= 0x20 && ch != 0x7f {
			b.WriteRune(ch)
		}
	}
	return strings.TrimSpace(b.String())
}

func (r *Router) approvalsEvictStale() {
	now := time.Now().UnixMilli()
	list := r.store.ListPending()

	for _, p := range list {
		if now-p.CreatedAt > approvalsPendingMaxAgeMs {
			r.store.RemovePending(p.ID)
			r.store.RemoveDecisionChannel(p.ID)
			notifyForget(p.ID)
		}
	}

	list = r.store.ListPending()
	if len(list) > approvalsPendingMaxSize {
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].CreatedAt < list[j].CreatedAt
		})
		toRemove := list[:len(list)-approvalsPendingMaxSize]
		for _, p := range toRemove {
			r.store.RemovePending(p.ID)
			r.store.RemoveDecisionChannel(p.ID)
			notifyForget(p.ID)
		}
	}
}

func (r *Router) approvalsInsertPending(ctx context.Context, p *PendingApproval, tc *approvalsToolCall, prompt *string) {
	if r.db == nil {
		return
	}
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return
	}

	encoded := approvalsEncodeToolCall(tc)
	if r := []rune(encoded); len(r) > approvalsInputMaxBytes {
		encoded = string(r[:approvalsInputMaxBytes]) + "…[truncated]"
	}

	var promptVal any
	if prompt != nil {
		promptVal = *prompt
	}

	_, _ = sqlDB.ExecContext(ctx,
		`INSERT OR IGNORE INTO pending_approvals
		 (id, tool, input, rule_id, rule_message, prompt, created_at, source)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID,
		p.Tool,
		db.SealSensitive(encoded),
		p.RuleID,
		p.Message,
		promptVal,
		p.CreatedAt/1000,
		"dashboard",
	)
}

func (r *Router) approvalsResolveRow(ctx context.Context, id, wireDecision, decidedBy string) {
	if r.db == nil {
		return
	}
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return
	}
	var by any
	if decidedBy != "" {
		by = decidedBy
	}
	_, _ = sqlDB.ExecContext(ctx,
		`UPDATE pending_approvals SET decision = ?, resolved_at = ?, decided_by = COALESCE(?, decided_by) WHERE id = ?`,
		wireDecision,
		time.Now().Unix(),
		by,
		id,
	)
}

type autopilotRuleState int

const (
	autopilotRuleNotWritten autopilotRuleState = iota
	autopilotRuleWritten
	autopilotRuleAlreadyPresent
	autopilotRuleFailed
)

type approvalsRuleWrite struct {
	name     string
	priority int
	state    autopilotRuleState
}

func (w approvalsRuleWrite) saved() bool {
	return w.state == autopilotRuleWritten || w.state == autopilotRuleAlreadyPresent
}

func autopilotStateOf(res autopilotEditResult) autopilotRuleState {
	switch res {
	case editWrote:
		return autopilotRuleWritten
	case editUnchanged:
		return autopilotRuleAlreadyPresent
	case editRefused:
		return autopilotRuleNotWritten
	}
	return autopilotRuleFailed
}

func (r *Router) approvalsWriteAutopilotRule(ctx context.Context, p *PendingApproval, finalDecision string) approvalsRuleWrite {
	dir := r.store.RulesDir()
	if dir == "" {
		dir = resolveServerRulesDir()
	}
	if dir == "" {
		return approvalsRuleWrite{state: autopilotRuleFailed}
	}

	tc := &approvalsToolCall{Tool: p.Tool, Input: p.Input}
	if finalDecision != "allow" {
		rule := autopilotSynthesizeRule(tc, "deny", approvalsAutopilotBasePriority)
		if !autopilotRuleParses(rule) {
			return approvalsRuleWrite{}
		}
		allowName := ""
		if cond, _, exact := autopilotExactCondition(tc); exact {
			allowName = autopilotSynthesizeRuleWith(tc, "allow", approvalsAutopilotBasePriority, cond).name
		}
		return autopilotFinishWrite(rule.name, approvalsAutopilotBasePriority, autopilotAppendDroppingRule(dir, rule, allowName))
	}

	plan, ok := r.approvalsAlwaysAllowPlan(ctx, p)
	if !ok {
		return approvalsRuleWrite{}
	}
	rule := autopilotSynthesizeRuleWith(tc, "allow", plan.priority, plan.cond)
	if !autopilotRuleParses(rule) {
		return approvalsRuleWrite{}
	}
	return autopilotFinishWrite(rule.name, plan.priority, autopilotReplaceGuarded(dir, rule, plan.capability))
}

func autopilotFinishWrite(name string, priority int, res autopilotEditResult) approvalsRuleWrite {
	state := autopilotStateOf(res)
	if state == autopilotRuleNotWritten || state == autopilotRuleFailed {
		return approvalsRuleWrite{state: state}
	}
	return approvalsRuleWrite{name: name, priority: priority, state: state}
}

func autopilotRuleParses(rule autopilotSynthesizedRule) bool {
	parsed, err := rules.ParseRulesText(rule.content, autopilotRulesFile)
	return err == nil && len(parsed) == 1 && parsed[0].ID == rule.name
}

type autopilotSynthesizedRule struct {
	name    string
	content string
}

func autopilotHashStr(s string) string {
	var h uint32 = 5381
	for _, cu := range autopilotUTF16Units(s) {
		h = ((h << 5) + h) ^ uint32(cu)
	}
	return fmt.Sprintf("%08x", h)
}

func autopilotUTF16Units(s string) []uint16 {
	out := make([]uint16, 0, len(s))
	for _, r := range s {
		if r <= 0xFFFF {
			out = append(out, uint16(r))
			continue
		}
		r -= 0x10000
		out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
	}
	return out
}

func autopilotToolCapabilityFor(tool string) string {
	t := strings.ToLower(tool)
	containsAny := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(t, k) {
				return true
			}
		}
		return false
	}
	if containsAny("bash", "shell", "exec", "run") {
		return "execution"
	}
	if containsAny("read", "cat", "head", "tail") {
		return "read"
	}
	if containsAny("write", "edit", "multiedit", "create", "patch") {
		return "write"
	}
	if containsAny("glob", "grep", "find", "rg", "search") {
		return "search"
	}
	if containsAny("agent", "spawn", "subprocess") {
		return "agent"
	}
	if containsAny("fetch", "curl", "web", "http") {
		return "network"
	}
	return "execution"
}

type autopilotCondition struct {
	field string
	op    string
	value string
}

func autopilotInputString(input map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := input[k]; ok && v != nil {
			return autopilotJSString(v)
		}
	}
	return ""
}

func autopilotExtractCondition(tc *approvalsToolCall) autopilotCondition {
	input := tc.Input
	if input == nil {
		input = map[string]any{}
	}
	capability := autopilotToolCapabilityFor(tc.Tool)

	switch capability {
	case "execution":
		cmd := autopilotSliceRunes(strings.TrimSpace(autopilotInputString(input, "command", "cmd")), 80)
		if cmd == "" {
			cmd = tc.Tool
		}
		return autopilotCondition{field: "command", op: "CONTAINS", value: cmd}
	case "read", "write":
		p := strings.TrimSpace(autopilotInputString(input, "file_path", "path", "target"))
		if p == "" {
			p = "*"
		}
		return autopilotCondition{field: "path", op: "GLOB", value: p}
	case "search":
		pattern := autopilotSliceRunes(strings.TrimSpace(autopilotInputString(input, "pattern", "query")), 60)
		if pattern == "" {
			pattern = "*"
		}
		return autopilotCondition{field: "pattern", op: "CONTAINS", value: pattern}
	case "network":
		url := autopilotSliceRunes(strings.TrimSpace(autopilotInputString(input, "url", "query")), 80)
		if url == "" {
			url = "*"
		}
		return autopilotCondition{field: "url", op: "CONTAINS", value: url}
	}
	return autopilotCondition{field: "command", op: "CONTAINS", value: tc.Tool}
}

func autopilotSynthesizeRule(tc *approvalsToolCall, decision string, priority int) autopilotSynthesizedRule {
	return autopilotSynthesizeRuleWith(tc, decision, priority, autopilotExtractCondition(tc))
}

func autopilotRuleField(field string) string {
	switch field {
	case "url", "pattern":
		return "input." + field
	}
	return field
}

func autopilotSynthesizeRuleWith(tc *approvalsToolCall, decision string, priority int, cond autopilotCondition) autopilotSynthesizedRule {
	cond.field = autopilotRuleField(cond.field)
	capability := autopilotToolCapabilityFor(tc.Tool)
	kind := decision
	if cond.op == "EQUALS" {
		kind = decision + "-exact"
	}
	key := kind + ":" + capability + ":" + cond.field + ":" + cond.value
	hash := autopilotHashStr(key)
	name := "autopilot-" + kind + "-" + hash

	decisionUpper := "DENY"
	if decision == "allow" {
		decisionUpper = "ALLOW"
	}
	escapedValue := strings.ReplaceAll(cond.value, `\`, `\\`)
	escapedValue = strings.ReplaceAll(escapedValue, `"`, `\"`)
	message := "Autopilot: auto-allowed " + capability + "."
	if decision != "allow" {
		message = "Autopilot: auto-denied " + capability + "."
	}

	content := strings.Join([]string{
		"rule " + name + " {",
		"  enabled true",
		fmt.Sprintf("  priority %d", priority),
		"  severity info",
		"  " + decisionUpper + " " + capability,
		fmt.Sprintf(`  IF %s %s "%s"`, cond.field, cond.op, escapedValue),
		fmt.Sprintf(`  MESSAGE "%s"`, message),
		"}",
		"",
	}, "\n")

	return autopilotSynthesizedRule{name: name, content: content}
}

var autopilotFileMu sync.Mutex

const autopilotRulesFile = "autopilot.rules"

func autopilotWriteFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".autopilot-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

type autopilotEditResult int

const (
	editWrote autopilotEditResult = iota
	editUnchanged
	editRefused
	editFailed
)

func autopilotEditFile(dir string, edit func(existing string) (string, autopilotEditResult)) autopilotEditResult {
	autopilotFileMu.Lock()
	defer autopilotFileMu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return editFailed
	}
	path := filepath.Join(dir, autopilotRulesFile)
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return editFailed
	}
	updated, res := edit(string(data))
	if res != editWrote {
		return res
	}
	if autopilotWriteFileAtomic(path, []byte(updated)) != nil {
		return editFailed
	}
	return editWrote
}

func autopilotBlockRe(name string) *regexp.Regexp {
	return regexp.MustCompile(`rule ` + regexp.QuoteMeta(name) + ` \{[\s\S]*?\n\}\n?`)
}

func autopilotAppendBlock(existing string, rule autopilotSynthesizedRule) (string, autopilotEditResult) {
	if strings.Contains(existing, "rule "+rule.name+" {") {
		return existing, editUnchanged
	}
	return existing + rule.content, editWrote
}

func autopilotAppendRule(dir string, rule autopilotSynthesizedRule) bool {
	return autopilotEditFile(dir, func(existing string) (string, autopilotEditResult) {
		return autopilotAppendBlock(existing, rule)
	}) == editWrote
}

func autopilotAppendDroppingRule(dir string, rule autopilotSynthesizedRule, dropName string) autopilotEditResult {
	return autopilotEditFile(dir, func(existing string) (string, autopilotEditResult) {
		dropped := false
		if dropName != "" {
			if stripped := autopilotBlockRe(dropName).ReplaceAllString(existing, ""); stripped != existing {
				existing, dropped = stripped, true
			}
		}
		updated, res := autopilotAppendBlock(existing, rule)
		if dropped {
			return updated, editWrote
		}
		return updated, res
	})
}

func autopilotUpsertRule(dir string, rule autopilotSynthesizedRule) bool {
	return autopilotUpsertWith(dir, rule, false, nil) == editWrote
}

func autopilotReplaceRule(dir string, rule autopilotSynthesizedRule) bool {
	return autopilotUpsertWith(dir, rule, true, nil) == editWrote
}

func autopilotReplaceGuarded(dir string, rule autopilotSynthesizedRule, capability string) autopilotEditResult {
	return autopilotUpsertWith(dir, rule, true, func(existing string) bool {
		return autopilotHoldsApplicableDeny(existing, capability)
	})
}

func autopilotHoldsApplicableDeny(existing, capability string) bool {
	if strings.TrimSpace(existing) == "" {
		return false
	}
	parsed, err := rules.ParseRulesText(existing, autopilotRulesFile)
	if err != nil {
		return true
	}
	for _, pr := range parsed {
		if strings.HasPrefix(pr.ID, "autopilot-deny-") && approvalsTargetApplies(pr.Target, capability) {
			return true
		}
	}
	return false
}

func autopilotUpsertWith(dir string, rule autopilotSynthesizedRule, replaceWhenDifferent bool, refuse func(existing string) bool) autopilotEditResult {
	return autopilotEditFile(dir, func(existing string) (string, autopilotEditResult) {
		if refuse != nil && refuse(existing) {
			return existing, editRefused
		}
		blockRe := autopilotBlockRe(rule.name)
		found := blockRe.FindString(existing)
		if found == "" {
			return existing + rule.content, editWrote
		}
		if strings.TrimSpace(found) == strings.TrimSpace(rule.content) {
			return existing, editUnchanged
		}
		if !replaceWhenDifferent && autopilotPriorityOf(rule.content) <= autopilotPriorityOf(found) {
			return existing, editUnchanged
		}
		return blockRe.ReplaceAllString(existing, autopilotEscapeReplacement(rule.content)), editWrote
	})
}

func autopilotEscapeReplacement(s string) string {
	return strings.ReplaceAll(s, "$", "$$")
}

func autopilotPriorityOf(block string) int {
	m := autopilotPriorityRe().FindStringSubmatch(block)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

var autopilotPriorityRe = lazyRe(`(?m)^\s*priority\s+(\d+)`)

func autopilotSliceRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func autopilotJSString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case nil:
		return ""
	default:
		if b, err := json.Marshal(x); err == nil {
			return string(b)
		}
		return fmt.Sprintf("%v", x)
	}
}

func approvalsEncodeToolCall(tc *approvalsToolCall) string {
	if tc == nil {
		return "{}"
	}
	b, err := json.Marshal(tc)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func approvalsWireDecision(d Decision) string {
	if d == DecisionDeny {
		return "block"
	}
	return "allow"
}

func approvalsStoreDecision(wire string) Decision {
	if wire == "block" {
		return DecisionDeny
	}
	return DecisionAllow
}

func approvalsWriteConfirmFragment(w http.ResponseWriter, label, tool, border, suffix string) {
	fragment := fmt.Sprintf(
		`<div class="card" style="border-left: 4px solid %s; opacity: 0.7;"><p>%s: <code>%s</code>%s</p></div>`,
		approvalsHTMLEscape(border),
		approvalsHTMLEscape(label),
		approvalsHTMLEscape(tool),
		approvalsHTMLEscape(suffix),
	)
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(fragment))
}

func approvalsPromptValue(p *PendingApproval) any {
	if p == nil || p.Prompt == nil {
		return nil
	}
	return *p.Prompt
}

func approvalsHTMLEscape(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#39;",
	)
	return replacer.Replace(s)
}
