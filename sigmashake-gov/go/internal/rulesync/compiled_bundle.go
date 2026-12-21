package rulesync

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	CompiledBundleSuffix = ".ssgbundle.json"

	compiledBundleMaxBytes = 4 << 20
	compiledBundleMaxRules = 4096
	compiledRuleIDMaxLen   = 200
)

var compiledOperatorTags = map[string]int{
	"CONTAINS":      0,
	"GLOB":          1,
	"REGEX":         2,
	"STARTS_WITH":   3,
	"ENDS_WITH":     4,
	"EQUALS":        5,
	"WORD":          6,
	"LINE_CONTAINS": 7,
	"LINE_REGEX":    8,
}

var compiledDecisions = map[string]bool{
	"allow": true, "block": true, "log": true, "shadow": true, "ask": true, "force": true,
}

var compiledSeverities = map[string]bool{"error": true, "warning": true, "info": true}

var compiledTargets = map[string]bool{
	"execution": true, "read": true, "write": true, "edit": true,
	"search": true, "agent": true, "network": true, "any": true,
}

type compiledBundleDoc struct {
	ID            string            `json:"id"`
	OrgID         string            `json:"org_id"`
	CompiledRules []json.RawMessage `json:"compiled_rules"`
}

type compiledCondition struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	Negate   bool   `json:"negate"`
}

type compiledGroup struct {
	Conditions []compiledCondition `json:"conditions"`
}

type compiledRule struct {
	ID         *string          `json:"id"`
	Priority   *json.RawMessage `json:"priority"`
	Severity   *string          `json:"severity"`
	Decision   *string          `json:"decision"`
	Target     *string          `json:"target"`
	Groups     []compiledGroup  `json:"groups"`
	Message    *string          `json:"message"`
	Prompt     *string          `json:"prompt"`
	Substitute *string          `json:"substitute"`
	Enabled    *bool            `json:"enabled"`
}

func RulesFromCompiledBundle(raw []byte, sourceFile string) (accepted []db.Rule, rejected []string, err error) {
	if len(raw) == 0 || len(raw) > compiledBundleMaxBytes {
		return nil, nil, fmt.Errorf("compiled bundle: size %d is outside 1..%d bytes", len(raw), compiledBundleMaxBytes)
	}
	var doc compiledBundleDoc
	if derr := json.Unmarshal(raw, &doc); derr != nil {
		return nil, nil, fmt.Errorf("compiled bundle: invalid JSON: %w", derr)
	}
	if len(doc.CompiledRules) > compiledBundleMaxRules {
		return nil, nil, fmt.Errorf("compiled bundle: %d rules exceed the limit of %d", len(doc.CompiledRules), compiledBundleMaxRules)
	}
	seen := make(map[string]bool, len(doc.CompiledRules))
	for i, rawRule := range doc.CompiledRules {
		row, perr := compiledRuleToDB(rawRule, sourceFile)
		if perr != nil {
			return nil, nil, fmt.Errorf("compiled bundle: rule %d: %w", i, perr)
		}
		if seen[row.ID] {
			return nil, nil, fmt.Errorf("compiled bundle: rule %d: duplicate rule id %q", i, row.ID)
		}
		seen[row.ID] = true
		if reason := RejectReason(row); reason != "" {
			rejected = append(rejected, row.ID+": "+reason)
			continue
		}
		accepted = append(accepted, row)
	}
	return accepted, rejected, nil
}

func compiledRuleToDB(raw json.RawMessage, sourceFile string) (db.Rule, error) {
	var cr compiledRule
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&cr); err != nil {
		return db.Rule{}, fmt.Errorf("invalid rule: %w", err)
	}
	if cr.ID == nil || !validCompiledRuleID(*cr.ID) {
		return db.Rule{}, fmt.Errorf("missing or invalid rule id")
	}
	id := *cr.ID
	if cr.Decision == nil || !compiledDecisions[*cr.Decision] {
		return db.Rule{}, fmt.Errorf("rule %q: missing or unknown decision", id)
	}
	pr := rules.ParsedRule{
		ID:         id,
		Priority:   50,
		Severity:   "warning",
		Decision:   *cr.Decision,
		Target:     "any",
		Message:    "Rule " + id,
		Enabled:    true,
		SourceFile: sourceFile,
	}
	if err := compiledRuleToDBHeader(&pr, &cr, id); err != nil {
		return db.Rule{}, err
	}
	compiledRuleToDBText(&pr, &cr)
	groups, err := compiledRuleToDBGroups(id, cr.Groups)
	if err != nil {
		return db.Rule{}, err
	}
	pr.Groups = groups
	row, err := parsedToDB(pr)
	if err != nil {
		return db.Rule{}, fmt.Errorf("rule %q: %w", id, err)
	}
	return row, nil
}

func compiledRuleToDBHeader(pr *rules.ParsedRule, cr *compiledRule, id string) error {
	if cr.Priority != nil {
		n, err := compiledRulePriority(id, *cr.Priority)
		if err != nil {
			return err
		}
		pr.Priority = n
	}
	if cr.Severity != nil {
		if !compiledSeverities[*cr.Severity] {
			return fmt.Errorf("rule %q: unknown severity %q", id, *cr.Severity)
		}
		pr.Severity = *cr.Severity
	}
	if cr.Target != nil {
		if !compiledTargets[*cr.Target] {
			return fmt.Errorf("rule %q: unknown target %q", id, *cr.Target)
		}
		pr.Target = *cr.Target
	}
	return nil
}

