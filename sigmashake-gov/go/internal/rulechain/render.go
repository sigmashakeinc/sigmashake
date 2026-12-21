package rulechain

import (
	"errors"
	"strconv"
	"strings"
)

type Condition struct {
	Field    string
	Operator string
	Value    string
}

type CandidateRule struct {
	ID         string
	Priority   int
	Severity   string
	Decision   string
	Target     string
	Conditions [][]Condition
	Message    string
	Prompt     string
	Substitute string
	Reason     string
}

func RenderRule(r CandidateRule) (string, error) {
	id, decision, err := validateRenderInput(r)
	if err != nil {
		return "", err
	}

	lines := renderReasonLines(r.Reason)
	lines = append(lines,
		"rule "+id+" {",
		"  priority "+strconv.Itoa(r.Priority),
		"  severity "+normalizeSeverity(r.Severity),
		"  "+decision+" "+normalizeTarget(r.Target),
	)
	lines = append(lines, renderConditionLines(r.Conditions)...)

	lines = append(lines, "  MESSAGE "+strconv.Quote(r.Message))

	extra, err := renderDecisionLines(decision, r)
	if err != nil {
		return "", err
	}
	lines = append(lines, extra...)

	lines = append(lines, "}", "")
	return strings.Join(lines, "\n"), nil
}

func validateRenderInput(r CandidateRule) (id, decision string, err error) {
	id = strings.TrimSpace(r.ID)
	if id == "" {
		return "", "", errors.New("rulechain: rule id is required")
	}
	if len(r.Conditions) == 0 || len(r.Conditions[0]) == 0 {
		return "", "", errors.New("rulechain: rule needs at least one condition")
	}
	decision = strings.ToUpper(strings.TrimSpace(r.Decision))
	if !isRenderableDecision(decision) {
		return "", "", errors.New("rulechain: decision must be one of DENY, ASK, FORCE, ALLOW, LOG, SHADOW")
	}
	if strings.TrimSpace(r.Message) == "" {
		return "", "", errors.New("rulechain: message is required")
	}
	return id, decision, nil
}

func isRenderableDecision(decision string) bool {
	switch decision {
	case "DENY", "ASK", "FORCE", "ALLOW", "LOG", "SHADOW":
		return true
	}
	return false
}

func renderReasonLines(reason string) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(reason), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, "# "+l)
		}
	}
	return lines
}

func renderConditionLines(conditions [][]Condition) []string {
	var lines []string
	for i, group := range conditions {
		if len(group) == 0 {
			continue
		}
		keyword := "IF"
		if i > 0 {
			keyword = "OR"
		}
		parts := make([]string, 0, len(group))
		for _, cond := range group {
			field := strings.TrimSpace(cond.Field)
			op := strings.ToUpper(strings.TrimSpace(cond.Operator))
			parts = append(parts, field+" "+op+" "+strconv.Quote(cond.Value))
		}
		lines = append(lines, "  "+keyword+" "+strings.Join(parts, " AND "))
	}
	return lines
}

func renderDecisionLines(decision string, r CandidateRule) ([]string, error) {
	switch decision {
	case "ASK":
		if strings.TrimSpace(r.Prompt) == "" {
			return nil, errors.New("rulechain: ASK rule requires a prompt")
		}
		return []string{"  PROMPT " + strconv.Quote(r.Prompt)}, nil
	case "FORCE":
		if strings.TrimSpace(r.Substitute) == "" {
			return nil, errors.New("rulechain: FORCE rule requires a substitute")
		}
		return []string{"  SUBSTITUTE " + strconv.Quote(r.Substitute)}, nil
	}
	return nil, nil
}

func normalizeSeverity(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "error", "warning", "info":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "warning"
	}
}

func normalizeTarget(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "execution", "read", "write", "edit", "search", "agent", "network", "any":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "any"
	}
}
