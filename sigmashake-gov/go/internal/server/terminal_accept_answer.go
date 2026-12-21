package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

var (
	acceptFollowUpWait    = 30 * time.Second
	acceptFollowUpPoll    = 500 * time.Millisecond
	acceptFollowUpAskWait = 3 * time.Second
	acceptFollowNow       = time.Now
	acceptFollowSleep     = time.Sleep
)

var acceptFollowWG sync.WaitGroup

var acceptTargetFor = func(s *terminal.Session) accept.Target { return s }

func (r *Router) registerTerminalAcceptAnswer() {
	r.mux.HandleFunc("GET /api/terminal/accept/held", r.handleTerminalAcceptHeld)
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/accept/answer", r.handleTerminalAcceptAnswer)
}

type heldReply struct {
	accept.HeldDialog
	AutoAccept bool `json:"autoAccept"`
}

var acceptToolInputFor = func(e *accept.Engine, h accept.HeldDialog) accept.HeldDialog { return e.WithToolInput(h) }

func (r *Router) handleTerminalAcceptHeld(w http.ResponseWriter, req *http.Request) {
	held := []heldReply{}
	if r.acceptEngine != nil {
		remote := isRemoteListenerRequest(req)
		for _, h := range r.acceptEngine.Held() {
			d := h
			if !remote {
				d = acceptToolInputFor(r.acceptEngine, h)
			}
			held = append(held, heldReply{HeldDialog: d, AutoAccept: r.acceptEngine.AutoAccept(h.SessionID)})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": r.acceptStatus().Enabled, "held": held})
}

type optionField string

func (o *optionField) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*o = optionField(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*o = optionField(n.String())
	return nil
}

type answerBody struct {
	StateKey string      `json:"stateKey"`
	Action   string      `json:"action"`
	Option   optionField `json:"option"`
	Reason   string      `json:"reason"`
	DialogID string      `json:"dialogId"`
}

const answerRetryAfter = "2"

func answerStatus(code string) int {
	switch code {
	case accept.CodeBadRequest:
		return http.StatusBadRequest
	case accept.CodeNoHeld:
		return http.StatusNotFound
	case accept.CodeStateMismatch, accept.CodeDialogChanged, accept.CodeAPIKeyNotEngaged:
		return http.StatusConflict
	case accept.CodeInputBusy, accept.CodeBlocked, accept.CodeCaptureFailed:
		return http.StatusServiceUnavailable
	case accept.CodeAutoAcceptOff:
		return http.StatusLocked
	case accept.CodePersistent, accept.CodeDeclineOnly, accept.CodeNotYes, accept.CodeUnknownOption, accept.CodeNoDeclineOption, accept.CodeNotAgentDialog:
		return http.StatusUnprocessableEntity
	case accept.CodeWriteFailed:
		return http.StatusBadGateway
	}
	return http.StatusInternalServerError
}

func (r *Router) handleTerminalAcceptAnswer(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	var body answerBody
	if !acceptReadBody(w, req, &body) {
		r.noteAnswerRefusal(req, id, "", accept.CodeBadRequest)
		return
	}
	sess := r.acceptAnswerSession(id)
	if sess == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		r.noteAnswerRefusal(req, id, body.Action, "session-not-found")
		return
	}
	if r.acceptEngine == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "auto-accept engine is not running"})
		return
	}
	dialogID, ok := r.remoteChoiceCheck(w, req, id, &body)
	if !ok {
		r.noteAnswerRefusal(req, id, body.Action, errRemoteChoiceNotAllowed)
		return
	}
	defer noteRemoteAnswerOrigin(req, id)()
	res, err := r.acceptEngine.Answer(req.Context(), acceptTargetFor(sess), accept.AnswerRequest{
		SessionID: id, StateKey: body.StateKey, Action: body.Action, Option: string(body.Option), Reason: body.Reason,
		DialogID: dialogID,
	})
	if err != nil {
		acceptAnswerFail(w, err)
		return
	}
	followUp := "none"
	if res.FollowUp != "" {
		followUp = "queued"
		acceptFollowWG.Add(1)
		go r.acceptFollowUp(sess, id, body.StateKey, res.FollowUp)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kind": res.Kind, "digit": res.Digit, "followUp": followUp})
}

