package terminal

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"runtime"
	"strconv"
	"time"
)

var (
	inheritPauseMax = 60 * time.Second
	sweepPausedHook = func() {}
)

func (h *Hub) pauseSweep() {
	h.execMu.Lock()
	defer h.execMu.Unlock()
	h.execPausedUntil = time.Now().Add(inheritPauseMax)
	if h.execResume == nil {
		h.execResume = make(chan struct{})
	}
}

func (h *Hub) resumeAfterExec() {
	h.previewHalt.Store(false)
	h.execMu.Lock()
	defer h.execMu.Unlock()
	h.execPausedUntil = time.Time{}
	if h.execResume != nil {
		close(h.execResume)
		h.execResume = nil
	}
}

func (h *Hub) beginSweepRestore() (end func()) {
	for {
		h.execMu.Lock()
		wait := time.Until(h.execPausedUntil)
		if h.execResume == nil || wait <= 0 {
			h.execInflight++
			h.execMu.Unlock()
			return func() {
				h.execMu.Lock()
				h.execInflight--
				h.execMu.Unlock()
			}
		}
		resume := h.execResume
		h.execMu.Unlock()
		sweepPausedHook()
		t := time.NewTimer(wait)
		select {
		case <-resume:
		case <-t.C:
		}
		t.Stop()
	}
}

func (h *Hub) sweepRestoring() int {
	h.execMu.Lock()
	defer h.execMu.Unlock()
	return h.execInflight
}

var ErrPTYInheritUnsupported = errors.New("terminal: pty inherit unsupported on this platform")

const (
	envInheritPID          = "SSG_INHERIT_PID"
	envTermInherit         = "SSG_TERM_INHERIT"
	envInheritSweep        = "SSG_INHERIT_SWEEP"
	envInheritSweepPending = "pending"
)

type inheritEntry struct {
	//goperf:ignore GP001 the JSON handoff record keys are written in field order
	ID             string `json:"id"`
	FD             int    `json:"fd"`
	PID            int    `json:"pid"`
	Cols           uint16 `json:"cols"`
	Rows           uint16 `json:"rows"`
	Title          string `json:"title"`
	Cwd            string `json:"cwd"`
	Agent          string `json:"agent"`
	AgentSessionID string `json:"agentSessionId"`
	ShellPref      string `json:"shellPref"`

	APIKeyAccepted bool `json:"apiKeyAccepted,omitempty"`
	APIKeyPid      int  `json:"apiKeyPid,omitempty"`
}

const envTermInheritInf = "SSG_TERM_INHERIT_INF"

const envTermInheritScopes = "SSG_TERM_INHERIT_SCOPES"

type inheritInference struct {
	Agent   string `json:"agent"`
	Sig     string `json:"sig"`
	Backend string `json:"backend,omitempty"`
	Model   string `json:"model,omitempty"`
	Cred    string `json:"cred,omitempty"`
	Label   string `json:"label,omitempty"`
}

func parseInheritInference(raw string) map[string]inheritInference {
	if raw == "" {
		return nil
	}
	var m map[string]inheritInference
	if json.Unmarshal([]byte(raw), &m) != nil {
		log.Printf("[terminal/inherit] corrupt %s: the kept panes have an unknown inference record", envTermInheritInf)
		return nil
	}
	return m
}

func inheritInferenceOf(sh inferenceShell) *inheritInference {
	if sh.unknown {
		return nil
	}
	return &inheritInference{Agent: sh.agent, Sig: sh.sig, Backend: sh.backend, Model: sh.model, Cred: sh.cred, Label: sh.label}
}

func shellFromInherit(in *inheritInference) inferenceShell {
	if in == nil {
		return inferenceShell{unknown: true}
	}
	if in.Agent == claudeAgentID && in.Backend == APIBackendVertex {
		return inferenceShell{unknown: true}
	}
	return inferenceShell{agent: in.Agent, sig: in.Sig, backend: in.Backend, model: in.Model, cred: in.Cred, label: in.Label}
}

func PtyInheritMode() string {
	if runtime.GOOS == "windows" {
		return "none"
	}
	return "exec"
}

func InheritedSessionPIDs() map[int]struct{} {
	pidStr := os.Getenv(envInheritPID)
	raw := os.Getenv(envTermInherit)
	if pidStr == "" || raw == "" {
		return nil
	}
	wantPID, err := strconv.Atoi(pidStr)
	if err != nil || wantPID != os.Getpid() {
		return nil
	}
	var entries []inheritEntry
	if json.Unmarshal([]byte(raw), &entries) != nil {
		return nil
	}
	pids := make(map[int]struct{}, len(entries))
	for _, e := range entries {
		if e.PID > 0 {
			pids[e.PID] = struct{}{}
		}
	}
	return pids
}
