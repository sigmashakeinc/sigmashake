package terminal

import "time"

func SetRedrawNudgeDelayForTest(d time.Duration) (restore func()) {
	old := redrawNudgeDelay
	redrawNudgeDelay = d
	return func() { redrawNudgeDelay = old }
}
