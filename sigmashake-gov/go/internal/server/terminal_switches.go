package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	switchCloudTests      = "cloud_tests"
	switchOpenrigSessions = "openrig_sessions"
)

const (
	terminalSwitchesMaxSessionIDs     = 256
	terminalSwitchesMaxSessionEntries = 256
	terminalSwitchesMaxIDLen          = netallow.MaxPaneIDLen
)

const (
	errCodeSwitchesFileUnhealthy = "switches_file_unhealthy"
	errCodeSwitchesNoSession     = "session_ids_unknown"
	errCodeSwitchesTooManyEntry  = "switches_sessions_full"
)

const terminalSessionIDHeader = "X-SSG-Terminal-Session-Id"

const terminalSwitchesAuditTool = "terminal.switches"

const (
	errCodeOpenrigSessionsOff = "openrig_sessions_off"
	openrigSessionsOffText    = "openrig sessions are off (SS Terminal switch)"
	openrigRequestIDPrefix    = "og-"
)

var terminalSwitchesMu sync.Mutex

type terminalSwitches struct {
	CloudTests      bool                       `json:"cloud_tests"`
	OpenrigSessions bool                       `json:"openrig_sessions"`
	UpdatedAt       *string                    `json:"updated_at"`
	Sessions        map[string]map[string]bool `json:"sessions"`
}

func resolveTerminalSwitch(st terminalSwitches, key, sessionID string) bool {
	if sessionID != "" {
		if v, ok := st.Sessions[sessionID][key]; ok {
			return v
		}
	}
	if key == switchCloudTests {
		return st.CloudTests
	}
	return st.OpenrigSessions
}

type terminalSwitchesFile struct {
	Version         int    `json:"version"`
	CloudTests      bool   `json:"cloud_tests"`
	OpenrigSessions bool   `json:"openrig_sessions"`
	UpdatedAt       string `json:"updated_at"`

	Sessions map[string]map[string]bool `json:"sessions,omitempty"`
}

func terminalSwitchesPath() string {
	return filepath.Join(config.Home(), ".sigmashake", "terminal", "switches.json")
}

func loadTerminalSwitches() terminalSwitches {
	st, _ := readTerminalSwitches()
	return st
}

func readTerminalSwitches() (terminalSwitches, bool) {
	raw, err := os.ReadFile(terminalSwitchesPath())
	if errors.Is(err, os.ErrNotExist) {
		return terminalSwitches{CloudTests: true, OpenrigSessions: true, Sessions: map[string]map[string]bool{}}, true
	}
	off := terminalSwitches{Sessions: map[string]map[string]bool{}}
	if err != nil {
		acceptLogf("[terminal/switches] warning: cannot read %s: %v: both switches are off", terminalSwitchesPath(), err)
		return off, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		acceptLogf("[terminal/switches] warning: %s is not a JSON object: both switches are off", terminalSwitchesPath())
		return off, false
	}
	st := terminalSwitches{
		CloudTests:      switchValue(obj, switchCloudTests),
		OpenrigSessions: switchValue(obj, switchOpenrigSessions),
		Sessions:        sessionSwitchValues(obj["sessions"]),
	}
	var at string
	if v, ok := obj["updated_at"]; ok && json.Unmarshal(v, &at) == nil {
		st.UpdatedAt = &at
	}
	return st, true
}

func switchValue(obj map[string]json.RawMessage, key string) bool {
	v, ok := obj[key]
	if !ok {
		return true
	}
	var b bool
	return json.Unmarshal(v, &b) == nil && b
}

func sessionSwitchValues(raw json.RawMessage) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	var sessions map[string]json.RawMessage
	if raw == nil || json.Unmarshal(raw, &sessions) != nil {
		return out
	}
	for id, entryRaw := range sessions {
		var entry map[string]json.RawMessage
		if json.Unmarshal(entryRaw, &entry) != nil || entry == nil {
			continue
		}
		vals := map[string]bool{}
		for _, key := range []string{switchCloudTests, switchOpenrigSessions} {
			if v, ok := entry[key]; ok {
				var b bool
				vals[key] = json.Unmarshal(v, &b) == nil && b
			}
		}
		if len(vals) > 0 {
			out[id] = vals
		}
	}
	return out
}

func saveTerminalSwitches(st terminalSwitches, at time.Time) error {
	path := terminalSwitchesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(terminalSwitchesFile{
		Version: 1, CloudTests: st.CloudTests, OpenrigSessions: st.OpenrigSessions,
		UpdatedAt: at.UTC().Format(time.RFC3339), Sessions: st.Sessions,
	})
	if err != nil {
		return err
	}
	return config.AtomicWriteSecret(path, append(data, '\n'))
}

