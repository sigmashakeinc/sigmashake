package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrClaudePermissionModeInvalid = errors.New("terminal: invalid claude permission mode")

var claudePermissionModes = map[string]bool{
	"acceptEdits": true, "auto": true, "bypassPermissions": true,
	"manual": true, "dontAsk": true, "plan": true,
}

func ValidClaudePermissionMode(mode string) bool { return claudePermissionModes[mode] }

const (
	claudePermissionFlag  = "--permission-mode"
	claudeSkipPermissions = "--dangerously-skip-permissions"
)

const claudeSkipPermissionsEnv = "CLAUDE_CODE_EVEN_MORE_DANGEROUSLY_SKIP_PERMISSIONS"

type ClaudeNewSessionDefaults struct {
	PermissionMode     string `json:"permissionMode"`
	SkipPermissionsEnv bool   `json:"skipPermissionsEnv"`
	Ultracode          bool   `json:"ultracode"`
}

func (d ClaudeNewSessionDefaults) validate() error {
	if d.PermissionMode != "" && !ValidClaudePermissionMode(d.PermissionMode) {
		return fmt.Errorf("%w: newSessionDefaults permissionMode %q is not allowed", ErrClaudeAccountInvalid, d.PermissionMode)
	}
	return nil
}

func (d ClaudeNewSessionDefaults) normalized() ClaudeNewSessionDefaults {
	if d.validate() != nil {
		d.PermissionMode = ""
	}
	return d
}

var newSessionDefaultsSource = func() ClaudeNewSessionDefaults {
	st, err := ActiveClaudeAccountStore().Settings()
	if err != nil {
		return ClaudeNewSessionDefaults{}
	}
	return st.NewSessionDefaults.normalized()
}

func newSessionDefaultsFor(a Agent) ClaudeNewSessionDefaults {
	if a.ID != claudeAgentID {
		return ClaudeNewSessionDefaults{}
	}
	return newSessionDefaultsSource()
}

func (d ClaudeNewSessionDefaults) applyTo(f ShellFamily, a Agent, mode string) (Agent, string) {
	if a.ID != claudeAgentID {
		return a, mode
	}
	mode = d.EffectiveMode(mode)
	if d.Ultracode {
		a = a.withDefaultUltracode(f)
	}
	return a, mode
}

func (d ClaudeNewSessionDefaults) EffectiveMode(mode string) string {
	if mode == "" && ValidClaudePermissionMode(d.PermissionMode) {
		return d.PermissionMode
	}
	return mode
}

func (d ClaudeNewSessionDefaults) on() bool {
	return ValidClaudePermissionMode(d.PermissionMode) || d.SkipPermissionsEnv || d.Ultracode
}

func (d ClaudeNewSessionDefaults) envCommand(f ShellFamily, cmd string) string {
	if !d.on() {
		return cmd
	}
	if d.SkipPermissionsEnv {
		cmd = claudeScopedEnvCommand(f, claudeSkipPermissionsEnv, "1", cmd)
	}
	n := ActiveClaudeAccountStore().AgentBudget(ClaudeAccount{ID: DefaultClaudeAccountID})
	return claudeAgentBudgetCommand(f, n, cmd)
}

func claudePermissionModeFromTranscript(tail []byte) string {
	for end := len(tail); end > 0; {
		start := bytes.LastIndexByte(tail[:end], '\n') + 1
		line := tail[start:end]
		end = start - 1
		if !bytes.Contains(line, []byte(`"permissionMode"`)) {
			continue
		}
		var e struct {
			Mode string `json:"permissionMode"`
		}
		if json.Unmarshal(line, &e) != nil || e.Mode == "" {
			continue
		}
		if claudePermissionModes[e.Mode] {
			return e.Mode
		}
		return ""
	}
	return ""
}

func claudePermissionModeFromArgs(args []string) string {
	mode := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == claudeSkipPermissions:
			mode = "bypassPermissions"
		case args[i] == claudePermissionFlag && i+1 < len(args):
			i++
			mode = args[i]
		case strings.HasPrefix(args[i], claudePermissionFlag+"="):
			mode = strings.TrimPrefix(args[i], claudePermissionFlag+"=")
		}
	}
	if !claudePermissionModes[mode] {
		return ""
	}
	return mode
}

func (s *Session) defaultClaudeDir() string {
	if h := s.hub; h != nil && h.claudeHome != "" {
		return filepath.Join(h.claudeHome, ".claude")
	}
	return ActiveClaudeAccountStore().claudeHome
}

