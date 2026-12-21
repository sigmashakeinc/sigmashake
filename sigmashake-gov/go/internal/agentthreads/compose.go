package agentthreads

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type Milestone struct {
	At   time.Time
	Kind string
	Text string
}

const (
	milestoneTextMax = 240
	recentMax        = 8
	childLinksMax    = 25
	safeMessage      = 1900
)

func (m Milestone) Line() string {
	t := m.At.UTC().Format("15:04:05Z")
	txt := oneLine(Redact(StripEscapes(m.Text)), milestoneTextMax)
	if txt == "" {
		return t + " " + m.Kind
	}
	return t + " " + m.Kind + ": " + txt
}

func FirstMessage(e Entity, promptMax int) string {
	var b strings.Builder
	kv := func(k, v string) {
		if v = oneLine(Redact(v), 300); v != "" {
			fmt.Fprintf(&b, "%s: %s\n", k, v)
		}
	}
	kv("title", e.DisplayTitle())
	kv("project", e.Project)
	kv("line", ProductLine(e.Project))
	kv("cwd", e.Cwd)
	kv("kind", string(e.Kind))
	kv("key", e.Key())
	kv("host", e.Host)
	kv("account", e.Account)
	kv("agent", e.Harness)
	kv("session", e.SessionID)
	kv("swarm", e.SwarmID)
	kv("run", e.RunID)
	kv("parent", e.ParentKey)
	kv("bridge_thread", e.BridgeThread)
	if !e.StartedAt.IsZero() {
		kv("started", e.StartedAt.UTC().Format(time.RFC3339))
	}
	out := b.String()
	if e.Prompt != "" {
		room := safeMessage - len([]rune(out)) - len("prompt: ")
		if promptMax > 0 && room > promptMax {
			room = promptMax
		}
		if room > 0 {
			out += "prompt: " + Truncate(strings.TrimSpace(Redact(e.Prompt)), room)
		}
	}
	return strings.TrimRight(out, "\n")
}

func StateLabel(state string) string {
	switch state {
	case "", StateActive:
		return "🟢 working"
	case StateWaiting:
		return "🟡 waiting for input"
	case StateExited:
		return "⏹ ended"
	case StateFailed:
		return "❌ failed"
	case StateBlocked, StateDone:
		return state
	}
	return "unknown"
}

func (s Stats) Line() string {
	if s.Turn == 0 && s.Tools == 0 && s.Last.IsZero() {
		return ""
	}
	last := "-"
	if !s.Last.IsZero() {
		last = s.Last.UTC().Format("15:04") + " UTC"
	}
	return fmt.Sprintf("turn: %d · last activity: %s · tools: %d", s.Turn, last, s.Tools)
}

func StatusMessage(ref ThreadRef, state string, links map[string]string, recent []Milestone, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "status: %s\n", StateLabel(state))
	if line := ref.Stats.Line(); line != "" {
		b.WriteString(line + "\n")
	}
	fmt.Fprintf(&b, "updated: %s\n", now.UTC().Format(time.RFC3339))
	for _, k := range ref.Entity.LinkKeys() {
		label, _, _ := strings.Cut(k, ":")
		if k == ref.Entity.ParentKey {
			label = "parent"
		}
		fmt.Fprintf(&b, "%s: %s\n", label, statusMessageLink(links, k))
	}
	statusMessageChildren(&b, ref.Children, links)
	statusMessageRecent(&b, recent)
	return Truncate(strings.TrimRight(b.String(), "\n"), safeMessage)
}

func statusMessageLink(links map[string]string, key string) string {
	if id := links[key]; id != "" {
		return "<#" + id + ">"
	}
	return key
}

func statusMessageChildren(b *strings.Builder, children []string, links map[string]string) {
	n := len(children)
	if n == 0 {
		return
	}
	kids := append([]string(nil), children...)
	sort.Strings(kids)
	shown := kids
	if len(shown) > childLinksMax {
		shown = shown[len(shown)-childLinksMax:]
	}
	parts := make([]string, 0, len(shown))
	for _, k := range shown {
		parts = append(parts, statusMessageLink(links, k))
	}
	fmt.Fprintf(b, "threads (%d): %s\n", n, strings.Join(parts, " "))
}

func statusMessageRecent(b *strings.Builder, recent []Milestone) {
	if len(recent) == 0 {
		return
	}
	b.WriteString("recent:\n")
	start := 0
	if len(recent) > recentMax {
		start = len(recent) - recentMax
	}
	for _, m := range recent[start:] {
		b.WriteString("- " + m.Line() + "\n")
	}
}

func BatchMessage(ms []Milestone) (string, int) {
	var b strings.Builder
	n := 0
	for _, m := range ms {
		line := m.Line()
		if n > 0 && b.Len()+len(line)+1 > safeMessage {
			break
		}
		if n > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(Truncate(line, safeMessage))
		n++
	}
	return b.String(), n
}
