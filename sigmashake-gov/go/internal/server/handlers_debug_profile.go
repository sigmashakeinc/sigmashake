package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/perfprof"
)

const perfCaptureEvent = "perf-capture"

const perfBodyMax = 4 << 10

type perfState struct {
	once sync.Once
	mgr  atomic.Pointer[perfprof.Manager]
}

func (r *Router) perfManager() *perfprof.Manager {
	r.perf.once.Do(func() {
		store := &perfprof.Store{
			Dir: func() string { return config.Path("profiles") },
			FreeBytes: func(dir string) (uint64, error) {
				v, err := pulseStatVolume(dir)
				return v.Avail, err
			},
		}
		m := perfprof.NewManager(store)
		m.Notify = func(id string, untilMs int64) {
			if r.hub != nil {
				r.hub.Broadcast(perfCaptureEvent, map[string]any{"id": id, "until_ms": untilMs})
			}
		}
		m.Expected = func() int {
			if r.hub == nil {
				return 0
			}
			return r.hub.ClientCount()
		}
		r.perf.mgr.Store(m)
	})
	return r.perf.mgr.Load()
}

func (p *perfState) close() {
	p.mgr.Load().Close()
}

func (p *perfState) cancelActive() {
	p.mgr.Load().CancelActive()
}

func (r *Router) perfObserve(req *http.Request, start time.Time, status int, bytes int64) {
	route := req.Pattern
	if route == "" {
		route = "(no route)"
	}
	if status == 0 {
		status = http.StatusOK
	}
	r.perfManager().RecordCaller(route, req.UserAgent(), start, time.Since(start), status, bytes)
}

func (r *Router) serveUncaptured(w http.ResponseWriter, req *http.Request) {
	if isSSEPath(req.URL.Path) {
		r.mux.ServeHTTP(w, req)
		return
	}
	cw := &perfCountWriter{ResponseWriter: w}
	start := time.Now()
	r.mux.ServeHTTP(cw, req)
	r.perfObserve(req, start, cw.status, cw.bytes)
}

func (r *Router) serveCaptured(cap *responseCapture, req *http.Request) {
	start := time.Now()
	r.mux.ServeHTTP(cap, req)
	if !cap.hijacked {
		r.perfObserve(req, start, cap.code, int64(len(cap.body)))
	}
}

type perfCountWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *perfCountWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *perfCountWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *perfCountWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *perfCountWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (r *Router) registerDebugProfile() {
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return perfLoopbackOnly(h)
	}
	r.mux.HandleFunc("POST /api/debug/profile", guard(r.handleDebugProfileRun))
	r.mux.HandleFunc("POST /api/debug/profile/{id}/client", guard(r.handleDebugProfileClient))
	r.mux.HandleFunc("GET /api/debug/profile", guard(r.handleDebugProfileList))
	r.mux.HandleFunc("GET /api/debug/profile/{id}/trace.json", guard(r.handleDebugProfileTrace))
	r.mux.HandleFunc("GET /api/debug/perf/routes", guard(r.handleDebugPerfRoutes))
}

func perfLoopbackOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if !isLoopbackPeer(req.RemoteAddr) {
			writeError(w, http.StatusForbidden, "403 — the profiler answers local peers only")
			return
		}
		h(w, req)
	}
}

type profileRunBody struct {
	Seconds *int `json:"seconds"`
	Top     *int `json:"top"`
}

func readProfileRunBody(w http.ResponseWriter, req *http.Request) (profileRunBody, bool) {
	var body profileRunBody
	req.Body = http.MaxBytesReader(w, req.Body, perfBodyMax)
	err := json.NewDecoder(req.Body).Decode(&body)
	if err == nil || errors.Is(err, io.EOF) {
		return body, true
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
		return body, false
	}
	writeError(w, http.StatusBadRequest, "body must be JSON like {\"seconds\":10,\"top\":10}")
	return body, false
}

func parseProfileRun(w http.ResponseWriter, req *http.Request) (seconds, top int, ok bool) {
	body, ok := readProfileRunBody(w, req)
	if !ok {
		return 0, 0, false
	}
	seconds, top = perfprof.DefaultSeconds, perfprof.DefaultTop
	if body.Seconds != nil {
		seconds = *body.Seconds
	}
	if body.Top != nil {
		top = *body.Top
	}
	if seconds < perfprof.MinSeconds || seconds > perfprof.MaxSeconds {
		writeError(w, http.StatusBadRequest, "seconds must be 1..30")
		return 0, 0, false
	}
	if top < perfprof.MinTop || top > perfprof.MaxTop {
		writeError(w, http.StatusBadRequest, "top must be 1..50")
		return 0, 0, false
	}
	return seconds, top, true
}

func writeProfileJSON(w http.ResponseWriter, code int, v any) {
	b, err := perfprof.MarshalPlain(v)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(b)
}

func writeProfileRunResult(w http.ResponseWriter, sum *perfprof.Summary, err error) {
	switch {
	case err == nil:
		writeProfileJSON(w, http.StatusOK, sum)
	case errors.Is(err, perfprof.ErrBusy):
		writeError(w, http.StatusConflict, "a capture is already running")
	case errors.Is(err, perfprof.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, perfprof.ErrDiskLow):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, perfprof.ErrCanceled):
		writeError(w, http.StatusServiceUnavailable, "capture canceled")
	default:
		writeError(w, http.StatusInternalServerError, "capture failed: "+err.Error())
	}
}

func (r *Router) handleDebugProfileRun(w http.ResponseWriter, req *http.Request) {
	seconds, top, ok := parseProfileRun(w, req)
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})

	sum, err := r.perfManager().Run(req.Context(), seconds, top)
	writeProfileRunResult(w, sum, err)
}

func (r *Router) handleDebugProfileClient(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if !perfprof.ValidID(id) {
		writeError(w, http.StatusNotFound, "unknown capture")
		return
	}
	req.Body = http.MaxBytesReader(w, req.Body, perfprof.MaxClientBody)
	var ct perfprof.ClientTracks
	if err := json.NewDecoder(req.Body).Decode(&ct); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "body is over 1 MiB")
			return
		}
		writeError(w, http.StatusBadRequest, "body is not valid JSON")
		return
	}
	switch err := r.perfManager().AddClient(id, ct); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, perfprof.ErrUnknown):
		writeError(w, http.StatusNotFound, "unknown capture")
	case errors.Is(err, perfprof.ErrClosed):
		writeError(w, http.StatusConflict, "capture is closed")
	case errors.Is(err, perfprof.ErrTooMany):
		writeError(w, http.StatusTooManyRequests, "too many client posts for this capture")
	case errors.Is(err, perfprof.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func (r *Router) handleDebugProfileList(w http.ResponseWriter, _ *http.Request) {
	writeProfileJSON(w, http.StatusOK, map[string]any{
		"captures": r.perfManager().Store.List(perfprof.KeepCaptures),
	})
}

func (r *Router) handleDebugProfileTrace(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if !perfprof.ValidID(id) {
		writeError(w, http.StatusNotFound, "unknown capture")
		return
	}
	data, err := os.ReadFile(r.perfManager().Store.TracePath(id))
	if err != nil {
		writeError(w, http.StatusNotFound, "unknown capture")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (r *Router) handleDebugPerfRoutes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.perfManager().Counters.Report())
}
