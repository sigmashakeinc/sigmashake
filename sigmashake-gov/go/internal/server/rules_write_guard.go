package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

func rulesCheckDelete(name string, ids []string, old, updated string) error {
	exempt := make(map[string]bool, len(ids))
	for _, id := range ids {
		exempt[id] = true
	}
	return allowrule.CheckNoRuleLost(name, exempt, old, updated)
}

func rulesUnclosedError(source string, ids []string) error {
	lines := strings.Split(source, "\n")
	for _, id := range ids {
		start := rulesFindRuleStart(lines, id)
		if start < 0 {
			continue
		}
		if _, closed := rules.RuleBlockEnd(lines, start); !closed {
			return &allowrule.WriteRefusedError{Reason: fmt.Sprintf("rule %s has no closing }; fix the file", id)}
		}
	}
	return nil
}

func rulesUnclosedLoads(source, name, id string) bool {
	return rulesUnclosedError(source, []string{id}) != nil && allowrule.LoadsRule(source, name, id)
}

func rulesMissingReason(source, id string) string {
	if err := rulesUnclosedError(source, []string{id}); err != nil {
		return err.Error()
	}
	return "rule_not_found"
}

func rulesNotFoundError(source, ruleID, notFound string) error {
	if err := rulesUnclosedError(source, []string{ruleID}); err != nil {
		return err
	}
	return errString(notFound)
}

func rulesMissingAnswer(w http.ResponseWriter, source, ruleID string, asJSON bool, notFound string) {
	if err := rulesUnclosedError(source, []string{ruleID}); err != nil {
		rulesFailEdit(w, err, asJSON, "")
		return
	}
	if asJSON {
		writeError(w, http.StatusNotFound, notFound)
		return
	}
	http.Error(w, notFound, http.StatusNotFound)
}

func rulesDeleteMissing(w http.ResponseWriter, source, ruleID string) {
	rulesMissingAnswer(w, source, ruleID, false, "Rule not found in file")
}

const rulesBusyMessage = "rules files are busy; try again"

func rulesFailEdit(w http.ResponseWriter, err error, asJSON bool, fallback string) {
	status, msg := http.StatusInternalServerError, fallback
	var refused *allowrule.WriteRefusedError
	if errors.As(err, &refused) {
		status, msg = http.StatusBadRequest, refused.Reason
	}
	if errors.Is(err, allowrule.ErrLockTimeout) {
		status, msg = http.StatusServiceUnavailable, rulesBusyMessage
	}
	if asJSON {
		writeError(w, status, msg)
		return
	}
	http.Error(w, msg, status)
}
