package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/configguard"
)

func (r *Router) registerConfigGuard() {
	r.registerGuardGroup("/api/config-guard")
	r.registerGuardGroup("/api/memory-guard")
}

func (r *Router) registerGuardGroup(base string) {
	r.mux.HandleFunc("GET "+base+"/health", r.handleGuardHealth)
	r.mux.HandleFunc("GET "+base+"/status", r.handleGuardHealth)
	r.mux.HandleFunc("GET "+base+"/files", r.handleGuardFiles)
	r.mux.HandleFunc("GET "+base+"/enabled", r.handleGuardGetEnabled)
	r.mux.HandleFunc("POST "+base+"/enabled", r.handleGuardSetEnabled)
	r.mux.HandleFunc("GET "+base+"/mode", r.handleGuardGetMode)
	r.mux.HandleFunc("POST "+base+"/mode", r.handleGuardSetMode)
	r.mux.HandleFunc("GET "+base+"/history", r.handleGuardHistory)
	r.mux.HandleFunc("GET "+base+"/diff", r.handleGuardDiff)
	r.mux.HandleFunc("POST "+base+"/scan", r.handleGuardScan)
	r.mux.HandleFunc("POST "+base+"/accept", r.handleGuardAccept)
	r.mux.HandleFunc("POST "+base+"/restore", r.handleGuardRestore)
	r.mux.HandleFunc("POST "+base+"/quarantine", r.handleGuardQuarantine)
	r.mux.HandleFunc("GET "+base+"/policy", r.handleGuardGetPolicy)
	r.mux.HandleFunc("POST "+base+"/policy", r.handleGuardSetPolicy)
}

func (r *Router) guardFor(req *http.Request) *configguard.Watcher {
	if strings.HasPrefix(req.URL.Path, "/api/memory-guard/") {
		return r.memoryGuard
	}
	return r.configGuard
}

func guardLabel(req *http.Request) string {
	if strings.HasPrefix(req.URL.Path, "/api/memory-guard/") {
		return "memory-guard"
	}
	return "config-guard"
}

func (r *Router) handleGuardHealth(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	writeJSON(w, http.StatusOK, g.Health())
}

func (r *Router) handleGuardFiles(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	writeJSON(w, http.StatusOK, g.Files())
}

func (r *Router) handleGuardScan(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	checked := 0
	if g != nil {
		checked = g.Scan(req.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"checked": checked,
		"health":  g.Health(),
	})
}

func (r *Router) handleGuardGetEnabled(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	enabled := g != nil && g.IsEnabled()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":   enabled,
		"mode":      string(g.GetMode()),
		"supported": g != nil,
		"health":    g.Health(),
	})
}

type configGuardEnabledReq struct {
	Enabled *bool `json:"enabled"`
}

func (r *Router) handleGuardSetEnabled(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	if g == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": guardLabel(req) + " not available on this daemon"})
		return
	}
	var body configGuardEnabledReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "enabled must be a boolean"})
		return
	}
	if !*body.Enabled && !rulesAllowTamperToggleOrRemoteConfirmed(req) {
		writeError(w, http.StatusForbidden, guardWeakenDenied(req, "turn off"))
		return
	}
	on := g.SetEnabled(*body.Enabled)
	if on {
		g.Scan(req.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"enabled": on,
		"health":  g.Health(),
	})
}

func guardWeakenDenied(req *http.Request, verb string) string {
	return "DENY: agents cannot " + verb + " " + guardLabel(req) +
		". A human must use the dashboard toggle."
}

func (r *Router) handleGuardGetMode(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":      string(g.GetMode()),
		"enabled":   g != nil && g.IsEnabled(),
		"supported": g != nil,
	})
}

type guardModeReq struct {
	Mode string `json:"mode"`
}

func (r *Router) handleGuardSetMode(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	if g == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": guardLabel(req) + " not available on this daemon"})
		return
	}
	var body guardModeReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Mode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": `mode must be "detect" or "prevent"`})
		return
	}
	if g.GetMode() == configguard.ModePrevent &&
		configguard.Mode(body.Mode) != configguard.ModePrevent &&
		!rulesAllowHumanTamperToggle(req) {
		writeError(w, http.StatusForbidden, guardWeakenDenied(req, "set a weaker mode on"))
		return
	}
	m := g.SetMode(configguard.Mode(body.Mode))
	out := map[string]any{
		"ok":     true,
		"mode":   string(m),
		"health": g.Health(),
	}
	if failure := r.guardModeFailure(g.Domain()); failure != "" {
		out["enforcement_error"] = failure
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *Router) handleGuardHistory(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	path := req.URL.Query().Get("path")
	if path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing path query param"})
		return
	}
	if g == nil {
		writeJSON(w, http.StatusOK, configguard.HistoryResult{Path: path, Versions: []configguard.VersionEntry{}})
		return
	}
	writeJSON(w, http.StatusOK, g.History(req.Context(), path))
}

func (r *Router) handleGuardDiff(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	path := req.URL.Query().Get("path")
	if path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing path query param"})
		return
	}
	if g == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": guardLabel(req) + " not available on this daemon", "gitAvailable": false,
		})
		return
	}
	from := req.URL.Query().Get("from")
	to := req.URL.Query().Get("to")
	diff, err := g.Diff(path, from, to)
	if err != nil {
		code := http.StatusInternalServerError
		if err == configguard.ErrGitUnavailable {
			code = http.StatusServiceUnavailable
		}
		writeJSON(w, code, map[string]any{
			"error": err.Error(), "path": path, "gitAvailable": err != configguard.ErrGitUnavailable,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path": path, "from": from, "to": to, "diff": diff, "gitAvailable": true,
		"empty": diff == "",
	})
}

