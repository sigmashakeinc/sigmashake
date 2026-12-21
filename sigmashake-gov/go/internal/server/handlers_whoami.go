package server

import "net/http"

type whoamiReply struct {
	Principal string       `json:"principal"`
	Name      string       `json:"name"`
	Role      string       `json:"role"`
	Classes   []routeClass `json:"classes"`
}

func (r *Router) registerWhoami() {
	r.mux.HandleFunc("GET /api/json/whoami", r.handleWhoami)
}

func (r *Router) handleWhoami(w http.ResponseWriter, req *http.Request) {
	p, ok := principalFromContext(req.Context())
	if !ok {
		p = ownerPrincipal()
	}
	writeJSON(w, http.StatusOK, whoamiReply{
		Principal: p.ID,
		Name:      p.Name,
		Role:      p.Role,
		Classes:   allowedClasses(p.Role),
	})
}
