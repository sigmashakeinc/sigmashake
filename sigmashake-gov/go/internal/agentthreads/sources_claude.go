package agentthreads

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type ClaudeDir struct {
	Path    string
	Account string
}

type ClaudeFS struct {
	Dirs []ClaudeDir
}

type LiveSession struct {
	PID       int
	SessionID string
	Cwd       string
	Name      string
	Status    string
	StartedAt time.Time
	Account   string
}

var sessionIDRe = lazyRe(`^[0-9a-fA-F-]{8,64}$`)

func (c ClaudeFS) Live() []LiveSession {
	var out []LiveSession
	for _, d := range c.Dirs {
		files, _ := filepath.Glob(filepath.Join(d.Path, "sessions", "*.json"))
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var j struct {
				PID       int    `json:"pid"`
				SessionID string `json:"sessionId"`
				Cwd       string `json:"cwd"`
				Name      string `json:"name"`
				Status    string `json:"status"`
				StartedAt int64  `json:"startedAt"`
			}
			if json.Unmarshal(raw, &j) != nil || !sessionIDRe().MatchString(j.SessionID) {
				continue
			}
			ls := LiveSession{PID: j.PID, SessionID: j.SessionID, Cwd: j.Cwd, Name: j.Name, Status: j.Status, Account: d.Account}
			if j.StartedAt > 0 {
				ls.StartedAt = time.UnixMilli(j.StartedAt)
			}
			out = append(out, ls)
		}
	}
	return out
}

const transcriptLimit = 512 << 10

func (c ClaudeFS) transcriptPath(sessionID string) string {
	if !sessionIDRe().MatchString(sessionID) {
		return ""
	}
	for _, d := range c.Dirs {
		m, _ := filepath.Glob(filepath.Join(d.Path, "projects", "*", sessionID+".jsonl"))
		if len(m) > 0 {
			return m[0]
		}
	}
	return ""
}

func firstUserRecord(path string, wantSidechain bool) (prompt, cwd string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), transcriptLimit)
	read := 0
	for sc.Scan() {
		line := sc.Bytes()
		read += len(line)
		if read > transcriptLimit {
			break
		}
		var rec struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			Cwd         string `json:"cwd"`
			Message     struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec.IsSidechain != wantSidechain {
			continue
		}
		if cwd == "" {
			cwd = rec.Cwd
		}
		if rec.Type != "user" {
			continue
		}
		if txt := contentText(rec.Message.Content); txt != "" {
			return txt, cwd
		}
	}
	return "", cwd
}

func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
}

func (c ClaudeFS) Info(sessionID string) SessionInfo {
	var info SessionInfo
	if path := c.transcriptPath(sessionID); path != "" {
		info.Prompt, info.Cwd = firstUserRecord(path, false)
	}
	for _, ls := range c.Live() {
		if ls.SessionID == sessionID {
			info.Title = ls.Name
			if info.Cwd == "" {
				info.Cwd = ls.Cwd
			}
		}
	}
	return info
}

type SubagentInfo struct {
	AgentID       string
	ParentAgentID string
	Type          string
	Description   string
	Prompt        string
	Cwd           string
}

func (c ClaudeFS) Subagents(sessionID string, skip func(agentID string) bool) []SubagentInfo {
	if !sessionIDRe().MatchString(sessionID) {
		return nil
	}
	var out []SubagentInfo
	seen := map[string]bool{}
	for _, d := range c.Dirs {
		files, _ := filepath.Glob(filepath.Join(d.Path, "projects", "*", sessionID, "subagents", "agent-*.jsonl"))
		sort.Strings(files)
		for _, f := range files {
			id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "agent-"), ".jsonl")
			if seen[id] || (skip != nil && skip(id)) {
				continue
			}
			seen[id] = true
			out = append(out, subagentInfoOf(f, id))
		}
	}
	return out
}

func subagentInfoOf(f, id string) SubagentInfo {
	si := SubagentInfo{AgentID: id}
	if raw, err := os.ReadFile(strings.TrimSuffix(f, ".jsonl") + ".meta.json"); err == nil {
		var m struct {
			AgentType     string `json:"agentType"`
			Description   string `json:"description"`
			ParentAgentID string `json:"parentAgentId"`
		}
		if json.Unmarshal(raw, &m) == nil {
			si.Type, si.Description, si.ParentAgentID = m.AgentType, m.Description, m.ParentAgentID
		}
	}
	si.Prompt, si.Cwd = firstUserRecord(f, true)
	return si
}

