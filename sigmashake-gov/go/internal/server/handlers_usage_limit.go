package server

import (
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
)

func (r *Router) registerUsageLimit() {
	r.mux.HandleFunc("GET /api/json/usage-limit", r.handleGetUsageLimit)
}

func (r *Router) handleGetUsageLimit(w http.ResponseWriter, _ *http.Request) {
	snap := ccusage.Default.GetAsync()
	writeJSON(w, http.StatusOK, snap)
}
