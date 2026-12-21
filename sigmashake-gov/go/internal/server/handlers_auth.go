package server

import (
	"fmt"
	"net/http"
	"os"
)

type AuthStateView struct {
	Authenticated bool
	Login         string
	Method        string
}

var authProvider struct {
	resolve func() AuthStateView
	clear   func() error
}

func SetAuthProvider(
	resolve func() AuthStateView,
	clear func() error,
) {
	authProvider.resolve = resolve
	authProvider.clear = clear
}

func (r *Router) registerAuth() {
	r.mux.HandleFunc("GET /api/auth/status", r.handleAuthStatus)
	r.mux.HandleFunc("POST /api/auth/logout", r.handleAuthLogout)
}

func (r *Router) handleAuthStatus(w http.ResponseWriter, req *http.Request) {
	evalsToday := r.statsEvalsToday(req)

	var st AuthStateView
	if authProvider.resolve != nil {
		st = authProvider.resolve()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": st.Authenticated,
		"status":        "healthy",
		"detail":        nil,
		"email":         nilIfEmpty(st.Login),
		"auth_method":   nilIfEmpty(st.Method),
		"evals_today":   evalsToday,
	})
}

const logoutClearFailedText = "Sign out failed. Credentials were not cleared."

func (r *Router) handleAuthLogout(w http.ResponseWriter, _ *http.Request) {
	if authProvider.clear == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "Auth provider unavailable in this runtime",
		})
		return
	}
	if err := authProvider.clear(); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] dashboard logout: clear credentials failed: %v\n", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok":    false,
			"error": logoutClearFailedText,
		})
		return
	}

	if r.hub != nil {
		r.hub.Broadcast("auth-changed", map[string]any{"authenticated": false})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Logged out",
	})
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
