package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

func distillLLMModel() string {
	if m := strings.TrimSpace(os.Getenv("SSG_DISTILL_MODEL")); m != "" {
		return m
	}
	return "claude-haiku-4-5-20251001"
}

var distillLLMAnthropicURL = "https://api.anthropic.com/v1/messages"

func distillLLMSuggestOperands(apiKey string, directives []string) (map[string]string, error) {
	prompt := distillLLMPrompt(directives)

	reqBody := map[string]any{
		"model":      distillLLMModel(),
		"max_tokens": 1024,
		"messages": []map[string]any{
			{"role": "user", "content": prompt},
		},
	}
	buf, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", distillLLMAnthropicURL, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic API returned %s", resp.Status)
	}

	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode anthropic response: %w", err)
	}
	var text strings.Builder
	for _, c := range parsed.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return distillParseLLMJSON(text.String()), nil
}

func distillLLMPrompt(directives []string) string {
	var b strings.Builder
	b.WriteString("You convert standing AI-agent behavioral directives into a single concrete operand each, ")
	b.WriteString("so a deterministic rule engine can gate on it. For each directive below, return the ONE ")
	b.WriteString("concrete token to match — a command substring (e.g. a CLI name), a file path/glob, or a ")
	b.WriteString("keyword. If a directive is a vague preference with no concrete enforceable token, return an ")
	b.WriteString("empty string for it. Respond with ONLY a JSON object mapping each exact directive string to ")
	b.WriteString("its operand. No prose.\n\nDirectives:\n")
	for _, d := range directives {
		b.WriteString("- ")
		b.WriteString(secretmask.Mask(d))
		b.WriteString("\n")
	}
	return b.String()
}

func distillParseLLMJSON(text string) map[string]string {
	out := map[string]string{}
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return out
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return out
	}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if s != "" {
				out[k] = s
			}
		}
	}
	return out
}

func distillPrintJSON(res distillResult) error {
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return fmt.Errorf("distill: %w", err)
	}
	fmt.Println(string(b))
	return nil
}
