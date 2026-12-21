package agentthreads

import (
	"path"
	"strings"
)

const MaxThreadName = 100

const nameSep = " · "

func ThreadName(project, title, host, account string) string {
	project = oneLine(project, 1<<10)
	if project == "" {
		project = "unknown"
	}
	title = oneLine(title, 1<<10)
	suffix := nameSuffix(host, account)
	if n := runeLen(project); n >= MaxThreadName {
		return string([]rune(project)[:MaxThreadName])
	}
	build := func(t, s string) string {
		out := project
		if t != "" {
			out += nameSep + t
		}
		if s != "" {
			out += nameSep + s
		}
		return out
	}
	full := build(title, suffix)
	if runeLen(full) <= MaxThreadName {
		return full
	}
	room := MaxThreadName - runeLen(build("x", suffix)) + 1
	if title != "" && room >= 2 {
		return build(Truncate(title, room), suffix)
	}
	room = MaxThreadName - runeLen(project) - runeLen(nameSep)
	if room < 2 {
		return project
	}
	return project + nameSep + Truncate(suffix, room)
}

func nameSuffix(host, account string) string {
	suffix := oneLine(host, 64)
	if a := oneLine(account, 64); a != "" {
		if suffix == "" {
			return a
		}
		suffix += "/" + a
	}
	return suffix
}

func runeLen(s string) int { return len([]rune(s)) }

const maxThreadUnits = 100

func TerminalThreadName(redactedTitle, agent, sessionID string) string {
	name := collapseSpace(stripControl(redactedTitle))
	if name == "" {
		name = FallbackThreadName(agent, sessionID)
	}
	return strings.TrimSpace(capThreadName(name))
}

func FallbackThreadName(agent, sessionID string) string {
	short := firstRunes(sessionID, 8)
	if a := collapseSpace(Redact(agent)); a != "" {
		if short == "" {
			return a
		}
		return a + nameSep + short
	}
	return strings.TrimSpace("terminal " + short)
}

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func capThreadName(s string) string {
	runes, units := 0, 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if runes+1 > MaxThreadName || units+w > maxThreadUnits {
			return s[:i]
		}
		runes++
		units += w
	}
	return s
}

func (e Entity) threadNameWith(redact NameRedactor) string {
	if id := termSessionID(e); id != "" {
		title := e.Title
		if e.titleUnknown() {
			title = ""
		}
		if redact == nil {
			redact = StrictNameRedact
		}
		return TerminalThreadName(redact(title), e.Harness, id)
	}
	return ThreadName(e.Project, e.DisplayTitle(), e.Host, e.Account)
}

func (e Entity) titleUnknown() bool {
	if termSessionID(e) == "" {
		return false
	}
	title := collapseSpace(e.Title)
	return title == "" || (e.Harness != "" && title == collapseSpace(e.Harness))
}

var projectComponent = lazyRe(`^(sigmashake-[a-z0-9]+(?:-[a-z0-9]+)*)(\..+)?$`)

func DeriveProject(paths ...string) string {
	fallback := ""
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = strings.ReplaceAll(p, `\`, "/")
		found, root := deriveProjectScan(p)
		if found != "" {
			return found
		}
		if root != "" {
			if fallback == "" {
				fallback = root
			}
			continue
		}
		if fallback == "" {
			fallback = deriveProjectBase(p)
		}
	}
	if fallback == "" {
		return "unknown"
	}
	return fallback
}

func deriveProjectScan(p string) (found, root string) {
	for _, c := range strings.Split(p, "/") {
		m := projectComponent().FindStringSubmatch(c)
		if m == nil {
			continue
		}
		if m[1] != "sigmashake-mono" {
			return m[1], ""
		}
		root = m[1]
	}
	return "", root
}

func deriveProjectBase(p string) string {
	base := path.Base(strings.TrimRight(p, "/"))
	if base != "." && base != "/" && base != "" && !strings.ContainsAny(base, "*?") {
		return base
	}
	return ""
}

const (
	LineGovernance = "governance"
	LineStreaming  = "streaming"
	LinePlatform   = "platform"
)

var governanceProjects = map[string]bool{
	"sigmashake-gov":  true,
	"sigmashake-siem": true, "sigmashake-sso": true, "sigmashake-redactor": true,
	"sigmashake-trust": true, "sigmashake-rsi": true, "sigmashake-ssg": true,
}

var streamingProjects = map[string]bool{
	"sigmashake-obs": true, "sigmashake-onair": true,
	"sigmashake-chat": true, "sigmashake-vfx": true,
	"sigmashake-twitch": true, "sigmashake-navi": true, "sigmashake-sigmabots": true,
}

func ProductLine(project string) string {
	switch {
	case governanceProjects[project]:
		return LineGovernance
	case streamingProjects[project]:
		return LineStreaming
	}
	return LinePlatform
}

func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	if n == 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}
