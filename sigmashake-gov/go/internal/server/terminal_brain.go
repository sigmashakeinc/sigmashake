package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sync"
	"time"
)

const (
	brainTopMax  = 5
	brainBodyMax = 4 << 10
	brainReadMax = 1 << 20

	brainObjectiveReqMax = 8 << 10
	brainObjectiveResMax = 16 << 10
)

var brainTimeout = 2 * time.Second

func (r *Router) registerTerminalBrain() {
	r.mux.HandleFunc("GET /api/terminal/brain/status", r.handleTerminalBrainStatus)
	r.mux.HandleFunc("GET /api/terminal/brain/objective", r.handleTerminalBrainObjectiveGet)
	r.mux.HandleFunc("PUT /api/terminal/brain/objective", r.handleTerminalBrainObjectivePut)
	r.mux.HandleFunc("POST /api/terminal/brain/{action}", r.handleTerminalBrainControl)
}

type terminalBrainTop struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	Score float64 `json:"score"`
}

type terminalBrainStatus struct {
	//goperf:ignore GP001 the JSON response keys are written in field order
	Reachable    bool               `json:"reachable"`
	Status       string             `json:"status"`
	Paused       *bool              `json:"paused"`
	ObjectiveSet bool               `json:"objectiveSet"`
	LastTickAt   *string            `json:"lastTickAt"`
	Top          []terminalBrainTop `json:"top"`
	FetchedAt    string             `json:"fetchedAt"`
	Error        string             `json:"error,omitempty"`
}

var errBrainAnswer = errors.New("brain_bad_response")

func brainCall(ctx context.Context, method, path, token string, max int64) (int, []byte, error) {
	return brainCallBody(ctx, method, path, token, nil, max)
}

func brainCallBody(ctx context.Context, method, path, token string, reqBody []byte, max int64) (int, []byte, error) {
	target := decisionsLoopbackURL(decisionsEnv("BRAIN_URL", decisionsBrainDefault), path)
	if target == "" {
		return 0, nil, errors.New("brain_unreachable")
	}
	ctx, cancel := context.WithTimeout(ctx, brainTimeout)
	defer cancel()
	var rdr io.Reader
	if reqBody != nil {
		rdr = bytes.NewReader(reqBody)
	}
	rq, err := http.NewRequestWithContext(ctx, method, target, rdr)
	if err != nil {
		return 0, nil, err
	}
	if reqBody != nil {
		rq.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		rq.Header.Set("X-SigmaShake-Token", token)
	}
	rs, err := decisionsHTTPClient.Do(rq)
	if err != nil {
		return 0, nil, err
	}
	defer rs.Body.Close()
	body, err := io.ReadAll(io.LimitReader(rs.Body, max+1))
	if err != nil {
		return 0, nil, err
	}
	return rs.StatusCode, body, nil
}

func brainHealthStatus(s string) string {
	switch s {
	case "ok", "starting":
		return "ok"
	case "stale":
		return "stale"
	}
	return "degraded"
}

func brainMillis(ms *float64) *string {
	if ms == nil {
		return nil
	}
	s := time.UnixMilli(int64(*ms)).UTC().Format(time.RFC3339)
	return &s
}

