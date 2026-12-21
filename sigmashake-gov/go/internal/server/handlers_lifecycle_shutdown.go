package server

import (
	"encoding/json"
	"fmt"
	"net/http"
)

const shutdownExitCode = 0

var shutdownLogLine = func(line string) { fmt.Println(line) }

const shutdownLogFieldMax = 120

func shutdownCapField(s string) string {
	if len(s) > shutdownLogFieldMax {
		return s[:shutdownLogFieldMax]
	}
	return s
}

func shutdownAPILine(req *http.Request, operationID string) string {
	ua := shutdownCapField(req.UserAgent())
	operationID = shutdownCapField(operationID)
	return fmt.Sprintf("Shutting down ssg dashboard... reason=api route=%s %s operation_id=%q caller=%s user_agent=%q exit=%d",
		req.Method, "/api/internal/shutdown", operationID, req.RemoteAddr, ua, shutdownExitCode)
}

func (r *Router) registerLifecycleShutdown() {
	r.mux.HandleFunc("POST /api/internal/shutdown", r.handleInternalShutdown)
	r.mux.HandleFunc("POST /api/internal/reexec", r.handleInternalReexec)
}

type shutdownRequest struct {
	OperationID string `json:"operation_id"`
}

type reexecRequest struct {
	OperationID    string `json:"operation_id"`
	BinaryPath     string `json:"binary_path"`
	AllowDowngrade bool   `json:"allow_downgrade"`
}

func (r *Router) handleInternalShutdown(w http.ResponseWriter, req *http.Request) {
	if !isLoopbackRemote(req.RemoteAddr) {
		http.Error(w, "loopback only", http.StatusForbidden)
		return
	}

	var body shutdownRequest
	if req.Body != nil {
		_ = json.NewDecoder(req.Body).Decode(&body)
	}
	if body.OperationID == "" {
		http.Error(w, `{"ok":false,"error":"operation_id required"}`, http.StatusBadRequest)
		return
	}

	r.shutdownMu.Lock()
	switch {
	case r.shutdownClaimed && r.shutdownOperationID != body.OperationID:
		r.shutdownMu.Unlock()
		http.Error(w, `{"ok":false,"error":"shutdown already claimed by a different operation"}`, http.StatusConflict)
		return
	case r.shutdownClaimed:
	default:
		r.shutdownClaimed = true
		r.shutdownOperationID = body.OperationID
	}
	r.shutdownMu.Unlock()

	shutdownLogLine(shutdownAPILine(req, body.OperationID))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"ok":true,"accepted":true}`))

	if r.shutdownFn != nil {
		r.shutdownFn()
	}
}

func (r *Router) handleInternalReexec(w http.ResponseWriter, req *http.Request) {
	if !isLoopbackRemote(req.RemoteAddr) {
		http.Error(w, "loopback only", http.StatusForbidden)
		return
	}

	if !reexecSupported {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"ok":    false,
			"error": "reexec_unsupported",
			"hint":  "live reexec is not available on this platform; stop and respawn serve",
		})
		return
	}

	var body reexecRequest
	if req.Body != nil {
		_ = json.NewDecoder(req.Body).Decode(&body)
	}
	if body.OperationID == "" {
		http.Error(w, `{"ok":false,"error":"operation_id required"}`, http.StatusBadRequest)
		return
	}

	if !r.reexecDowngradeAllowed(w, body) {
		return
	}

	startExec, conflict := r.claimReexec(body.OperationID)
	if conflict {
		http.Error(w, `{"ok":false,"error":"reexec already claimed by a different operation"}`, http.StatusConflict)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"ok":true,"accepted":true}`))

	if startExec && r.reexecFn != nil {
		r.reexecFn(body.BinaryPath)
	}
}

func (r *Router) claimReexec(operationID string) (startExec, conflict bool) {
	r.reexecMu.Lock()
	defer r.reexecMu.Unlock()
	if r.reexecClaimed {
		return false, r.reexecOperationID != operationID
	}
	r.reexecClaimed = true
	r.reexecOperationID = operationID
	return true, false
}

var reexecSupported = reexecSupportedOnPlatform

func (r *Router) releaseReexecClaim() {
	r.reexecMu.Lock()
	r.reexecClaimed = false
	r.reexecOperationID = ""
	r.reexecMu.Unlock()
}
