package daemon

import (
	"sync"
	"time"
)

const (
	alertCooldown       = 10 * time.Minute
	alertMaxPerHour     = 6
	alertBurstWindow    = time.Minute
	alertBurstThreshold = 10

	alertTitle = "SigmaShake security alert"
)

var alertBodies = map[string]string{
	"update_verify_failed":    "A downloaded update failed verification and was discarded. See the desktop log.",
	"serve_ownership_refused": "A dashboard server on the local port was not started by this app, so the app refused to use it. See the desktop log.",
}

var alertBurstBodies = map[string]string{
	"rpc_origin_rejected": "Many messages from an unexpected page origin were refused. See the desktop log.",
	"csp_violation":       "The dashboard page reported many content security policy violations. See the desktop log.",
}

var (
	alertMu         sync.Mutex
	alertFn         func(id, title, body string)
	alertLast       = map[string]time.Time{}
	alertSent       []time.Time
	alertBursts     = map[string][]time.Time{}
	alertSuppressed int

	alertNow      = time.Now
	alertDispatch = func(f func()) { go f() }
)

func SetSecurityAlert(f func(id, title, body string)) {
	alertMu.Lock()
	defer alertMu.Unlock()
	alertFn = f
	alertLast = map[string]time.Time{}
	alertSent = nil
	alertBursts = map[string][]time.Time{}
	alertSuppressed = 0
}

func SecurityAlertsSuppressed() int {
	alertMu.Lock()
	defer alertMu.Unlock()
	return alertSuppressed
}

func raiseSecurityAlert(event string) {
	body, burst := alertBurstBodies[event]
	if !burst {
		var ok bool
		if body, ok = alertBodies[event]; !ok {
			return
		}
	}
	alertMu.Lock()
	fn := alertFn
	if fn == nil {
		alertMu.Unlock()
		return
	}
	now := alertNow()
	if burst && !burstReachedLocked(event, now) {
		alertMu.Unlock()
		return
	}
	if !allowAlertLocked(event, now) {
		alertSuppressed++
		alertMu.Unlock()
		return
	}
	alertMu.Unlock()
	id := "sec-alert-" + event
	alertDispatch(func() {
		defer func() { _ = recover() }()
		fn(id, alertTitle, body)
	})
}

func burstReachedLocked(event string, now time.Time) bool {
	cut := now.Add(-alertBurstWindow)
	kept := alertBursts[event][:0]
	for _, t := range alertBursts[event] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	kept = append(kept, now)
	if len(kept) >= alertBurstThreshold {
		alertBursts[event] = nil
		return true
	}
	alertBursts[event] = kept
	return false
}

func allowAlertLocked(event string, now time.Time) bool {
	if last, ok := alertLast[event]; ok && now.Sub(last) < alertCooldown {
		return false
	}
	cut := now.Add(-time.Hour)
	kept := alertSent[:0]
	for _, t := range alertSent {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	alertSent = kept
	if len(alertSent) >= alertMaxPerHour {
		return false
	}
	alertSent = append(alertSent, now)
	alertLast[event] = now
	return true
}
