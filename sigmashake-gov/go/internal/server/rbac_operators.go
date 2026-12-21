package server

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

var openOperatorsFn = func() *operators.Store {
	return operators.Open(operators.DefaultPath(), logOperators)
}

func logOperators(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "[serve] "+format+"\n", a...)
}

func authOffReason(ops *operators.Store, now time.Time) string {
	if ops == nil {
		return ""
	}
	active := ops.ActiveCount(now)
	if ops.LoadFailed() {
		return "operators.json exists and did not load"
	}
	if active > 0 {
		return fmt.Sprintf("%d active named operator(s)", active)
	}
	return ""
}

func (r *Router) refuseAuthOff(w http.ResponseWriter, public bool) bool {
	if r.ownerToken() != "" || public || r.opStore == nil || authOffReason(r.opStore, r.now()) == "" {
		return false
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "auth_restart_required"})
	return true
}

func logAuthOffRefused(reason string) {
	logOperators("dashboard auth-off ignored, the token gate stays on: %s", reason)
}

func AuthOffRefusal() string {
	return authOffReason(openOperatorsFn(), time.Now())
}
