package goengine

import (
	"encoding/json"
	"sort"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

type wireCondJSON struct {
	Field    string         `json:"field"`
	Operator string         `json:"operator"`
	Value    string         `json:"value"`
	Negate   bool           `json:"negate"`
	Data     *rules.DataRef `json:"data"`
}

type wireGroupJSON struct {
	Conditions []wireCondJSON   `json:"conditions"`
	Branch     *rules.BranchRef `json:"branch"`
}

func decodeWireGroups(groupsJSON string) ([]WireGroup, error) {
	if groupsJSON == "" || groupsJSON == "[]" {
		return nil, nil
	}
	var raw []wireGroupJSON
	if err := json.Unmarshal([]byte(groupsJSON), &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]WireGroup, 0, len(raw))
	for _, g := range raw {
		wg := WireGroup{Branch: g.Branch}
		for _, c := range g.Conditions {
			wg.Conditions = append(wg.Conditions, WireCondition{
				Field: c.Field, Operator: c.Operator, Value: c.Value, Negate: c.Negate, Data: c.Data,
			})
		}
		out = append(out, wg)
	}
	return out, nil
}

func indexRuleFor(r db.Rule, m *engine.RuleMeta, applyWaivers bool, in dataInterner) (ir IndexRule, accepted, indexed bool) {
	wireGroups, err := decodeWireGroups(r.Groups)
	if err != nil {
		return IndexRule{}, false, false
	}
	ir = IndexRule{
		ID:       r.ID,
		Priority: uint8(clamp(r.Priority, 0, 255)),
		Decision: decisionNameToInt(r.Decision),
		Severity: severityNameToInt(r.Severity),
		Target:   targetNameToInt(r.Target),
		Message:  r.Message,
	}
	ir.Substitute = rowSubstitute(r)
	if m != nil {
		ir.Message = firstNonEmpty(ir.Message, m.Message)
		if ir.Substitute == nil {
			ir.Substitute = m.Substitute
		}
		ir.Run = m.Run
		ir.Webhook = m.Webhook
	}
	if isV2Rule(wireGroups) {
		if !buildV2Rule(&ir, wireGroups, r, in) {
			return ir, false, false
		}
		if applyWaivers {
			ir.Waivers = decodeWaivers(r)
		}
		return ir, headerKnown(r), true
	}
	ir.Groups = convertWireGroups(wireGroups)
	if applyWaivers {
		ir.Waivers = decodeWaivers(r)
	}
	return ir, v1Accepted(r, wireGroups, ir), true
}

func rowSubstitute(r db.Rule) json.RawMessage {
	if r.Substitute == nil || *r.Substitute == "" {
		return nil
	}
	return substituteJSON(*r.Substitute)
}

func substituteJSON(sub string) json.RawMessage {
	if json.Valid([]byte(sub)) {
		return json.RawMessage(sub)
	}
	enc, err := json.Marshal(sub)
	if err != nil {
		return nil
	}
	return enc
}

func headerKnown(r db.Rule) bool {
	return knownDecision(r.Decision) && knownSeverity(r.Severity) && knownTarget(r.Target)
}

func v1Accepted(r db.Rule, wireGroups []WireGroup, ir IndexRule) bool {
	conditionCount, acceptedConditionCount := 0, 0
	fieldsKnown := true
	for _, group := range wireGroups {
		conditionCount += len(group.Conditions)
		for _, condition := range group.Conditions {
			if !knownField(condition.Field) {
				fieldsKnown = false
			}
		}
	}
	for _, group := range ir.Groups {
		acceptedConditionCount += len(group.Conditions)
	}
	return len(ir.Groups) > 0 &&
		len(ir.Groups) == len(wireGroups) &&
		acceptedConditionCount == conditionCount &&
		fieldsKnown &&
		headerKnown(r)
}

func isV2Rule(wireGroups []WireGroup) bool {
	for _, g := range wireGroups {
		if g.Branch != nil {
			return true
		}
		for _, c := range g.Conditions {
			if c.Data != nil {
				return true
			}
		}
	}
	return false
}

type branchWire struct {
	ref    *rules.BranchRef
	groups []WireGroup
}

func splitBranches(wire []WireGroup) []branchWire {
	byN := map[int]*branchWire{}
	var order []int
	for _, g := range wire {
		n := 0
		if g.Branch != nil {
			n = g.Branch.N
		}
		bw := byN[n]
		if bw == nil {
			bw = &branchWire{ref: g.Branch}
			byN[n] = bw
			order = append(order, n)
		}
		bw.groups = append(bw.groups, g)
	}
	sort.Ints(order)
	out := make([]branchWire, 0, len(order))
	for _, n := range order {
		out = append(out, *byN[n])
	}
	return out
}

