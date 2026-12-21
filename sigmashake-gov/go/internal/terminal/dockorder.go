package terminal

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"
)

const (
	dockOrderFile    = "dock-order.json"
	dockOrderVersion = 1
	dockOrderRefresh = time.Hour
)

type dockOrderBody struct {
	Version   int       `json:"version"`
	UpdatedMs int64     `json:"updated_ms"`
	Panes     []string  `json:"panes"`
	Prio      *dockPrio `json:"prio,omitempty"`
}

type dockPrio struct {
	Build []string `json:"build,omitempty"`
	Test  []string `json:"test,omitempty"`
	Push  []string `json:"push,omitempty"`
}

func prioEqual(a, b *dockPrio) bool {
	var za, zb dockPrio
	if a != nil {
		za = *a
	}
	if b != nil {
		zb = *b
	}
	return slices.Equal(za.Build, zb.Build) &&
		slices.Equal(za.Test, zb.Test) &&
		slices.Equal(za.Push, zb.Push)
}

type dockTree struct {
	T         string    `json:"t"`
	SessionID string    `json:"sessionId"`
	First     *dockTree `json:"first"`
	Second    *dockTree `json:"second"`
}

type dockWindow struct {
	Root     *dockTree       `json:"root"`
	GatePrio json.RawMessage `json:"gatePrio"`
}

type dockLayout struct {
	Windows []dockWindow `json:"windows"`
}

type gatePrioFlags struct {
	build, test, push bool
}

func (w dockWindow) gatePrioFlags() gatePrioFlags {
	var m map[string]json.RawMessage
	if len(w.GatePrio) == 0 || json.Unmarshal(w.GatePrio, &m) != nil {
		return gatePrioFlags{}
	}
	on := func(k string) bool { return string(bytes.TrimSpace(m[k])) == "true" }
	return gatePrioFlags{build: on("build"), test: on("test"), push: on("push")}
}

func (t *dockTree) appendLeafIDs(out []string) []string {
	if t == nil {
		return out
	}
	if t.T == "l" || (t.First == nil && t.Second == nil) {
		if t.SessionID != "" {
			out = append(out, t.SessionID)
		}
		return out
	}
	out = t.First.appendLeafIDs(out)
	return t.Second.appendLeafIDs(out)
}

type dockWindowIDs struct {
	ids  []string
	prio gatePrioFlags
}

func layoutWindows(raw json.RawMessage) []dockWindowIDs {
	if len(raw) == 0 {
		return nil
	}
	var l dockLayout
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil
	}
	out := make([]dockWindowIDs, 0, len(l.Windows))
	for _, w := range l.Windows {
		out = append(out, dockWindowIDs{ids: w.Root.appendLeafIDs(nil), prio: w.gatePrioFlags()})
	}
	return out
}

type dockWorkspaceView struct {
	layout json.RawMessage
	ids    []string
}

func (h *Hub) dockWorkspaceViews() []dockWorkspaceView {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	views := make([]dockWorkspaceView, 0, len(h.wsOrder))
	for _, wid := range h.wsOrder {
		ws := h.workspaces[wid]
		if ws == nil {
			continue
		}
		views = append(views, dockWorkspaceView{layout: ws.layout, ids: append([]string(nil), ws.sessionIDs...)})
	}
	return views
}

func (h *Hub) sessionsSnapshot() map[string]*Session {
	h.mu.RLock()
	defer h.mu.RUnlock()
	sessions := make(map[string]*Session, len(h.sessions))
	for id, s := range h.sessions {
		if s.previewOf != "" {
			continue
		}
		sessions[id] = s
	}
	return sessions
}

type dockCollector struct {
	sessions map[string]*Session
	seen     map[string]struct{}
	out      []string
}

func (c *dockCollector) add(id string) {
	if _, dup := c.seen[id]; dup {
		return
	}
	s, ok := c.sessions[id]
	if !ok || s.isDormant() {
		return
	}
	c.seen[id] = struct{}{}
	c.out = append(c.out, id)
}

