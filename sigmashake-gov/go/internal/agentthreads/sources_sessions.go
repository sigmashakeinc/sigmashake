package agentthreads

import (
	"fmt"
	"strings"
	"time"
)

type SessionSnapshot struct {
	Created        time.Time
	Updated        time.Time
	ID             string
	Title          string
	Agent          string
	Cwd            string
	Account        string
	AgentSessionID string
	QuotaKind      string
	FailoverFrom   string
	FailoverTo     string
	Dormant        bool
	AllExhausted   bool
}

func (s SessionSnapshot) countsAsLive() bool {
	return !s.Dormant || s.Agent != ""
}

const DefaultAccount = "default"

type SessionPoller struct {
	List    func() []SessionSnapshot
	Prompt  func(agentSessionID string) string
	CwdFor  func(agentSessionID string) string
	Host    string
	Agents  []string
	Turns   *TurnLog
	Orphans func(live func(termID string) bool) []Orphan
	Now     func() time.Time

	since   time.Time
	prev    map[string]SessionSnapshot
	missing map[string]int
	prompts map[string]string
	tries   map[string]int
}

func (p *SessionPoller) Name() string { return "sessions" }

const promptTries = 6

var (
	swarmBriefRe = lazyRe(`mailbox/swarm/(sw-[0-9a-f]+)/`)
	workIDRe     = lazyRe(`\bw-[0-9a-f]{8}\b`)
)

func LinksFromPrompt(prompt string) (swarmID, runID string) {
	if m := swarmBriefRe().FindStringSubmatch(prompt); m != nil {
		swarmID = m[1]
	}
	runID = workIDRe().FindString(prompt)
	return swarmID, runID
}

func (p *SessionPoller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *SessionPoller) entity(s SessionSnapshot) Entity {
	e := Entity{
		Kind: KindSession, ID: terminalIDPrefix + s.ID, TermID: s.ID, Title: s.Title, Host: p.Host,
		Harness: s.Agent, SessionID: s.AgentSessionID, Account: s.Account, StartedAt: s.Created,
	}
	cwd := s.Cwd
	if cwd == "" && s.AgentSessionID != "" && p.CwdFor != nil {
		cwd = p.CwdFor(s.AgentSessionID)
	}
	e.Cwd = cwd
	e.Project = DeriveProject(cwd)
	if e.Account == "" && s.Agent == "claude" {
		e.Account = DefaultAccount
	}
	if e.Title == "" {
		e.Title = s.Agent
	}
	e.Prompt = p.entityPrompt(s)
	e.SwarmID, e.RunID = LinksFromPrompt(e.Prompt)
	return e
}

func (p *SessionPoller) entityPrompt(s SessionSnapshot) string {
	if s.AgentSessionID == "" || p.Prompt == nil {
		return ""
	}
	if pr, ok := p.prompts[s.ID]; ok {
		return pr
	}
	if p.tries[s.ID] < promptTries {
		p.tries[s.ID]++
		if pr := p.Prompt(s.AgentSessionID); pr != "" {
			p.prompts[s.ID] = pr
			return pr
		}
	}
	return ""
}

func (p *SessionPoller) Poll() []Update {
	now := p.now()
	if p.prev == nil {
		p.prev, p.prompts, p.tries = map[string]SessionSnapshot{}, map[string]string{}, map[string]int{}
		p.missing = map[string]int{}
		p.since = now
	}
	cur, live := map[string]SessionSnapshot{}, map[string]bool{}
	var out []Update
	list := p.List()
	for _, s := range list {
		if s.ID != "" && s.countsAsLive() {
			live[s.ID] = true
		}
		if p.restingAgent(s) {
			cur[s.ID] = s
			continue
		}
		if !p.wanted(s) {
			continue
		}
		cur[s.ID] = s
		out = append(out, p.observe(s, now)...)
	}
	for id, old := range p.prev {
		if _, ok := cur[id]; !ok {
			out = append(out, p.exit(id, old, now)...)
		}
	}
	p.prev = cur
	if list != nil {
		out = append(out, p.orphanUpdates(live, now)...)
	}
	return out
}

const orphanPolls = 2

type Orphan struct {
	Entity      Entity
	Turns       int
	Last        string
	Since       time.Time
	EndLineSent bool
}

func (p *SessionPoller) orphanUpdates(live map[string]bool, now time.Time) []Update {
	if p.Orphans == nil {
		return nil
	}
	var out []Update
	seen := map[string]bool{}
	for _, o := range p.Orphans(func(id string) bool { return live[id] }) {
		id := o.Entity.TermID
		seen[id] = true
		if p.missing[id]++; p.missing[id] >= orphanPolls {
			out = append(out, p.orphanEnd(o, now))
			delete(p.missing, id)
		}
	}
	for id := range p.missing {
		if !seen[id] {
			delete(p.missing, id)
		}
	}
	return out
}

