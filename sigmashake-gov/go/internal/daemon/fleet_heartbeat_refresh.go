package daemon

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const (
	fleetHBRefreshPath     = "/api/v1/agents/token/refresh"
	fleetHBRefreshLogEvery = time.Hour
)

var fleetHBNow = time.Now

func fleetHBJWTExpired(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return false
	}
	var claims struct {
		Exp *float64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp == nil {
		return false
	}
	return int64(*claims.Exp) <= fleetHBNow().Unix()
}

func fleetHBRefresh(st *fleetHBState, jwt, agentID, orgID string) (fresh string, ok bool) {
	endpoint, err := fleetHBURL(fleetHBRefreshPath)
	if err != nil {
		st.failures++
		fleetHBLogf("warn: %v. No token refresh sent", err)
		return "", false
	}
	status, respBody, err := fleetHBPostCtx(st.context(), endpoint, jwt, []byte("{}"))
	if err != nil {
		st.failures++
		fleetHBLogf("warn: token refresh transport error (next tick retries): %v", err)
		return "", false
	}
	if status == http.StatusUnauthorized {
		fleetHBRefreshDenied(st)
		return "", false
	}
	var reply struct {
		AgentJWT string `json:"agent_jwt"`
	}
	if status != http.StatusOK || json.Unmarshal(respBody, &reply) != nil || reply.AgentJWT == "" {
		st.failures++
		fleetHBLogf("warn: token refresh answered HTTP %d without a usable JWT (next tick retries)", status)
		return "", false
	}
	if stored, _ := fleetHBStoreJWT(st, jwt, agentID, orgID, reply.AgentJWT, nil); !stored {
		st.failures++
		return "", false
	}
	st.failures = 0
	st.unauthLogged = false
	st.refreshLogAt = time.Time{}
	fleetHBLogf("info: the agent JWT had expired. Refreshed it")
	return reply.AgentJWT, true
}

func fleetHBRefreshDenied(st *fleetHBState) {
	st.failures++
	now := fleetHBNow()
	if !st.refreshLogAt.IsZero() && now.Sub(st.refreshLogAt) < fleetHBRefreshLogEvery {
		return
	}
	st.refreshLogAt = now
	fleetHBLogf("warn: the fleet server refused to refresh the expired agent JWT (refresh_denied). " +
		"Next step: run `ssg fleet enroll` with a new code. If it says already enrolled, " +
		"run `ssg fleet unenroll --local-only` first")
}
