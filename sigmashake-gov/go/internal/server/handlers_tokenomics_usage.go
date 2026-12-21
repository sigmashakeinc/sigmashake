package server

import (
	"net/http"
	"strconv"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/tokenomics/usage"
)

const maxTargetBody = 4096

const usageDefaultDays = 7

var (
	usageSvcMu sync.Mutex
	usageSvcBy = map[*Router]*usage.Service{}
)

func (r *Router) usageService() *usage.Service {
	usageSvcMu.Lock()
	defer usageSvcMu.Unlock()
	svc, ok := usageSvcBy[r]
	if !ok {
		svc = usage.NewService(usage.DefaultOptions(config.Home(), config.Path("tokenomics")))
		usageSvcBy[r] = svc
	}
	return svc
}

func (r *Router) registerTokenomicsUsage() {
	r.mux.HandleFunc("GET /api/json/tokenomics/usage", r.handleTokenomicsUsage)
	r.mux.HandleFunc("GET /api/json/tokenomics/target", r.handleTokenomicsTargetGet)
	r.mux.HandleFunc("PUT /api/json/tokenomics/target", r.handleTokenomicsTargetPut)
}

func (r *Router) handleTokenomicsUsage(w http.ResponseWriter, req *http.Request) {
	days := usageDefaultDays
	if v := req.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > usage.MaxDays {
			writeError(w, http.StatusBadRequest, "days must be an integer from 1 to 90")
			return
		}
		days = n
	}
	svc := r.usageService()
	svc.Trigger()
	writeJSON(w, http.StatusOK, svc.Report(days))
}

func (r *Router) handleTokenomicsTargetGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.usageService().Target())
}

func (r *Router) handleTokenomicsTargetPut(w http.ResponseWriter, req *http.Request) {
	t, err := usage.ParseTarget(http.MaxBytesReader(w, req.Body, maxTargetBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := r.usageService().SetTarget(t); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save target: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}
