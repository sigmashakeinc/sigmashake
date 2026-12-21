package terminal

import "unicode/utf8"

const MaxStoredPromptBytes = 2048

func TruncatePromptUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func (s *Session) NotePrompt(prompt string) {
	prompt = TruncatePromptUTF8(prompt, MaxStoredPromptBytes)
	if prompt == "" {
		return
	}
	s.snapshotMu.Lock()
	if s.prompt != "" {
		s.snapshotMu.Unlock()
		return
	}
	s.prompt = prompt
	s.dirty = true
	hub := s.hub
	s.snapshotMu.Unlock()
	if hub != nil {
		hub.bumpSessionsRev()
	}
}

func (s *Session) PromptSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.prompt
}

func (s *Session) loadPrompt(sr sessionRecord) {
	s.prompt = TruncatePromptUTF8(sr.Prompt, MaxStoredPromptBytes)
}