func compiledRulePriority(id string, raw json.RawMessage) (int, error) {
	tok := bytes.TrimSpace(raw)
	var n int64
	perr := fmt.Errorf("priority is a string")
	if len(tok) > 0 && tok[0] != '"' {
		n, perr = json.Number(string(tok)).Int64()
	}
	if perr != nil || n < -1_000_000 || n > 1_000_000 {
		return 0, fmt.Errorf("rule %q: priority is not an integer in range", id)
	}
	return int(n), nil
}

func compiledRuleToDBText(pr *rules.ParsedRule, cr *compiledRule) {
	if cr.Message != nil {
		pr.Message = *cr.Message
	}
	if cr.Prompt != nil {
		pr.Prompt = *cr.Prompt
	}
	if cr.Substitute != nil {
		pr.Substitute = *cr.Substitute
	}
	if cr.Enabled != nil {
		pr.Enabled = *cr.Enabled
	}
}

func compiledRuleToDBGroups(id string, groups []compiledGroup) ([]rules.ConditionGroup, error) {
	if len(groups) == 0 {
		return nil, fmt.Errorf("rule %q: no condition group", id)
	}
	var out []rules.ConditionGroup
	for gi, g := range groups {
		group, err := compiledRuleToDBGroup(id, gi, g)
		if err != nil {
			return nil, err
		}
		out = append(out, group)
	}
	return out, nil
}

func compiledRuleToDBGroup(id string, gi int, g compiledGroup) (rules.ConditionGroup, error) {
	if len(g.Conditions) == 0 {
		return rules.ConditionGroup{}, fmt.Errorf("rule %q: condition group %d is empty", id, gi)
	}
	group := rules.ConditionGroup{Conditions: make([]rules.Condition, 0, len(g.Conditions))}
	for ci, c := range g.Conditions {
		if !validCompiledField(c.Field) {
			return rules.ConditionGroup{}, fmt.Errorf("rule %q: group %d condition %d: invalid field %q", id, gi, ci, c.Field)
		}
		tag, ok := compiledOperatorTags[c.Operator]
		if !ok {
			return rules.ConditionGroup{}, fmt.Errorf("rule %q: group %d condition %d: invalid operator %q", id, gi, ci, c.Operator)
		}
		group.Conditions = append(group.Conditions, rules.Condition{
			Field: c.Field, Operator: c.Operator, OpTag: tag, Value: c.Value, Negate: c.Negate,
		})
	}
	return group, nil
}

func validCompiledRuleID(id string) bool {
	if id == "" || len(id) > compiledRuleIDMaxLen {
		return false
	}
	for _, c := range id {
		if !isCompiledRuleIDRune(c) {
			return false
		}
	}
	return true
}

func isCompiledRuleIDRune(c rune) bool {
	if isCompiledRuleIDAlnum(c) {
		return true
	}
	switch c {
	case '_', '.', ':', '-':
		return true
	}
	return false
}

func isCompiledRuleIDAlnum(c rune) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func validCompiledField(f string) bool {
	switch f {
	case "command", "path", "content", "tool":
		return true
	}
	return strings.HasPrefix(f, "input.") && len(f) > len("input.")
}

func loadFleetBundles(dir string) (out []db.Rule, skipped, rejected, unloaded []string) {
	out, skipped, rejected, unloaded, _ = loadFleetBundlesInvalid(dir)
	return out, skipped, rejected, unloaded
}

func loadFleetBundlesInvalid(dir string) (out []db.Rule, skipped, rejected, unloaded []string, invalid []*rules.RuleError) {
	if dir == "" || !underFleetRoot(dir) {
		return nil, nil, nil, nil, nil
	}
	if _, err := os.Stat(dir); err != nil {
		return nil, nil, nil, nil, nil
	}
	var l fleetBundleLoad
	_ = filepath.WalkDir(dir, l.visit)
	return l.out, l.skipped, l.rejected, l.unloaded, l.invalid
}

type fleetBundleLoad struct {
	out      []db.Rule
	skipped  []string
	rejected []string
	unloaded []string
	invalid  []*rules.RuleError
}

func (l *fleetBundleLoad) skip(path string, reason error) {
	l.skipped = append(l.skipped, fmt.Sprintf("Skipped bundle %s: %v", path, reason))
	l.unloaded = append(l.unloaded, path)
	l.invalid = append(l.invalid, &rules.RuleError{
		File: path, Code: CodeBundleInvalid, Message: reason.Error(),
		Hint: "ask the fleet admin to publish the ruleset again",
	})
}

func (l *fleetBundleLoad) visit(path string, d fs.DirEntry, werr error) error {
	if werr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), CompiledBundleSuffix) {
		return nil
	}
	data, rerr := readBundleFile(path, d)
	if rerr != nil {
		l.skip(path, rerr)
		return nil
	}
	rows, rej, perr := RulesFromCompiledBundle(data, path)
	if perr != nil {
		l.skip(path, perr)
		return nil
	}
	l.out = append(l.out, rows...)
	l.rejected = append(l.rejected, rej...)
	return nil
}

func readBundleFile(path string, d fs.DirEntry) ([]byte, error) {
	if !d.Type().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	fi, serr := d.Info()
	if serr != nil || fi.Size() > compiledBundleMaxBytes {
		return nil, fmt.Errorf("unreadable or over %d bytes", compiledBundleMaxBytes)
	}
	return os.ReadFile(path)
}

func previousVersionKeep(dir string, unloaded []string) []string {
	if len(unloaded) == 0 || dir == "" || !underFleetRoot(dir) {
		return nil
	}
	parent := filepath.Dir(cleanAbs(dir))
	if parent == cleanAbs(FleetRulesRoot()) || !underFleetRoot(parent) {
		return nil
	}
	return []string{parent}
}
