package agentthreads

import (
	"strings"
	"time"
)

type Kind string

const (
	KindSession  Kind = "session"
	KindSubagent Kind = "subagent"
	KindSwarm    Kind = "swarm"
	KindRun      Kind = "run"
	KindHost     Kind = "host"
	KindAccount  Kind = "account"
	KindCloud    Kind = "cloud"
)

func kindRank(k Kind) int {
	switch k {
	case KindHost:
		return 0
	case KindAccount:
		return 1
	case KindSwarm, KindRun:
		return 2
	case KindSession, KindCloud:
		return 3
	case KindSubagent:
		return 4
	}
	return 5
}

const (
	MsStart      = "start"
	MsPrompt     = "prompt"
	MsClaim      = "claim"
	MsProgress   = "progress"
	MsDone       = "done"
	MsBlocked    = "blocked"
	MsCommit     = "commit"
	MsPush       = "push"
	MsNeedsInput = "needs-input"
	MsFailover   = "failover"
	MsLimit      = "limit"
	MsError      = "error"
	MsExit       = "exit"
	MsNote       = "note"
)

const (
	StateActive  = "active"
	StateWaiting = "waiting"
	StateBlocked = "blocked"
	StateDone    = "done"
	StateFailed  = "failed"
	StateExited  = "exited"
)

func endedState(s string) bool {
	return s == StateExited || s == StateDone || s == StateFailed
}

const titleCleanVersion uint8 = 1

type Entity struct {
	Kind             Kind      `json:"kind"`
	ID               string    `json:"id"`
	Project          string    `json:"project,omitempty"`
	Title            string    `json:"title,omitempty"`
	Prompt           string    `json:"prompt,omitempty"`
	Host             string    `json:"host,omitempty"`
	Account          string    `json:"account,omitempty"`
	Harness          string    `json:"harness,omitempty"`
	Cwd              string    `json:"cwd,omitempty"`
	SessionID        string    `json:"session_id,omitempty"`
	TermID           string    `json:"term_id,omitempty"`
	SwarmID          string    `json:"swarm_id,omitempty"`
	RunID            string    `json:"run_id,omitempty"`
	ParentKey        string    `json:"parent_key,omitempty"`
	BridgeThread     string    `json:"bridge_thread,omitempty"`
	AttachedTerminal string    `json:"attached_terminal,omitempty"`
	StartedAt        time.Time `json:"started_at,omitempty"`
	TitleClean       uint8     `json:"title_clean,omitempty"`
}

func AccountID(host, account string) string {
	if host == "" {
		return account
	}
	return host + "/" + account
}

func (e Entity) Key() string { return string(e.Kind) + ":" + e.ID }

func (e Entity) linksAccount() bool {
	switch e.Kind {
	case KindHost, KindAccount, KindCloud:
		return false
	}
	return e.Account != "" && e.Account != "-"
}

func (e Entity) LinkKeys() []string {
	var out []string
	add := func(k Kind, id string) {
		if id != "" && !(k == e.Kind && id == e.ID) {
			out = append(out, string(k)+":"+id)
		}
	}
	add(KindHost, e.Host)
	if e.linksAccount() {
		add(KindAccount, AccountID(e.Host, e.Account))
	}
	add(KindSwarm, e.SwarmID)
	add(KindRun, e.RunID)
	if e.ParentKey != "" && e.ParentKey != e.Key() {
		out = append(out, e.ParentKey)
	}
	return out
}

func (e Entity) DisplayTitle() string {
	if e.Title != "" {
		return e.Title
	}
	return e.ID
}

func (e *Entity) merge(src Entity) {
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&e.Project, src.Project)
	if src.Title != "" {
		e.Title, e.TitleClean = src.Title, src.TitleClean
	}
	if e.Prompt == "" {
		e.Prompt = src.Prompt
	}
	set(&e.Host, src.Host)
	set(&e.Account, src.Account)
	set(&e.Harness, src.Harness)
	set(&e.Cwd, src.Cwd)
	set(&e.SessionID, src.SessionID)
	set(&e.TermID, src.TermID)
	set(&e.SwarmID, src.SwarmID)
	set(&e.RunID, src.RunID)
	set(&e.ParentKey, src.ParentKey)
	set(&e.BridgeThread, src.BridgeThread)
	set(&e.AttachedTerminal, src.AttachedTerminal)
	if e.StartedAt.IsZero() {
		e.StartedAt = src.StartedAt
	}
	if e.Kind == "" {
		e.Kind = src.Kind
	}
	if e.ID == "" {
		e.ID = src.ID
	}
}

type Stats struct {
	Turn  int       `json:"turn,omitempty"`
	Tools int       `json:"tools,omitempty"`
	Last  time.Time `json:"last,omitzero"`
}

type Update struct {
	Entity        Entity
	MilestoneKind string
	Text          string
	TextMax       int
	State         string
	At            time.Time
	Post          string
	Stats         *Stats
	Archive       bool
	Cursor        *Cursor
}

type Cursor struct {
	Name  string
	Value int64
}

type Poller interface {
	Name() string
	Poll() []Update
}

func oneLine(s string, max int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t' || r == ' ':
			space = true
		case r < 0x20 || r == 0x7f:
		default:
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		}
	}
	return Truncate(b.String(), max)
}
