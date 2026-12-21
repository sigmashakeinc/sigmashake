package terminal

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
)

func ValidateShellPref(pref string) error {
	if pref == "" {
		return nil
	}
	if strings.ContainsRune(pref, '\\') || strings.ContainsFunc(pref, unicode.IsControl) {
		return fmt.Errorf("shell %q is not a shell name", pref)
	}
	if runtime.GOOS == "windows" {
		return validateWindowsShellPref(pref)
	}
	return validateUnixShellPref(pref)
}

func validateWindowsShellPref(pref string) error {
	if strings.Contains(pref, "/") {
		return fmt.Errorf("shell %q is not a shell name", pref)
	}
	_, _, err := shellSelectionWindows(pref, "")
	return err
}

func validateUnixShellPref(pref string) error {
	if !strings.Contains(pref, "/") {
		return nil
	}
	if !filepath.IsAbs(pref) {
		return fmt.Errorf("shell %q is a relative path", pref)
	}
	st, err := os.Stat(pref)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("shell %q is not an executable file", pref)
	}
	return nil
}

const dormantSessionCeiling = 256

var ErrMaxDormantSessions = errors.New("terminal hub: max dormant sessions reached")

func maxDormantSessions() int {
	return min(dormantSessionCeiling, 4*hardSessionCap())
}

func (h *Hub) dormantSessionCountLocked() int {
	n := 0
	for _, s := range h.sessions {
		if s.isDormant() {
			n++
		}
	}
	return n
}

func (h *Hub) CreateDormant(title string, cols, rows uint16, shell, cwd string, requestGoverned *bool) (*Session, error) {
	return h.CreateDormantEnv(title, cols, rows, shell, cwd, requestGoverned, nil, "")
}

func (h *Hub) CreateDormantEnv(title string, cols, rows uint16, shell, cwd string, requestGoverned *bool, env map[string]string, wsID string) (*Session, error) {
	env, err := ValidateCreateEnv(env)
	if err != nil {
		return nil, err
	}
	capWS, err := h.bindCapWorkspace(wsID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	s := newDormantSession(newSessionID(), title, cols, rows, cwd, now, "")
	s.ShellPref = shell
	s.OS = runtime.GOOS
	s.Host = hostname()
	s.hub = h
	s.Ungoverned = requestGoverned != nil && !*requestGoverned
	s.noteCreateEnv(env)
	s.capWS = capWS

	h.mu.Lock()
	if limit := maxDormantSessions(); h.dormantSessionCountLocked() >= limit {
		h.mu.Unlock()
		return nil, fmt.Errorf("%w (%d)", ErrMaxDormantSessions, limit)
	}
	h.sessions[s.ID] = s
	h.mu.Unlock()

	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] CreateDormant writeManifest %s: %v", s.ID, err)
		}
	}
	h.bumpSessionsRev()
	return s, nil
}