func buildV2Rule(ir *IndexRule, wire []WireGroup, r db.Rule, in dataInterner) bool {
	table := dataTable(wire)
	var branches []IndexBranch
	for _, bw := range splitBranches(wire) {
		b, ok := buildBranch(bw, r, table, in)
		if !ok {
			return false
		}
		branches = append(branches, b)
	}
	if len(branches) == 0 {
		return false
	}
	ir.Substitute = nil
	if len(branches) > 1 || isPermissiveDecision(branches[0].Decision) {
		ir.Groups, ir.Branches = nil, branches
		return headerKnown(r)
	}
	b := branches[0]
	ir.Groups, ir.Decision, ir.Substitute = b.Groups, b.Decision, b.Substitute
	ir.Message = firstNonEmpty(b.Message, ir.Message)
	if ref := bwRef(wire); ref != nil {
		ir.Target = targetNameToInt(ref.Target)
	}
	return true
}

func bwRef(wire []WireGroup) *rules.BranchRef {
	for _, g := range wire {
		if g.Branch != nil {
			return g.Branch
		}
	}
	return nil
}

func buildBranch(bw branchWire, r db.Rule, table map[string]*rules.DataRef, in dataInterner) (IndexBranch, bool) {
	groups, ok := convertV2Groups(bw.groups, table, in)
	if !ok {
		return IndexBranch{}, false
	}
	b := IndexBranch{Groups: groups}
	if bw.ref == nil {
		b.Decision, b.CapMask = decisionNameToInt(r.Decision), TargetToCapMask(targetNameToInt(r.Target))
		return b, knownDecision(r.Decision) && knownTarget(r.Target)
	}
	ref := bw.ref
	if !knownDecision(ref.Decision) || !knownTarget(ref.Target) {
		return IndexBranch{}, false
	}
	b.Decision = decisionNameToInt(ref.Decision)
	b.CapMask = TargetToCapMask(targetNameToInt(ref.Target))
	b.Message = ref.Message
	if ref.Substitute != "" {
		b.Substitute = substituteJSON(ref.Substitute)
	}
	return b, true
}

func dataTable(wire []WireGroup) map[string]*rules.DataRef {
	table := map[string]*rules.DataRef{}
	for _, g := range wire {
		for _, c := range g.Conditions {
			if d := c.Data; d != nil && (len(d.Entries) > 0 || len(d.Pairs) > 0) && table[d.Name] == nil {
				table[d.Name] = d
			}
		}
	}
	return table
}

func convertV2Groups(groups []WireGroup, table map[string]*rules.DataRef, in dataInterner) ([]IndexGroup, bool) {
	out := make([]IndexGroup, 0, len(groups))
	for _, wg := range groups {
		ig := IndexGroup{}
		for _, wc := range wg.Conditions {
			ic, ok := convertV2Condition(wc, table, in)
			if !ok {
				return nil, false
			}
			ig.Conditions = append(ig.Conditions, ic)
		}
		out = append(out, ig)
	}
	return out, true
}

func convertV2Condition(wc WireCondition, table map[string]*rules.DataRef, in dataInterner) (IndexCondition, bool) {
	field, key := fieldNameToInt(wc.Field)
	op := opNameToInt(wc.Operator)
	if op == 0xFF || !knownField(wc.Field) {
		return IndexCondition{}, false
	}
	ic := IndexCondition{Field: field, Operator: op, Negate: wc.Negate, Value: wc.Value, CustomKey: key}
	if wc.Data == nil {
		return ic, !isDataOp(op)
	}
	return attachData(ic, wc.Data, table, in)
}

func isDataOp(op uint8) bool {
	return op >= OpIn && op <= OpMap
}

func isOwnedOp(op uint8) bool {
	return op == OpOwnedEgress || op == OpOwnedEgressPipeShell
}

func attachData(ic IndexCondition, ref *rules.DataRef, table map[string]*rules.DataRef, in dataInterner) (IndexCondition, bool) {
	full := table[ref.Name]
	if full == nil || full.Kind != ref.Kind || !dataKindMatches(ic.Operator, full.Kind) {
		return IndexCondition{}, false
	}
	ic.Data = in.compile(full)
	if ic.Operator == OpMap {
		ic.Inner = opNameToInt(ref.Op)
		if ic.Inner == 0xFF || isDataOp(ic.Inner) || isOwnedOp(ic.Inner) {
			return IndexCondition{}, false
		}
	}
	return ic, true
}

func dataKindMatches(op uint8, kind string) bool {
	switch op {
	case OpIn:
		return kind == rules.DataKindSet
	case OpHostIn:
		return kind == rules.DataKindDomains
	case OpUnder:
		return kind == rules.DataKindPrefixes
	case OpMap:
		return kind == rules.DataKindMap
	}
	return false
}
