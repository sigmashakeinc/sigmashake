package rules

import (
	"errors"
	"fmt"
	"strings"
)

type RuleError struct {
	File    string
	Line    int
	Col     int
	RuleID  string
	Code    string
	Message string
	Hint    string

	cause error
}

const (
	CodeSyntax       = "RULE_SYNTAX"
	CodeTooComplex   = "V2_TOO_COMPLEX"
	CodeExpectedRule = "V2_EXPECTED_RULE"

	CodeDataSyntax       = "V2_DATA_SYNTAX"
	CodeDataBadName      = "V2_DATA_BAD_NAME"
	CodeDataRedeclared   = "V2_DATA_REDECLARED"
	CodeDataEmpty        = "V2_DATA_EMPTY"
	CodeDataTooLarge     = "V2_DATA_TOO_LARGE"
	CodeDataTooMany      = "V2_DATA_TOO_MANY_BLOCKS"
	CodeDataBadEntry     = "V2_DATA_BAD_ENTRY"
	CodeDataDuplicate    = "V2_DATA_DUPLICATE_ENTRY"
	CodeDataUnknownName  = "V2_DATA_UNKNOWN_NAME"
	CodeDataKindMismatch = "V2_DATA_KIND_MISMATCH"

	CodeBranchTooMany       = "V2_TOO_MANY_BRANCHES"
	CodeElseWithoutIf       = "V2_ELSE_WITHOUT_IF"
	CodeBranchAfterElse     = "V2_BRANCH_AFTER_ELSE"
	CodeIfInLaterBranch     = "V2_IF_IN_LATER_BRANCH"
	CodeBranchNoCondition   = "V2_BRANCH_NO_CONDITION"
	CodeBranchNoDecision    = "V2_BRANCH_NO_DECISION"
	CodeMissingEnd          = "V2_MISSING_END"
	CodeAfterEnd            = "V2_AFTER_END"
	CodeMissingMessage      = "V2_MISSING_MESSAGE"
	CodeMissingPrompt       = "V2_MISSING_PROMPT"
	CodeMissingSubstitute   = "V2_MISSING_SUBSTITUTE"
	CodeDuplicateDirective  = "V2_DUPLICATE_DIRECTIVE"
	CodeNestingTooDeep      = "V2_NESTING_TOO_DEEP"
	CodeMapOperatorInvalid  = "V2_MAP_OPERATOR_INVALID"
	CodeUnterminatedRule    = "V2_UNTERMINATED_RULE"
	CodeAmbientHasCondition = "V2_AMBIENT_HAS_CONDITION"
)

func (e *RuleError) Error() string {
	file := e.File
	if file == "" {
		file = "<input>"
	}
	var sb strings.Builder
	sb.WriteString(file)
	sb.WriteByte(':')
	if e.Line > 0 {
		fmt.Fprintf(&sb, "%d", e.Line)
		if e.Col > 0 {
			fmt.Fprintf(&sb, ":%d", e.Col)
		}
	} else {
		sb.WriteByte('?')
	}
	sb.WriteString(": ")
	if e.RuleID != "" {
		fmt.Fprintf(&sb, "rule %q: ", e.RuleID)
	}
	fmt.Fprintf(&sb, "%s [%s]", e.Message, e.Code)
	if e.Hint != "" {
		sb.WriteString(". Hint: ")
		sb.WriteString(e.Hint)
	}
	return sb.String()
}

func (e *RuleError) Unwrap() error { return e.cause }

func AsRuleError(err error) *RuleError {
	if err == nil {
		return nil
	}
	var re *RuleError
	if errors.As(err, &re) {
		return re
	}
	var pe *ParseError
	if errors.As(err, &pe) {
		return &RuleError{File: pe.File, Line: pe.Line, Code: CodeSyntax, Message: pe.Msg, cause: err}
	}
	var le *ParseLimitError
	if errors.As(err, &le) {
		return &RuleError{
			File: le.File, Line: le.Line, Code: CodeTooComplex, Message: le.Msg,
			Hint:  "split the rule, or use fewer OR and AND groups in one condition",
			cause: err,
		}
	}
	return &RuleError{Code: CodeSyntax, Message: err.Error(), cause: err}
}

func ruleErr(file string, line, col int, ruleID, code, msg, hint string) *RuleError {
	return &RuleError{File: file, Line: line, Col: col, RuleID: ruleID, Code: code, Message: msg, Hint: hint}
}
