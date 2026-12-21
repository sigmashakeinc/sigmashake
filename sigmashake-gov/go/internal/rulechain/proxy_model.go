package rulechain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/govguard"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

const (
	proxyModelAuthHeader     = "Authorization"
	proxyModelMaxPromptBytes = 4 << 10
	proxyModelMaxRespBytes   = 32 << 10
	proxyModelTimeout        = 30 * time.Second
)

var errProxyModelRedirect = errors.New("rulechain: proxy model does not follow redirects")

var ErrProxyModelNotConfigured = errors.New("rulechain: proxy model not configured: set SSG_BUILD_API_URL to a generation service URL")

var ErrProxyModelURLRejected = errors.New("rulechain: SSG_BUILD_API_URL is set but not usable: use an https URL with no credentials, or an http URL on a loopback host")

type Credential func() (string, error)

type ProxyModel struct {
	Endpoint   string
	Credential Credential
	HTTPClient *http.Client
}

func NewProxyModel(credential Credential) *ProxyModel {
	return &ProxyModel{Credential: credential}
}

func (p *ProxyModel) endpoint() string {
	if p.Endpoint != "" {
		return p.Endpoint
	}
	base := govguard.BuildAPIBase()
	if base == "" {
		return ""
	}
	return base + "/daemon/generate"
}

func (p *ProxyModel) client() *http.Client {
	if p.HTTPClient != nil {
		return p.HTTPClient
	}
	return &http.Client{
		Timeout: proxyModelTimeout,
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			req.Header.Del(proxyModelAuthHeader)
			return errProxyModelRedirect
		},
	}
}

func (p *ProxyModel) Complete(ctx context.Context, prompt string) (string, error) {
	if p.endpoint() == "" {
		if govguard.BuildAPIRejected() {
			return "", ErrProxyModelURLRejected
		}
		return "", ErrProxyModelNotConfigured
	}
	prompt, err := checkProxyPrompt(prompt)
	if err != nil {
		return "", err
	}
	token, err := p.bearerToken()
	if err != nil {
		return "", err
	}

	req, err := p.newProxyRequest(ctx, prompt, token)
	if err != nil {
		return "", err
	}

	resp, err := p.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("rulechain: proxy request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := readProxyResponse(resp)
	if err != nil {
		return "", err
	}

	draft, err := decodeProxyDraft(raw)
	if err != nil {
		return "", err
	}
	return RenderRule(draft)
}

func checkProxyPrompt(prompt string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", errors.New("rulechain: empty prompt")
	}
	if len([]byte(prompt)) > proxyModelMaxPromptBytes {
		return "", fmt.Errorf("rulechain: prompt exceeds %d bytes", proxyModelMaxPromptBytes)
	}
	return secretmask.Mask(prompt), nil
}

func (p *ProxyModel) bearerToken() (string, error) {
	if p.Credential == nil {
		return "", ErrModelUnavailable
	}
	token, err := p.Credential()
	token = strings.TrimSpace(token)
	if err != nil || token == "" {
		return "", ErrModelUnavailable
	}
	return token, nil
}

func (p *ProxyModel) newProxyRequest(ctx context.Context, prompt, token string) (*http.Request, error) {
	body, err := json.Marshal(struct {
		Prompt string `json:"prompt"`
	}{Prompt: prompt})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(proxyModelAuthHeader, "Bearer "+token)
	return req, nil
}

func readProxyResponse(resp *http.Response) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, proxyModelMaxRespBytes+1))
	if err != nil {
		return nil, fmt.Errorf("rulechain: reading proxy response: %w", err)
	}
	if len(raw) > proxyModelMaxRespBytes {
		return nil, errors.New("rulechain: proxy response exceeds size limit")
	}

	if resp.StatusCode == http.StatusPaymentRequired {
		return nil, ErrModelUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rulechain: proxy returned %s", resp.Status)
	}
	return raw, nil
}

type proxyDraftWire struct {
	Name       string `json:"name"`
	Decision   string `json:"decision"`
	Target     string `json:"target"`
	Field      string `json:"field"`
	Operator   string `json:"operator"`
	Value      string `json:"value"`
	Message    string `json:"message"`
	Severity   string `json:"severity"`
	Priority   *int   `json:"priority"`
	Prompt     string `json:"prompt,omitempty"`
	Substitute string `json:"substitute,omitempty"`
}

func decodeProxyDraft(raw []byte) (CandidateRule, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var wire proxyDraftWire
	if err := dec.Decode(&wire); err != nil {
		return CandidateRule{}, fmt.Errorf("rulechain: invalid proxy draft: %w", err)
	}

	id := strings.TrimSpace(wire.Name)
	if id == "" {
		return CandidateRule{}, errors.New("rulechain: proxy draft is missing a name")
	}
	field := strings.TrimSpace(wire.Field)
	if field == "" {
		return CandidateRule{}, errors.New("rulechain: proxy draft is missing a condition field")
	}
	op := strings.ToUpper(strings.TrimSpace(wire.Operator))
	if op == "" {
		return CandidateRule{}, errors.New("rulechain: proxy draft is missing an operator")
	}

	decision, err := proxyDraftDecision(wire.Decision)
	if err != nil {
		return CandidateRule{}, err
	}

	return CandidateRule{
		ID:         id,
		Priority:   proxyDraftPriority(wire.Priority),
		Severity:   normalizeSeverity(wire.Severity),
		Decision:   decision,
		Target:     normalizeTarget(wire.Target),
		Conditions: [][]Condition{{{Field: field, Operator: op, Value: wire.Value}}},
		Message:    wire.Message,
		Prompt:     wire.Prompt,
		Substitute: wire.Substitute,
		Reason:     "AI-generated via the configured generation service",
	}, nil
}

func proxyDraftDecision(raw string) (string, error) {
	decision := strings.ToUpper(strings.TrimSpace(raw))
	if decision == "BLOCK" {
		decision = "DENY"
	}
	if decision != "DENY" && decision != "ASK" && decision != "FORCE" {
		return "", fmt.Errorf("rulechain: proxy draft has an unsupported decision %q", raw)
	}
	return decision, nil
}

func proxyDraftPriority(p *int) int {
	priority := 50
	if p != nil {
		priority = *p
	}
	if priority < 0 || priority > 100 {
		priority = 50
	}
	return priority
}
