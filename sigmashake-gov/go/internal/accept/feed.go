package accept

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	ResultAccepted = "accepted"
	ResultSkipped  = "skipped"
	ResultAnswered = "answered"
	ResultRefused  = "refused"
	ResultSent     = "sent"
	ResultDropped  = "dropped"
)

const (
	ringSize    = 100
	recentSize  = 50
	logMaxBytes = 5 << 20
	logFileName = "accept-log.jsonl"
	logFileMode = 0o600
	logDirMode  = 0o700
)

type Event struct {
	At           time.Time `json:"at"`
	SessionID    string    `json:"session_id"`
	Title        string    `json:"title,omitempty"`
	Kind         string    `json:"kind"`
	Keys         string    `json:"keys,omitempty"`
	Label        string    `json:"label,omitempty"`
	Excerpt      string    `json:"excerpt,omitempty"`
	Result       string    `json:"result"`
	Reason       string    `json:"reason,omitempty"`
	AskPath      string    `json:"path,omitempty"`
	AskMarker    string    `json:"marker,omitempty"`
	Detail       string    `json:"detail,omitempty"`
	Source       string    `json:"source,omitempty"`
	Hosts        []string  `json:"hosts,omitempty"`
	Judge        *Verdict  `json:"judge,omitempty"`
	RiskyPattern string    `json:"riskyPattern,omitempty"`

	StateKey    string `json:"state_key,omitempty"`
	HeldReason  string `json:"held_reason,omitempty"`
	BrainReason string `json:"brain_reason,omitempty"`
	Code        string `json:"code,omitempty"`
	Origin      string `json:"origin,omitempty"`
}

type feed struct {
	logPath  string
	maxBytes int64

	mu        sync.Mutex
	accepted  int
	skipped   int
	ring      []Event
	logErrs   int
	auditErrs int
}

func newFeed(logPath string) *feed {
	return &feed{logPath: logPath, maxBytes: logMaxBytes}
}

var answerOrigins struct {
	mu sync.Mutex
	m  map[string]string
}

const maxOriginRunes = 64

func NoteAnswerOrigin(sessionID, origin string) (done func()) {
	origin = cleanOrigin(origin)
	if sessionID == "" || origin == "" {
		return func() {}
	}
	answerOrigins.mu.Lock()
	if answerOrigins.m == nil {
		answerOrigins.m = map[string]string{}
	}
	answerOrigins.m[sessionID] = origin
	answerOrigins.mu.Unlock()
	return func() {
		answerOrigins.mu.Lock()
		if answerOrigins.m[sessionID] == origin {
			delete(answerOrigins.m, sessionID)
		}
		answerOrigins.mu.Unlock()
	}
}

func cleanOrigin(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return truncate(strings.TrimSpace(s), maxOriginRunes)
}

func originOf(sessionID string) string {
	answerOrigins.mu.Lock()
	defer answerOrigins.mu.Unlock()
	return answerOrigins.m[sessionID]
}

func (f *feed) add(ev Event) {
	if ev.Origin == "" && ev.Result == ResultAnswered {
		ev.Origin = originOf(ev.SessionID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch ev.Result {
	case ResultAccepted:
		f.accepted++
	case ResultAnswered, ResultRefused, ResultSent, ResultDropped:
	default:
		f.skipped++
	}
	f.ring = append(f.ring, ev)
	if len(f.ring) > ringSize {
		f.ring = append([]Event(nil), f.ring[len(f.ring)-ringSize:]...)
	}
	if err := f.appendLog(ev); err != nil {
		f.logErrs++
	}
}

func (f *feed) auditFailed() {
	f.mu.Lock()
	f.auditErrs++
	f.mu.Unlock()
}

func (f *feed) snapshot() (accepted, skipped int, last *Event, recent []Event, auditErrs, logErrs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := min(len(f.ring), recentSize)
	recent = make([]Event, 0, n)
	for i := len(f.ring) - 1; i >= len(f.ring)-n; i-- {
		recent = append(recent, f.ring[i])
	}
	if n > 0 {
		l := recent[0]
		last = &l
	}
	return f.accepted, f.skipped, last, recent, f.auditErrs, f.logErrs
}

func (f *feed) appendLog(ev Event) error {
	if f.logPath == "" {
		return nil
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(f.logPath), logDirMode); err != nil {
		return err
	}
	if fi, err := os.Stat(f.logPath); err == nil && fi.Size()+int64(len(b)) > f.maxBytes {
		if err := os.Rename(f.logPath, f.logPath+".1"); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(f.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, logFileMode)
	if err != nil {
		return err
	}
	if _, err := file.Write(b); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
