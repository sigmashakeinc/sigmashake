package jevassist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

var systemOneURL = "https://api.typesafe.ai/v1/systemone"

func SetSystemOneURLForTest(u string) func() {
	orig := systemOneURL
	systemOneURL = u
	return func() { systemOneURL = orig }
}

const maxInputBytes = 8192

type systemOneState struct {
	Tool         string `json:"tool"`
	Input        any    `json:"input"`
	MatchedRules []any  `json:"matched_rules"`
}

type systemOneRequest struct {
	State     systemOneState      `json:"state"`
	Model     string              `json:"model"`
	Questions map[string]Question `json:"questions"`
}

type noulAnswer struct {
	Type string   `json:"type"`
	Noul *float64 `json:"noul"`
}

type systemOneResponse struct {
	Model   string                `json:"model,omitempty"`
	Answers map[string]noulAnswer `json:"answers,omitempty"`
}

func prepareInput(input any) any {
	if input == nil {
		return "{}"
	}
	var raw []byte
	switch v := input.(type) {
	case json.RawMessage:
		raw = []byte(v)
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "{}"
		}
		raw = b
	}

	if len(raw) == 0 {
		return "{}"
	}

	if len(raw) <= maxInputBytes {
		var obj any
		if err := json.Unmarshal(raw, &obj); err == nil {
			return obj
		}
		return string(raw)
	}

	return string(raw[:maxInputBytes]) + "... [truncated]"
}

func querySystemOne(ctx context.Context, apiKey, tool string, input any, timeout time.Duration) (map[string]float64, error) {
	reqPayload := systemOneRequest{
		State: systemOneState{
			Tool:         tool,
			Input:        prepareInput(input),
			MatchedRules: []any{},
		},
		Model:     "jev-latest",
		Questions: BatteryQuestions(),
	}

	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, fmt.Errorf("marshal systemone request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, systemOneURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create systemone request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("systemone request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
		return nil, fmt.Errorf("systemone API returned HTTP %d", resp.StatusCode)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read systemone response: %w", err)
	}

	return parseSystemOneResponse(respBytes)
}

func parseSystemOneResponse(data []byte) (map[string]float64, error) {
	var resp systemOneResponse
	if err := json.Unmarshal(data, &resp); err == nil && len(resp.Answers) > 0 {
		return noulScores(resp.Answers), nil
	}

	var rootAnswers map[string]noulAnswer
	if err := json.Unmarshal(data, &rootAnswers); err == nil && len(rootAnswers) > 0 {
		if out := noulScores(rootAnswers); len(out) > 0 {
			return out, nil
		}
	}

	return nil, errors.New("systemone response contained no valid noul answers")
}

func noulScores(answers map[string]noulAnswer) map[string]float64 {
	out := make(map[string]float64, len(answers))
	for k, v := range answers {
		if v.Noul != nil {
			out[k] = *v.Noul
		}
	}
	return out
}
