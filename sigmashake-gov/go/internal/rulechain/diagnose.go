package rulechain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/nfaregex"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	CodeDuplicateID            = "RULE_DUPLICATE_ID"
	CodeReservedID             = "RULE_RESERVED_ID"
	CodeRegexQuantifiedAlt     = "RULE_REGEX_QUANTIFIED_ALTERNATION"
	CodeRegexRejected          = "RULE_REGEX_REJECTED"
	CodeRegexDoubledQuantifier = "RULE_REGEX_DOUBLED_QUANTIFIER"
)

func IsVersionTwo(text string) bool { return rules.HeaderVersion(text) == 2 }

func ErrorText(re *rules.RuleError) string {
	if cause := errors.Unwrap(re); cause != nil {
		return cause.Error()
	}
	return re.Error()
}

func Check(text, file string) error {
	errs, _, _ := Diagnose(text, file)
	if len(errs) == 0 {
		return nil
	}
	lines := make([]string, len(errs))
	for i, e := range errs {
		lines[i] = e.Error()
	}
	return errors.New(strings.Join(lines, "\n"))
}

func Diagnose(text, file string) (errs, warns []*rules.RuleError, parsed []rules.ParsedRule) {
	v2 := IsVersionTwo(text)
	var skipped []*rules.RuleError
	parsed, skipped, _ = rules.ParseLenient(text, file, v2)
	errs = append(errs, skipped...)
	if !v2 && len(skipped) == 0 {
		_, strictSkips, _ := rules.ParseLenient(text, file, true)
		warns = append(warns, strictSkips...)
	}
	checkErrs, checkWarns := checkParsed(parsed, file, v2)
	errs = append(errs, checkErrs...)
	warns = append(warns, checkWarns...)
	return errs, warns, parsed
}

func checkParsed(parsed []rules.ParsedRule, file string, v2 bool) (errs, warns []*rules.RuleError) {
	seen := make(map[string]bool, len(parsed))
	for _, pr := range parsed {
		if seen[pr.ID] {
			errs = append(errs, ruleError(pr, file, CodeDuplicateID,
				fmt.Sprintf("duplicate rule id %q", pr.ID), "give each rule its own id"))
		}
		seen[pr.ID] = true
		if wire.IsBuiltinBlockID(pr.ID) {
			errs = append(errs, ruleError(pr, file, CodeReservedID,
				fmt.Sprintf("rule id %q uses a reserved built-in block prefix (ssg_hardblock_, ssg_guard_)", pr.ID),
				"give the rule another id"))
		}
		for _, group := range pr.Groups {
			for _, cond := range group.Conditions {
				errs, warns = checkPattern(errs, warns, pr, file, cond, v2)
			}
		}
	}
	return errs, warns
}

func ruleError(pr rules.ParsedRule, file, code, msg, hint string) *rules.RuleError {
	return &rules.RuleError{File: file, Line: pr.StartLine, RuleID: pr.ID, Code: code, Message: msg, Hint: hint}
}

func checkPattern(errs, warns []*rules.RuleError, pr rules.ParsedRule, file string, cond rules.Condition, v2 bool) (outErrs, outWarns []*rules.RuleError) {
	op := patternOperator(cond)
	if op != "REGEX" && op != "LINE_REGEX" {
		return errs, warns
	}
	e, w := patternFinding(pr, file, op, cond.Value, v2)
	if e != nil {
		errs = append(errs, e)
	}
	if w != nil {
		warns = append(warns, w)
	}
	return errs, warns
}

func patternOperator(cond rules.Condition) string {
	if cond.Operator == rules.OpNameMap && cond.Data != nil {
		return cond.Data.Op
	}
	return cond.Operator
}

func patternFinding(pr rules.ParsedRule, file, op, pattern string, v2 bool) (e, w *rules.RuleError) {
	if dialect := engineDialectError(pattern); dialect != "" {
		return rejectedError(pr, file, op, pattern, dialect), nil
	}
	shape := CatastrophicRegex(pattern)
	problem := nfaregex.Problem(pattern)
	switch {
	case shape && (problem != "" || v2):
		e := quantifiedAltError(pr, file, op, pattern)
		if problem != "" {
			e.Message += "; " + unsafePatternText(pr.ID, op, pattern, problem)
		}
		return e, nil
	case shape:
		return nil, quantifiedAltError(pr, file, op, pattern)
	case problem != "":
		return rejectedError(pr, file, op, pattern, problem), nil
	}
	return nil, doubledQuantifierWarning(pr, file, op, pattern)
}

func quantifiedAltError(pr rules.ParsedRule, file, op, pattern string) *rules.RuleError {
	return ruleError(pr, file, CodeRegexQuantifiedAlt, quantifiedAltMessage(pr.ID, op, pattern),
		"write the alternatives as separate IF / OR conditions")
}

func doubledQuantifierWarning(pr rules.ParsedRule, file, op, pattern string) *rules.RuleError {
	at := doubledQuantifierAt(pattern)
	if at < 0 {
		return nil
	}
	return ruleError(pr, file, CodeRegexDoubledQuantifier, doubledQuantifierMessage(pr.ID, op, pattern, at),
		fmt.Sprintf("write \\%s to match the character itself, or remove the second operator", pattern[at:at+1]))
}

func rejectedError(pr rules.ParsedRule, file, op, pattern, problem string) *rules.RuleError {
	return ruleError(pr, file, CodeRegexRejected, unsafePatternText(pr.ID, op, pattern, problem),
		"shorten or simplify the pattern")
}

func doubledQuantifierMessage(id, op, pattern string, at int) string {
	return fmt.Sprintf(
		"rule %q: %s pattern %q has a repeat operator %q right after another repeat operator: "+
			"the engine reads the second one as a literal character, not as a possessive or a nested repeat",
		id, op, truncatePattern(pattern), pattern[at:at+1])
}

func quantifiedAltMessage(id, op, pattern string) string {
	return fmt.Sprintf(
		"rule %q: %s pattern %q applies a quantifier to an alternation group "+
			"(e.g. (a|b)*) — this compiles to match-everything and would block "+
			"every tool call; rewrite it without a top-level quantified alternation",
		id, op, pattern)
}
