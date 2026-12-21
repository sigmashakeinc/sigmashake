package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	terminalAskMaxTextBytes   = 4000
	terminalAskMaxBodyBytes   = 64 << 10
	terminalAskDefaultTimeout = 12 * time.Second
	terminalAskMinTimeout     = time.Second
	terminalAskMaxTimeout     = time.Minute
)

const (
	errCodeTermAskBusy      = "SSG-TERM-0011"
	errCodeTermAskNotClaude = "SSG-TERM-0012"
	errCodeTermAskTimeout   = "SSG-TERM-0013"
	errCodeTermAskFailed    = "SSG-TERM-0014"
	errCodeTermAskNotReady  = "SSG-TERM-0015"
)

var terminalAskBusy sync.Map

var (
	terminalAskPort      = func(r *Router) chatbridge.AskPort { return chatAnswerPort{newChatSpawner(r)} }
	terminalAskOptions   = func() chatbridge.AskOptions { return chatbridge.AskOptions{} }
	terminalAskLiveAgent = func(s *terminal.Session) string { return s.LiveAgent() }
	terminalAskScreen    = terminal.ClaudeScreen
)

type terminalAskRequest struct {
	Text      string `json:"text"`
	TimeoutMs *int   `json:"timeoutMs"`
}

func clampAskTimeout(ms *int) time.Duration {
	if ms == nil {
		return terminalAskDefaultTimeout
	}
	d := time.Duration(*ms) * time.Millisecond
	switch {
	case d < terminalAskMinTimeout:
		return terminalAskMinTimeout
	case d > terminalAskMaxTimeout:
		return terminalAskMaxTimeout
	}
	return d
}

func decodeTerminalAsk(w http.ResponseWriter, req *http.Request) (terminalAskRequest, bool) {
	var body terminalAskRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, terminalAskMaxBodyBytes)).Decode(&body); err != nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "invalid JSON body")
		return body, false
	}
	if body.Text == "" || len(body.Text) > terminalAskMaxTextBytes {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidPrompt, "text must be 1 to 4000 bytes")
		return body, false
	}
	return body, true
}

func (r *Router) askableSession(w http.ResponseWriter, id string) (*terminal.Session, bool) {
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return nil, false
	}
	if sess.AgentSnapshot() != "claude" || terminalAskLiveAgent(sess) != "claude" {
		writeTerminalError(w, http.StatusUnprocessableEntity, errCodeTermAskNotClaude, "session agent is not Claude Code")
		return nil, false
	}
	return sess, true
}

func askPaneEmpty(sess *terminal.Session) bool {
	screen, ok := terminalAskScreen(sess)
	return ok && terminal.ClaudePromptEmpty(screen)
}

func terminalAskFailure(err error) (status int, code, msg string) {
	switch {
	case errors.Is(err, chatbridge.ErrAskTimeout):
		return http.StatusGatewayTimeout, errCodeTermAskTimeout, "timeout"
	case errors.Is(err, chatbridge.ErrAskSessionGone):
		return http.StatusNotFound, errCodeTermNotFound, "session ended during the ask"
	case errors.Is(err, chatbridge.ErrAskEmpty), errors.Is(err, chatbridge.ErrAskShellMode), errors.Is(err, chatbridge.ErrAskCommandPrefix):
		return http.StatusBadRequest, errCodeTermInvalidPrompt, "text is empty or starts with one of ! / # & @"
	}
	return http.StatusBadGateway, errCodeTermAskFailed, "could not send the text to the session"
}

func askOptionsClock(opts chatbridge.AskOptions) func() time.Time {
	if opts.Now == nil {
		return time.Now
	}
	return opts.Now
}

func (r *Router) handleTerminalAsk(w http.ResponseWriter, req *http.Request) {
	body, ok := decodeTerminalAsk(w, req)
	if !ok {
		return
	}
	id := req.PathValue("id")
	sess, ok := r.askableSession(w, id)
	if !ok {
		return
	}
	if _, busy := terminalAskBusy.LoadOrStore(id, struct{}{}); busy {
		writeTerminalError(w, http.StatusConflict, errCodeTermAskBusy, "another ask is in flight on this session")
		return
	}
	defer terminalAskBusy.Delete(id)
	if !askPaneEmpty(sess) {
		writeTerminalError(w, http.StatusConflict, errCodeTermAskNotReady, "pane is not at an empty Claude prompt")
		return
	}

	opts := terminalAskOptions()
	opts.Timeout = clampAskTimeout(body.TimeoutMs)
	now := askOptionsClock(opts)
	start := now()
	res, err := chatbridge.Ask(req.Context(), r.govAskPort(), id, body.Text, opts)
	if err != nil {
		status, code, msg := terminalAskFailure(err)
		writeTerminalError(w, status, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reply": res.Reply, "model": res.Model, "ms": now().Sub(start).Milliseconds()})
}
