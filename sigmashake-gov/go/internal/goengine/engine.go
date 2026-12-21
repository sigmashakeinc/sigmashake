package goengine

import (
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/builtinowned"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

type EvalRequest struct {
	Tool                 string
	Input                json.RawMessage
	PID                  int
	RuleWriteEnforcement bool
	Cwd                  string
	NowMs                int64
	RelaxRuleIDs         func(ruleID string) bool
}

type EvalResponse struct {
	Result          *wire.EvalResult
	GuardCode       int
	FailSecureCount uint64
	Matched         bool
	Relaxed         bool
	NormalizedMatch bool
}

const oversizedInputReason = "Input exceeds 1MB limit"

const FailSecureReasonMarker = "unsafe pattern: rule fails secure"

const NormalizedReasonMarker = "matched after quote removal"

func normalizedReason(msg string) string {
	if msg == "" {
		return "[" + NormalizedReasonMarker + "]"
	}
	return msg + " [" + NormalizedReasonMarker + "]"
}

func failSecureReason(msg string) string {
	if msg == "" {
		return "[" + FailSecureReasonMarker + "]"
	}
	return msg + " [" + FailSecureReasonMarker + "]"
}

const pathOverflowReason = "path field too large or too deeply nested to check: blocked (fail closed)"

type RuleLoadReport struct {
	Enabled  int
	Accepted int
	Complete bool
}

type Engine struct {
	mu sync.RWMutex

	index     *RuleIndex
	ruleMeta  []engine.RuleMeta
	coversAll bool

	guards Guards

	regexCache RegexCache

	failSecureTotal atomic.Uint64

	pathRealOff atomic.Bool
}

func New() *Engine {
	return &Engine{
		regexCache: peekCache(),
	}
}

func (e *Engine) LoadRules(rules []db.Rule, meta []engine.RuleMeta, coversAll bool) error {
	_, err := e.LoadRulesWithReport(rules, meta, coversAll)
	return err
}

func (e *Engine) LoadRulesWithReport(rules []db.Rule, meta []engine.RuleMeta, coversAll bool) (RuleLoadReport, error) {
	n := len(rules)
	st := ruleLoad{
		n:            n,
		meta:         meta,
		applyWaivers: loadRulesApplyWaivers(rules),
		interner:     dataInterner{},
		indexRules:   make([]IndexRule, 0, n),
		report:       RuleLoadReport{Complete: coversAll},
		pathReal:     !e.pathRealOff.Load(),
	}
	rules = append(rules[:n:n], builtinowned.Rows(rules)...)
	for i, r := range rules {
		if r.Enabled != 0 {
			st.add(i, r)
		}
	}

	sortByPriority(st.indexRules)

	newIndex := BuildIndex(st.indexRules)

	e.mu.Lock()
	e.index = newIndex
	e.ruleMeta = meta
	e.coversAll = coversAll
	e.mu.Unlock()

	if st.report.Accepted != st.report.Enabled {
		st.report.Complete = false
	}
	return st.report, nil
}

type ruleLoad struct {
	n            int
	meta         []engine.RuleMeta
	interner     dataInterner
	indexRules   []IndexRule
	report       RuleLoadReport
	applyWaivers bool
	pathReal     bool
}

func (l *ruleLoad) add(i int, r db.Rule) {
	if i >= l.n {
		l.addBuiltin(r)
		return
	}
	l.report.Enabled++
	ir, accepted, indexed := indexRuleFor(r, l.metaAt(i), l.applyWaivers, l.interner)
	if !indexed {
		l.report.Complete = false
		return
	}
	if accepted {
		l.report.Accepted++
	} else {
		l.report.Complete = false
	}
	if l.pathReal {
		applyPathReal(&ir, r.Tags)
	}
	ir.YieldsToBlock = ownedAllowIndexed(&ir)
	l.indexRules = append(l.indexRules, ir)
}

func (l *ruleLoad) addBuiltin(r db.Rule) {
	ir, _, indexed := indexRuleFor(r, nil, l.applyWaivers, l.interner)
	if !indexed {
		return
	}
	ir.YieldsToBlock = true
	l.indexRules = append(l.indexRules, ir)
}

func (l *ruleLoad) metaAt(i int) *engine.RuleMeta {
	if len(l.meta) != l.n {
		return nil
	}
	return &l.meta[i]
}

func ownedAllowIndexed(ir *IndexRule) bool {
	if ir.Branches == nil {
		return ir.Decision == DecisionAllow && groupsUseOwnedOp(ir.Groups)
	}
	for i := range ir.Branches {
		if ir.Branches[i].Decision == DecisionAllow && groupsUseOwnedOp(ir.Branches[i].Groups) {
			return true
		}
	}
	return false
}

func loadRulesApplyWaivers(rules []db.Rule) bool {
	for _, r := range rules {
		if r.Enabled != 0 && hasExceptionsJSON(r) {
			return true
		}
	}
	return false
}

func groupsUseOwnedOp(groups []IndexGroup) bool {
	for _, g := range groups {
		for _, c := range g.Conditions {
			if c.Operator == OpOwnedEgress || c.Operator == OpOwnedEgressPipeShell {
				return true
			}
		}
	}
	return false
}

func knownField(name string) bool {
	switch name {
	case "command", "path", "content", "tool":
		return true
	}
	return strings.HasPrefix(name, "input.") && len(name) > len("input.")
}

func knownDecision(name string) bool {
	switch name {
	case "allow", "block", "log", "shadow", "ask", "force":
		return true
	}
	return false
}

func knownSeverity(name string) bool {
	switch name {
	case "error", "warning", "info":
		return true
	}
	return false
}

func knownTarget(name string) bool {
	switch name {
	case "execution", "read", "write", "edit", "search", "agent", "network", "any":
		return true
	}
	return false
}

func (e *Engine) CoversAll() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.coversAll
}

