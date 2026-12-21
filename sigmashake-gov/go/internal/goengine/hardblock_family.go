package goengine

import (
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	FamilyTamperGovernanceFile = "tamper_governance_file"
	FamilyDashboardToken       = "dashboard_token"
	FamilyModeLowering         = "mode_lowering"
	FamilyDaemonEnv            = "daemon_env_takeover"
	FamilyStateWrite           = "state_file_write"
	FamilyNetAllowWrite        = "net_allow_write"
	FamilyStreamLiveWrite      = "stream_live_write"
	FamilyConfigWrite          = "config_write"
	FamilyLinkCreate           = "link_create"
	FamilySymlinkUnresolvable  = "symlink_unresolvable"
	FamilyRuleProtect          = "rule_protect"
	FamilyRuleSyncFloor        = "rule_sync_floor"
)

var hardBlockFamilyByReason = sync.OnceValue(func() map[string]string {
	pairs := []struct{ reason, family string }{
		{TamperProtectReason, FamilyTamperGovernanceFile},
		{DashboardTokenReason, FamilyDashboardToken},
		{ModeLowerReason, FamilyModeLowering},
		{DaemonEnvReason, FamilyDaemonEnv},
		{StateWriteReason, FamilyStateWrite},
		{NetAllowWriteReason, FamilyNetAllowWrite},
		{StreamLiveWriteReason, FamilyStreamLiveWrite},
		{ConfigWriteReason, FamilyConfigWrite},
		{LinkCreateReason, FamilyLinkCreate},
		{SymlinkUnresolvableReason, FamilySymlinkUnresolvable},
		{RuleProtectReason, FamilyRuleProtect},
		{RuleSyncFloorReason, FamilyRuleSyncFloor},
	}
	m := make(map[string]string, len(pairs))
	for _, p := range pairs {
		m[db.CutRunes(p.reason, db.AuditReasonMaxRunes)] = p.family
	}
	return m
})

func HardBlockFamily(ruleID, reason string) string {
	if ruleID != "" && !wire.IsBuiltinBlockID(ruleID) {
		return ""
	}
	if strings.HasPrefix(reason, TamperProtectReason+reasonPartMark) {
		reason = TamperProtectReason
	}
	if f, ok := hardBlockFamilyByReason()[db.CutRunes(reason, db.AuditReasonMaxRunes)]; ok {
		return f
	}
	if ruleID == "" {
		return ""
	}
	l := strings.ToLower(ruleID)
	if strings.HasPrefix(l, wire.BuiltinGuardPrefix) {
		return "guard_" + l[len(wire.BuiltinGuardPrefix):]
	}
	return l[len(wire.BuiltinHardblockPrefix):]
}
