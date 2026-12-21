package server

import (
	"net/http"
	"slices"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/monoprogress"
)

func (r *Router) handleFactoryProgress(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	panes := r.factoryProgressPanes()
	snap := monoprogress.LoadPanes(time.Now(), panes)
	live := make(map[string]bool, len(panes))
	for _, p := range panes {
		live[p.SessionID] = true
	}
	snap.Runs = slices.DeleteFunc(snap.Runs, func(run monoprogress.Run) bool { return !live[run.TerminalSessionID] })
	writeJSON(w, http.StatusOK, snap)
}
