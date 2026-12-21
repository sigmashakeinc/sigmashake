package server

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/anomalies"
)

func (r *Router) startAnomalySampler() {
	s := anomalies.NewSampler(anomalies.ConfigFromEnv(os.Getenv))
	s.Start(context.Background())
	r.anomalySampler = s
}

func (r *Router) startAnomalySamplerOutsideTests() {
	if testing.Testing() {
		return
	}
	r.startAnomalySampler()
}

func (r *Router) stopAnomalySampler() {
	if r != nil && r.anomalySampler != nil {
		r.anomalySampler.Stop()
	}
}

func (r *Router) handleAnomalies(w http.ResponseWriter, req *http.Request) {
	win, ok := anomalies.ParseWindow(req.URL.Query().Get("window"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid window: use 24h or 7d"})
		return
	}
	var q anomalies.Querier
	if rd := r.auditReadDB(req.Context()); rd != nil {
		q = rd
	}
	ctx := req.Context()
	resp := auditSnapDo(&r.auditSnap, "anomalies:"+win.Name, true, func() (anomalies.Response, bool) {
		out := anomalies.Build(ctx, q, r.anomalySampler, time.Now(), win)
		return out, ctx.Err() == nil
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}
