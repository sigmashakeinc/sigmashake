package server

import (
	"encoding/json"
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	errCodeTermInvalidRequestID = "SSG-TERM-0017"
	errCodeTermCreateCanceled   = "SSG-TERM-0018"
	errCodeTermDuplicateRequest = "SSG-TERM-0019"
)

var terminalCreateBoundSeam = func(requestID string) {}

type terminalCreateCancelRequest struct {
	RequestID *string `json:"requestId"`
}

type terminalCreateCancelResponseJSON struct {
	OK             bool   `json:"ok"`
	RequestID      string `json:"requestId"`
	Outcome        string `json:"outcome"`
	EndedSessionID string `json:"endedSessionId,omitempty"`
}

func validRequestIDField(id *string) bool {
	return id == nil || terminal.ValidCreateRequestID(*id)
}

func (r *Router) beginCreateRequest(w http.ResponseWriter, id *string) (*terminal.CreateRequest, bool) {
	if id == nil {
		return nil, true
	}
	creq, res := r.termHub.BeginCreateRequest(*id)
	switch res {
	case terminal.CreateRequestCanceled:
		writeTerminalError(w, http.StatusConflict, errCodeTermCreateCanceled, "the create was canceled")
		return nil, false
	case terminal.CreateRequestDuplicate:
		writeTerminalError(w, http.StatusConflict, errCodeTermDuplicateRequest, "a create with this requestId was already made")
		return nil, false
	}
	return creq, true
}

func (r *Router) settleCreateRequest(w http.ResponseWriter, creq *terminal.CreateRequest, sess *terminal.Session) bool {
	if creq == nil {
		return true
	}
	terminalCreateBoundSeam(creq.ID())
	if !creq.Bind(sess.ID) {
		return true
	}
	r.termHub.Kill(sess.ID)
	writeTerminalError(w, http.StatusConflict, errCodeTermCreateCanceled, "the create was canceled")
	return false
}

func (r *Router) handleTerminalCreateCancel(w http.ResponseWriter, req *http.Request) {
	var body terminalCreateCancelRequest
	if err := decodeJSONBody(w, req, &body); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return
	}
	if body.RequestID == nil || !terminal.ValidCreateRequestID(*body.RequestID) {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidRequestID, "requestId must be 8 to 128 characters of A-Z a-z 0-9 _ -")
		return
	}
	outcome, ended := r.termHub.CancelCreateRequest(*body.RequestID)
	writeJSON(w, http.StatusOK, terminalCreateCancelResponseJSON{
		OK:             true,
		RequestID:      *body.RequestID,
		Outcome:        string(outcome),
		EndedSessionID: ended,
	})
}

func decodeJSONBody(w http.ResponseWriter, req *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, req.Body, 4096)).Decode(v)
}