func (r *Router) registerTerminalSwitches() {
	r.mux.HandleFunc("GET /api/terminal/switches", r.handleTerminalSwitchesGet)
	r.mux.HandleFunc("PUT /api/terminal/switches", r.handleTerminalSwitchesPut)
	terminal.SetSessionEndHook(forgetTerminalSwitchSession)
}

func forgetTerminalSwitchSession(id string) {
	if id == "" {
		return
	}
	terminalSwitchesMu.Lock()
	defer terminalSwitchesMu.Unlock()
	st, healthy := readTerminalSwitches()
	if _, ok := st.Sessions[id]; !healthy || !ok {
		return
	}
	delete(st.Sessions, id)
	if err := saveTerminalSwitches(st, time.Now()); err != nil {
		acceptLogf("[terminal/switches] drop session %s failed: %v", id, err)
	}
}

func ownsDefaultDataDir() bool {
	return filepath.Clean(config.Dir()) == filepath.Clean(filepath.Join(config.Home(), ".sigmashake"))
}

func (r *Router) pruneTerminalSwitchSessions(st *terminalSwitches) {
	if r.termHub == nil || !ownsDefaultDataDir() {
		return
	}
	for id := range st.Sessions {
		if r.termHub.Get(id) == nil {
			delete(st.Sessions, id)
		}
	}
}

func (r *Router) requestTerminalSessionID(req *http.Request) string {
	id := strings.TrimSpace(req.Header.Get(terminalSessionIDHeader))
	if id == "" || len(id) > terminalSwitchesMaxIDLen || r.termHub == nil || r.termHub.Get(id) == nil {
		return ""
	}
	return id
}

func cloneTerminalSwitches(st terminalSwitches) terminalSwitches {
	out := st
	out.Sessions = make(map[string]map[string]bool, len(st.Sessions))
	for id, entry := range st.Sessions {
		cp := make(map[string]bool, len(entry))
		for k, v := range entry {
			cp[k] = v
		}
		out.Sessions[id] = cp
	}
	return out
}

func (r *Router) handleTerminalSwitchesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, loadTerminalSwitches())
}

type terminalSwitchesPutAnswer struct {
	terminalSwitches
	SkippedSessionIDs []string `json:"skipped_session_ids,omitempty"`
}

func (r *Router) handleTerminalSwitchesPut(w http.ResponseWriter, req *http.Request) {
	patch, ok := readTerminalSwitchesPatch(w, req)
	if !ok {
		return
	}
	terminalSwitchesMu.Lock()
	defer terminalSwitchesMu.Unlock()
	old, healthy := readTerminalSwitches()
	if sessionPatchOnUnhealthyFile(w, patch, healthy) {
		return
	}
	next, skipped, ok := r.applyTerminalSwitchesPatch(w, old, patch)
	if !ok {
		return
	}
	if healthy && !terminalSwitchesChanged(old, next) {
		writeJSON(w, http.StatusOK, terminalSwitchesPutAnswer{old, skipped})
		return
	}
	r.pruneTerminalSwitchSessions(&next)
	if terminalSwitchesOverCap(patch, old, next) {
		writeTerminalError(w, http.StatusBadRequest, errCodeSwitchesTooManyEntry, "too many sessions hold a switch value")
		return
	}
	r.saveTerminalSwitchesAndAnswer(w, req, old, next, skipped)
}

func readTerminalSwitchesPatch(w http.ResponseWriter, req *http.Request) (terminalSwitchesPatch, bool) {
	var body map[string]json.RawMessage
	if !acceptReadBody(w, req, &body) {
		return terminalSwitchesPatch{}, false
	}
	patch, msg := parseTerminalSwitchesPatch(body)
	if msg != "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, msg)
		return patch, false
	}
	return patch, true
}

func sessionPatchOnUnhealthyFile(w http.ResponseWriter, patch terminalSwitchesPatch, healthy bool) bool {
	if patch.sessionIDs == nil || healthy {
		return false
	}
	writeTerminalError(w, http.StatusConflict, errCodeSwitchesFileUnhealthy, "the switch file is not healthy: set a host value first to repair it")
	return true
}

func (r *Router) applyTerminalSwitchesPatch(w http.ResponseWriter, old terminalSwitches, patch terminalSwitchesPatch) (terminalSwitches, []string, bool) {
	next := cloneTerminalSwitches(old)
	if patch.sessionIDs == nil {
		applyHostSwitchPatch(&next, patch.values)
		return next, nil, true
	}
	skipped, known := r.applySessionSwitchPatch(&next, patch)
	if known == 0 {
		writeTerminalError(w, http.StatusBadRequest, errCodeSwitchesNoSession, "no session id is known to the terminal hub")
		return next, skipped, false
	}
	return next, skipped, true
}

func applyHostSwitchPatch(next *terminalSwitches, values map[string]bool) {
	if v, ok := values[switchCloudTests]; ok {
		next.CloudTests = v
	}
	if v, ok := values[switchOpenrigSessions]; ok {
		next.OpenrigSessions = v
	}
}

