package terminal

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const paneLayoutVersion = 1

const paneTitleSeparator = " · "

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00A0, 0xFEFF, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

func PaneDisplayTitle(tabName, liveTitle, sessionID string) string {
	tab := jsTrim(tabName)
	live := jsTrim(liveTitle)
	informative := live != "" && live != "Terminal" && live != jsTrim(sessionID) && live != tab
	if !informative {
		return tab
	}
	if tab == "" {
		return live
	}
	return tab + paneTitleSeparator + live
}

type jsonString struct {
	val string
	ok  bool
}

func (j *jsonString) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '"' {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	j.val, j.ok = s, true
	return nil
}

type displayLayout struct {
	V       float64           `json:"v"`
	Windows []json.RawMessage `json:"windows"`
}

type displayWindow struct {
	Name jsonString   `json:"name"`
	Root *displayNode `json:"root"`
}

type displayNode struct {
	T         string       `json:"t"`
	SessionID string       `json:"sessionId"`
	Title     jsonString   `json:"title"`
	TabName   jsonString   `json:"tabName"`
	First     *displayNode `json:"first"`
	Second    *displayNode `json:"second"`
}

func (n *displayNode) collectLeaves(out *[]*displayNode) {
	if n == nil {
		return
	}
	if n.T == "l" {
		*out = append(*out, n)
		return
	}
	n.First.collectLeaves(out)
	n.Second.collectLeaves(out)
}

func (w displayWindow) windowName(kept int) string {
	if w.Name.ok {
		return w.Name.val
	}
	return strconv.Itoa(kept)
}

func (n *displayNode) leafTitle(windowName string) string {
	tab := windowName
	if n.TabName.ok && n.TabName.val != "" {
		tab = n.TabName.val
	}
	live := n.SessionID
	if n.Title.ok {
		live = n.Title.val
	}
	return PaneDisplayTitle(tab, live, n.SessionID)
}

func layoutTitles(raw json.RawMessage) map[string]string {
	var l displayLayout
	if len(raw) == 0 || json.Unmarshal(raw, &l) != nil || l.V != paneLayoutVersion {
		return nil
	}
	out := map[string]string{}
	kept := 0
	for _, rw := range l.Windows {
		var w displayWindow
		if json.Unmarshal(rw, &w) != nil || w.Root == nil {
			continue
		}
		kept++
		w.addTitles(out, w.windowName(kept))
	}
	return out
}

func (w displayWindow) addTitles(out map[string]string, name string) {
	var leaves []*displayNode
	w.Root.collectLeaves(&leaves)
	for _, lf := range leaves {
		if _, seen := out[lf.SessionID]; lf.SessionID == "" || seen {
			continue
		}
		out[lf.SessionID] = lf.leafTitle(name)
	}
}

func (w displayWindow) addWindowName(out map[string]string) {
	name := ""
	if w.Name.ok {
		name = jsTrim(w.Name.val)
	}
	var leaves []*displayNode
	w.Root.collectLeaves(&leaves)
	for _, lf := range leaves {
		if _, seen := out[lf.SessionID]; lf.SessionID != "" && !seen {
			out[lf.SessionID] = name
		}
	}
}

func layoutWindowNames(raw json.RawMessage) map[string]string {
	var l displayLayout
	if len(raw) == 0 || json.Unmarshal(raw, &l) != nil || l.V != paneLayoutVersion {
		return nil
	}
	out := map[string]string{}
	for _, rw := range l.Windows {
		var w displayWindow
		if json.Unmarshal(rw, &w) != nil || w.Root == nil {
			continue
		}
		w.addWindowName(out)
	}
	return out
}

type layoutRef struct {
	id      string
	updated time.Time
	layout  json.RawMessage
	active  bool
}

func (h *Hub) layoutRefs() []layoutRef {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	refs := make([]layoutRef, 0, len(h.workspaces))
	for id, ws := range h.workspaces {
		if len(ws.layout) == 0 {
			continue
		}
		refs = append(refs, layoutRef{id: id, updated: ws.updated, layout: ws.layout, active: id == h.activeWorkspaceID})
	}
	return refs
}

func layoutRefBefore(a, b layoutRef) bool {
	if a.active != b.active {
		return a.active
	}
	if !a.updated.Equal(b.updated) {
		return a.updated.After(b.updated)
	}
	return a.id < b.id
}

func (h *Hub) DisplayTitles() map[string]string {
	out := map[string]string{}
	for sid, title := range h.pickLayoutValues(layoutTitles) {
		if title != "" {
			out[sid] = title
		}
	}
	return out
}

func (h *Hub) WindowNames() map[string]string {
	return h.pickLayoutValues(layoutWindowNames)
}

func (h *Hub) pickLayoutValues(read func(json.RawMessage) map[string]string) map[string]string {
	out := map[string]string{}
	if h == nil {
		return out
	}
	refs := h.layoutRefs()
	sort.Slice(refs, func(i, j int) bool { return layoutRefBefore(refs[i], refs[j]) })
	for _, ref := range refs {
		for sid, val := range read(ref.layout) {
			if _, claimed := out[sid]; !claimed {
				out[sid] = val
			}
		}
	}
	return out
}