type ClaudePoller struct {
	FS   ClaudeFS
	Host string
	Now  func() time.Time

	prev      map[string]LiveSession
	subagents map[string]bool
	prompts   map[string]string
	tries     map[string]int
}

func (p *ClaudePoller) Name() string { return "claude" }

func (p *ClaudePoller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *ClaudePoller) entity(ls LiveSession) Entity {
	e := Entity{
		Kind: KindSession, ID: ls.SessionID, SessionID: ls.SessionID, Host: p.Host, Harness: "claude",
		Title: ls.Name, Project: DeriveProject(ls.Cwd), Account: ls.Account, StartedAt: ls.StartedAt,
	}
	if e.Account == "" {
		e.Account = DefaultAccount
	}
	if pr, ok := p.prompts[ls.SessionID]; ok {
		e.Prompt = pr
	} else if p.tries[ls.SessionID] < promptTries {
		p.tries[ls.SessionID]++
		if info := p.FS.Info(ls.SessionID); info.Prompt != "" {
			p.prompts[ls.SessionID] = info.Prompt
			e.Prompt = info.Prompt
		}
	}
	e.SwarmID, e.RunID = LinksFromPrompt(e.Prompt)
	return e
}

func waiting(status string) bool { return strings.HasPrefix(strings.ToLower(status), "waiting") }

func (p *ClaudePoller) Poll() []Update {
	if p.prev == nil {
		p.prev, p.subagents = map[string]LiveSession{}, map[string]bool{}
		p.prompts, p.tries = map[string]string{}, map[string]int{}
	}
	now := p.now()
	cur := map[string]LiveSession{}
	var out []Update
	for _, ls := range p.FS.Live() {
		cur[ls.SessionID] = ls
		e := p.entity(ls)
		old, seen := p.prev[ls.SessionID]
		out = append(out, claudePollUpdate(ls, old, seen, e, now))
		out = append(out, p.subagentUpdates(ls, e)...)
	}
	out = append(out, p.pollExits(cur, now)...)
	p.prev = cur
	return out
}

func claudePollUpdate(ls, old LiveSession, seen bool, e Entity, now time.Time) Update {
	u := Update{Entity: e, At: now}
	switch {
	case !seen:
		u.MilestoneKind, u.State, u.Text = MsStart, StateActive, "Claude session is live"
		if waiting(ls.Status) {
			u.State = StateWaiting
		}
	case waiting(ls.Status) && !waiting(old.Status):
		u.MilestoneKind, u.State, u.Text = MsNeedsInput, StateWaiting, "waiting for input"
	case !waiting(ls.Status) && waiting(old.Status):
		u.State = StateActive
	}
	return u
}

func (p *ClaudePoller) pollExits(cur map[string]LiveSession, now time.Time) []Update {
	var out []Update
	for id, old := range p.prev {
		if _, ok := cur[id]; !ok {
			e := Entity{Kind: KindSession, ID: id, SessionID: id}
			out = append(out, Update{Entity: e, At: now, MilestoneKind: MsExit, State: StateExited,
				Text: "Claude session ended (" + orStr(old.Name, "no name") + ")"})
			delete(p.prompts, id)
			delete(p.tries, id)
		}
	}
	return out
}

func (p *ClaudePoller) subagentUpdates(ls LiveSession, parent Entity) []Update {
	var out []Update
	known := func(id string) bool { return p.subagents[ls.SessionID+"/"+id] }
	for _, sa := range p.FS.Subagents(ls.SessionID, known) {
		key := ls.SessionID + "/" + sa.AgentID
		p.subagents[key] = true
		pk := "session:" + ls.SessionID
		if sa.ParentAgentID != "" && sa.ParentAgentID != sa.AgentID {
			pk = "subagent:" + ls.SessionID + "/" + sa.ParentAgentID
		}
		e := Entity{
			Kind: KindSubagent, ID: key, SessionID: ls.SessionID, Host: p.Host, Harness: sa.Type,
			Title: orStr(sa.Description, sa.AgentID), Prompt: sa.Prompt, ParentKey: pk,
			Project: DeriveProject(orStr(sa.Cwd, ls.Cwd)), Account: parent.Account, StartedAt: p.now(),
			SwarmID: parent.SwarmID, RunID: parent.RunID,
		}
		out = append(out, Update{Entity: e, At: p.now(), MilestoneKind: MsStart, State: StateActive,
			Text: "subagent started (" + orStr(sa.Type, "agent") + ")"})
	}
	return out
}