func (r *Router) acceptAnswerSession(id string) *terminal.Session {
	if id != "" && r.termHub != nil {
		return r.termHub.Get(id)
	}
	return nil
}

func acceptAnswerFail(w http.ResponseWriter, err error) {
	code := accept.AnswerCode(err)
	if code == accept.CodeBadRequest {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "action, option, or reason is missing or not valid")
		return
	}
	status := answerStatus(code)
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", answerRetryAfter)
	}
	writeJSON(w, status, map[string]any{"error": code})
}

const errRemoteChoiceNotAllowed = "remote_choice_not_allowed"

func (r *Router) remoteChoiceCheck(w http.ResponseWriter, req *http.Request, id string, body *answerBody) (string, bool) {
	dialogID := strings.TrimSpace(body.DialogID)
	if !isRemoteListenerRequest(req) || (body.Action != accept.ActionApprove && body.Action != accept.ActionChoose) {
		return dialogID, true
	}
	h, ok := r.acceptEngine.HeldEntry(id)
	if !ok {
		return dialogID, true
	}
	if !accept.OnceChoice(h, string(body.Option)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": errRemoteChoiceNotAllowed})
		return "", false
	}
	if dialogID == "" {
		dialogID = h.DialogID
	}
	return dialogID, true
}

func (r *Router) noteAnswerRefusal(req *http.Request, id, action, code string) {
	if r.acceptEngine != nil {
		r.acceptEngine.NoteRouteRefusal(req.Context(), id, action, code)
	}
}

var (
	errFollowBusy     = errors.New("another ask runs on the session")
	errFollowNotReady = errors.New("the pane is not at an empty Claude prompt")
	errFollowNotLive  = errors.New("the session has no live Claude")
)

func (r *Router) acceptFollowUp(sess *terminal.Session, id, stateKey, text string) {
	defer acceptFollowWG.Done()
	eng := r.acceptEngine
	deadline := acceptFollowNow().Add(acceptFollowUpWait)
	for {
		if r.termHub == nil || r.termHub.Get(id) == nil {
			eng.NoteFollowUp(context.Background(), id, stateKey, false, "session ended")
			return
		}
		switch err := r.acceptSendAsk(sess, id, text); {
		case err == nil:
			eng.NoteFollowUp(context.Background(), id, stateKey, true, "")
			return
		case errors.Is(err, errFollowBusy), errors.Is(err, errFollowNotReady):
		default:
			eng.NoteFollowUp(context.Background(), id, stateKey, false, err.Error())
			return
		}
		if !acceptFollowNow().Before(deadline) {
			eng.NoteFollowUp(context.Background(), id, stateKey, false, "timeout: no empty prompt")
			return
		}
		acceptFollowSleep(acceptFollowUpPoll)
	}
}

func (r *Router) acceptSendAsk(sess *terminal.Session, id, text string) error {
	if sess.AgentSnapshot() != "claude" || terminalAskLiveAgent(sess) != "claude" {
		return errFollowNotLive
	}
	if _, busy := terminalAskBusy.LoadOrStore(id, struct{}{}); busy {
		return errFollowBusy
	}
	defer terminalAskBusy.Delete(id)
	if !askPaneEmpty(sess) {
		return errFollowNotReady
	}
	opts := terminalAskOptions()
	opts.Timeout = acceptFollowUpAskWait
	_, err := chatbridge.Ask(context.Background(), r.govAskPort(), id, text, opts)
	if err != nil && !errors.Is(err, chatbridge.ErrAskTimeout) {
		return err
	}
	return nil
}
