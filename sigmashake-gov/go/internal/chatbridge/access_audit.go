package chatbridge

import "errors"

const (
	AccessActionNeedsInput  = "needs-input"
	AccessActionThreadInput = "thread-input"
	AccessActionThreadKey   = "thread-key"
	AccessActionThreadStop  = "thread-stop"
)

const AccessReasonPartial = "partial"

type AccessRecord struct {
	Provider  string
	UserID    string
	Action    string
	SessionID string
	Allowed   bool
	Reason    string
}

func (r *Router) SetAccessAudit(fn func(AccessRecord)) {
	r.mu.Lock()
	r.access = fn
	r.mu.Unlock()
}

func (r *Router) auditAccess(rec AccessRecord) {
	r.mu.Lock()
	fn := r.access
	r.mu.Unlock()
	if fn != nil {
		fn(rec)
	}
}

func (r *Router) auditThread(prov, user, action, sessionID string) {
	r.auditAccess(AccessRecord{Provider: prov, UserID: user, Action: action, SessionID: sessionID, Allowed: true})
}

func (r *Router) auditThreadRefused(prov, user, sessionID, reason string) {
	r.auditAccess(AccessRecord{Provider: prov, UserID: user, Action: AccessActionThreadInput, SessionID: sessionID, Reason: reason})
}

type textTypedError struct{ err error }

func (e *textTypedError) Error() string { return e.err.Error() }
func (e *textTypedError) Unwrap() error { return e.err }

func (r *Router) auditPartial(prov, user, action, sessionID string, err error) {
	var typed *textTypedError
	if errors.As(err, &typed) {
		r.auditAccess(AccessRecord{Provider: prov, UserID: user, Action: action, SessionID: sessionID, Allowed: true, Reason: AccessReasonPartial})
	}
}
