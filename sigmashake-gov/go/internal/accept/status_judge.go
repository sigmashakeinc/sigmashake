package accept

import "strings"

type JudgeState struct {
	StateKey string `json:"stateKey"`
	Calls    int    `json:"calls"`
	Dialogs  int    `json:"dialogs"`
}

func skipReasonKey(reason string) string {
	key, _, _ := strings.Cut(reason, ": ")
	return key
}

func (e *Engine) countSkipLocked(reason string) {
	if e.skips == nil {
		e.skips = map[string]int{}
	}
	e.skips[skipReasonKey(reason)]++
	e.countHoldLocked(reason)
}

const (
	HoldNoDialog     = "no-dialog"
	HoldTombstone    = "tombstone"
	HoldCaptureError = "capture-error"
)

func (e *Engine) countHoldLocked(reason string) {
	if e.holds == nil {
		e.holds = map[string]int{}
	}
	e.holds[skipReasonKey(reason)]++
}

func (e *Engine) countHold(reason string) {
	e.mu.Lock()
	e.countHoldLocked(reason)
	e.mu.Unlock()
}

func (e *Engine) countNoDialogHold(d Decision) {
	reason := d.Skip
	if reason == "" {
		reason = HoldNoDialog
	}
	e.countHold(reason)
}

func (e *Engine) heldStats() (int, map[string]int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	total := 0
	reasons := make(map[string]int, len(e.holds))
	for r, n := range e.holds {
		reasons[r] = n
		total += n
	}
	return total, reasons
}

func (e *Engine) judgeStats() (int, map[string]int, map[string]JudgeState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	skips := make(map[string]int, len(e.skips))
	for r, n := range e.skips {
		skips[r] = n
	}
	states := make(map[string]JudgeState, len(e.spend))
	for id, s := range e.spend {
		states[id] = JudgeState{StateKey: s.key, Calls: s.calls, Dialogs: len(s.sigs)}
	}
	return e.judgeCalls, skips, states
}
