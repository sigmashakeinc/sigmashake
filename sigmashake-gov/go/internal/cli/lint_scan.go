package cli

import (
	"fmt"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	dslrules "github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
)

type lintRun struct {
	src, path string
	errors    []string
	warnings  []string
	diags     []rulesync.InvalidRule
}

func (l *lintRun) fail(text string, d rulesync.InvalidRule) {
	l.errors = append(l.errors, text)
	l.diags = append(l.diags, d)
}

func (l *lintRun) warn(text string, d rulesync.InvalidRule) {
	l.warnings = append(l.warnings, text)
	l.diags = append(l.diags, d)
}

func (l *lintRun) failDiag(de *dslrules.RuleError) {
	l.fail(fmt.Sprintf("%s:%d: %s", l.path, de.Line, de.Message), lintDiagOf(de))
}

func (l *lintRun) parse() ([]dslrules.ParsedRule, map[string]struct{}) {
	realRules, parseErrs, failed := parseRulesForLint(l.src, l.path)
	for _, re := range parseErrs {
		l.fail(rulechain.ErrorText(re), lintDiagOf(re))
	}
	return realRules, failed
}

func isRegexDiagCode(code string) bool {
	return code == rulechain.CodeRegexQuantifiedAlt || code == rulechain.CodeRegexRejected
}

func (l *lintRun) writeChecks(rules []dslrules.ParsedRule) {
	diagErrs, diagWarns, _ := rulechain.Diagnose(l.src, l.path)
	regexErrRules := l.duplicateIDs(diagErrs)
	l.regexFindings(rules, regexErrRules)
	for _, de := range diagErrs {
		if isRegexDiagCode(de.Code) && regexErrRules[de.RuleID] {
			l.failDiag(de)
		}
	}
	for _, dw := range diagWarns {
		if dw.Code == rulechain.CodeRegexDoubledQuantifier {
			d := lintDiagOf(dw)
			d.Severity = "warning"
			l.warn(fmt.Sprintf("%s:%d: %s", l.path, dw.Line, dw.Message), d)
		}
	}
	l.scopeTagChecks(rules)
}

func (l *lintRun) duplicateIDs(diagErrs []*dslrules.RuleError) map[string]bool {
	regexErrRules := map[string]bool{}
	for _, de := range diagErrs {
		switch {
		case de.Code == rulechain.CodeDuplicateID:
			l.failDiag(de)
		case isRegexDiagCode(de.Code):
			regexErrRules[de.RuleID] = true
		}
	}
	return regexErrRules
}

func (l *lintRun) regexFindings(rules []dslrules.ParsedRule, regexErrRules map[string]bool) {
	for _, r := range rules {
		if r.Ambient {
			continue
		}
		e, w := ruleRegexFindings(r, l.path)
		if len(e) > 0 {
			delete(regexErrRules, r.ID)
		}
		l.errors = append(l.errors, e...)
		l.warnings = append(l.warnings, w...)
		l.regexDiags(r, e, w)
	}
}

func (l *lintRun) regexDiags(r dslrules.ParsedRule, errs, warns []string) {
	for _, msg := range errs {
		l.diags = append(l.diags, lintDiag(l.path, r.StartLine, r.ID, lintCodeRegex, "error", msg, "shorten or simplify the pattern"))
	}
	for _, msg := range warns {
		l.diags = append(l.diags, lintDiag(l.path, r.StartLine, r.ID, lintCodeRegexWarn, "warning", msg, "rewrite the pattern"))
	}
}

func nonAmbientGroups(rules []dslrules.ParsedRule) map[string][]dslrules.ConditionGroup {
	groups := map[string][]dslrules.ConditionGroup{}
	for _, r := range rules {
		if !r.Ambient {
			groups[r.ID] = r.Groups
		}
	}
	return groups
}

func lintHasSizeOperator(upper string) bool {
	for _, op := range []string{"LENGTH_GT", "LENGTH_LT", "TOKENS_GT", "TOKENS_LT"} {
		if strings.Contains(upper, op) {
			return true
		}
	}
	return false
}

type lintScan struct {
	l      *lintRun
	groups map[string][]dslrules.ConditionGroup
	failed map[string]struct{}

	ruleCount     int
	open, closed  int
	inRule        bool
	currentRule   string
	ruleLine      int
	hasDecision   bool
	hasCondition  bool
	hasMessage    bool
	orGroupCount  int
	naiveGroupCnt []int
	rulesWithWarn map[string]struct{}
	condText      strings.Builder
}

func (s *lintScan) scan() {
	for i, raw := range strings.Split(s.l.src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		s.scanLine(i+1, line)
	}
}

func (s *lintScan) scanLine(lineNo int, line string) {
	switch {
	case strings.HasPrefix(line, "rule ") && strings.HasSuffix(line, "{"):
		s.startRule(lineNo, line)
	case line == "}":
		s.closeRule()
		s.closed++
	case s.inRule:
		s.bodyLine(lineNo, line)
	}
}

