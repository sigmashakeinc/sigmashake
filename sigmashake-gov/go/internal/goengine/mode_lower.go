package goengine

import (
	"github.com/sigmashakeinc/ssg-go/internal/rulesyncdeny"
)

func modeLowerBlocked(tool, cmd, cwd string) bool {
	return isShellTool(tool) && textFloorBlocks(rulesyncdeny.ModeLoweringBlocks, cmd, cwd)
}

func ownTamperBlock(hardCode HardBlockCode, tool, cmd, cwd string) (HardBlockCode, string) {
	if hardCode != HardBlockAllow {
		return hardCode, ""
	}
	switch {
	case modeLowerBlocked(tool, cmd, cwd):
		return HardBlockTamperProtect, ModeLowerReason
	case daemonEnvTakeover(tool, cmd):
		return HardBlockTamperProtect, DaemonEnvReason
	}
	return hardCode, ""
}

func ownReasonOr(ownReason, reason string) string {
	if ownReason != "" {
		return ownReason
	}
	return reason
}
