package terminal

import (
	"bytes"
	"time"
)

var (
	bracketedPasteStart = []byte("\x1b[200~")
	bracketedPasteEnd   = []byte("\x1b[201~")
	stringTerminator    = []byte("\x1b\\")
)

const (
	operatorStepNone = iota
	operatorStepText
	operatorStepSubmit
)

func operatorInputKind(b []byte) (text, submit bool) {
	text, submit, _ = operatorInputKindFrom(b, false)
	return text, submit
}

func operatorInputKindFrom(b []byte, afterBackslash bool) (text, submit, endsBackslash bool) {
	bs := afterBackslash
	for i := 0; i < len(b); {
		n, kind := operatorInputStep(b[i:])
		switch kind {
		case operatorStepText:
			text = true
			bs = n == 1 && b[i] == '\\'
		case operatorStepSubmit:
			if bs {
				text, bs = true, false
			} else {
				submit, text = true, false
			}
		}
		i += n
	}
	return text, submit, bs
}

func operatorInputStep(b []byte) (n, kind int) {
	c := b[0]
	switch {
	case c == 0x1b && bytes.HasPrefix(b, bracketedPasteStart):
		return operatorPasteLen(b)
	case c == 0x1b:
		return operatorEscapeLen(b), operatorStepNone
	case c == '\r':
		return 1, operatorStepSubmit
	case c < 0x20 || c == 0x7f:
		return 1, operatorStepNone
	}
	return 1, operatorStepText
}

func operatorPasteLen(b []byte) (n, kind int) {
	n = len(bracketedPasteStart)
	body := bytes.Index(b[n:], bracketedPasteEnd)
	if body < 0 {
		body = len(b) - n
	}
	n += body
	if bytes.HasPrefix(b[n:], bracketedPasteEnd) {
		n += len(bracketedPasteEnd)
	}
	if body > 0 {
		return n, operatorStepText
	}
	return n, operatorStepNone
}

func operatorEscapeLen(b []byte) int {
	if len(b) < 2 || b[1] == 0x1b {
		return 1
	}
	switch b[1] {
	case '[':
		return operatorCSILen(b)
	case ']':
		return operatorOSCLen(b)
	case 'P':
		return operatorDCSLen(b)
	case 'O':
		return min(3, len(b))
	}
	return 2
}

func operatorCSILen(b []byte) int {
	if len(b) > 2 && b[2] == 'M' {
		return min(6, len(b))
	}
	for j := 2; j < len(b); j++ {
		if b[j] >= 0x40 && b[j] <= 0x7e {
			return j + 1
		}
	}
	return len(b)
}

func operatorOSCLen(b []byte) int {
	for j := 2; j < len(b); j++ {
		if b[j] == 0x07 {
			return j + 1
		}
		if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
			return j + 2
		}
	}
	return len(b)
}

func operatorDCSLen(b []byte) int {
	if end := bytes.Index(b[2:], stringTerminator); end >= 0 {
		return 2 + end + len(stringTerminator)
	}
	return 2
}

func (s *Session) NoteOperatorBytes(b []byte) {
	if s == nil {
		return
	}
	if text, submit := operatorInputKind(b); !text && !submit {
		return
	}
	if !s.operatorBoxFocused() {
		return
	}
	at := now()
	s.snapshotMu.Lock()
	text, submit, bs := operatorInputKindFrom(b, s.operatorBackslash)
	s.operatorBackslash = bs
	if text || submit {
		s.noteOperatorBytesLocked(at, text, submit)
	}
	s.snapshotMu.Unlock()
}

func (s *Session) noteOperatorBytesLocked(at time.Time, text, submit bool) {
	if submit {
		s.operatorSubmitAt = at
		s.operatorDraftPending = false
		at = at.Add(time.Nanosecond)
	}
	if text {
		s.operatorTextAt = at
		s.operatorDraftPending = true
	}
}

func (s *Session) OperatorTextPending() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.operatorDraftPending
}

type operatorTextRecord struct {
	Pending  bool      `json:"pending,omitempty"`
	TextAt   time.Time `json:"textAt,omitzero"`
	SubmitAt time.Time `json:"submitAt,omitzero"`
}

func (s *Session) operatorTextRecordKeptLocked() *operatorTextRecord {
	if s.operatorDraftPending || !s.operatorTextAt.IsZero() || !s.operatorSubmitAt.IsZero() {
		return &operatorTextRecord{Pending: s.operatorDraftPending, TextAt: s.operatorTextAt, SubmitAt: s.operatorSubmitAt}
	}
	if s.dormant {
		return s.operatorSaved
	}
	return nil
}

func (s *Session) loadOperatorText(sr sessionRecord) {
	s.operatorSaved = sr.OperatorText
}

func (s *Session) adoptOperatorTextLocked() {
	rec := s.operatorSaved
	s.operatorSaved = nil
	if rec == nil || s.operatorDraftPending || !s.operatorTextAt.IsZero() || !s.operatorSubmitAt.IsZero() {
		return
	}
	s.operatorDraftPending = rec.Pending
	s.operatorTextAt, s.operatorSubmitAt = rec.TextAt, rec.SubmitAt
}

func (s *Session) claudeNoteTurnSubmitLocked() {
	fo := &s.claudeFO
	if sub := s.operatorSubmitAt; !fo.probeIdleAt.IsZero() && sub.After(fo.probeIdleAt) && sub.After(fo.turnSeenAt) {
		fo.turnSeenAt = sub
	}
}
