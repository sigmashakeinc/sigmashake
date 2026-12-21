package cli

import (
	"github.com/sigmashakeinc/ssg-go/internal/askwait"
)

const (
	hookAskDashboardURLEnv     = askwait.URLEnv
	hookAskDashboardTimeoutEnv = askwait.TimeoutEnv
)

func hookAskDashboardResolve() (dashboard string, ok bool) {
	return askwait.Resolve()
}

func hookAskDashboardWait(tool string, input any, ruleID, ruleMessage string, timeoutMs int) (string, bool) {
	return askwait.Wait(tool, input, ruleID, ruleMessage, timeoutMs)
}

func hookAskDashboardWaitSession(tool string, input any, ruleID, ruleMessage, sessionID string, timeoutMs int) (string, bool) {
	return askwait.WaitWithSession(tool, input, ruleID, ruleMessage, sessionID, timeoutMs)
}

func hookAskDashboardTimeoutMs(def, ceilingMs int) int {
	return askwait.TimeoutMs(def, ceilingMs)
}
