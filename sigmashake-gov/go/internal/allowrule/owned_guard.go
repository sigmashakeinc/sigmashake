package allowrule

import (
	"errors"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const OwnedRuleRefusal = db.OwnedRuleRefusal

var ErrOwnedRule = db.ErrOwnedRule

func RuleUsesOwnedOperator(groupsJSON string) bool {
	return db.GroupsUseOwnedOperator(groupsJSON)
}

func BlockUsesOwnedOperator(block string) bool {
	return strings.Contains(strings.ToUpper(block), "OWNED_EGRESS")
}

func RefuseOwnedRule(groupsJSON string) error {
	if RuleUsesOwnedOperator(groupsJSON) {
		return ErrOwnedRule
	}
	return nil
}

func RefuseOwnedBlock(block string) error {
	if BlockUsesOwnedOperator(block) {
		return ErrOwnedRule
	}
	return nil
}

func IsOwnedRefusal(err error) bool {
	return errors.Is(err, ErrOwnedRule)
}
