package agentthreads

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const DefaultBoardURL = "http://127.0.0.1:7934"

type BoardPost struct {
	ID      int64    `json:"id"`
	TS      int64    `json:"ts"`
	Host    string   `json:"host"`
	Agent   string   `json:"agent"`
	Harness string   `json:"harness"`
	Kind    string   `json:"kind"`
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	WorkID  string   `json:"work_id"`
	Paths   []string `json:"paths"`
}

type BoardHost struct {
	Host  string `json:"host"`
	OS    string `json:"os"`
	TS    int64  `json:"ts"`
	Stale bool   `json:"stale"`
}

type BoardSource interface {
	Posts(since int64, limit int) ([]BoardPost, int64, error)
	Hosts() ([]BoardHost, error)
}

type BoardClient struct {
	Base string
	HTTP *http.Client
}

func (c *BoardClient) get(path string, out any) error {
	base := c.Base
	if base == "" {
		base = DefaultBoardURL
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("board: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

func (c *BoardClient) Posts(since int64, limit int) ([]BoardPost, int64, error) {
	var out struct {
		Posts  []BoardPost `json:"posts"`
		Cursor int64       `json:"cursor"`
	}
	if err := c.get(fmt.Sprintf("/api/board?since=%d&limit=%d", since, limit), &out); err != nil {
		return nil, since, err
	}
	return out.Posts, out.Cursor, nil
}

func (c *BoardClient) Hosts() ([]BoardHost, error) {
	var out struct {
		Hosts []BoardHost `json:"hosts"`
	}
	if err := c.get("/api/hosts", &out); err != nil {
		return nil, err
	}
	return out.Hosts, nil
}

type BoardPoller struct {
	Src      BoardSource
	Store    *Store
	Lookback time.Duration
	Now      func() time.Time

	loaded bool
	cursor int64
	stale  map[string]bool
}

const (
	boardCursorName = "board"
	boardPage       = 200
	boardMaxPages   = 40
)

var (
	commitWordRe = lazyRe(`(?i)\bcommit(?:ted)?\b`)
	pushWordRe   = lazyRe(`(?i)\bpush(?:ed)?\b`)
	shaRe        = lazyRe(`\b[0-9a-f]{7,40}\b`)
)

func (p *BoardPoller) Name() string { return "board" }

func (p *BoardPoller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func milestoneFor(po BoardPost) (kind, state string) {
	switch po.Kind {
	case "claim":
		return MsClaim, StateActive
	case "done":
		return MsDone, StateDone
	case "blocked":
		return MsBlocked, StateBlocked
	case "release":
		return "release", StateDone
	case "progress", "note":
		return milestoneForProgress(po)
	}
	return po.Kind, ""
}

func milestoneForProgress(po BoardPost) (kind, state string) {
	text := po.Subject + " " + po.Body
	switch {
	case pushWordRe().MatchString(text) && shaRe().MatchString(text):
		return MsPush, StateActive
	case commitWordRe().MatchString(text) && shaRe().MatchString(text):
		return MsCommit, StateActive
	}
	if po.Kind == "note" {
		return MsNote, ""
	}
	return MsProgress, StateActive
}

func (p *BoardPoller) Poll() []Update {
	if !p.loaded {
		p.loaded = true
		p.stale = map[string]bool{}
		if p.Store != nil {
			p.cursor = p.Store.Cursor(boardCursorName)
		}
	}
	oldest := p.now().Add(-p.Lookback)
	var out []Update
	for page := 0; page < boardMaxPages; page++ {
		posts, cur, err := p.Src.Posts(p.cursor, boardPage)
		if err != nil || len(posts) == 0 {
			break
		}
		for _, po := range posts {
			if time.UnixMilli(po.TS).Before(oldest) {
				continue
			}
			out = append(out, p.updateFor(po)...)
		}
		p.cursor = cur
		if len(posts) < boardPage {
			break
		}
	}
	if p.Store != nil {
		_ = p.Store.SetCursor(boardCursorName, p.cursor)
	}
	return append(out, p.hostUpdates()...)
}

func (p *BoardPoller) updateFor(po BoardPost) []Update {
	at := time.UnixMilli(po.TS)
	harness := po.Harness
	if harness == "" {
		harness, _, _ = strings.Cut(po.Agent, ":")
	}
	if po.WorkID == "" {
		if po.Kind == "attest" || po.Host == "" {
			return nil
		}
		text := orStr(po.Subject, po.Body)
		if text == "" {
			return nil
		}
		kind, _ := milestoneFor(po)
		return []Update{{Entity: hostEntity(po.Host, ""), At: at, MilestoneKind: kind, Text: Redact(StripEscapes(text))}}
	}
	e := Entity{
		Kind: KindRun, ID: po.WorkID, RunID: po.WorkID, Host: po.Host, Harness: harness,
		Project: DeriveProject(po.Paths...),
	}
	if po.Kind == "claim" {
		e.Title, e.Prompt, e.StartedAt = po.Subject, po.Body, at
	}
	kind, state := milestoneFor(po)
	text := po.Subject
	if po.Kind == "claim" && len(po.Paths) > 0 {
		text += " [" + strings.Join(po.Paths, ", ") + "]"
	}
	return []Update{{Entity: e, At: at, MilestoneKind: kind, State: state, Text: Redact(StripEscapes(orStr(text, po.Body)))}}
}

func hostEntity(host, osName string) Entity {
	title := ""
	if osName != "" {
		title = host + " (" + osName + ")"
	}
	return Entity{Kind: KindHost, ID: host, Host: host, Project: "hosts", Title: title, Harness: osName}
}

func (p *BoardPoller) hostUpdates() []Update {
	hosts, err := p.Src.Hosts()
	if err != nil {
		return nil
	}
	var out []Update
	for _, h := range hosts {
		if h.Host == "" {
			continue
		}
		out = append(out, p.hostUpdate(h))
	}
	return out
}

func (p *BoardPoller) hostUpdate(h BoardHost) Update {
	u := Update{Entity: hostEntity(h.Host, h.OS), At: p.now()}
	wasStale, known := p.stale[h.Host]
	switch {
	case known && h.Stale && !wasStale:
		u.MilestoneKind, u.State, u.Text = MsNote, StateBlocked, "attestation is stale"
	case known && !h.Stale && wasStale:
		u.MilestoneKind, u.State, u.Text = MsNote, StateActive, "attestation is fresh again"
	case !known:
		u.State = StateActive
		if h.Stale {
			u.State = StateBlocked
		}
	}
	p.stale[h.Host] = h.Stale
	return u
}