func (e *Engine) FailSecureTotal() uint64 {
	return e.failSecureTotal.Load()
}

func (e *Engine) Evaluate(req EvalRequest) EvalResponse {
	if requestTooLarge(req) {
		return blockResponse(0, wire.RuleIDGuardInputLimit, oversizedInputReason)
	}

	nowMs := req.NowMs
	if nowMs == 0 {
		nowMs = time.Now().UnixMilli()
	}

	fields := ExtractFields(req.Tool, req.Input)
	fieldArray := fields.FieldArray()

	hb := evalHardBlockBounded(req, fields)
	if hb.blocked {
		return hb.resp
	}

	if fields.PathOverflow {
		return blockResponse(0, wire.RuleIDGuardPathOverflow, pathOverflowReason)
	}

	guardResult := e.guards.Check(req.Tool, fields.Command, uint32(req.PID), nowMs)
	if guardResult != GuardAllow {
		return blockResponse(int(guardResult), guardRuleID(guardResult), guardReason(guardResult))
	}

	hookAsk := hb.hookAsk

	e.mu.RLock()
	idx := e.index
	e.mu.RUnlock()

	if idx == nil {
		return withHookConfigAsk(EvalResponse{Matched: false}, hookAsk)
	}

	capability := ClassifyCapability(req.Tool)
	call := &matchCall{idx: idx, capability: capability, fields: fieldArray,
		pathValues: fields.PathValues, customFields: extractCustomFieldsFor(idx, req.Input), cache: e.cacheOrDefault()}
	fillRealPaths(call, req, &fields)
	result, relaxed := e.matchRules(call, req.RelaxRuleIDs)

	if result.RuleIdx < 0 {
		return withHookConfigAsk(EvalResponse{Matched: false, Relaxed: relaxed, FailSecureCount: result.FailSecureCount}, hookAsk)
	}

	return withHookConfigAsk(ruleMatchResponse(result, relaxed), hookAsk)
}

func requestTooLarge(req EvalRequest) bool {
	return len(req.Input) > wire.MaxRequestBytes || len(req.Tool) > wire.MaxRequestBytes
}

func (e *Engine) cacheOrDefault() RegexCache {
	if e.regexCache == nil {
		return defaultRegexCache()
	}
	return e.regexCache
}

func fillRealPaths(call *matchCall, req EvalRequest, fields *Fields) {
	if call.idx.pathRealCaps&(1<<call.capability) == 0 {
		return
	}
	call.realPaths = realPaths(req.Tool, fields, req.Cwd)
	if len(fields.PathValues) == 0 {
		call.fields[FieldPathReal] = call.realPaths[fields.Path]
	}
}

func blockResponse(guardCode int, ruleID, reason string) EvalResponse {
	return EvalResponse{
		GuardCode: guardCode,
		Matched:   true,
		Result: &wire.EvalResult{
			Decision: wire.Block,
			RuleID:   ruleID,
			Reason:   reason,
		},
	}
}

