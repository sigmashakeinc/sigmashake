package terminal

import (
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/rulesyncdeny"
)

func LaunchLineTamperBlocked(line string) bool {
	if rulesyncdeny.Blocks(line) || rulesyncdeny.DashboardTokenBlocks(line) {
		return true
	}
	return goengine.CheckHardBlocks("Bash", line, "", true) != goengine.HardBlockAllow
}
