package terminal

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const SharedExecSessionID = "desktop-exec"

var newExecPty = newPty

const (
	sharedExecTitle = "desktop-exec"
	sharedExecCols  = uint16(80)
	sharedExecRows  = uint16(24)
)

func (h *Hub) EnsureSharedExecSession() (*Session, error) {
	if s := h.Get(SharedExecSessionID); s != nil {
		if err := s.EnsureLive(); err != nil {
			return nil, fmt.Errorf("terminal exec: EnsureLive on existing session: %w", err)
		}
		return s, nil
	}

	release, capErr := h.reserveLiveSlot("")
	if capErr != nil {
		return nil, fmt.Errorf("terminal exec: cannot create %s: %w", SharedExecSessionID, capErr)
	}
	defer release()

	artifacts, err := governedShell(SharedExecSessionID, "")
	if err != nil {
		return nil, fmt.Errorf("terminal exec: governed shell: %w", err)
	}

	env := buildSessionEnv(withPaneEnv(artifacts.env, SharedExecSessionID))
	ssgBin, lookErr := resolveSsgBin()
	if lookErr != nil {
		removeLaunchArtifacts(artifacts)
		return nil, fmt.Errorf("terminal exec: resolve ssg binary: %w", lookErr)
	}
	env = append(env, "SSG_BIN="+ssgBin)

	pty, err := newExecPty(artifacts.shell, artifacts.args, env, sharedExecCols, sharedExecRows)
	if err != nil {
		removeLaunchArtifacts(artifacts)
		return nil, fmt.Errorf("terminal exec: new pty: %w", err)
	}

	s := &Session{
		ID:         SharedExecSessionID,
		Title:      sharedExecTitle,
		Cols:       sharedExecCols,
		Rows:       sharedExecRows,
		Created:    time.Now(),
		pty:        pty,
		scrollback: newRing(scrollbackCap),
		rcPath:     artifacts.rcPath,
		zdotDir:    artifacts.zdotDir,
	}

	h.mu.Lock()
	if existing, ok := h.sessions[SharedExecSessionID]; ok {
		h.mu.Unlock()
		s.kill()
		release()
		if err := existing.EnsureLive(); err != nil {
			return nil, fmt.Errorf("terminal exec: EnsureLive (lost race): %w", err)
		}
		return existing, nil
	}
	h.sessions[SharedExecSessionID] = s
	h.mu.Unlock()
	release()

	s.startPump()

	return s, nil
}

func InjectCommand(s *Session, cmd string) error {
	if s == nil {
		return fmt.Errorf("InjectCommand: nil session")
	}
	if _, err := s.Write([]byte(cmd + "\n")); err != nil {
		return fmt.Errorf("InjectCommand: PTY write: %w", err)
	}
	return nil
}

const typedRunIn = "\x15\x15"

func WithTypedRunIn(f ShellFamily, line string) string {
	if f != ShellPOSIX && f != ShellFish {
		return line
	}
	return typedRunIn + line
}

var ErrDraftControlChar = errors.New("draft command must not contain control characters")

func ControlIndex(s string) int {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || (r == utf8.RuneError && n == 1) {
			return i
		}
		i += n
	}
	return -1
}

func ValidateDraft(cmd string) error {
	if ControlIndex(strings.TrimRight(cmd, "\r\n")) >= 0 {
		return ErrDraftControlChar
	}
	return nil
}

func InjectOperatorDraft(s *Session, cmd string) error {
	if err := InjectDraft(s, cmd); err != nil {
		return err
	}
	s.NoteOperatorBytes([]byte(strings.TrimRight(cmd, "\r\n")))
	return nil
}

func InjectDraft(s *Session, cmd string) error {
	if s == nil {
		return fmt.Errorf("InjectDraft: nil session")
	}
	cmd = strings.TrimRight(cmd, "\r\n")
	if cmd == "" {
		return nil
	}
	if err := ValidateDraft(cmd); err != nil {
		return fmt.Errorf("InjectDraft: %w", err)
	}
	if _, err := s.Write([]byte(cmd)); err != nil {
		return fmt.Errorf("InjectDraft: PTY write: %w", err)
	}
	return nil
}
