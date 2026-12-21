package accept

import (
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	EgressAskWindow = 120 * time.Second
	askClockSkew    = 5 * time.Second
	askBindBefore   = 15 * time.Second
	askBindAfter    = 5 * time.Second
	cutAskLookback  = 60 * time.Second
)

type EgressAsk struct {
	ID      string
	RuleID  string
	Message string
	Tool    string
	Command string
	URL     string
	At      time.Time

	SessionID   string
	Description string
}

func squeezeBlanks(s string) string { return strings.Join(strings.Fields(s), " ") }

func (a EgressAsk) recent(now time.Time) bool {
	return !a.At.IsZero() && !a.At.Before(now.Add(-EgressAskWindow)) && !a.At.After(now.Add(askClockSkew))
}

func askLines(s string) []string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return lines
}

type askMatch int

const (
	askNone askMatch = iota
	askLook
	askStart
	askExact
)

func (a EgressAsk) relation(req NetRequest) askMatch {
	switch {
	case req.Tool == "Bash" && a.Tool == "Bash":
		return a.bashRelation(req.Command)
	case req.Tool == "WebFetch" && a.Tool == "WebFetch":
		if u := strings.TrimSpace(a.URL); u != "" && u == req.URL {
			return askExact
		}
	}
	return askNone
}

func (a EgressAsk) bashRelation(cmd string) askMatch {
	if cmd == "" {
		return askNone
	}
	lines := askLines(a.Command)
	switch {
	case lines[0] == cmd && len(lines) == 1:
		return askExact
	case lines[0] == cmd:
		return askStart
	case squeezeBlanks(lines[0]) == squeezeBlanks(cmd):
		return askLook
	}
	return askNone
}

func pickAsk(now time.Time, asks []EgressAsk, screen NetRequest) (NetRequest, EgressAsk, bool) {
	var hit EgressAsk
	candidates, looks := 0, 0
	exact := false
	for _, a := range asks {
		if !a.recent(now) {
			continue
		}
		switch a.relation(screen) {
		case askExact:
			hit, exact = a, true
			candidates++
		case askStart:
			candidates++
		case askLook:
			looks++
		}
	}
	if candidates != 1 || looks != 0 || !exact {
		return NetRequest{}, EgressAsk{}, false
	}
	out := screen
	if screen.Tool == "Bash" {
		out.Command = askLines(hit.Command)[0]
	} else {
		out.URL = strings.TrimSpace(hit.URL)
	}
	return out, hit, true
}

type askBinding struct {
	msg         string
	prefix      bool
	seen        time.Time
	unavailable func(id string) bool
	consumed    func(id string) bool
	dialog      string
}

func (b askBinding) binds(a EgressAsk) bool {
	if a.ID == "" || b.seen.IsZero() || b.unavailable == nil || b.unavailable(a.ID) {
		return false
	}
	return b.timeOK(a.At) && b.messageOK(a.Message)
}

func (b askBinding) timeOK(at time.Time) bool {
	return !at.Before(b.seen.Add(-askBindBefore)) && !at.After(b.seen.Add(askBindAfter))
}

func (b askBinding) messageOK(message string) bool {
	have := SqueezeSpace(message)
	return b.msg != "" && have != "" && (have == b.msg || (b.prefix && strings.HasPrefix(have, b.msg)))
}

func (b askBinding) soleInWindow(asks []EgressAsk, hit EgressAsk) bool {
	for _, a := range asks {
		if a.ID != "" && a.ID == hit.ID && a.At.Equal(hit.At) {
			continue
		}
		if !b.timeOK(a.At) {
			continue
		}
		if a.ID != "" && b.consumed != nil && b.consumed(a.ID) {
			continue
		}
		return false
	}
	return true
}

func hiddenByte(s string) bool {
	for _, r := range s {
		if r == '\u2502' || (r != '\n' && unicode.IsControl(r)) || unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

var fetchHostRe = regexp.MustCompile(`(?i)fetch content from\s+(\S+)`)

func fetchHostsOK(text, rawURL string) bool {
	rows := strings.Split(text, "\n")
	q, _ := questionRow(rows)
	if q < 0 {
		q = len(rows)
	}
	var shown []string
	for _, r := range rows[:q] {
		if m := fetchHostRe.FindStringSubmatch(trimBorder(r)); m != nil {
			shown = append(shown, strings.ToLower(strings.TrimRight(m[1], ".,")))
		}
	}
	if len(shown) == 0 {
		return true
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	host, hostPort := strings.ToLower(u.Hostname()), strings.ToLower(u.Host)
	for _, h := range shown {
		if h != host && h != hostPort {
			return false
		}
	}
	return true
}

func (b askBinding) admits(asks []EgressAsk, hit EgressAsk, req NetRequest) bool {
	if !b.binds(hit) || hiddenByte(hit.Command) || hiddenByte(hit.URL) {
		return false
	}
	if req.Tool == "WebFetch" && !fetchHostsOK(b.dialog, req.URL) {
		return false
	}
	return b.soleInWindow(asks, hit)
}

func trustedRequest(now time.Time, asks []EgressAsk, screen NetRequest, b askBinding) (NetRequest, EgressAsk, bool) {
	req, hit, ok := pickAsk(now, asks, screen)
	if !ok || !b.admits(asks, hit, req) {
		return NetRequest{}, EgressAsk{}, false
	}
	return req, hit, true
}
