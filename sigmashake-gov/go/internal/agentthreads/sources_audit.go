package agentthreads

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type AuditRecord struct {
	ID        string
	Tool      string
	Input     string
	RuleID    string
	Decision  string
	Client    string
	SessionID string
	At        time.Time
}

type SessionInfo struct {
	Prompt string
	Cwd    string
	Title  string
}

type AuditPoller struct {
	Fetch              func() []AuditRecord
	FetchPage          func(ts int64, afterID string, limit int) []AuditRecord
	PageSize, MaxPages int
	Logf               func(format string, args ...any)
	Enrich             func(sessionID string) SessionInfo
	Host               string
	Store              *Store
	Lookback           time.Duration
	Now                func() time.Time

	cursor  int64
	lastIDs map[string]bool
	seen    map[string]bool
	loaded  bool
	first   bool
}

const auditCursorName = "audit"

var auditRedact = Redact

const (
	auditCommandMax = 140
	auditInputMax   = 100
)

func (p *AuditPoller) Name() string { return "audit" }

var (
	gitCommitRe = lazyRe(`\bgit\s+(?:-[^\s]+\s+)*commit\b`)
	gitPushRe   = lazyRe(`\bgit\s+(?:-[^\s]+\s+)*push\b`)
	projectInRe = lazyRe(`[\w./~-]*sigmashake-[a-z0-9-]+[\w./-]*`)
)

func (p *AuditPoller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func inputFields(input string) (command string, paths []string) {
	var m map[string]any
	if json.Unmarshal([]byte(input), &m) == nil {
		for _, k := range []string{"command", "cmd"} {
			if v, ok := m[k].(string); ok {
				command = v
			}
		}
		for _, k := range []string{"file_path", "path", "cwd", "notebook_path", "workdir"} {
			if v, ok := m[k].(string); ok {
				paths = append(paths, v)
			}
		}
	}
	paths = append(paths, projectInRe().FindAllString(input, 3)...)
	return command, paths
}

func harnessName(client string) string {
	switch client {
	case "claude-code":
		return "claude"
	case "":
		return ""
	}
	return client
}

func (p *AuditPoller) Poll() []Update {
	p.pollLoad()
	rows := p.fetchRows()
	p.first = false
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].At.Before(rows[j].At) })
	out, newCursor, newIDs := p.pollScan(rows)
	p.pollCommit(newCursor, newIDs)
	return out
}

func (p *AuditPoller) pollLoad() {
	if p.loaded {
		return
	}
	p.loaded = true
	p.lastIDs, p.seen = map[string]bool{}, map[string]bool{}
	if p.Store != nil {
		p.cursor = p.Store.Cursor(auditCursorName)
	}
	if p.cursor == 0 {
		p.cursor = p.now().Add(-p.Lookback).Unix()
		p.first = true
	}
}

func (p *AuditPoller) pollScan(rows []AuditRecord) (out []Update, newCursor int64, newIDs map[string]bool) {
	newCursor, newIDs = p.cursor, map[string]bool{}
	for _, r := range rows {
		ts := r.At.Unix()
		if ts < p.cursor || (ts == p.cursor && p.lastIDs[r.ID]) {
			continue
		}
		if ts > newCursor {
			newCursor, newIDs = ts, map[string]bool{}
		}
		if ts == newCursor {
			newIDs[r.ID] = true
		}
		if r.SessionID == "" {
			continue
		}
		out = append(out, p.updatesFor(r)...)
	}
	return out, newCursor, newIDs
}

func (p *AuditPoller) pollCommit(newCursor int64, newIDs map[string]bool) {
	if newCursor == p.cursor {
		for id := range newIDs {
			p.lastIDs[id] = true
		}
	} else {
		p.cursor, p.lastIDs = newCursor, newIDs
	}
	if p.Store != nil {
		_ = p.Store.SetCursor(auditCursorName, p.cursor)
	}
}

const (
	auditPageSize = 200
	auditMaxPages = 25
)

func (p *AuditPoller) fetchRows() []AuditRecord {
	if p.FetchPage == nil || (p.first && p.Fetch != nil) {
		if p.Fetch == nil {
			return nil
		}
		return p.Fetch()
	}
	size, maxPages := p.fetchBounds()
	var all []AuditRecord
	ts, afterID := p.cursor, ""
	if len(p.lastIDs) >= size*maxPages {
		afterID, all = p.fetchResume(size)
	}
	for page := 0; page < maxPages; page++ {
		rows := p.FetchPage(ts, afterID, size)
		all = append(all, rows...)
		if len(rows) < size {
			return all
		}
		last := rows[len(rows)-1]
		ts, afterID = last.At.Unix(), last.ID
	}
	if p.Logf != nil {
		p.Logf("audit poll hit its bound of %d rows; the rest waits for the next poll", size*maxPages)
	}
	return all
}

