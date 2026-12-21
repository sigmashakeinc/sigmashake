package askwait

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const tokenHeader = "X-SigmaShake-Token"

func readDashboardToken() string {
	rec, err := config.ReadDashboardTokenFileOnly()
	if err != nil {
		return ""
	}
	return rec.Token
}

func setDashboardToken(req *http.Request) {
	if req == nil {
		return
	}
	if key := config.ReadHookKey(); key != "" {
		req.Header.Set(config.HookKeyHeader, key)
		return
	}
	if tok := readDashboardToken(); tok != "" {
		req.Header.Set(tokenHeader, tok)
	}
}

const (
	DefaultURL      = "http://127.0.0.1:5599"
	HealthTimeoutMs = 1000
	URLEnv          = "SSG_DASHBOARD_URL"
	TimeoutEnv      = "SSG_ASK_DASHBOARD_TIMEOUT_MS"
)

func Resolve() (dashboard string, ok bool) {
	if v := os.Getenv(URLEnv); v != "" {
		return v, true
	}
	if config.RunningFromTestBinary() {
		return "", false
	}
	return DefaultURL, true
}

func Healthy(dashboard string) bool {
	healthy, _ := probe(dashboard)
	return healthy
}

const maxHealthBody = 64 << 10

func Probe(dashboard string) (healthy, approverLive bool) { return probe(dashboard) }

func probe(dashboard string) (healthy, approverLive bool) {
	client := &http.Client{Timeout: HealthTimeoutMs * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, dashboard+"/api/health", nil)
	if err != nil {
		return false, false
	}
	setDashboardToken(req)
	res, err := client.Do(req)
	if err != nil {
		return false, false
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return false, false
	}
	var body struct {
		AskApproverLive *bool `json:"askApproverLive"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, maxHealthBody)).Decode(&body) != nil ||
		body.AskApproverLive == nil {
		return true, true
	}
	return true, *body.AskApproverLive
}

func Wait(tool string, input any, ruleID, ruleMessage string, timeoutMs int) (string, bool) {
	return WaitWithSession(tool, input, ruleID, ruleMessage, "", timeoutMs)
}

func WaitWithSession(tool string, input any, ruleID, ruleMessage, sessionID string, timeoutMs int) (string, bool) {
	dashboard, ok := Resolve()
	if !ok {
		return "", false
	}
	if healthy, approverLive := probe(dashboard); !healthy || !approverLive {
		return "", false
	}
	id, ok := submitPending(dashboard, tool, input, ruleID, ruleMessage, sessionID)
	if !ok {
		return "", false
	}
	return fetchDecision(dashboard, id, timeoutMs)
}

func submitPending(dashboard, tool string, input any, ruleID, ruleMessage, sessionID string) (string, bool) {
	payload := map[string]any{
		"toolCall":    map[string]any{"tool": tool, "input": input},
		"ruleId":      ruleID,
		"ruleMessage": ruleMessage,
	}
	if sid := strings.TrimSpace(sessionID); sid != "" {
		payload["sessionId"] = sid
	}
	postBody, err := json.Marshal(payload)
	if err != nil {
		return "", false
	}
	client := &http.Client{Timeout: HealthTimeoutMs * time.Millisecond * 5}
	postReq, err := http.NewRequest(http.MethodPost, dashboard+"/api/pending", bytes.NewReader(postBody))
	if err != nil {
		return "", false
	}
	postReq.Header.Set("Content-Type", "application/json")
	setDashboardToken(postReq)
	postRes, err := client.Do(postReq)
	if err != nil {
		return "", false
	}
	var pending struct {
		ID string `json:"id"`
	}
	decErr := json.NewDecoder(postRes.Body).Decode(&pending)
	postRes.Body.Close()
	if postRes.StatusCode < 200 || postRes.StatusCode >= 300 || decErr != nil || pending.ID == "" {
		return "", false
	}
	return pending.ID, true
}

const reconnectPause = 200 * time.Millisecond

var reconnectBudget = 5 * time.Second

func fetchDecision(dashboard, id string, timeoutMs int) (string, bool) {
	if timeoutMs <= 0 {
		timeoutMs = 1
	}
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	remainingMs := timeoutMs
	firstBreak := time.Time{}
	for {
		decision, ok, retry := fetchDecisionOnce(dashboard, id, remainingMs)
		if ok || !retry {
			return decision, ok
		}
		if firstBreak.IsZero() {
			firstBreak = time.Now()
		} else if time.Since(firstBreak) > reconnectBudget {
			return "", false
		}
		time.Sleep(reconnectPause)
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return "", false
		}
		remainingMs = int(remaining / time.Millisecond)
		if remainingMs <= 0 {
			remainingMs = 1
		}
	}
}

func fetchDecisionOnce(dashboard, id string, timeoutMs int) (decision string, ok, retry bool) {
	clientTimeout := time.Duration(timeoutMs+5000) * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), clientTimeout)
	defer cancel()
	url := fmt.Sprintf("%s/api/pending/%s/wait?timeout=%d", dashboard, id, timeoutMs)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", false, false
	}
	setDashboardToken(httpReq)
	res, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return "", false, !errors.Is(err, context.DeadlineExceeded)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", false, false
	}
	var body struct {
		Status   string `json:"status"`
		Decision string `json:"decision"`
	}
	if json.NewDecoder(res.Body).Decode(&body) != nil {
		return "", false, false
	}
	if body.Status == "decided" && (body.Decision == "allow" || body.Decision == "block") {
		return body.Decision, true, false
	}
	return "", false, false
}

func TimeoutMs(def, ceilingMs int) int {
	ms := def
	if v := os.Getenv(TimeoutEnv); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			ms = n
		}
	}
	if ms <= 0 {
		ms = def
	}
	if ms > ceilingMs {
		ms = ceilingMs
	}
	return ms
}
