package rules

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

func isStrictRuleCategory(cat string) bool {
	switch cat {
	case "destructive-ops", "privilege-escalation", "code-execution",
		"credential-access", "network-egress", "supply-chain",
		"process-control", "version-control", "source-integrity",
		"data-handling", "agent-hygiene":
		return true
	}
	return false
}

func isStrictExceptionReason(reason string) bool {
	switch reason {
	case "false_positive", "accepted_risk", "compensating_control",
		"mitigated", "not_applicable", "wont_fix", "temporary",
		"deprecated_path", "maintenance_window", "vendor_dependency":
		return true
	}
	return false
}

func isStrictExpiryRequired(reason string) bool {
	switch reason {
	case "accepted_risk", "compensating_control", "mitigated", "temporary",
		"deprecated_path", "maintenance_window", "vendor_dependency":
		return true
	}
	return false
}

var strictRelativeExpiry = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[0-9]+[smhdwMy]$`)
})

type strictException struct {
	lines  []string
	i      int
	id     string
	file   string
	budget *strictParseBudget

	groups []ConditionGroup
	have   bool

	reason        string
	justification string
	createdBy     string
	expires       string
	approvedBy    string
}

func parseExceptionBlockStrict(lines []string, startIdx int, exceptionID, sourceFile string, budget *strictParseBudget) (int, error) {
	e := &strictException{
		lines:  lines,
		i:      startIdx,
		id:     exceptionID,
		file:   sourceFile,
		budget: budget,
	}

	closed, err := e.readBody()
	if err != nil {
		return e.i, err
	}
	if !closed {
		return e.i, e.fail(
			fmt.Sprintf("Unterminated EXCEPTION %q block (missing closing })", e.id))
	}
	return e.i, e.validate()
}

func (e *strictException) fail(msg string) error {
	return newParseError(e.file, e.i, msg)
}

func (e *strictException) readBody() (bool, error) {
	for e.i < len(e.lines) {
		bodyLine := strings.TrimSpace(e.lines[e.i])
		e.i++
		if bodyLine == "}" {
			return true, nil
		}
		if isSkippableLine(bodyLine) {
			continue
		}

		if keyword, expression, ok := matchConditionKeyword(bodyLine); ok {
			if err := e.applyCondition(keyword, expression); err != nil {
				return false, err
			}
			continue
		}
		e.groups = nil
		e.have = false

		if err := e.applyDirective(bodyLine); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (e *strictException) applyCondition(keyword, expression string) error {
	groups, err := parseConditionExpressionWithBudget(expression, e.file, e.i, e.budget)
	if err != nil {
		return err
	}
	switch keyword {
	case "IF":
		e.groups = groups
		e.have = true
	case "OR":
		if !e.have {
			return e.fail(fmt.Sprintf("Exception %q: OR must follow an IF", e.id))
		}
		if err := e.budget.reserve(len(groups), 0, e.file, e.i); err != nil {
			return err
		}
		e.groups = append(e.groups, groups...)
	case "AND":
		if !e.have {
			return e.fail(fmt.Sprintf("Exception %q: AND must follow an IF", e.id))
		}
		e.groups, err = crossProductStrict(e.groups, groups, e.budget, e.file, e.i)
		if err != nil {
			return err
		}
	}
	return nil
}

func (e *strictException) applyDirective(line string) error {
	if value, ok := strictBareDirective(line, "REASON"); ok {
		if !isStrictExceptionReason(value) {
			return e.fail(fmt.Sprintf("Exception %q: invalid REASON %q", e.id, value))
		}
		e.reason = value
		return nil
	}
	for _, kw := range [...]string{
		"JUSTIFICATION", "CREATED_BY", "CREATED_AT", "EXPIRES",
		"APPROVED_BY", "LAST_REVIEWED", "SOURCE", "NOTE",
	} {
		if value, ok := matchQuotedDirective(line, kw); ok {
			return e.applyQuoted(kw, value)
		}
	}
	return e.fail(fmt.Sprintf("Exception %q: unknown syntax %q", e.id, line))
}

func (e *strictException) applyQuoted(kw, value string) error {
	switch kw {
	case "JUSTIFICATION":
		e.justification = unescapeValue(value)
	case "CREATED_BY":
		e.createdBy = unescapeValue(value)
	case "APPROVED_BY":
		e.approvedBy = unescapeValue(value)
	case "CREATED_AT", "LAST_REVIEWED":
		if !strictAbsoluteDate(unescapeValue(value)) {
			return e.fail(fmt.Sprintf("Exception %q: invalid %s date", e.id, kw))
		}
	case "EXPIRES":
		e.expires = unescapeValue(value)
		if !strictRelativeExpiry().MatchString(e.expires) && !strictAbsoluteDate(e.expires) {
			return e.fail(fmt.Sprintf("Exception %q: invalid EXPIRES value", e.id))
		}
	}
	return nil
}

func (e *strictException) validate() error {
	if e.reason == "" {
		return e.fail(fmt.Sprintf("Exception %q missing REASON", e.id))
	}
	if len(strings.TrimSpace(e.justification)) < 10 {
		return e.fail(fmt.Sprintf("Exception %q JUSTIFICATION must be at least 10 chars", e.id))
	}
	if e.createdBy == "" {
		return e.fail(fmt.Sprintf("Exception %q missing CREATED_BY", e.id))
	}
	return e.validateApproval()
}

func (e *strictException) validateApproval() error {
	if isStrictExpiryRequired(e.reason) && e.expires == "" {
		return e.fail(fmt.Sprintf("Exception %q with REASON %s must set EXPIRES", e.id, e.reason))
	}
	if (e.reason == "accepted_risk" || e.reason == "compensating_control") && e.approvedBy == "" {
		return e.fail(fmt.Sprintf("Exception %q with REASON %s must set APPROVED_BY", e.id, e.reason))
	}
	return nil
}

func strictBareDirective(line, keyword string) (string, bool) {
	if !strings.HasPrefix(line, keyword) {
		return "", false
	}
	rest := line[len(keyword):]
	if rest == "" || !isSpace(rest[0]) {
		return "", false
	}
	value := strings.TrimSpace(rest)
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return "", false
	}
	return value, true
}

func strictAbsoluteDate(value string) bool {
	if value == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value)
	return err == nil
}
