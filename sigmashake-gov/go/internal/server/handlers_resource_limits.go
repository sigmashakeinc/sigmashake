package server

import (
	"net/http"
	"runtime"

	"github.com/sigmashakeinc/ssg-go/internal/resourcelimit"
)

func (r *Router) registerResourceLimits() {
	r.mux.HandleFunc("GET /api/json/resource-limits", r.handleGetResourceLimits)
	r.mux.HandleFunc("POST /api/json/resource-limits", r.handlePostResourceLimits)
}

func (r *Router) handleGetResourceLimits(w http.ResponseWriter, req *http.Request) {
	cfg, _ := resourcelimit.Load()
	applied := resourcelimit.Apply(cfg)

	writeJSON(w, http.StatusOK, map[string]any{
		"config":  cfg,
		"applied": applied,
		"numCPU":  runtime.NumCPU(),
	})
}

func (r *Router) handlePostResourceLimits(w http.ResponseWriter, req *http.Request) {
	var body struct {
		MemoryLimitMB int `json:"memoryLimitMB"`
		CPUPercent    int `json:"cpuPercent"`
	}
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cfg := resourcelimit.Config{
		MemoryLimitMB: body.MemoryLimitMB,
		CPUPercent:    body.CPUPercent,
	}

	sanitized, warnings := resourcelimit.Sanitize(cfg)

	if err := resourcelimit.Save(sanitized); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if persisted, loadErr := resourcelimit.Load(); loadErr == nil {
		sanitized = persisted
	}

	applied := resourcelimit.Apply(sanitized)

	if warnings == nil {
		warnings = []string{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"config":                   sanitized,
		"applied":                  applied,
		"warnings":                 warnings,
		"restartRequiredForDaemon": true,
	})
}