func (s *Session) claudeResumeMode(claudeHome, sid string) string {
	return s.claudeModeWith(sid, claudeNewestTranscriptMode(claudeHome, sid))
}

func (s *Session) claudeListMode(claudeHome, sid string) string {
	tm := s.claudeListTranscriptMode(claudeHome, sid)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeModeOrFallbackLocked(s.claudeFO.modeOverride.peekLocked(sid, tm), tm)
}

func (s *Session) claudeModeWith(sid, tm string) string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeModeOrFallbackLocked(s.claudeFO.modeOverride.activeLocked(sid, tm), tm)
}

func (s *Session) claudeModeOrFallbackLocked(m, tm string) string {
	if m != "" {
		return m
	}
	if tm != "" {
		return tm
	}
	return claudePermissionModeFromArgs(s.agentArgs)
}

func claudeNewestTranscriptMode(claudeHome, sid string) string {
	return claudePermissionModeFromTranscript(claudeTranscriptTail(claudeHome, sid))
}

type claudeModeCache struct {
	home, sid, path string
	size            int64
	mtime           time.Time
	checked         time.Time
	mode            string
	valid           bool
}

const claudeStatTTLDefault = 2 * time.Second

var claudeStatTTL = claudeStatTTLDefault

var claudeStatNow = time.Now

func (c claudeModeCache) fresh(home, sid string, now time.Time, ttl time.Duration) bool {
	if ttl <= 0 || !c.holds(home, sid) || now.Before(c.checked) {
		return false
	}
	return now.Sub(c.checked) < ttl
}

func (c claudeModeCache) holds(home, sid string) bool {
	return c.valid && c.home == home && c.sid == sid
}

var claudeTranscriptStat = statClaudeTranscript

func regularFileInfo(path string) (os.FileInfo, bool) {
	if path == "" {
		return nil, false
	}
	fi, err := os.Stat(path)
	return fi, err == nil && fi.Mode().IsRegular()
}

func statClaudeTranscript(home, sid string) (path string, size int64, mtime time.Time, ok bool) {
	path = findClaudeTranscript(home, sid)
	fi, ok := regularFileInfo(path)
	if !ok {
		return "", 0, time.Time{}, false
	}
	return path, fi.Size(), fi.ModTime(), true
}

func (s *Session) claudeListTranscriptMode(claudeHome, sid string) string {
	now := claudeStatNow()
	ttl := claudeStatTTL
	s.snapshotMu.Lock()
	c := s.permModeCache
	s.snapshotMu.Unlock()
	if c.fresh(claudeHome, sid, now, ttl) {
		return c.mode
	}
	path, size, mtime, ok := claudeTranscriptStat(claudeHome, sid)
	if !ok {
		return claudePermissionModeFromTranscript(claudeTranscriptTail(claudeHome, sid))
	}
	if c.holds(claudeHome, sid) && c.path == path && c.size == size && c.mtime.Equal(mtime) {
		c.checked = now
		s.storeModeCache(c)
		return c.mode
	}
	mode := claudePermissionModeFromTranscript(claudeTranscriptTail(claudeHome, sid))
	s.storeModeCache(claudeModeCache{home: claudeHome, sid: sid, path: path, size: size, mtime: mtime, checked: now, mode: mode, valid: true})
	return mode
}

func (s *Session) storeModeCache(c claudeModeCache) {
	s.snapshotMu.Lock()
	s.permModeCache = c
	s.snapshotMu.Unlock()
}

type claudeModeOverride struct {
	mode string
	sid  string
	seen string
}

func (o claudeModeOverride) peekLocked(sid, tm string) string {
	if o.mode == "" || tm != o.seen || (o.sid != "" && o.sid != sid) {
		return ""
	}
	return o.mode
}

func (o *claudeModeOverride) activeLocked(sid, tm string) string {
	if o.mode == "" {
		return ""
	}
	if o.peekLocked(sid, tm) == "" {
		*o = claudeModeOverride{}
		return ""
	}
	if o.sid == "" && ValidAgentSessionID(sid) {
		o.sid = sid
	}
	return o.mode
}

func (s *Session) setModeOverrideLocked(o claudeModeOverride) {
	s.claudeFO.modeOverride = o
	s.permModeCache.valid = false
	s.dirty = true
}