func (p *SessionPoller) orphanEnd(o Orphan, now time.Time) Update {
	e := o.Entity
	var lived time.Duration
	if !o.Since.IsZero() {
		lived = now.Sub(o.Since)
	}
	e.Title, e.TitleClean = "", 0
	u := Update{Entity: e, At: now, State: StateExited, Archive: true}
	if o.EndLineSent {
		return u
	}
	u.Post = endSummary(lived, o.Turns, o.Last)
	if e.SessionID != "" {
		u.Cursor = &Cursor{Name: turnCursorPrefix + e.SessionID, Value: -1}
	}
	return u
}

func (p *SessionPoller) restingAgent(s SessionSnapshot) bool {
	_, was := p.prev[s.ID]
	return was && s.Dormant && s.countsAsLive() && p.agentWanted(s)
}

func (p *SessionPoller) wanted(s SessionSnapshot) bool {
	return s.ID != "" && !s.Dormant && p.agentWanted(s)
}

func (p *SessionPoller) agentWanted(s SessionSnapshot) bool {
	if len(p.Agents) == 0 {
		return true
	}
	for _, a := range p.Agents {
		if strings.EqualFold(a, s.Agent) {
			return true
		}
	}
	return false
}

func (p *SessionPoller) observe(s SessionSnapshot, now time.Time) []Update {
	e := p.entity(s)
	old, seen := p.prev[s.ID]
	out := []Update{{Entity: e, At: now}}
	if !seen {
		out[0].MilestoneKind, out[0].State = MsStart, StateActive
		out[0].Text = fmt.Sprintf("session started (%s)", e.Harness)
		if p.Turns != nil && s.Created.After(p.since) {
			p.Turns.Fresh(s.ID)
		}
	} else {
		out = append(out, p.changes(old, s, e, now)...)
	}
	return append(out, p.turnUpdates(s, e, now)...)
}

func (p *SessionPoller) changes(old, s SessionSnapshot, e Entity, now time.Time) []Update {
	var out []Update
	if s.QuotaKind != "" && s.QuotaKind != old.QuotaKind {
		out = append(out, Update{Entity: e, At: now, MilestoneKind: MsLimit, Text: "provider quota: " + s.QuotaKind})
	}
	if (s.FailoverTo != "" && s.FailoverTo != old.FailoverTo) || (s.AllExhausted && !old.AllExhausted) {
		out = append(out, p.failover(e, s)...)
	}
	return out
}

func (p *SessionPoller) turnUpdates(s SessionSnapshot, e Entity, now time.Time) []Update {
	if p.Turns == nil || s.AgentSessionID == "" || !strings.EqualFold(s.Agent, "claude") {
		return nil
	}
	d := p.Turns.Advance(s.ID, s.AgentSessionID, now)
	var out []Update
	if len(d.Posts) > 0 {
		out = make([]Update, 0, len(d.Posts))
	}
	for _, post := range d.Posts {
		c := post.Cursor
		out = append(out, Update{Entity: e, At: now, Post: post.Text, Cursor: &c})
	}
	if d.State != "" || d.StatsChanged {
		u := Update{Entity: e, At: now, State: d.State}
		if d.StatsChanged {
			st := d.Stats
			u.Stats = &st
		}
		out = append(out, u)
	}
	return out
}

func (p *SessionPoller) exit(id string, old SessionSnapshot, now time.Time) []Update {
	e := Entity{Kind: KindSession, ID: terminalIDPrefix + id, TermID: id, SessionID: old.AgentSessionID}
	end := p.endTurns(id, now)
	out := make([]Update, 0, len(end.Posts))
	for _, post := range end.Posts {
		c := post.Cursor
		out = append(out, Update{Entity: e, At: now, Post: post.Text, Cursor: &c})
	}
	var lived time.Duration
	if !old.Created.IsZero() {
		lived = now.Sub(old.Created)
	}
	out = append(out, Update{Entity: e, At: now, State: StateExited, Archive: true, Cursor: end.Cursor,
		Post: endSummary(lived, end.Turns, end.Last)})
	delete(p.prompts, id)
	delete(p.tries, id)
	return out
}

func (p *SessionPoller) endTurns(id string, now time.Time) TurnEnd {
	if p.Turns == nil {
		return TurnEnd{Last: "unknown"}
	}
	return p.Turns.End(id, now)
}

func (p *SessionPoller) failover(e Entity, s SessionSnapshot) []Update {
	now := p.now()
	if s.AllExhausted {
		return []Update{{Entity: e, At: now, MilestoneKind: MsLimit, State: StateBlocked, Text: "all Claude accounts are out of quota"}}
	}
	from := s.FailoverFrom
	if from == "" {
		from = DefaultAccount
	}
	text := fmt.Sprintf("account failover: %s -> %s", from, s.FailoverTo)
	out := []Update{{Entity: e, At: now, MilestoneKind: MsFailover, Text: text}}
	for _, acct := range []string{from, s.FailoverTo} {
		out = append(out, Update{Entity: accountEntity(p.Host, acct), At: now, MilestoneKind: MsFailover,
			Text: fmt.Sprintf("%s (%s)", text, e.Title)})
	}
	return out
}

func accountEntity(host, account string) Entity {
	return Entity{
		Kind: KindAccount, ID: AccountID(host, account), Host: host, Account: account,
		Project: "accounts", Title: "claude account " + account,
	}
}