func (r *Router) applySessionSwitchPatch(next *terminalSwitches, patch terminalSwitchesPatch) ([]string, int) {
	var skipped []string
	known := 0
	for _, id := range patch.sessionIDs {
		if r.termHub != nil && r.termHub.Get(id) == nil {
			skipped = append(skipped, id)
			continue
		}
		known++
		entry := next.Sessions[id]
		if entry == nil {
			entry = map[string]bool{}
		}
		for k, v := range patch.values {
			entry[k] = v
		}
		next.Sessions[id] = entry
	}
	return skipped, known
}

func terminalSwitchesChanged(old, next terminalSwitches) bool {
	return next.CloudTests != old.CloudTests || next.OpenrigSessions != old.OpenrigSessions || !reflect.DeepEqual(next.Sessions, old.Sessions)
}

func terminalSwitchesOverCap(patch terminalSwitchesPatch, old, next terminalSwitches) bool {
	return patch.sessionIDs != nil && len(next.Sessions) > terminalSwitchesMaxSessionEntries && len(next.Sessions) > len(old.Sessions)
}

func (r *Router) saveTerminalSwitchesAndAnswer(w http.ResponseWriter, req *http.Request, old, next terminalSwitches, skipped []string) {
	now := time.Now().UTC()
	if err := saveTerminalSwitches(next, now); err != nil {
		acceptLogf("[terminal/switches] save failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "save terminal switches failed"})
		return
	}
	at := now.Format(time.RFC3339)
	next.UpdatedAt = &at
	r.terminalSwitchesAudit(req, old, next, now)
	writeJSON(w, http.StatusOK, terminalSwitchesPutAnswer{next, skipped})
}

type terminalSwitchesPatch struct {
	values     map[string]bool
	sessionIDs []string
}

func parseTerminalSwitchesPatch(body map[string]json.RawMessage) (terminalSwitchesPatch, string) {
	patch := terminalSwitchesPatch{values: make(map[string]bool, len(body))}
	for k, v := range body {
		if k == "session_ids" {
			ids, msg := parseTerminalSwitchSessionIDs(v)
			if msg != "" {
				return patch, msg
			}
			patch.sessionIDs = ids
			continue
		}
		if k != switchCloudTests && k != switchOpenrigSessions {
			return patch, "unknown key: " + k
		}
		switch strings.TrimSpace(string(v)) {
		case "true":
			patch.values[k] = true
		case "false":
			patch.values[k] = false
		default:
			return patch, k + " must be a boolean"
		}
	}
	if len(patch.values) == 0 {
		return patch, "cloud_tests or openrig_sessions is required"
	}
	return patch, ""
}

func parseTerminalSwitchSessionIDs(raw json.RawMessage) ([]string, string) {
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil || ids == nil {
		return nil, "session_ids must be an array of strings"
	}
	if len(ids) == 0 {
		return nil, "session_ids must not be empty"
	}
	if len(ids) > terminalSwitchesMaxSessionIDs {
		return nil, "session_ids has too many ids"
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" || len(id) > terminalSwitchesMaxIDLen {
			return nil, "session_ids must hold non-empty ids of at most 128 bytes"
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, ""
}

type terminalSwitchesAuditRow struct {
	Old        terminalSwitches `json:"old"`
	New        terminalSwitches `json:"new"`
	RemoteAddr string           `json:"remote_addr"`
	UserAgent  string           `json:"user_agent"`
	At         time.Time        `json:"at"`
}

func (r *Router) terminalSwitchesAudit(req *http.Request, oldV, newV terminalSwitches, at time.Time) {
	if r.db == nil {
		return
	}
	input, _ := json.Marshal(terminalSwitchesAuditRow{
		Old: oldV, New: newV, RemoteAddr: req.RemoteAddr, UserAgent: cutUserAgent(req.UserAgent()), At: at,
	})
	zero := int64(0)
	source, client := "daemon", "ssg-terminal-switches"
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           terminalSwitchesAuditTool,
		Input:          string(input),
		Decision:       "log",
		Timestamp:      at.Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if host := acceptPeerHost(req.RemoteAddr); host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[terminal/switches] audit: from=%s: write failed: %v", req.RemoteAddr, err)
	}
}

func (r *Router) openrigCreateRefused(w http.ResponseWriter, req *http.Request, body terminalCreateRequest) bool {
	if body.RequestID == nil || !strings.HasPrefix(*body.RequestID, openrigRequestIDPrefix) {
		return false
	}
	if resolveTerminalSwitch(loadTerminalSwitches(), switchOpenrigSessions, r.requestTerminalSessionID(req)) {
		return false
	}
	writeTerminalError(w, http.StatusConflict, errCodeOpenrigSessionsOff, openrigSessionsOffText)
	return true
}
