package chatbridge

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const (
	EvConnectorStatus = "connector.status"
	EvChatInbound     = "chat.inbound"
	EvAuthzDenied     = "authz.denied"
	EvSessionSpawn    = "session.spawn"
	EvSessionInput    = "session.input"
	EvSessionOutput   = "session.output"
	EvChatReply       = "chat.reply"
	EvSessionExit     = "session.exit"
	EvSessionTitle    = "session.title"
	EvSessionPrompt   = "session.prompt"
	EvRatelimit       = "ratelimit"
	EvError           = "error"
)

const (
	eventRingSize   = 256
	eventTextMax    = 280
	eventSubBufSize = 64
)

type Event struct {
	Seq       int64     `json:"seq"`
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Provider  string    `json:"provider"`
	ChannelID string    `json:"channel_id"`
	ThreadID  string    `json:"thread_id"`
	User      string    `json:"user"`
	SessionID string    `json:"session_id"`
	Agent     string    `json:"agent"`
	Project   string    `json:"project"`
	Account   string    `json:"account"`
	Text      string    `json:"text"`
	State     string    `json:"state"`
}

var tokenPatterns = []func() *regexp.Regexp{
	lazyRe(`xox[abprs]-[A-Za-z0-9-]{8,}`),
	lazyRe(`xapp-[A-Za-z0-9-]{8,}`),
	lazyRe(`[A-Za-z0-9_-]{23,28}\.[A-Za-z0-9_-]{6,7}\.[A-Za-z0-9_-]{27,}`),
	lazyRe(`ticket=[^&\s"']+`),
}

type EventBus struct {
	mu      sync.Mutex
	ring    []Event
	seq     int64
	subs    map[int]chan Event
	nextSub int
	secrets []string
	gen     uint64
}

func NewEventBus(secrets ...string) *EventBus {
	b := &EventBus{subs: map[int]chan Event{}}
	b.AddSecrets(secrets...)
	return b
}

func (b *EventBus) AddSecrets(secrets ...string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range secrets {
		if len(s) >= 4 {
			b.secrets = append(b.secrets, s)
			b.gen++
		}
	}
}

func (b *EventBus) secretGen() uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gen
}

func (b *EventBus) scrub(s string) string {
	for _, sec := range b.secrets {
		s = strings.ReplaceAll(s, sec, "[redacted]")
	}
	for _, re := range tokenPatterns {
		s = re().ReplaceAllString(s, "[redacted]")
	}
	return agentthreads.Redact(s)
}

func (b *EventBus) matchSpans(s string) [][2]int {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out [][2]int
	for _, sec := range b.secrets {
		for from := 0; from < len(s); {
			i := strings.Index(s[from:], sec)
			if i < 0 {
				break
			}
			out = append(out, [2]int{from + i, from + i + len(sec)})
			from += i + len(sec)
		}
	}
	for _, re := range tokenPatterns {
		for _, m := range re().FindAllStringIndex(s, -1) {
			out = append(out, [2]int{m[0], m[1]})
		}
	}
	return out
}

func (b *EventBus) Redact(s string) string {
	if b == nil {
		return s
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scrub(s)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (b *EventBus) Publish(e Event) Event {
	if b == nil {
		return e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e.Seq = b.seq
	if e.At.IsZero() {
		e.At = time.Now()
	}
	e.Text = truncateRunes(b.scrub(e.Text), eventTextMax)
	for _, p := range []*string{&e.Kind, &e.Provider, &e.ChannelID, &e.ThreadID, &e.User,
		&e.SessionID, &e.Agent, &e.Project, &e.Account, &e.State} {
		*p = b.scrub(*p)
	}
	if len(b.ring) >= eventRingSize {
		copy(b.ring, b.ring[1:])
		b.ring = b.ring[:eventRingSize-1]
	}
	b.ring = append(b.ring, e)
	for _, ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
	return e
}

func (b *EventBus) Recent(sinceSeq int64) []Event {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Event, 0, len(b.ring))
	for _, e := range b.ring {
		if e.Seq > sinceSeq {
			out = append(out, e)
		}
	}
	return out
}

func (b *EventBus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, eventSubBufSize)
	if b == nil {
		close(ch)
		return ch, func() {}
	}
	b.mu.Lock()
	id := b.nextSub
	b.nextSub++
	b.subs[id] = ch
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, id)
			b.mu.Unlock()
			close(ch)
		})
	}
}