func (c *dockCollector) unseenSessionsOldestFirst() []*Session {
	rest := make([]*Session, 0)
	for id, s := range c.sessions {
		if _, ok := c.seen[id]; !ok {
			rest = append(rest, s)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		if !rest[i].Created.Equal(rest[j].Created) {
			return rest[i].Created.Before(rest[j].Created)
		}
		return rest[i].ID < rest[j].ID
	})
	return rest
}

func (h *Hub) DockOrder() []string {
	panes, _ := h.dockSnapshot()
	return panes
}

func (h *Hub) dockSnapshot() ([]string, *dockPrio) {
	views := h.dockWorkspaceViews()
	sessions := h.sessionsSnapshot()
	c := &dockCollector{
		sessions: sessions,
		seen:     make(map[string]struct{}, len(sessions)),
		out:      []string{},
	}
	on := map[string]gatePrioFlags{}
	for _, v := range views {
		collectViewPanes(c, v, on)
	}
	for _, s := range c.unseenSessionsOldestFirst() {
		c.add(s.ID)
	}
	return c.out, buildDockPrio(c.out, on)
}

func collectViewPanes(c *dockCollector, v dockWorkspaceView, on map[string]gatePrioFlags) {
	for _, w := range layoutWindows(v.layout) {
		for _, id := range w.ids {
			c.add(id)
			on[id] = on[id].or(w.prio)
		}
	}
	for _, id := range v.ids {
		c.add(id)
	}
}

func (f gatePrioFlags) or(o gatePrioFlags) gatePrioFlags {
	return gatePrioFlags{build: f.build || o.build, test: f.test || o.test, push: f.push || o.push}
}

func buildDockPrio(panes []string, on map[string]gatePrioFlags) *dockPrio {
	var p dockPrio
	for _, id := range panes {
		f := on[id]
		if f.build {
			p.Build = append(p.Build, id)
		}
		if f.test {
			p.Test = append(p.Test, id)
		}
		if f.push {
			p.Push = append(p.Push, id)
		}
	}
	if len(p.Build)+len(p.Test)+len(p.Push) == 0 {
		return nil
	}
	return &p
}

func readDockOrderFile(path string) (dockOrderBody, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return dockOrderBody{}, false
	}
	var b dockOrderBody
	if json.Unmarshal(data, &b) != nil || b.Version != dockOrderVersion {
		return dockOrderBody{}, false
	}
	return b, true
}

func writeDockOrderFile(path string, panes []string, nowMs int64) error {
	return writeDockOrderBody(path, dockOrderBody{Version: dockOrderVersion, UpdatedMs: nowMs, Panes: panes})
}

func writeDockOrderBody(path string, body dockOrderBody) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".dock-order-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmpName, path)
	}
	if werr != nil {
		_ = os.Remove(tmpName)
	}
	return werr
}

func (h *Hub) syncDockOrder() {
	h.syncDockOrderAt(time.Now())
}

func (h *Hub) syncDockOrderAt(now time.Time) {
	if h.st == nil {
		return
	}
	h.dockMu.Lock()
	defer h.dockMu.Unlock()
	panes, prio := h.dockSnapshot()
	path := filepath.Join(h.st.root, dockOrderFile)
	nowMs := now.UnixMilli()
	if cur, ok := readDockOrderFile(path); ok &&
		slices.Equal(cur.Panes, panes) &&
		prioEqual(cur.Prio, prio) &&
		cur.UpdatedMs <= nowMs &&
		nowMs-cur.UpdatedMs < dockOrderRefresh.Milliseconds() {
		return
	}
	body := dockOrderBody{Version: dockOrderVersion, UpdatedMs: nowMs, Panes: panes, Prio: prio}
	if err := writeDockOrderBody(path, body); err != nil {
		log.Printf("[terminal/dockorder] write %s: %v", path, err)
	}
}
