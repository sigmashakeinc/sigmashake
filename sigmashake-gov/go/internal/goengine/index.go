package goengine

import (
	"encoding/json"
	"math/bits"
	"sort"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

type IndexCondition struct {
	Value     string
	CustomKey string
	Data      *compiledData
	Field     uint8
	Operator  uint8
	Negate    bool
	Inner     uint8
}

type IndexGroup struct {
	Conditions []IndexCondition
}

type IndexBranch struct {
	Decision   int
	CapMask    uint8
	Message    string
	Substitute json.RawMessage
	Groups     []IndexGroup
}

type IndexRule struct {
	ID            string
	Groups        []IndexGroup
	Branches      []IndexBranch
	Message       string
	Substitute    json.RawMessage
	Run           json.RawMessage
	Webhook       string
	Waivers       []IndexWaiver
	Decision      int
	Severity      int
	Priority      uint8
	Target        uint8
	YieldsToBlock bool
	canBlock      bool
	pathReal      bool
	pathRealMask  uint8
}

func (r *IndexRule) capMask() uint8 {
	if r.Branches == nil {
		return TargetToCapMask(r.Target)
	}
	var mask uint8
	for i := range r.Branches {
		mask |= r.Branches[i].CapMask
	}
	return mask
}

const emptySlot uint32 = 1<<32 - 1

type equalsEntry struct {
	value    string
	keyHash  uint64
	ruleIdx  uint32
	field    uint8
	priority uint8
}

type equalsTable struct {
	slots     []equalsEntry
	mask      uint64
	fieldMask uint8
}

func newEqualsTable(capacity int) *equalsTable {
	if capacity == 0 {
		return &equalsTable{}
	}
	cap2 := 16
	for cap2 < capacity {
		cap2 *= 2
	}
	slots := make([]equalsEntry, cap2)
	for i := range slots {
		slots[i].ruleIdx = emptySlot
	}
	return &equalsTable{
		slots: slots,
		mask:  uint64(cap2) - 1,
	}
}

func hashFieldValue(field uint8, value string) uint64 {
	var buf [1]byte
	buf[0] = field
	h := wyhashBytes(buf[:])
	return h ^ wyhashBytes([]byte(value))
}

func (t *equalsTable) insert(e equalsEntry) {
	if len(t.slots) == 0 {
		return
	}
	idx := e.keyHash & t.mask
	for {
		s := &t.slots[idx]
		if s.ruleIdx == emptySlot {
			*s = e
			t.fieldMask |= 1 << e.field
			return
		}
		if s.field == e.field && s.keyHash == e.keyHash && s.value == e.value {
			if e.priority > s.priority {
				*s = e
			}
			return
		}
		idx = (idx + 1) & t.mask
	}
}

func (t *equalsTable) lookup(field uint8, value string) (equalsEntry, bool) {
	if len(t.slots) == 0 {
		return equalsEntry{}, false
	}
	if t.fieldMask&(1<<field) == 0 {
		return equalsEntry{}, false
	}
	h := hashFieldValue(field, value)
	idx := h & t.mask
	for {
		s := &t.slots[idx]
		if s.ruleIdx == emptySlot {
			return equalsEntry{}, false
		}
		if s.field == field && s.keyHash == h && s.value == value {
			return *s, true
		}
		idx = (idx + 1) & t.mask
	}
}

type scanEntry struct {
	ruleIdx    uint32
	priority   uint8
	firstByte  byte
	secondByte byte
}

type targetBucket struct {
	equals    equalsTable
	scanRules []scanEntry
}

type RuleIndex struct {
	buckets      [NumCaps]targetBucket
	rules        []IndexRule
	customKeys   map[string]struct{}
	pathRealCaps uint8
	usesCustom   bool
}

func (idx *RuleIndex) UsesCustomFields() bool {
	return idx.usesCustom
}

func collectCustomKeys(keys map[string]struct{}, groups []IndexGroup) {
	for gi := range groups {
		conds := groups[gi].Conditions
		for ci := range conds {
			if conds[ci].Field == FieldCustomByte && conds[ci].CustomKey != "" {
				keys[conds[ci].CustomKey] = struct{}{}
			}
		}
	}
}

func collectRuleCustomKeys(keys map[string]struct{}, r *IndexRule) {
	collectCustomKeys(keys, r.Groups)
	for bi := range r.Branches {
		collectCustomKeys(keys, r.Branches[bi].Groups)
	}
	for wi := range r.Waivers {
		collectCustomKeys(keys, r.Waivers[wi].Groups)
	}
}

func conditionsUseCustom(groups []IndexGroup) bool {
	for gi := range groups {
		conds := groups[gi].Conditions
		for ci := range conds {
			if conds[ci].Field == FieldCustomByte || conds[ci].CustomKey != "" {
				return true
			}
		}
	}
	return false
}

func ruleUsesCustom(r *IndexRule) bool {
	if conditionsUseCustom(r.Groups) {
		return true
	}
	for bi := range r.Branches {
		if conditionsUseCustom(r.Branches[bi].Groups) {
			return true
		}
	}
	for wi := range r.Waivers {
		if conditionsUseCustom(r.Waivers[wi].Groups) {
			return true
		}
	}
	return false
}

func isPureEquals(r *IndexRule) bool {
	if len(r.Groups) != 1 || len(r.Waivers) > 0 {
		return false
	}
	g := &r.Groups[0]
	if len(g.Conditions) != 1 {
		return false
	}
	c := &g.Conditions[0]
	return c.Operator == OpEquals && !c.Negate && c.Field <= FieldTool
}

func rulePrefilterBytes(r *IndexRule) (byte, byte) {
	if len(r.Groups) != 1 {
		return 0, 0
	}
	g := &r.Groups[0]
	if len(g.Conditions) != 1 {
		return 0, 0
	}
	c := &g.Conditions[0]
	if c.Negate || c.Field == FieldCustomByte {
		return 0, 0
	}
	switch c.Operator {
	case OpContains, OpEquals, OpStartsWith, OpEndsWith, OpWord, OpLineContains:
	default:
		return 0, 0
	}
	if len(c.Value) == 0 || c.Value[0] == 0 {
		return 0, 0
	}
	first := c.Value[0]
	second := byte(0)
	if len(c.Value) >= 2 {
		second = c.Value[1]
	}
	return first, second
}

func BuildIndex(rules []IndexRule) *RuleIndex {
	idx := &RuleIndex{rules: rules}
	customKeys := make(map[string]struct{})

	for i := range rules {
		rules[i].canBlock = hasBlockDecision(&rules[i])
		if rules[i].pathReal {
			idx.pathRealCaps |= rules[i].pathRealMask
		}
		if ruleUsesCustom(&rules[i]) {
			idx.usesCustom = true
		}
		collectRuleCustomKeys(customKeys, &rules[i])
	}
	if len(customKeys) > 0 {
		idx.customKeys = customKeys
	}
	eqCounts, scanCounts := buildIndexCounts(rules)

	for cap := 0; cap < int(NumCaps); cap++ {
		eqCap := 0
		if eqCounts[cap] > 0 {
			eqCap = eqCounts[cap]*3/2 + 1
		}
		idx.buckets[cap] = targetBucket{
			equals:    *newEqualsTable(eqCap),
			scanRules: make([]scanEntry, 0, scanCounts[cap]),
		}
	}

	for i := range rules {
		buildIndexAddRule(idx, rules, i)
	}

	for cap := 0; cap < int(NumCaps); cap++ {
		entries := idx.buckets[cap].scanRules
		sort.SliceStable(entries, func(a, b int) bool {
			return entries[a].priority > entries[b].priority
		})
	}

	return idx
}

func buildIndexCounts(rules []IndexRule) (eqCounts, scanCounts [NumCaps]int) {
	for i := range rules {
		r := &rules[i]
		capMask := r.capMask()
		isEq := isPureEquals(r)
		for cap := uint8(0); cap < NumCaps; cap++ {
			if capMask&(1<<cap) == 0 {
				continue
			}
			if isEq {
				eqCounts[cap]++
			} else {
				scanCounts[cap]++
			}
		}
	}
	return eqCounts, scanCounts
}

func buildIndexAddRule(idx *RuleIndex, rules []IndexRule, i int) {
	r := &rules[i]
	capMask := r.capMask()
	isEq := isPureEquals(r)

	for cap := uint8(0); cap < NumCaps; cap++ {
		if capMask&(1<<cap) == 0 {
			continue
		}
		bucket := &idx.buckets[cap]
		if isEq {
			c := &r.Groups[0].Conditions[0]
			entry := equalsEntry{
				field:    c.Field,
				keyHash:  hashFieldValue(c.Field, c.Value),
				value:    c.Value,
				ruleIdx:  uint32(i),
				priority: r.Priority,
			}
			bucket.equals.insert(entry)
		} else {
			fb, sb := rulePrefilterBytes(r)
			bucket.scanRules = append(bucket.scanRules, scanEntry{
				ruleIdx:    uint32(i),
				priority:   r.Priority,
				firstByte:  fb,
				secondByte: sb,
			})
		}
	}
}

type IndexEvalResult struct {
	RuleIdx         int
	Rule            *IndexRule
	FailSecureCount uint64
	Branch          int
	FailSecureRule  bool
	Normalized      bool
}

func (res IndexEvalResult) decision() int {
	if res.Rule == nil {
		return DecisionAllow
	}
	if res.Branch > 0 {
		return res.Rule.Branches[res.Branch-1].Decision
	}
	return res.Rule.Decision
}

func (res IndexEvalResult) message() string {
	if res.Branch > 0 {
		if m := res.Rule.Branches[res.Branch-1].Message; m != "" {
			return m
		}
	}
	return res.Rule.Message
}

func (res IndexEvalResult) substitute() json.RawMessage {
	if res.Branch > 0 {
		return res.Rule.Branches[res.Branch-1].Substitute
	}
	return res.Rule.Substitute
}

var NoMatch = IndexEvalResult{RuleIdx: -1}

func (idx *RuleIndex) Evaluate(
	capability uint8,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
	skip ...skipFn,
) IndexEvalResult {
	sk := firstSkip(skip)
	if int(capability) >= NumCaps {
		return NoMatch
	}

	var st scanState
	st.bestPriority, st.best.ruleIdx = idx.equalsBest(capability, fields, sk)
	st.deferred.ruleIdx = -1

	idx.scanRules(&st, capability, &fields, customFields, cache, sk)

	return idx.scanResult(&st, capability, fields, customFields, cache, sk)
}

type scanState struct {
	best         scanPick
	deferred     scanPick
	bestPriority int
	fs           uint64
}

func (idx *RuleIndex) scanRules(
	st *scanState,
	capability uint8,
	fields *[NumFields]string,
	customFields map[string]string,
	cache RegexCache,
	sk skipFn,
) {
	var pf scanPrefilter
	for _, se := range idx.buckets[capability].scanRules {
		if int(se.priority) <= st.bestPriority {
			break
		}
		if pf.rejects(se, fields) {
			continue
		}
		r := &idx.rules[se.ruleIdx]
		if sk.skips(r) {
			continue
		}

		m := matchScanRule(r, int(se.ruleIdx), capability, *fields, customFields, cache)
		st.fs += m.fs
		if m.ok && idx.scanTake(st, r, m, capability, fields, sk) {
			break
		}
	}
}

func (idx *RuleIndex) scanTake(
	st *scanState,
	r *IndexRule,
	m scanMatch,
	capability uint8,
	fields *[NumFields]string,
	sk skipFn,
) bool {
	if st.deferred.ruleIdx >= 0 && isPermissiveDecision(m.dec) {
		return false
	}
	if st.deferred.ruleIdx < 0 && m.pick.branch > 0 && isPermissiveDecision(m.dec) {
		st.deferred = m.pick
		st.bestPriority, st.best = idx.restrictiveEqualsBest(capability, *fields, sk)
		return false
	}
	st.bestPriority, st.best = int(r.Priority), m.pick
	return true
}

func (idx *RuleIndex) scanResult(
	st *scanState,
	capability uint8,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
	sk skipFn,
) IndexEvalResult {
	best := st.best
	if best.ruleIdx < 0 {
		best = st.deferred
	}
	if best.ruleIdx < 0 {
		return IndexEvalResult{RuleIdx: -1, FailSecureCount: st.fs}
	}
	if idx.rules[best.ruleIdx].YieldsToBlock {
		if blk, ok := idx.blockingMatch(capability, fields, customFields, cache, sk); ok {
			blk.FailSecureCount += st.fs
			return blk
		}
	}
	return IndexEvalResult{
		RuleIdx:         best.ruleIdx,
		Rule:            &idx.rules[best.ruleIdx],
		FailSecureCount: st.fs,
		FailSecureRule:  best.failSecure,
		Branch:          best.branch,
	}
}

type scanMatch struct {
	ok   bool
	pick scanPick
	dec  int
	fs   uint64
}

func matchScanRule(
	r *IndexRule,
	ruleIdx int,
	capability uint8,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
) scanMatch {
	matched, branch, fs, groupFS := ruleMatchBranch(r, capability, fields, customFields, cache)
	if matched && len(r.Waivers) > 0 && ruleWaived(r, fields, customFields, cache) {
		matched = false
	}
	return scanMatch{ok: matched, pick: scanPick{ruleIdx, branch, groupFS}, dec: branchDecision(r, branch), fs: fs}
}

type scanPick struct {
	ruleIdx    int
	branch     int
	failSecure bool
}

func hasBlockDecision(r *IndexRule) bool {
	if r.Branches == nil {
		return isBlockDecision(r.Decision)
	}
	for i := range r.Branches {
		if isBlockDecision(r.Branches[i].Decision) {
			return true
		}
	}
	return false
}

func isBlockDecision(d int) bool { return d == DecisionBlock || d == DecisionForce }

func skipNoBlock(r *IndexRule) bool { return !r.canBlock || r.YieldsToBlock }

func (idx *RuleIndex) blockingMatch(
	capability uint8,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
	sk skipFn,
) (IndexEvalResult, bool) {
	base := blockSkip(sk)
	skip := base
	var ps *passedSkip
	var fs uint64
	for {
		res := idx.Evaluate(capability, fields, customFields, cache, skip)
		fs += res.FailSecureCount
		if res.RuleIdx < 0 {
			return res, false
		}
		if isBlockDecision(res.decision()) {
			res.FailSecureCount = fs
			return res, true
		}
		if ps == nil {
			ps = &passedSkip{base: base}
			skip = skipFn{ps.skip}
		}
		ps.passed = append(ps.passed, res.Rule)
	}
}

func blockSkip(sk skipFn) skipFn {
	if sk.f == nil {
		return skipFn{skipNoBlock}
	}
	return skipFn{func(r *IndexRule) bool { return skipNoBlock(r) || sk.f(r) }}
}

type passedSkip struct {
	passed []*IndexRule
	base   skipFn
}

func (p *passedSkip) skip(r *IndexRule) bool {
	for _, q := range p.passed {
		if q == r {
			return true
		}
	}
	return p.base.skips(r)
}

func (idx *RuleIndex) restrictiveEqualsBest(capability uint8, fields [NumFields]string, sk skipFn) (int, scanPick) {
	skipPermissive := skipFn{func(r *IndexRule) bool { return sk.skips(r) || isPermissiveDecision(r.Decision) }}
	pri, ruleIdx := idx.equalsBest(capability, fields, skipPermissive)
	return pri, scanPick{ruleIdx: ruleIdx}
}

type scanPrefilter struct {
	bytePresent [32]uint8
	byteBuilt   bool
	pairPresent [pairBytes]uint8
	pairBuilt   bool
}

func (p *scanPrefilter) rejects(se scanEntry, fields *[NumFields]string) bool {
	if se.firstByte == 0 {
		return false
	}
	if !p.byteBuilt {
		p.bytePresent = buildBytePresent(*fields)
		p.byteBuilt = true
	}
	fb := se.firstByte
	if p.bytePresent[fb>>3]&(1<<(fb&7)) == 0 {
		return true
	}
	if se.secondByte == 0 {
		return false
	}
	if !p.pairBuilt {
		p.pairPresent = buildPairPresent(*fields)
		p.pairBuilt = true
	}
	pair := uint16(se.firstByte) | uint16(se.secondByte)<<8
	bit := pair & pairMask
	return p.pairPresent[bit>>3]&(1<<(bit&7)) == 0
}

type skipFn struct {
	f func(r *IndexRule) bool
}

func (s skipFn) skips(r *IndexRule) bool {
	return s.f != nil && s.f(r)
}

func firstSkip(skip []skipFn) skipFn {
	if len(skip) == 0 {
		return skipFn{}
	}
	return skip[0]
}

func (idx *RuleIndex) equalsBest(capability uint8, fields [NumFields]string, sk skipFn) (int, int) {
	bestPriority, bestRuleIdx := -1, -1
	eq := &idx.buckets[capability].equals
	if len(eq.slots) == 0 {
		return bestPriority, bestRuleIdx
	}
	for f := uint8(0); f < NumFields; f++ {
		if eq.fieldMask&(1<<f) == 0 {
			continue
		}
		entry, ok := eq.lookup(f, fields[f])
		if ok && sk.skips(&idx.rules[entry.ruleIdx]) {
			entry, ok = idx.equalsRunnerUp(capability, f, fields[f], sk)
		}
		if ok && int(entry.priority) > bestPriority {
			bestPriority = int(entry.priority)
			bestRuleIdx = int(entry.ruleIdx)
		}
	}
	return bestPriority, bestRuleIdx
}

func (idx *RuleIndex) equalsRunnerUp(
	capability, field uint8,
	value string,
	skip skipFn,
) (equalsEntry, bool) {
	best := equalsEntry{ruleIdx: emptySlot}
	for i := range idx.rules {
		r := &idx.rules[i]
		if TargetToCapMask(r.Target)&(1<<capability) == 0 || !isPureEquals(r) || skip.skips(r) {
			continue
		}
		c := &r.Groups[0].Conditions[0]
		if c.Field != field || c.Value != value {
			continue
		}
		if best.ruleIdx == emptySlot || r.Priority > best.priority {
			best = equalsEntry{field: field, value: value, ruleIdx: uint32(i), priority: r.Priority}
		}
	}
	return best, best.ruleIdx != emptySlot
}

func (idx *RuleIndex) EvaluateMultiPath(
	capability uint8,
	fields [NumFields]string,
	paths []string,
	customFields map[string]string,
	cache RegexCache,
	skip ...skipFn,
) IndexEvalResult {
	return idx.evaluateMultiPathReal(capability, fields, paths, nil, customFields, cache, skip...)
}

func (idx *RuleIndex) evaluateMultiPathReal(
	capability uint8,
	fields [NumFields]string,
	paths []string,
	reals map[string]string,
	customFields map[string]string,
	cache RegexCache,
	skip ...skipFn,
) IndexEvalResult {
	acc := multiPathAcc{best: NoMatch, permissiveAll: true}

	for _, p := range paths {
		fields[FieldPath] = p
		fields[FieldPathReal] = reals[p]
		acc.add(idx.Evaluate(capability, fields, customFields, cache, skip...))
	}

	return acc.result()
}

type multiPathAcc struct {
	totalFS       uint64
	best          IndexEvalResult
	permLow       IndexEvalResult
	permissiveAll bool
	havePerm      bool
}

func (a *multiPathAcc) add(res IndexEvalResult) {
	a.totalFS += res.FailSecureCount
	switch {
	case res.RuleIdx < 0:
		a.permissiveAll = false
	case isPermissiveDecision(res.decision()):
		if !a.havePerm ||
			res.Rule.Priority < a.permLow.Rule.Priority ||
			(res.Rule.Priority == a.permLow.Rule.Priority && res.RuleIdx < a.permLow.RuleIdx) {
			a.permLow = res
			a.havePerm = true
		}
	default:
		a.permissiveAll = false
		if betterRestrictive(res, a.best) {
			a.best = res
		}
	}
}

func (a *multiPathAcc) result() IndexEvalResult {
	switch {
	case a.best.RuleIdx >= 0:
		a.best.FailSecureCount = a.totalFS
		return a.best
	case a.permissiveAll && a.havePerm:
		a.permLow.FailSecureCount = a.totalFS
		return a.permLow
	}
	return IndexEvalResult{RuleIdx: -1, FailSecureCount: a.totalFS}
}

func isPermissiveDecision(d int) bool {
	switch d {
	case DecisionBlock, DecisionForce, DecisionAsk:
		return false
	}
	return true
}

func restrictiveRank(d int) int {
	switch d {
	case DecisionBlock:
		return 3
	case DecisionForce:
		return 2
	case DecisionAsk:
		return 1
	}
	return 0
}

func restrictiveBeats(a, b IndexEvalResult) bool {
	if ra, rb := restrictiveRank(a.decision()), restrictiveRank(b.decision()); ra != rb {
		return ra > rb
	}
	if a.Rule.Priority != b.Rule.Priority {
		return a.Rule.Priority > b.Rule.Priority
	}
	return a.RuleIdx < b.RuleIdx
}

func betterRestrictive(cand, cur IndexEvalResult) bool {
	if cand.RuleIdx < 0 {
		return false
	}
	if cur.RuleIdx < 0 {
		return true
	}
	return restrictiveBeats(cand, cur)
}

const (
	pairBits  = 8192
	pairBytes = pairBits / 8
	pairMask  = uint16(pairBits - 1)
)

func buildBytePresent(fields [NumFields]string) [32]uint8 {
	var bp [32]uint8
	for _, f := range fields {
		for i := 0; i < len(f); i++ {
			b := f[i]
			bp[b>>3] |= 1 << (b & 7)
		}
	}
	return bp
}

func buildPairPresent(fields [NumFields]string) [pairBytes]uint8 {
	var pp [pairBytes]uint8
	for _, f := range fields {
		for i := 0; i+1 < len(f); i++ {
			pair := uint16(f[i]) | uint16(f[i+1])<<8
			bit := pair & pairMask
			pp[bit>>3] |= 1 << (bit & 7)
		}
	}
	return pp
}

func ruleMatchesDetail(
	r *IndexRule,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
) (matched bool, totalFS uint64, failSecure bool) {
	return groupsMatchDetail(r.Groups, !isPermissiveDecision(r.Decision), fields, customFields, cache)
}

func groupsMatchDetail(
	groups []IndexGroup,
	blocking bool,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
) (matched bool, totalFS uint64, failSecure bool) {
	for i := range groups {
		groupOK, fs := groupMatches(&groups[i], blocking, fields, customFields, cache)
		totalFS += fs
		if groupOK {
			return true, totalFS, blocking && fs > 0
		}
	}
	return false, totalFS, false
}

func groupMatches(
	g *IndexGroup,
	blocking bool,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
) (bool, uint64) {
	var totalFS uint64
	for j := range g.Conditions {
		c := &g.Conditions[j]

		var fieldVal string
		if c.Field < NumFields {
			fieldVal = fields[c.Field]
		} else if c.Field == FieldCustomByte && c.CustomKey != "" {
			if customFields != nil {
				fieldVal = customFields[c.CustomKey]
			}
		}

		result, fs := matchIndexCondition(c, fieldVal, cache)
		if fs != 0 {
			totalFS += fs
			result = boolResult(blocking)
		}
		if result == MatchFalse {
			return false, totalFS
		}
	}
	return true, totalFS
}

type WireGroup struct {
	Conditions []WireCondition
	Branch     *rules.BranchRef
}

type WireCondition struct {
	Field    string
	Operator string
	Value    string
	Negate   bool
	Data     *rules.DataRef
}

func fieldNameToInt(name string) (field uint8, customKey string) {
	switch name {
	case "command":
		return FieldCommand, ""
	case "path":
		return FieldPath, ""
	case "content":
		return FieldContent, ""
	case "tool":
		return FieldTool, ""
	}
	if len(name) > 6 && name[:6] == "input." {
		return FieldCustomByte, name[6:]
	}
	return FieldCustomByte, name
}

func opNameToInt(name string) uint8 {
	if op, ok := opNameMatchToInt(name); ok {
		return op
	}
	switch name {
	case "LENGTH_GT":
		return OpLengthGt
	case "LENGTH_LT":
		return OpLengthLt
	case "TOKENS_GT":
		return OpTokensGt
	case "TOKENS_LT":
		return OpTokensLt
	case "THREAT_MATCH":
		return OpThreatMatch
	case "THREAT_MATCH_ASK":
		return OpThreatMatchAsk
	}
	return dataOpNameToInt(name)
}

func opNameMatchToInt(name string) (uint8, bool) {
	switch name {
	case "CONTAINS":
		return OpContains, true
	case "GLOB":
		return OpGlob, true
	case "REGEX":
		return OpRegex, true
	case "STARTS_WITH":
		return OpStartsWith, true
	case "ENDS_WITH":
		return OpEndsWith, true
	case "EQUALS":
		return OpEquals, true
	case "WORD":
		return OpWord, true
	case "LINE_CONTAINS":
		return OpLineContains, true
	case "LINE_REGEX":
		return OpLineRegex, true
	}
	return 0, false
}

func targetNameToInt(name string) uint8 {
	switch name {
	case "execution":
		return TargetExecution
	case "read":
		return TargetRead
	case "write":
		return TargetWrite
	case "edit":
		return TargetEdit
	case "search":
		return TargetSearch
	case "agent":
		return TargetAgent
	case "network":
		return TargetNetwork
	case "any":
		return TargetAny
	}
	return TargetAny
}

func decisionNameToInt(name string) int {
	switch name {
	case "allow":
		return DecisionAllow
	case "block":
		return DecisionBlock
	case "log":
		return DecisionLog
	case "shadow":
		return DecisionShadow
	case "ask":
		return DecisionAsk
	case "force":
		return DecisionForce
	}
	return DecisionAllow
}

func severityNameToInt(name string) int {
	switch name {
	case "error":
		return 0
	case "warning":
		return 1
	case "info":
		return 2
	}
	return 1
}

var _ = bits.OnesCount64
