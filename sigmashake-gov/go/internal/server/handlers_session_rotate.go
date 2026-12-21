package server

import (
	"errors"
	"net/http"
)

func init() { AuthCaps = append(AuthCaps, "rotate1") }

func mayRotateToken(id gateIdentity) bool {
	return !id.session && !id.legacyCookie &&
		id.p.Source == principalSourceOwner && id.p.Role == roleOwner
}

func (r *Router) handleDashboardRotate(w http.ResponseWriter, req *http.Request) {
	id, ok := req.Context().Value(principalCtxKey{}).(gateIdentity)
	if !ok || gateSkippedAuth(req) || r.ownerToken() == "" || !mayRotateToken(id) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "An explicit owner credential is required to rotate the token."})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	err := r.tokenRot.rotateNow()
	if errors.Is(err, errTokenFixed) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"rotated": false,
			"error":   "The token of this serve is fixed (environment or no store), so it cannot rotate live.",
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"rotated": false, "error": "Could not rotate the token. The old token is still valid."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rotated": true})
}