type configGuardPathReq struct {
	Path    string `json:"path"`
	Hash    string `json:"hash"`
	Restore *bool  `json:"restore"`
}

func (r *Router) handleGuardAccept(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	if g == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": guardLabel(req) + " disabled"})
		return
	}
	var body configGuardPathReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing path"})
		return
	}
	res, err := g.AcceptDrift(req.Context(), body.Path)
	if err != nil {
		code := http.StatusInternalServerError
		if err == configguard.ErrNoBaseline {
			code = http.StatusNotFound
		}
		writeJSON(w, code, map[string]any{"error": err.Error(), "path": body.Path})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": res,
		"health": g.Health(),
	})
}

func (r *Router) handleGuardRestore(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	if g == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": guardLabel(req) + " disabled"})
		return
	}
	var body configGuardPathReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing path"})
		return
	}
	res, err := g.RestoreVersion(req.Context(), body.Path, body.Hash)
	if err != nil {
		code := http.StatusInternalServerError
		switch err {
		case configguard.ErrNoBaseline, configguard.ErrUnknownVersion, configguard.ErrVersionUnavailable:
			code = http.StatusNotFound
		}
		writeJSON(w, code, map[string]any{"error": err.Error(), "path": body.Path})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": res,
		"health": g.Health(),
	})
}

func (r *Router) handleGuardQuarantine(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	if g == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": guardLabel(req) + " disabled"})
		return
	}
	var body configGuardPathReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing path"})
		return
	}
	restoreAfter := true
	if body.Restore != nil {
		restoreAfter = *body.Restore
	}
	res, err := g.Quarantine(req.Context(), body.Path, restoreAfter)
	if err != nil {
		code := http.StatusInternalServerError
		if err == configguard.ErrNoBaseline {
			code = http.StatusNotFound
		}
		writeJSON(w, code, map[string]any{"error": err.Error(), "path": body.Path})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": res,
		"health": g.Health(),
	})
}

func (r *Router) handleGuardGetPolicy(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	if g == nil {
		dom := configguard.DomainConfig
		if strings.HasPrefix(req.URL.Path, "/api/memory-guard/") {
			dom = configguard.DomainMemory
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"policy":    configguard.DefaultPolicy(dom),
			"isDefault": true,
		})
		return
	}
	p := g.GetPolicy()
	writeJSON(w, http.StatusOK, map[string]any{
		"policy":    p,
		"isDefault": false,
	})
}

type guardPolicyReq struct {
	Policy configguard.Policy `json:"policy"`
}

func guardPolicyWeakens(p configguard.Policy) bool {
	weak := func(l configguard.PolicyLevel) bool {
		return l == configguard.LevelRelaxed || l == configguard.LevelIgnore
	}
	if weak(p.DomainDefault) || len(p.IgnoreGlobs) > 0 {
		return true
	}
	for _, l := range p.KindOverrides {
		if weak(l) {
			return true
		}
	}
	for _, o := range p.GlobOverrides {
		if weak(o.Level) {
			return true
		}
	}
	return false
}

func guardPolicyInvalid(p configguard.Policy) string {
	if p.DomainDefault != "" && !configguard.IsKnownLevel(p.DomainDefault) {
		return "invalid domainDefault level: " + string(p.DomainDefault) +
			`; must be one of "strict", "normal", "relaxed", "ignore"`
	}
	for k, lvl := range p.KindOverrides {
		if !configguard.IsKnownLevel(lvl) {
			return "invalid level " + string(lvl) + " for kind " + k
		}
	}
	for _, o := range p.GlobOverrides {
		if o.Glob == "" {
			return "globOverride has empty glob"
		}
		if !configguard.IsKnownLevel(o.Level) {
			return "invalid level " + string(o.Level) + " for glob " + o.Glob
		}
	}
	return ""
}

func guardPolicyClampTunables(p *configguard.Policy) {
	if p.RetentionDays <= 0 {
		p.RetentionDays = 90
	}
	if p.DebounceMS <= 0 {
		p.DebounceMS = 1500
	}
	if p.SessionWindowMS <= 0 {
		p.SessionWindowMS = 30000
	}
}

func (r *Router) handleGuardSetPolicy(w http.ResponseWriter, req *http.Request) {
	g := r.guardFor(req)
	if g == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": guardLabel(req) + " not available on this daemon"})
		return
	}

	var body guardPolicyReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
		return
	}
	p := body.Policy

	if msg := guardPolicyInvalid(p); msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg})
		return
	}
	if p.DomainDefault == "" {
		p.DomainDefault = configguard.LevelNormal
	}

	if guardPolicyWeakens(p) && !rulesAllowHumanTamperToggle(req) {
		writeError(w, http.StatusForbidden, guardWeakenDenied(req, "relax the policy of"))
		return
	}

	guardPolicyClampTunables(&p)

	dom := g.Domain()
	if err := configguard.SavePolicy(dom, p, configguard.HomeForPolicy()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "save policy: " + err.Error()})
		return
	}
	g.SetPolicy(p)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"policy": p,
		"health": g.Health(),
	})
}
