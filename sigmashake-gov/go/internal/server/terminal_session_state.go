package server

import (
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"time"
)

const errCodeTermInvalidQuery = "SSG-TERM-0010"

const (
	termStateStarting = "starting"
	termStateRunning  = "running"
	termStateIdle     = "idle"
	termStateDormant  = "dormant"
)

const (
	maxStateScreenLines   = 500
	defaultStateIdleAfter = 5 * time.Second
	minStateIdleAfter     = 1.0
	maxStateIdleAfter     = 3600.0
)

var terminalStateNow = time.Now

type terminalSessionStateJSON struct { //goperf:ignore GP001 wire key order
	terminalSessionJSON
	State              string    `json:"state"`
	Alive              bool      `json:"alive"`
	LastOutputAt       time.Time `json:"lastOutputAt"`
	IdleSeconds        float64   `json:"idleSeconds"`
	LiveAgentSupported bool      `json:"liveAgentSupported"`
	Screen             *string   `json:"screen,omitempty"`
}

func deriveTerminalState(dormant bool, lastOutput, activity, now time.Time, idleAfter time.Duration) (string, time.Time) {
	if dormant {
		return termStateDormant, activity
	}
	if lastOutput.IsZero() {
		return termStateStarting, activity
	}
	if now.Sub(lastOutput) < idleAfter {
		return termStateRunning, lastOutput
	}
	return termStateIdle, lastOutput
}

func parseTerminalStateQuery(q url.Values) (screen int, idleAfter time.Duration, msg string) {
	idleAfter = defaultStateIdleAfter
	if raw := q.Get("screen"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > maxStateScreenLines {
			return 0, 0, "screen must be an integer from 0 to " + strconv.Itoa(maxStateScreenLines)
		}
		screen = n
	}
	if raw := q.Get("idleAfter"); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || !(v >= minStateIdleAfter && v <= maxStateIdleAfter) {
			return 0, 0, "idleAfter must be a number of seconds from 1 to 3600"
		}
		idleAfter = time.Duration(v * float64(time.Second))
	}
	return screen, idleAfter, ""
}

func (r *Router) handleTerminalSessionState(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	screen, idleAfter, msg := parseTerminalStateQuery(req.URL.Query())
	if msg != "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidQuery, msg)
		return
	}

	row := r.sessionJSONFor(sess)
	now := terminalStateNow()
	state, at := deriveTerminalState(row.Dormant, sess.LastOutput(), row.Updated, now, idleAfter)
	idle := now.Sub(at).Seconds()
	if idle < 0 {
		idle = 0
	}
	out := terminalSessionStateJSON{
		terminalSessionJSON: row,
		State:               state,
		Alive:               !row.Dormant,
		LastOutputAt:        at,
		IdleSeconds:         idle,
		LiveAgentSupported:  runtime.GOOS == "linux" || runtime.GOOS == "darwin",
	}
	if screen > 0 {
		tail, _ := sess.Peek(previewByteBudget)
		text, _ := lastNLines(string(tail), screen)
		out.Screen = &text
	}
	tag := out
	tag.IdleSeconds = 0
	writeJSONConditional(w, req, out, tag)
}