func guardRuleID(guardResult GuardResult) string {
	switch guardResult {
	case GuardRateLimit:
		return wire.RuleIDGuardRate
	case GuardThrash:
		return wire.RuleIDGuardThrash
	}
	return wire.RuleIDGuardLoop
}

func ruleProtectBlock(floorOnly bool) (int, string, string) {
	if floorOnly {
		return -6, wire.RuleIDHardblockRuleSyncFloor, RuleSyncFloorReason
	}
	return -6, wire.RuleIDHardblockRuleProtect, RuleProtectReason
}

type symlinkForms struct {
	cmds, paths, plain []string
}

func evalHardBlock(req EvalRequest, fields Fields) (EvalResponse, symlinkForms, bool) {
	var budget scanBudget
	hardCode, floorOnly := evalHardBlockCode(req, fields, &budget)
	var forms symlinkForms
	if hardCode == HardBlockAllow || floorOnly {
		var lerr error
		hardCode, floorOnly, forms, lerr = evalHardBlockSymlink(req, fields, hardCode, floorOnly, &budget)
		if lerr != nil {
			return blockResponse(-5, wire.RuleIDHardblockSymlink, SymlinkUnresolvableReason), symlinkForms{}, true
		}
	}
	hardCode, ownReason := ownTamperBlock(hardCode, req.Tool, fields.Command, req.Cwd)
	if hardCode == HardBlockAllow {
		return EvalResponse{}, forms, false
	}
	code := -5
	ruleID := wire.RuleIDHardblockTamper
	reason := TamperProtectReason
	if hardCode == HardBlockTamperProtect {
		reason = tamperReason(req.Tool, fields, req.Cwd, forms.cmds, appendCopy(forms.paths, forms.plain), budget.hit, req.RuleWriteEnforcement)
		reason = ownReasonOr(ownReason, reason)
	}
	if hardCode == HardBlockRuleProtect {
		code, ruleID, reason = ruleProtectBlock(floorOnly)
	}
	return blockResponse(code, ruleID, reason), forms, true
}

func evalHardBlockSymlink(req EvalRequest, fields Fields, hardCode HardBlockCode, floorOnly bool, b *scanBudget) (HardBlockCode, bool, symlinkForms, error) {
	sv, err := symlinkVariantsAt(req.Tool, &fields, req.Cwd)
	if err != nil {
		return hardCode, floorOnly, symlinkForms{}, err
	}
	for _, p := range appendCopy(sv.paths, sv.plain) {
		hardCode, floorOnly = strongerHardBlock(req, fields.Command, p, hardCode, floorOnly, b)
	}
	for _, cmd := range sv.cmds {
		hardCode, floorOnly = strongerHardBlock(req, cmd, fields.Path, hardCode, floorOnly, b)
	}
	return hardCode, floorOnly, symlinkForms{cmds: sv.cmds, paths: sv.paths, plain: sv.plain}, nil
}

func strongerHardBlock(req EvalRequest, cmd, path string, hardCode HardBlockCode, floorOnly bool, b *scanBudget) (HardBlockCode, bool) {
	if c, fo := checkHardBlocksDetailCwdBudget(req.Tool, cmd, path, req.Cwd, req.RuleWriteEnforcement, b); hardBlockRank(c, fo) > hardBlockRank(hardCode, floorOnly) {
		return c, fo
	}
	return hardCode, floorOnly
}

func evalHardBlockCode(req EvalRequest, fields Fields, b *scanBudget) (HardBlockCode, bool) {
	hardCode, floorOnly := checkHardBlocksDetailCwdBudget(req.Tool, fields.Command, fields.Path, req.Cwd, req.RuleWriteEnforcement, b)
	for _, p := range fields.PathValues {
		if hardCode == HardBlockRuleProtect && !floorOnly {
			break
		}
		if c, fo := checkHardBlocksDetailCwdBudget(req.Tool, fields.Command, p, req.Cwd, req.RuleWriteEnforcement, b); hardBlockRank(c, fo) > hardBlockRank(hardCode, floorOnly) {
			hardCode, floorOnly = c, fo
		}
	}
	if hardCode == HardBlockAllow && configPatchBlocks(req.Tool, fields.Content) {
		hardCode = HardBlockTamperProtect
	}
	if hardCode == HardBlockAllow && SearchGlobNamesSecret(req.Tool, req.Input) {
		hardCode = HardBlockTamperProtect
	}
	return hardCode, floorOnly
}

