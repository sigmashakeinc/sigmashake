package agentthreads

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type MailboxPoller struct {
	Dir      string
	Host     string
	Lookback time.Duration
	Now      func() time.Time

	known map[string]int
}

var (
	swarmDirRe  = lazyRe(`^sw-[0-9a-f]+$`)
	projectWord = lazyRe(`sigmashake-[a-z0-9]+(?:-[a-z0-9]+)*`)
)

func (p *MailboxPoller) Name() string { return "mailbox" }

func (p *MailboxPoller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func swarmGoal(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	_, after, ok := strings.Cut(string(raw), "## Swarm goal")
	if !ok {
		return ""
	}
	goal, _, _ := strings.Cut(after, "\n## ")
	return strings.TrimSpace(goal)
}

func (p *MailboxPoller) Poll() []Update {
	if p.known == nil {
		p.known = map[string]int{}
	}
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		return nil
	}
	now := p.now()
	var out []Update
	for _, en := range entries {
		if !en.IsDir() || !swarmDirRe().MatchString(en.Name()) {
			continue
		}
		id := en.Name()
		info, err := en.Info()
		if err != nil || (p.Lookback > 0 && now.Sub(info.ModTime()) > p.Lookback) {
			continue
		}
		out = append(out, p.swarmUpdate(id, info, now))
	}
	return out
}

func (p *MailboxPoller) swarmUpdate(id string, info os.FileInfo, now time.Time) Update {
	briefs, _ := filepath.Glob(filepath.Join(p.Dir, id, id+".*.md"))
	n := len(briefs)
	goal := swarmGoal(filepath.Join(p.Dir, id, id+".0.md"))
	e := Entity{
		Kind: KindSwarm, ID: id, SwarmID: id, Host: p.Host, Harness: "mailbox swarm",
		Title: oneLine(Redact(goal), 120), Prompt: goal, Project: swarmProject(goal), StartedAt: info.ModTime(),
	}
	old, seen := p.known[id]
	p.known[id] = n
	u := Update{Entity: e, At: now}
	switch {
	case !seen:
		u.MilestoneKind, u.State, u.Text = MsStart, StateActive, fmt.Sprintf("swarm seen with %d task brief(s)", n)
	case n != old:
		u.MilestoneKind, u.State, u.Text = MsProgress, StateActive, fmt.Sprintf("task briefs: %d", n)
	case now.Sub(info.ModTime()) > time.Hour:
		u.State = StateDone
	}
	return u
}

func swarmProject(goal string) string {
	if m := projectWord().FindString(goal); m != "" {
		return DeriveProject(m)
	}
	return "swarm"
}

type AccountPoller struct {
	Path string
	Host string
	Now  func() time.Time

	prev map[string]accountRow
}

type accountRow struct {
	ID             string `json:"id"`
	Enabled        bool   `json:"enabled"`
	ExhaustedUntil int64  `json:"exhaustedUntil"`
	LastLimitAt    int64  `json:"lastLimitAt"`
}

func (p *AccountPoller) Name() string { return "accounts" }

func AccountIDs(path string) []string {
	rows, _ := readAccounts(path)
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func readAccounts(path string) ([]accountRow, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Accounts []accountRow `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	return f.Accounts, nil
}

func (p *AccountPoller) Poll() []Update {
	rows, err := readAccounts(p.Path)
	if err != nil {
		return nil
	}
	now := time.Now()
	if p.Now != nil {
		now = p.Now()
	}
	first := p.prev == nil
	if first {
		p.prev = map[string]accountRow{}
	}
	var out []Update
	for _, r := range rows {
		if r.ID == "" {
			continue
		}
		e := accountEntity(p.Host, r.ID)
		old, seen := p.prev[r.ID]
		p.prev[r.ID] = r
		out = append(out, accountUpdate(e, r, old, seen, now))
	}
	return out
}

func accountUpdate(e Entity, r, old accountRow, seen bool, now time.Time) Update {
	u := Update{Entity: e, At: now, State: StateActive}
	if !r.Enabled {
		u.State = StateBlocked
	}
	switch {
	case !seen:
		u.MilestoneKind, u.Text = MsStart, "account is in the registry"
	case r.LastLimitAt != old.LastLimitAt && r.LastLimitAt > 0:
		u.MilestoneKind = MsLimit
		u.Text = "usage limit hit at " + time.UnixMilli(r.LastLimitAt).UTC().Format(time.RFC3339)
	case r.ExhaustedUntil != old.ExhaustedUntil && r.ExhaustedUntil > now.UnixMilli():
		u.MilestoneKind = MsLimit
		u.Text = "exhausted until " + time.UnixMilli(r.ExhaustedUntil).UTC().Format(time.RFC3339)
	case r.Enabled != old.Enabled:
		u.MilestoneKind = MsNote
		u.Text = fmt.Sprintf("account enabled: %v", r.Enabled)
	}
	return u
}
