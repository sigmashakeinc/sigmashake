package hook

import "regexp"

var ttyGuardModeOffRE = regexp.MustCompile(`(?i)ssg\s+mode\s+off`)

func TTYGuardLiftable(cmd string) bool {
	if cmd == "" {
		return false
	}
	return ttyGuardModeOffRE.MatchString(cmd) || commandContainsAgentOnlyLifecycleNeedle(cmd)
}
