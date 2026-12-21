package allowrule

import (
	"fmt"
	"math"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

type WriteRefusedError struct {
	Reason string
}

func (e *WriteRefusedError) Error() string { return e.Reason }

func parseForLoad(text, name string) (parsed []rules.ParsedRule, errs []*rules.RuleError, whole bool) {
	return rules.ParseLenient(text, name, rules.HeaderVersion(text) == 2)
}

func CheckNoRuleLost(name string, exempt map[string]bool, old, updated string) error {
	allow := make(map[string]int, len(exempt))
	for id, on := range exempt {
		if on {
			allow[id] = math.MaxInt
		}
	}
	return checkLoads(name, allow, "", old, updated)
}

func CheckRuleEdit(name, ruleID, old, updated string, want func(rules.ParsedRule) bool, wantText string) error {
	oldRules, _, _ := parseForLoad(old, name)
	now := loadText(updated, name)
	if err := now.refuseLost(nil, oldRules); err != nil {
		return err
	}
	if !holdsRule(oldRules, ruleID) {
		return nil
	}
	for _, pr := range now.parsed {
		if pr.ID == ruleID && !want(pr) {
			return &WriteRefusedError{Reason: fmt.Sprintf("the write does not set %s on rule %s", wantText, ruleID)}
		}
	}
	return nil
}

func LoadsRule(text, name, id string) bool {
	return loadText(text, name).count[id] > 0
}

func holdsRule(parsed []rules.ParsedRule, id string) bool {
	for _, pr := range parsed {
		if pr.ID == id {
			return true
		}
	}
	return false
}

func checkUpsert(name, ruleID string, replaced int, old, updated string) error {
	return checkLoads(name, map[string]int{ruleID: replaced}, ruleID, old, updated)
}

func checkLoads(name string, exempt map[string]int, mustOnce, old, updated string) error {
	oldRules, _, _ := parseForLoad(old, name)
	now := loadText(updated, name)
	if err := now.refuseLost(exempt, oldRules); err != nil {
		return err
	}
	if mustOnce == "" {
		return nil
	}
	return now.refuseNotOnce(mustOnce, exempt[mustOnce])
}

func (l loadedText) refuseLost(exempt map[string]int, oldRules []rules.ParsedRule) error {
	if id, reason := l.lost(oldRules, exempt); id != "" {
		return &WriteRefusedError{Reason: fmt.Sprintf("the write stops rule %s from loading: %s", id, reason)}
	}
	return nil
}

func (l loadedText) refuseNotOnce(id string, replaced int) error {
	n := l.count[id]
	if n == 0 {
		return &WriteRefusedError{Reason: fmt.Sprintf("rule %s does not load after the write: %s", id, lostReason(id, l.errs, l.whole))}
	}
	if n > max(replaced, 1) {
		return &WriteRefusedError{Reason: fmt.Sprintf("rule %s would load %d times: a copy has a header that the write cannot replace, fix the indent of the copy", id, n)}
	}
	return nil
}

type loadedText struct {
	parsed []rules.ParsedRule
	count  map[string]int
	errs   []*rules.RuleError
	whole  bool
}

func loadText(text, name string) loadedText {
	parsed, errs, whole := parseForLoad(text, name)
	l := loadedText{parsed: parsed, count: make(map[string]int, len(parsed)), errs: errs, whole: whole}
	for _, pr := range parsed {
		l.count[pr.ID]++
	}
	return l
}

func (l loadedText) lost(oldRules []rules.ParsedRule, exempt map[string]int) (id, reason string) {
	have := make(map[string]int, len(l.count))
	for k, v := range l.count {
		have[k] = v
	}
	free := make(map[string]int, len(exempt))
	for k, v := range exempt {
		free[k] = v
	}
	for _, pr := range oldRules {
		if free[pr.ID] > 0 {
			free[pr.ID]--
			continue
		}
		if have[pr.ID] > 0 {
			have[pr.ID]--
			continue
		}
		return pr.ID, lostReason(pr.ID, l.errs, l.whole)
	}
	return "", ""
}

func lostReason(id string, errs []*rules.RuleError, whole bool) string {
	var parts []string
	for _, e := range errs {
		if whole || e.RuleID == id {
			parts = append(parts, e.Error())
		}
	}
	if len(parts) == 0 {
		return "the write removes it from the file"
	}
	return strings.Join(parts, "; ")
}
