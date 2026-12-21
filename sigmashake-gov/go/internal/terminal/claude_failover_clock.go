package terminal

import (
	"sync/atomic"
	"time"
)

var claudeFailoverClock atomic.Pointer[func() time.Time]

func claudeFailoverNow() time.Time {
	if f := claudeFailoverClock.Load(); f != nil {
		return (*f)()
	}
	return time.Now()
}

func swapClaudeFailoverNow(f func() time.Time) func() {
	prev := claudeFailoverClock.Swap(&f)
	return func() { claudeFailoverClock.Store(prev) }
}
