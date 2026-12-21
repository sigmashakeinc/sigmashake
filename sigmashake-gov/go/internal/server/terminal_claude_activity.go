package server

import (
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

func (r *Router) handleClaudeActivity(w http.ResponseWriter, _ *http.Request) {
	store := claudeAccountStoreFunc()
	snap := r.termHub.ClaudeActivity(store)
	accts, err := store.List()
	registered := make([]string, 0, len(accts))
	if err == nil {
		for _, a := range accts {
			registered = append(registered, a.ID)
		}
	}
	writeJSON(w, http.StatusOK, claudeActivityBody(snap, registered, time.Now()))
}

func claudeActivityBody(snap terminal.ClaudeActivitySnapshot, registered []string, now time.Time) map[string]any {
	rows := map[string]terminal.ClaudeAccountActivity{}
	for _, a := range snap.Accounts {
		rows[a.Slot] = a
	}
	for _, id := range registered {
		if _, ok := rows[id]; !ok {
			rows[id] = terminal.ClaudeAccountActivity{Slot: id}
		}
	}
	out := make([]terminal.ClaudeAccountActivity, 0, len(rows))
	for _, a := range rows {
		a.TokPerSec = roundTenth(a.TokPerSec)
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	at := snap.At
	if at.IsZero() {
		at = now
	}
	source := snap.Source
	if source == "" {
		source = terminal.ActivitySourceTokens
	}
	var all *terminal.ClaudeActivityFigures
	if snap.All != nil {
		f := *snap.All
		f.TokPerSec = roundTenth(f.TokPerSec)
		all = &f
	}
	return map[string]any{
		"ok":       true,
		"at":       at.UnixMilli(),
		"source":   source,
		"pending":  snap.Pending,
		"accounts": out,
		"all":      all,
	}
}

func roundTenth(v float64) float64 { return math.Round(v*10) / 10 }