func (p *AuditPoller) fetchBounds() (size, maxPages int) {
	size, maxPages = p.PageSize, p.MaxPages
	if size <= 0 {
		size = auditPageSize
	}
	if maxPages <= 0 {
		maxPages = auditMaxPages
	}
	return size, maxPages
}

func (p *AuditPoller) fetchResume(size int) (afterID string, all []AuditRecord) {
	for id := range p.lastIDs {
		if id > afterID {
			afterID = id
		}
	}
	return afterID, p.unhandledPrefix(size, afterID)
}

func (p *AuditPoller) unhandledPrefix(size int, maxID string) []AuditRecord {
	var out []AuditRecord
	ts, afterID := p.cursor, ""
	for page := 0; page <= len(p.lastIDs)/size+1; page++ {
		rows := p.FetchPage(ts, afterID, size)
		for _, r := range rows {
			if r.At.Unix() != p.cursor || r.ID > maxID {
				return out
			}
			if !p.lastIDs[r.ID] {
				out = append(out, r)
			}
		}
		if len(rows) < size {
			return out
		}
		last := rows[len(rows)-1]
		ts, afterID = last.At.Unix(), last.ID
	}
	return out
}

func (p *AuditPoller) updatesFor(r AuditRecord) []Update {
	command, paths := inputFields(r.Input)
	e := Entity{
		Kind: KindSession, ID: r.SessionID, SessionID: r.SessionID, Host: p.Host,
		Harness: harnessName(r.Client), Project: DeriveProject(paths...),
	}
	if e.Harness == "claude" {
		e.Account = DefaultAccount
	}
	var out []Update
	if !p.seen[r.SessionID] {
		p.seen[r.SessionID] = true
		p.updatesForEnrich(&e, r.SessionID)
		out = append(out, Update{Entity: e, At: r.At, MilestoneKind: MsStart, State: StateActive,
			Text: "first governed tool call: " + r.Tool})
	}
	out = append(out, auditMilestone(e, r, command)...)
	if len(out) == 0 {
		out = append(out, Update{Entity: e, At: r.At, State: StateActive})
	}
	return out
}

func (p *AuditPoller) updatesForEnrich(e *Entity, sessionID string) {
	if p.Enrich == nil {
		return
	}
	info := p.Enrich(sessionID)
	e.Prompt, e.Title = info.Prompt, info.Title
	if e.Project == "unknown" && info.Cwd != "" {
		e.Project = DeriveProject(info.Cwd)
	}
	e.SwarmID, e.RunID = LinksFromPrompt(info.Prompt)
}

func auditMilestone(e Entity, r AuditRecord, command string) []Update {
	var out []Update
	switch {
	case r.Decision == "block":
		body, limit := auditRedact(command), auditCommandMax
		if strings.TrimSpace(body) == "" {
			body, limit = auditRedact(r.Input), auditInputMax
		}
		prefix := "blocked " + r.Tool + " by " + orDash(r.RuleID) + ":"
		out = append(out, Update{Entity: e, At: r.At, MilestoneKind: MsBlocked,
			Text:    prefix + " " + body,
			TextMax: utf8.RuneCountInString(oneLine(prefix, math.MaxInt)) + 1 + limit})
	case r.Decision == "ask":
		out = append(out, Update{Entity: e, At: r.At, MilestoneKind: MsNeedsInput, State: StateWaiting,
			Text: "approval needed for " + r.Tool + " (" + orDash(r.RuleID) + ")"})
	case command != "" && gitPushRe().MatchString(command):
		out = append(out, Update{Entity: e, At: r.At, MilestoneKind: MsPush, State: StateActive,
			Text: auditRedact(command), TextMax: auditCommandMax})
	case command != "" && gitCommitRe().MatchString(command):
		out = append(out, Update{Entity: e, At: r.At, MilestoneKind: MsCommit, State: StateActive,
			Text: auditRedact(command), TextMax: auditCommandMax})
	}
	return out
}

func orDash(s string) string { return orStr(s, "-") }

func orStr(s, alt string) string {
	if strings.TrimSpace(s) == "" {
		return alt
	}
	return s
}