func guardReason(guardResult GuardResult) string {
	switch guardResult {
	case GuardLoop:
		return "loop guard: identical command repeated too many times"
	case GuardRateLimit:
		return "rate limit: too many tool calls from this process"
	case GuardThrash:
		return "thrash guard: similar commands repeating — possible agent loop"
	}
	return ""
}

func ruleMatchResponse(result IndexEvalResult, relaxed bool) EvalResponse {
	r := result.Rule
	er := &wire.EvalResult{
		Decision: DecisionString(result.decision()),
		RuleID:   r.ID,
		Reason:   result.message(),
		Webhook:  r.Webhook,
	}
	if result.FailSecureRule {
		er.Reason = failSecureReason(er.Reason)
	}
	if result.Normalized {
		er.Reason = normalizedReason(er.Reason)
	}
	if sub := result.substitute(); len(sub) > 0 {
		er.Substitute = rawJSONString(sub)
	}
	if len(r.Run) > 0 {
		er.Run = rawJSONString(r.Run)
	}

	return EvalResponse{
		Result:          er,
		Matched:         true,
		Relaxed:         relaxed,
		FailSecureCount: result.FailSecureCount,
		NormalizedMatch: result.Normalized,
	}
}

func tamperReason(tool string, fields Fields, cwd string, symCmds, symPaths []string, tooLarge, rw bool) string {
	reason := TamperReasonCwd(tool, fields.Command, cwd)
	if reason != TamperProtectReason {
		return reason
	}
	if r := dataFileReason(tool, fields, cwd); r != "" {
		return r
	}
	if configWriteBlockedAny(tool, fields.Command, fields.Path, fields.PathValues) || configPatchBlocks(tool, fields.Content) {
		return ConfigWriteReason
	}
	if r := tamperReasonSymlink(tool, fields, symCmds, symPaths); r != "" {
		return r
	}
	if tooLarge {
		return ScanTooLargeReason
	}
	return tamperPartReason(tool, fields.Command, cwd, reason, rw)
}

func dataFileReason(tool string, fields Fields, cwd string) string {
	cmd, path, values := fields.Command, fields.Path, fields.PathValues
	switch {
	case stateWriteBlockedAnyCwd(tool, cmd, path, values, cwd):
		return StateWriteReason
	case switchNamed(fields) && switchWriteBlockedAnyCwd(tool, cmd, path, values, cwd):
		return SwitchWriteReason
	case netAllowWriteBlockedAnyCwd(tool, cmd, path, values, cwd):
		return NetAllowWriteReason
	case switchWriteBlockedAnyCwd(tool, cmd, path, values, cwd):
		return SwitchWriteReason
	case streamLiveWriteBlockedAnyCwd(tool, cmd, path, values, cwd):
		return StreamLiveWriteReason
	}
	return ""
}

func switchNamed(fields Fields) bool {
	text := strings.ToLower(fields.Command + "\n" + fields.Path + "\n" + strings.Join(fields.PathValues, "\n"))
	if strings.Contains(text, "network-allow-all.json") {
		return false
	}
	for _, n := range switchWriteNames {
		if strings.Contains(text, n[strings.LastIndexByte(n, '/')+1:]) {
			return true
		}
	}
	return false
}

func tamperReasonSymlink(tool string, fields Fields, symCmds, symPaths []string) string {
	sym := symlinkCalls(&fields, symCmds, symPaths)
	for _, k := range sym {
		if stateWriteBlocksIn(stateWriteNames, tool, k.cmd, k.path) {
			return StateWriteReason
		}
		if stateWriteBlocksIn(netAllowWriteNames, tool, k.cmd, k.path) {
			return NetAllowWriteReason
		}
		if stateWriteBlocksIn(switchWriteNames, tool, k.cmd, k.path) {
			return SwitchWriteReason
		}
		if stateWriteBlocksIn(streamLiveWriteNames, tool, k.cmd, k.path) {
			return StreamLiveWriteReason
		}
	}
	if r := linkReason(tool, fields.Command); r != "" {
		return r
	}
	for _, k := range sym {
		if r := linkReason(tool, k.cmd); r != "" {
			return r
		}
	}
	return ""
}

type matchCall struct {
	idx          *RuleIndex
	capability   uint8
	fields       [NumFields]string
	normCmd      string
	normDone     bool
	pathValues   []string
	realPaths    map[string]string
	customFields map[string]string
	cache        RegexCache
}

