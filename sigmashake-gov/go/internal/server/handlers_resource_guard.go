package server

import (
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/resourceguard"
)

func (r *Router) registerResourceGuard() {
	r.mux.HandleFunc("GET /api/json/resource-guard", r.handleGetResourceGuard)
}

func (r *Router) handleGetResourceGuard(w http.ResponseWriter, _ *http.Request) {
	p := resourceguard.DefaultReader().Read()
	cfg, _ := resourceguard.Load()
	caps := resourceguard.DetectCapabilities()
	lp := resourceguard.Plan(cfg, caps)
	v := resourceguard.Decide(p, cfg)

	notes := lp.Notes
	if notes == nil {
		notes = []string{}
	}
	planNotes := notes

	hotReasons := v.HotReasons
	if hotReasons == nil {
		hotReasons = []string{}
	}

	pressureNotes := p.Notes
	if pressureNotes == nil {
		pressureNotes = []string{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"pressure": map[string]any{
			"cpu_some10":   p.CPUSome10,
			"mem_some10":   p.MemSome10,
			"load1":        p.Load1,
			"mem_avail_mb": p.MemAvailMB,
			"mem_total_mb": p.MemTotalMB,
			"gpu_util":     p.GPUUtil,
			"gpu_draw_w":   p.GPUDrawW,
			"gpu_cap_w":    p.GPUCapW,
			"source":       p.Source,
			"degraded":     p.Degraded,
			"notes":        pressureNotes,
		},
		"config": cfg,
		"plan": map[string]any{
			"mechanism": lp.Mechanism,
			"enforced":  lp.Enforced,
			"args":      lp.Args,
			"notes":     planNotes,
		},
		"verdict": map[string]any{
			"action":      v.Action,
			"hot_reasons": hotReasons,
			"cap_lifted":  v.CapLifted,
		},
	})
}

const resourceGuardPressureTTL = 5 * time.Second

var (
	resourceGuardPressureMu   sync.Mutex
	resourceGuardPressureAt   time.Time
	resourceGuardPressureVal  resourceguard.Pressure
	resourceGuardPressureRead = func() resourceguard.Pressure { return resourceguard.DefaultReader().Read() }
	resourceGuardPressureNow  = time.Now
)

func resourceGuardHealthPressure() resourceguard.Pressure {
	resourceGuardPressureMu.Lock()
	defer resourceGuardPressureMu.Unlock()
	now := resourceGuardPressureNow()
	if !resourceGuardPressureAt.IsZero() && now.Sub(resourceGuardPressureAt) < resourceGuardPressureTTL {
		return resourceGuardPressureVal
	}
	resourceGuardPressureVal = resourceGuardPressureRead()
	resourceGuardPressureAt = resourceGuardPressureNow()
	return resourceGuardPressureVal
}

func resourceGuardHealthMap() map[string]any {
	cfg, _ := resourceguard.Load()
	p := resourceGuardHealthPressure()
	v := resourceguard.Decide(p, cfg)

	mechanism := "armed"
	if !cfg.Enabled {
		mechanism = "disabled"
	}

	return map[string]any{
		"enabled":   cfg.Enabled,
		"hot":       v.Action == "queue",
		"mechanism": mechanism,
		"degraded":  p.Degraded,
	}
}
