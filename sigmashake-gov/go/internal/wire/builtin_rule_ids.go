package wire

import "strings"

const (
	BuiltinHardblockPrefix = "ssg_hardblock_"
	BuiltinGuardPrefix     = "ssg_guard_"
)

const (
	RuleIDHardblockTamper        = BuiltinHardblockPrefix + "tamper_protect"
	RuleIDHardblockRuleProtect   = BuiltinHardblockPrefix + "rule_protect"
	RuleIDHardblockRuleSyncFloor = BuiltinHardblockPrefix + "rule_sync_floor"
	RuleIDHardblockSymlink       = BuiltinHardblockPrefix + "symlink_unresolvable"

	RuleIDGuardInputLimit   = BuiltinGuardPrefix + "input_limit"
	RuleIDGuardPathOverflow = BuiltinGuardPrefix + "path_overflow"
	RuleIDGuardLoop         = BuiltinGuardPrefix + "loop"
	RuleIDGuardRate         = BuiltinGuardPrefix + "rate"
	RuleIDGuardThrash       = BuiltinGuardPrefix + "thrash"
	RuleIDGuardAgentBudget  = BuiltinGuardPrefix + "agent_budget"
)

func IsBuiltinBlockID(id string) bool {
	l := strings.ToLower(id)
	return strings.HasPrefix(l, BuiltinHardblockPrefix) || strings.HasPrefix(l, BuiltinGuardPrefix)
}

const SQLNotBuiltinRuleID = "substr(lower(rule_id), 1, 14) != '" + BuiltinHardblockPrefix +
	"' AND substr(lower(rule_id), 1, 10) != '" + BuiltinGuardPrefix + "'"

const SQLNotBuiltinRuleIDAlias = "substr(lower(a.rule_id), 1, 14) != '" + BuiltinHardblockPrefix +
	"' AND substr(lower(a.rule_id), 1, 10) != '" + BuiltinGuardPrefix + "'"
