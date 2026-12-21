package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const pluginIntrospectMaxBody = 4 << 10

type pluginIntrospectRequest struct {
	Token  string `json:"token"`
	Plugin string `json:"plugin"`
}

type pluginIntrospectAnswer struct {
	Active bool   `json:"active"`
	Plugin string `json:"plugin"`
	Scope  string `json:"scope"`
	Role   string `json:"role"`
	Minter string `json:"minter"`
}

func (r *Router) registerPluginIntrospect() {
	r.mux.HandleFunc("POST /api/internal/plugin-token/introspect", r.handlePluginIntrospect)
}

func decodePluginIntrospect(w http.ResponseWriter, req *http.Request) (pluginIntrospectRequest, bool) {
	var body pluginIntrospectRequest
	if req.Body == nil {
		return body, false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, pluginIntrospectMaxBody))
	if err := dec.Decode(&body); err != nil {
		return pluginIntrospectRequest{}, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return pluginIntrospectRequest{}, false
	}
	if body.Token == "" || body.Plugin == "" {
		return pluginIntrospectRequest{}, false
	}
	return body, true
}

func (r *Router) pluginIntrospectCallerIsOwner(req *http.Request) bool {
	if p, ok := principalFromContext(req.Context()); ok {
		return p.Source == principalSourceOwner
	}
	return r.ownerToken() == ""
}

func (r *Router) handlePluginIntrospect(w http.ResponseWriter, req *http.Request) {
	if !isLoopbackRemote(req.RemoteAddr) {
		http.Error(w, "loopback only", http.StatusForbidden)
		return
	}
	if !r.pluginIntrospectCallerIsOwner(req) {
		http.Error(w, "owner only", http.StatusForbidden)
		return
	}
	body, ok := decodePluginIntrospect(w, req)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "token and plugin required"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p := r.ownerAuthAt(r.now()).pluginPrincipal(body.Token)
	if p.ID == "" || p.ID != body.Plugin {
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	minter := p.Minter
	if minter == "" {
		minter = roleOwner
	}
	writeJSON(w, http.StatusOK, pluginIntrospectAnswer{Active: true, Plugin: p.ID, Scope: p.Scope, Role: p.Role, Minter: minter})
}
