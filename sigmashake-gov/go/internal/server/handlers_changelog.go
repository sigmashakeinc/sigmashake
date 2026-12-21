package server

import (
	"fmt"
	"net/http"
	"strconv"

	govchangelog "github.com/sigmashakeinc/ssg-go/internal/changelog"
)

func (r *Router) registerChangelog() {
	r.mux.HandleFunc("GET /api/json/changelog", r.handleJSONChangelog)
}

func (r *Router) handleJSONChangelog(w http.ResponseWriter, req *http.Request) {
	limit, err := changelogLimit(req.URL.Query().Get("limit"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	entries, err := govchangelog.Recent(limit)
	if err != nil {
		http.Error(w, "failed to load changelog", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func changelogLimit(raw string) (int, error) {
	if raw == "" {
		return govchangelog.DefaultLimit, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 0 {
		return 0, fmt.Errorf("invalid limit %q", raw)
	}
	return limit, nil
}