func (c *matchCall) normalized() string {
	if !c.normDone {
		c.normCmd, c.normDone = quoteNormalize(c.fields[FieldCommand]), true
	}
	return c.normCmd
}

func (c *matchCall) match(fields [NumFields]string, skip skipFn) IndexEvalResult {
	return matchFieldsReal(c.idx, c.capability, fields, c.pathValues, c.realPaths, c.customFields, c.cache, skip)
}

func (e *Engine) matchOnce(c *matchCall, skip skipFn) IndexEvalResult {
	res := c.match(c.fields, skip)
	if rawBlock := res.RuleIdx >= 0 && res.decision() == DecisionBlock; !rawBlock {
		if nc := c.normalized(); nc != "" {
			fields := c.fields
			fields[FieldCommand] = nc
			res = stricterVerdict(res, c.match(fields, skip))
		}
	}
	e.failSecureTotal.Add(res.FailSecureCount)
	return res
}

func matchFields(
	idx *RuleIndex,
	capability uint8,
	fieldArray [NumFields]string,
	pathValues []string,
	customFields map[string]string,
	cache RegexCache,
	skip skipFn,
) IndexEvalResult {
	return matchFieldsReal(idx, capability, fieldArray, pathValues, nil, customFields, cache, skip)
}

func matchFieldsReal(
	idx *RuleIndex,
	capability uint8,
	fieldArray [NumFields]string,
	pathValues []string,
	reals map[string]string,
	customFields map[string]string,
	cache RegexCache,
	skip skipFn,
) IndexEvalResult {
	if len(pathValues) > 0 {
		return idx.evaluateMultiPathReal(capability, fieldArray, pathValues, reals, customFields, cache, skip)
	}
	return idx.Evaluate(capability, fieldArray, customFields, cache, skip)
}

func stricterVerdict(raw, norm IndexEvalResult) IndexEvalResult {
	total := max(raw.FailSecureCount, norm.FailSecureCount)
	if norm.RuleIdx < 0 || isPermissiveDecision(norm.decision()) {
		raw.FailSecureCount = total
		return raw
	}
	rawRank := 0
	if raw.RuleIdx >= 0 {
		rawRank = restrictiveRank(raw.decision())
	}
	if restrictiveRank(norm.decision()) <= rawRank {
		raw.FailSecureCount = total
		return raw
	}
	norm.FailSecureCount = total
	norm.Normalized = true
	return norm
}

func (e *Engine) matchRules(c *matchCall, relax func(string) bool) (IndexEvalResult, bool) {
	result := e.matchOnce(c, skipFn{})
	if relax == nil || result.RuleIdx < 0 || result.decision() != DecisionAsk || !relax(result.Rule.ID) {
		return result, false
	}
	first := result.FailSecureCount
	winner := result.Rule
	result = e.matchOnce(c, skipFn{func(r *IndexRule) bool { return r == winner || isRelaxable(r, relax) }})
	result.FailSecureCount += first
	return result, true
}

func isRelaxable(r *IndexRule, relax func(string) bool) bool {
	return askOnly(r) && relax(r.ID)
}

func (e *Engine) ResetGuards() {
	e.guards.mu.Lock()
	e.guards.loop = LoopGuard{}
	e.guards.rate = RateLimiter{}
	e.guards.thrash = ThrashDetector{}
	e.guards.mu.Unlock()
}

func (e *Engine) SetRegexCache(c RegexCache) {
	e.mu.Lock()
	e.regexCache = c
	e.mu.Unlock()
}

func rawJSONString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

func convertWireGroups(wire []WireGroup) []IndexGroup {
	out := make([]IndexGroup, 0, len(wire))
	for _, wg := range wire {
		ig := IndexGroup{}
		for _, wc := range wg.Conditions {
			field, customKey := fieldNameToInt(wc.Field)
			op := opNameToInt(wc.Operator)
			if op == 0xFF {
				continue
			}
			ig.Conditions = append(ig.Conditions, IndexCondition{
				Field:     field,
				Operator:  op,
				Negate:    wc.Negate,
				Value:     wc.Value,
				CustomKey: customKey,
			})
		}
		if len(ig.Conditions) > 0 {
			out = append(out, ig)
		}
	}
	return out
}

func sortByPriority(rules []IndexRule) {
	for i := 1; i < len(rules); i++ {
		j := i
		for j > 0 && rules[j].Priority > rules[j-1].Priority {
			rules[j], rules[j-1] = rules[j-1], rules[j]
			j--
		}
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