func (s *lintScan) startRule(lineNo int, line string) {
	if s.inRule {
		s.l.fail(fmt.Sprintf("%s:%d: unclosed rule block before new rule", s.l.path, lineNo),
			lintDiag(s.l.path, lineNo, s.currentRule, lintCodeUnclosedRule, "error",
				"unclosed rule block before new rule", "add } after the last line of the rule"))
	}
	s.ruleLine = lineNo
	s.inRule = true
	s.hasDecision = false
	s.hasCondition = false
	s.hasMessage = false
	s.orGroupCount = 0
	s.naiveGroupCnt = nil
	s.condText.Reset()
	if parts := strings.Fields(line); len(parts) >= 2 {
		s.currentRule = parts[1]
	}
	s.open++
}

func (s *lintScan) bodyLine(lineNo int, line string) {
	upper := strings.ToUpper(line)
	if matchesAny(upper, "DENY ", "ALLOW ", "LOG ", "SHADOW ", "ASK ", "FORCE ", "AMBIENT") {
		s.hasDecision = true
	}
	appendCondText(&s.condText, line, upper)
	if strings.HasPrefix(upper, "IF ") || strings.HasPrefix(upper, "OR ") {
		s.conditionLine(lineNo, upper)
	}
	if strings.HasPrefix(upper, "MESSAGE ") {
		s.hasMessage = true
	}
}

func (s *lintScan) conditionLine(lineNo int, upper string) {
	s.hasCondition = true
	s.orGroupCount++
	for _, branch := range splitTopLevelOr(upper) {
		s.naiveGroupCnt = append(s.naiveGroupCnt, countConditions(branch))
	}
	if !lintHasSizeOperator(upper) {
		return
	}
	w := fmt.Sprintf(
		"rule %q: numeric size operator (LENGTH_*/TOKENS_*) is evaluated by the default in-process engine, not the deprecated native sidecar wire (still fully enforced)",
		s.currentRule)
	s.l.warn(w, lintDiag(s.l.path, lineNo, s.currentRule, lintCodeNonNative, "warning", w, ""))
	s.rulesWithWarn[s.currentRule] = struct{}{}
}

func (s *lintScan) closeRule() {
	if !s.inRule {
		return
	}
	_, parserRejected := s.failed[s.currentRule]
	if code, msg, hint := lintMissingPart(s.currentRule, s.l.src, s.hasMessage, s.hasCondition, s.hasDecision); code != "" {
		s.l.errors = append(s.l.errors, s.l.path+": "+msg)
		s.l.diags = appendLintDiag(s.l.diags, parserRejected, lintDiag(s.l.path, s.ruleLine, s.currentRule, code, "error", msg, hint))
	} else if !parserRejected {
		s.ruleCount++
		s.checkGroupCaps()
	}
	s.inRule = false
	s.currentRule = ""
}

func (s *lintScan) groupShape() (int, []int) {
	groups, ok := s.groups[s.currentRule]
	if !ok {
		return s.orGroupCount, s.naiveGroupCnt
	}
	condCounts := make([]int, len(groups))
	for i, g := range groups {
		condCounts[i] = len(g.Conditions)
	}
	return len(groups), condCounts
}

func (s *lintScan) checkGroupCaps() {
	groupCount, condCounts := s.groupShape()
	if groupCount > lintMaxNativeOrGroups {
		chunks := (groupCount + lintMaxNativeOrGroups - 1) / lintMaxNativeOrGroups
		w := overCapGroupWarning(s.currentRule, groupCount, chunks, s.condText.String())
		s.l.warn(w, lintDiag(s.l.path, s.ruleLine, s.currentRule, lintCodeGroupCap, "warning", w, ""))
	}
	for i, n := range condCounts {
		if n > serialize.MaxConditionsPerGroup {
			s.warnGroupConds(i, n)
		}
	}
}

func (s *lintScan) warnGroupConds(i, n int) {
	w := fmt.Sprintf(
		"rule %q: OR-group %d has %d AND-conditions, exceeding the native per-group cap of %d — this rule is excluded from the wire blob (BuildWire coverage gap)",
		s.currentRule, i+1, n, serialize.MaxConditionsPerGroup)
	s.l.warn(w, lintDiag(s.l.path, s.ruleLine, s.currentRule, lintCodeGroupCap, "warning", w, "split the condition into two rules"))
	s.rulesWithWarn[s.currentRule] = struct{}{}
}

func (s *lintScan) finish() {
	if s.open != s.closed {
		msg := fmt.Sprintf("unbalanced braces (open %d, close %d)", s.open, s.closed)
		s.l.fail(s.l.path+": "+msg, lintDiag(s.l.path, 0, "", lintCodeBraces, "error", msg, "every rule needs one { and one }"))
	}
	if s.inRule {
		msg := fmt.Sprintf("rule %q: missing closing brace", s.currentRule)
		s.l.fail(s.l.path+": "+msg, lintDiag(s.l.path, s.ruleLine, s.currentRule, lintCodeUnclosedRule, "error", msg, "add } after the last line of the rule"))
	}
}