func (r *Router) handleTerminalBrainStatus(w http.ResponseWriter, req *http.Request) {
	out := terminalBrainStatus{
		Status:    "offline",
		Top:       []terminalBrainTop{},
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
	}
	var health struct {
		Status     string   `json:"status"`
		LastTickAt *float64 `json:"lastTickAt"`
	}
	var state struct {
		Paused       json.RawMessage `json:"paused"`
		ObjectiveSet bool            `json:"objectiveSet"`
		LastTickAt   *float64        `json:"lastTickAt"`
		Candidates   []struct {
			Key   string  `json:"key"`
			Title string  `json:"title"`
			Score float64 `json:"score"`
		} `json:"candidates"`
	}
	ctx, cancel := context.WithTimeout(req.Context(), brainTimeout)
	defer cancel()
	var hErr, sErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		hErr = brainGetJSON(ctx, "/healthz", &health)
	}()
	go func() {
		defer wg.Done()
		sErr = brainGetJSON(ctx, "/api/state", &state)
	}()
	wg.Wait()
	if hErr != nil && sErr != nil {
		out.Error = "brain_unreachable"
		if errors.Is(hErr, errBrainAnswer) || errors.Is(sErr, errBrainAnswer) {
			out.Error = errBrainAnswer.Error()
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Reachable = true
	out.Status = "degraded"
	if hErr == nil {
		out.Status = brainHealthStatus(health.Status)
		out.LastTickAt = brainMillis(health.LastTickAt)
	}
	if sErr == nil {
		if out.LastTickAt == nil {
			out.LastTickAt = brainMillis(state.LastTickAt)
		}
		out.Paused = brainPaused(state.Paused)
		out.ObjectiveSet = state.ObjectiveSet
		for _, c := range state.Candidates {
			if len(out.Top) == brainTopMax {
				break
			}
			out.Top = append(out.Top, terminalBrainTop{ID: c.Key, Title: c.Title, Score: c.Score})
		}
	} else {
		out.Error = brainStateErrorCode(sErr)
	}
	writeJSON(w, http.StatusOK, out)
}

func brainStateErrorCode(err error) string {
	if errors.Is(err, errBrainAnswer) {
		return errBrainAnswer.Error()
	}
	return "brain_unreachable"
}

func brainGetJSON(ctx context.Context, path string, out any) error {
	code, body, err := brainCall(ctx, http.MethodGet, path, "", brainReadMax)
	if err != nil {
		return err
	}
	if (path != "/healthz" && code != http.StatusOK) || len(body) > brainReadMax {
		return errBrainAnswer
	}
	if json.Unmarshal(body, out) != nil {
		return errBrainAnswer
	}
	return nil
}

func brainPaused(raw json.RawMessage) *bool {
	var obj struct {
		Paused *bool `json:"paused"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Paused != nil {
		return obj.Paused
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		b := true
		return &b
	case "false":
		b := false
		return &b
	}
	return nil
}

func (r *Router) handleTerminalBrainControl(w http.ResponseWriter, req *http.Request) {
	action := req.PathValue("action")
	switch action {
	case "pause", "resume", "tick":
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "unknown_action"})
		return
	}
	ownerTok := r.ownerToken()
	code, body, err := brainCall(req.Context(), http.MethodPost, "/api/"+action, ownerTok, brainBodyMax)
	if err != nil {
		log.Printf("[terminal/brain] %s: brain unreachable", action)
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "brain_unreachable"})
		return
	}
	log.Printf("[terminal/brain] %s: brain status %d", action, code)
	out := map[string]any{"ok": code >= 200 && code < 300, "action": action, "status": code}
	if len(body) <= brainBodyMax && json.Valid(body) && (ownerTok == "" || !bytes.Contains(body, []byte(ownerTok))) {
		out["body"] = json.RawMessage(body)
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *Router) brainObjectiveRelay(w http.ResponseWriter, req *http.Request, method string, reqBody []byte) {
	ownerTok := r.ownerToken()
	code, body, err := brainCallBody(req.Context(), method, "/api/objective", ownerTok, reqBody, brainObjectiveResMax)
	if err != nil {
		log.Printf("[terminal/brain] objective %s: brain unreachable", method)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "brain_unreachable"})
		return
	}
	log.Printf("[terminal/brain] objective %s: brain status %d", method, code)
	switch code {
	case http.StatusOK, http.StatusBadRequest, http.StatusRequestEntityTooLarge:
	default:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": errBrainAnswer.Error()})
		return
	}
	if len(body) > brainObjectiveResMax || !json.Valid(body) || (ownerTok != "" && bytes.Contains(body, []byte(ownerTok))) {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": errBrainAnswer.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func (r *Router) handleTerminalBrainObjectiveGet(w http.ResponseWriter, req *http.Request) {
	r.brainObjectiveRelay(w, req, http.MethodGet, nil)
}

func (r *Router) handleTerminalBrainObjectivePut(w http.ResponseWriter, req *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, req.Body, brainObjectiveReqMax))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "body_too_large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_body"})
		return
	}
	var in struct {
		Objective *string `json:"objective"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Objective == nil || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "objective must be a JSON object with a string objective"})
		return
	}
	fwd, err := json.Marshal(map[string]string{"objective": *in.Objective})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_body"})
		return
	}
	r.brainObjectiveRelay(w, req, http.MethodPut, fwd)
}
