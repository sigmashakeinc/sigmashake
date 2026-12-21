package chatbridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

var (
	ErrAskEmpty         = errors.New("chatbridge: ask text is empty")
	ErrAskShellMode     = errors.New("chatbridge: ask text starts with !")
	ErrAskCommandPrefix = errors.New("chatbridge: ask text starts with a command character")
	ErrAskTimeout       = errors.New("chatbridge: ask timeout")
	ErrAskSessionGone   = errors.New("chatbridge: ask session ended")
)

const (
	askDefaultPoll   = 100 * time.Millisecond
	askDefaultSubmit = 150 * time.Millisecond
	askDefaultWait   = 12 * time.Second

	askGoneMisses = 3

	askClearLine = "\x15"
)

type AskPort interface {
	Write(sessionID, text string) error
	TranscriptPath(sessionID string) (string, bool)
}

type AskOptions struct {
	Timeout     time.Duration
	SubmitDelay time.Duration
	PollEvery   time.Duration
	Now         func() time.Time
	Sleep       func(ctx context.Context, d time.Duration) error
}

type AskResult struct {
	Reply string
	Model string
}

func Ask(ctx context.Context, p AskPort, sessionID, text string, o AskOptions) (AskResult, error) {
	line, err := cleanAskLine(text)
	if err != nil {
		return AskResult{}, err
	}
	o = o.withDefaults()
	deadline := o.Now().Add(o.Timeout)

	poll := newAskPoll(p, sessionID)
	if err := sendAskLine(ctx, p, sessionID, line, o); err != nil {
		return AskResult{}, err
	}

	turn := askTurn{want: normalizeSpace(line)}
	for {
		if err := poll.step(p, sessionID, &turn); err != nil {
			return AskResult{}, err
		}
		if turn.ended {
			return AskResult{Reply: turn.reply(), Model: turn.model}, nil
		}
		if !o.Now().Before(deadline) {
			return AskResult{}, ErrAskTimeout
		}
		if err := o.Sleep(ctx, o.PollEvery); err != nil {
			return AskResult{}, err
		}
	}
}

func cleanAskLine(text string) (string, error) {
	line := sanitizeInput(text)
	if line == "" {
		return "", ErrAskEmpty
	}
	line = strings.TrimRight(line, `\ `)
	if line == "" {
		return "", ErrAskEmpty
	}
	if strings.HasPrefix(line, "!") {
		return "", ErrAskShellMode
	}
	if strings.ContainsRune("/#&@", rune(line[0])) {
		return "", ErrAskCommandPrefix
	}
	return line, nil
}

func sendAskLine(ctx context.Context, p AskPort, sessionID, line string, o AskOptions) error {
	typed := false
	write := func(s string) error {
		err := p.Write(sessionID, s)
		if err == nil && s != "\r" {
			typed = true
		}
		return err
	}
	releaseLane := holdInputLane(ctx, p, sessionID, 0)
	defer releaseLane()
	err := typeThenEnter(ctx, write, o.Sleep, o.SubmitDelay, line)
	if err != nil && typed {
		_ = p.Write(sessionID, askClearLine)
	}
	return err
}

type askPoll struct {
	path          string
	off           int64
	known         bool
	absentAtStart bool
	misses        int
}

func newAskPoll(p AskPort, sessionID string) *askPoll {
	path, known := p.TranscriptPath(sessionID)
	return &askPoll{
		path:          path,
		off:           fileSize(path),
		known:         known,
		absentAtStart: known && !fileExists(path),
	}
}

func (s *askPoll) step(p AskPort, sessionID string, turn *askTurn) error {
	if err := s.resolve(p, sessionID); err != nil {
		return err
	}
	if lines, next, err := readNewLines(s.path, s.off); err == nil {
		s.off = next
		for _, ln := range lines {
			turn.feed(ln)
		}
	}
	return nil
}

func (s *askPoll) resolve(p AskPort, sessionID string) error {
	np, ok := p.TranscriptPath(sessionID)
	if ok {
		s.rebase(np)
		s.known = true
		s.misses = 0
		return nil
	}
	if !s.known {
		return nil
	}
	s.misses++
	if s.misses >= askGoneMisses {
		return ErrAskSessionGone
	}
	return nil
}

func (s *askPoll) rebase(np string) {
	if np == s.path {
		return
	}
	s.path = np
	s.off = 0
	if !s.absentAtStart {
		s.off = fileSize(np)
	}
}

func fileSize(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.Size()
	}
	return 0
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (o AskOptions) withDefaults() AskOptions {
	if o.Timeout <= 0 {
		o.Timeout = askDefaultWait
	}
	if o.SubmitDelay <= 0 {
		o.SubmitDelay = askDefaultSubmit
	}
	if o.PollEvery <= 0 {
		o.PollEvery = askDefaultPoll
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = sleepCtx
	}
	return o
}

type askTurn struct {
	parts   []string
	want    string
	model   string
	started bool
	ended   bool
}

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (t *askTurn) feed(line []byte) {
	var l transcriptLine
	if json.Unmarshal(line, &l) != nil || l.IsSidechain {
		return
	}
	if !t.started {
		t.tryStart(&l)
		return
	}
	switch l.Type {
	case "assistant":
		t.addAssistant(&l)
	case "system":
		if l.Subtype == "turn_duration" {
			t.ended = true
		}
	}
}

func (t *askTurn) tryStart(l *transcriptLine) {
	if l.Type != "user" || t.want == "" {
		return
	}
	if strings.Contains(normalizeSpace(toolResultText(l.Message.Content)), t.want) {
		*t = askTurn{want: t.want, started: true}
	}
}

func (t *askTurn) addAssistant(l *transcriptLine) {
	if t.model == "" && l.Message.Model != "<synthetic>" {
		t.model = l.Message.Model
	}
	if items, ok := assistantItems(l); ok && !l.IsAPIError {
		t.parts = appendTextParts(t.parts, items)
	}
	if l.Message.StopReason == "end_turn" {
		t.ended = true
	}
}

func appendTextParts(parts []string, items []assistantItem) []string {
	for _, it := range items {
		if it.Type == "text" && strings.TrimSpace(it.Text) != "" {
			parts = append(parts, it.Text)
		}
	}
	return parts
}

func (t *askTurn) reply() string {
	return strings.TrimSpace(strings.Join(t.parts, "\n\n"))
}
