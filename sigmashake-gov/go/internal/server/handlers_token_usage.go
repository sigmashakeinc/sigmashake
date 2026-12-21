package server

import (
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/tokenstore"
)

func (r *Router) registerTokenUsage() {
	r.mux.HandleFunc("GET /api/json/token-usage", r.handleGetTokenUsage)
}

func (r *Router) handleGetTokenUsage(w http.ResponseWriter, _ *http.Request) {
	snap := tokenstore.Default.Get()
	writeJSON(w, http.StatusOK, snap)
}