func (s *Session) loadClaudeModeOverride(sr sessionRecord) {
	if sr.Agent != claudeAgentID || !ValidClaudePermissionMode(sr.ClaudeModeOverride) {
		return
	}
	if sr.ClaudeModeSid != "" && !ValidAgentSessionID(sr.ClaudeModeSid) {
		return
	}
	if sr.ClaudeModeSeen != "" && !ValidClaudePermissionMode(sr.ClaudeModeSeen) {
		return
	}
	s.claudeFO.modeOverride = claudeModeOverride{mode: sr.ClaudeModeOverride, sid: sr.ClaudeModeSid, seen: sr.ClaudeModeSeen}
}

func (s *Session) swapClaudeModeOverride(mode string) claudeModeOverride {
	s.snapshotMu.Lock()
	sid := s.AgentSessionID
	s.snapshotMu.Unlock()
	seen, bound := "", ""
	if ValidAgentSessionID(sid) {
		seen = claudeNewestTranscriptMode(ActiveClaudeAccountStore().claudeHome, sid)
		bound = sid
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	prev := s.claudeFO.modeOverride
	s.setModeOverrideLocked(claudeModeOverride{mode: mode, sid: bound, seen: seen})
	return prev
}

func (s *Session) ClaudePermissionMode() string {
	s.snapshotMu.Lock()
	agent, sid := s.Agent, s.AgentSessionID
	s.snapshotMu.Unlock()
	if agent != claudeAgentID {
		return ""
	}
	return s.claudeListMode(ActiveClaudeAccountStore().claudeHome, sid)
}

func (s *Session) NoteClaudePermissionMode(mode string) {
	if ValidClaudePermissionMode(mode) {
		s.swapClaudeModeOverride(mode)
	}
}

func (s *Session) SetClaudePermissionMode(mode string) (restarted bool, err error) {
	if !ValidClaudePermissionMode(mode) {
		return false, ErrClaudePermissionModeInvalid
	}
	s.snapshotMu.Lock()
	agent, sid, shellPref, bound := s.Agent, s.AgentSessionID, s.ShellPref, s.ClaudeAccount
	s.snapshotMu.Unlock()
	if agent != claudeAgentID {
		return false, ErrClaudeSwitchNotClaude
	}
	if !ValidAgentSessionID(sid) {
		return false, ErrClaudeSwitchNoSession
	}
	if s.isDormant() {
		s.swapClaudeModeOverride(mode)
		s.dropSkipEnvForMode(mode)
		return false, nil
	}
	return s.resumeClaudeWithMode(mode, sid, shellPref, bound)
}

func (s *Session) resumeClaudeWithMode(mode, sid, shellPref, bound string) (bool, error) {
	next := ClaudeAccount{ID: DefaultClaudeAccountID}
	if bound != "" {
		var err error
		if next, err = s.claudeBoundAccount(bound); err != nil {
			return false, err
		}
	}
	settings, err := ActiveClaudeAccountStore().Settings()
	if err != nil {
		return false, err
	}
	if !s.claimClaudeSwitch() {
		return false, ErrClaudeSwitchBusy
	}
	defer s.releaseClaudeSwitch()
	prev := s.swapClaudeModeOverride(mode)
	prevEnv := s.dropSkipEnvForMode(mode)
	if err := s.execClaudeSwitchFor(next, sid, shellPref, settings.ContinuePrompt, true, nil); err != nil {
		if !errors.Is(err, ErrClaudeSwitchWrongAccount) {
			s.snapshotMu.Lock()
			s.setModeOverrideLocked(prev)
			s.snapshotMu.Unlock()
			s.NoteClaudeSkipPermissionsEnv(prevEnv)
		}
		return false, err
	}
	return true, nil
}

func (s *Session) claimClaudeSwitch() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.claudeFO.running {
		return false
	}
	s.claudeFO.running = true
	return true
}

func (s *Session) releaseClaudeSwitch() {
	s.snapshotMu.Lock()
	s.claudeFO.running = false
	s.snapshotMu.Unlock()
}

func withClaudePermissionMode(args []string, mode string) []string {
	if mode == "" {
		return args
	}
	out := make([]string, 0, len(args)+2)
	placed := false
	for i := 0; i < len(args); i++ {
		isFlag := args[i] == claudeSkipPermissions || args[i] == claudePermissionFlag || strings.HasPrefix(args[i], claudePermissionFlag+"=")
		if !isFlag {
			out = append(out, args[i])
			continue
		}
		if args[i] == claudePermissionFlag {
			i++
		}
		if !placed {
			out = append(out, claudePermissionFlag, mode)
			placed = true
		}
	}
	if !placed {
		out = append(out, claudePermissionFlag, mode)
	}
	return out
}
