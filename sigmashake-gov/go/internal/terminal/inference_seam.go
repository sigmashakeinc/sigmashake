package terminal

import "time"

func (s *Session) SetInferencePinForTest(backend, id, label string) {
	s.snapshotMu.Lock()
	s.shellInf = inferenceShell{agent: claudeAgentID, backend: backend, cred: id, label: label, sig: "pin-for-test"}
	s.snapshotMu.Unlock()
}

func MarkCredentialRefusedForTest(c Credential, kind string, now time.Time) {
	markCredRefused(c, kind, now)
}

func ResetAllCredentialHealthForTest() { resetCredHealthForTest() }
