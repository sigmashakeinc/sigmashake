package chatbridge

import (
	"os"
	"strings"
	"time"
)

const (
	CommandsAll       = "all"
	CommandsAddressed = "addressed"
	CommandsOff       = "off"
)

const (
	defaultMirrorMinPostSec = 15
	minMirrorMinPostSec     = 5
	maxHostRunes            = 24
)

var hostnameFn = os.Hostname

func (c Config) hostLabel() string {
	h := strings.TrimSpace(c.Host)
	if h == "" {
		h, _ = hostnameFn()
		if i := strings.IndexByte(h, '.'); i > 0 {
			h = h[:i]
		}
	}
	h = sanitizeTitle(h)
	if r := []rune(h); len(r) > maxHostRunes {
		h = string(r[:maxHostRunes])
	}
	if h == "" {
		h = "ssg"
	}
	return h
}

func hostToken(label string) string {
	return strings.Join(strings.Fields(label), "-")
}

func (c Config) commandsMode() (mode string, valid bool) {
	switch m := strings.ToLower(strings.TrimSpace(c.Discord.Commands)); m {
	case "", CommandsAll:
		return CommandsAll, true
	case CommandsAddressed, CommandsOff:
		return m, true
	}
	return CommandsOff, false
}

func (c Config) mirrorChannel() string {
	if c.Discord.MirrorChannelID != "" {
		return c.Discord.MirrorChannelID
	}
	if len(c.Discord.ChannelIDs) > 0 {
		return c.Discord.ChannelIDs[0]
	}
	return ""
}

func (c Config) mirrorMinPost() time.Duration {
	sec := c.Discord.MirrorMinPostSec
	if sec <= 0 {
		sec = defaultMirrorMinPostSec
	}
	if sec < minMirrorMinPostSec {
		sec = minMirrorMinPostSec
	}
	return time.Duration(sec) * time.Second
}

var hostTokenRe = lazyRe(`(^|\s)@([A-Za-z0-9._-]+)`)

func (r *Router) hostFilter(text string) (string, bool) {
	mode, _ := r.cfg.commandsMode()
	mine, other := false, false
	tok := hostToken(r.host)
	out := hostTokenRe().ReplaceAllStringFunc(text, func(m string) string {
		name := strings.TrimLeft(m, " \t\r\n")[1:]
		lead := m[:len(m)-len(name)-1]
		switch {
		case strings.EqualFold(name, tok):
			mine = true
			return lead
		case strings.EqualFold(name, "everyone"), strings.EqualFold(name, "here"):
			return m
		}
		other = true
		return m
	})
	switch {
	case mode == CommandsOff, other && !mine:
		return text, false
	case mine:
		return strings.TrimSpace(out), true
	case mode == CommandsAddressed:
		return text, false
	}
	return text, true
}
