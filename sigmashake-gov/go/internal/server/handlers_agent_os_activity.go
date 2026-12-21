package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var agentOSMintToken = config.MintAgentOSToken

var agentOSDaemonBase = func() string { return "http://127.0.0.1:7930" }

const (
	agentOSActivityTimeout = 3 * time.Second
	agentOSActivityMaxBody = 600 * 1024
)

const agentOSActivityPath = "/api/json/agent-os/activity"

func (r *Router) registerAgentOSActivity() {
	r.mux.HandleFunc("GET "+agentOSActivityPath, r.handleAgentOSActivity)
}

func (r *Router) handleAgentOSActivity(w http.ResponseWriter, req *http.Request) {
	token, ok := agentOSMintOrReject(w)
	if !ok {
		return
	}
	data, latencyMs, ok := agentOSFetchActivity(w, req, token)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "latencyMs": latencyMs, "data": data,
	})
}

func agentOSMintOrReject(w http.ResponseWriter) (string, bool) {
	minted, err := agentOSMintToken(time.Now())
	if err == nil && minted != nil {
		return minted.Token, true
	}
	var storage *config.AgentOSWriteError
	if errors.As(err, &storage) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "code": "agent_os_token_unavailable",
		})
		return "", false
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
		"ok": false, "code": "agent_os_unavailable",
	})
	return "", false
}

func agentOSFetchActivity(w http.ResponseWriter, req *http.Request, token string) (json.RawMessage, int64, bool) {
	ctx, cancel := context.WithTimeout(req.Context(), agentOSActivityTimeout)
	defer cancel()
	daemonReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		agentOSDaemonBase()+"/v1/operation", bytes.NewReader([]byte(`{"operation":"activity"}`)))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "code": "internal"})
		return nil, 0, false
	}
	daemonReq.Header.Set("Content-Type", "application/json")
	daemonReq.Header.Set("Authorization", "Bearer "+token)

	started := time.Now()
	resp, err := http.DefaultClient.Do(daemonReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok": false, "code": "agent_os_unreachable",
		})
		return nil, 0, false
	}
	defer resp.Body.Close()
	latencyMs := time.Since(started).Milliseconds()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, agentOSActivityMaxBody))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok": false, "code": "agent_os_unreachable",
		})
		return nil, 0, false
	}
	var reply struct {
		OK   bool            `json:"ok"`
		Code string          `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &reply) != nil || resp.StatusCode != http.StatusOK || !reply.OK || len(reply.Data) == 0 {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok": false, "code": "agent_os_refused", "daemonCode": safeAgentOSCode(reply.Code),
			"latencyMs": latencyMs,
		})
		return nil, 0, false
	}
	return reply.Data, latencyMs, true
}

func safeAgentOSCode(code string) string {
	if len(code) < 3 || len(code) > 64 || code[:2] != "E_" {
		return "unknown"
	}
	for _, c := range code[2:] {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return "unknown"
		}
	}
	return code
}
