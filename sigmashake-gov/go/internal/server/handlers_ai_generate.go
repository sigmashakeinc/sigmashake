package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/govguard"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

const (
	aiGenerateMaxRequest  = 8 << 10
	aiGenerateMaxPrompt   = 4 << 10
	aiGenerateMaxResponse = 256 << 10
	aiGenerateTimeout     = 30 * time.Second
)

var errAIGenerateRedirect = errors.New("AI generation redirects are not allowed")

var aiGenerateHTTPClient = &http.Client{
	Timeout:       aiGenerateTimeout,
	CheckRedirect: aiGenerateRejectRedirect,
}

type aiGenerateRequest struct {
	Prompt string `json:"prompt"`
}

type aiGenerateDraftWire struct {
	Name       string  `json:"name"`
	Decision   string  `json:"decision"`
	Target     string  `json:"target"`
	Field      string  `json:"field"`
	Operator   string  `json:"operator"`
	Value      string  `json:"value"`
	Message    string  `json:"message"`
	Severity   string  `json:"severity"`
	Priority   *int    `json:"priority"`
	Prompt     *string `json:"prompt,omitempty"`
	Substitute *string `json:"substitute,omitempty"`
}

func (r *Router) registerAIGenerate() {
	r.mux.HandleFunc("POST /api/json/ai/generate", r.handleAIGenerate)
}

func aiGenerateAPIBase() string { return govguard.BuildAPIBase() }

func aiGenerateTrustedOverride(u *url.URL) bool { return govguard.TrustedBuildOrigin(u) }

func aiGenerateEndpoint() string { return aiGenerateAPIBase() + "/daemon/generate" }

func aiGenerateRejectRedirect(req *http.Request, _ []*http.Request) error {
	req.Header.Del("Authorization")
	return errAIGenerateRedirect
}

func aiGenerateDecodeStrict(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("expected one JSON value")
	}
	return nil
}

func aiGenerateReadRequest(req *http.Request) (string, error) {
	defer func() { _ = req.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(req.Body, aiGenerateMaxRequest+1))
	if err != nil || len(raw) > aiGenerateMaxRequest {
		return "", errors.New("request body exceeds limit")
	}
	var body aiGenerateRequest
	if err := aiGenerateDecodeStrict(raw, &body); err != nil {
		return "", err
	}
	if len([]byte(body.Prompt)) > aiGenerateMaxPrompt {
		return "", errors.New("prompt exceeds limit")
	}
	prompt := strings.TrimSpace(body.Prompt)
	if prompt == "" {
		return "", errors.New("prompt is empty or exceeds limit")
	}
	return secretmask.Mask(prompt), nil
}

func aiGenerateAllowedErrorStatus(status int) bool {
	switch status {
	case http.StatusUnprocessableEntity,
		http.StatusTooManyRequests, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func aiGenerateDefaultError(status int) string {
	switch status {
	case http.StatusUnprocessableEntity:
		return "invalid_draft"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusServiceUnavailable:
		return "provider_unavailable"
	case http.StatusGatewayTimeout:
		return "timeout"
	default:
		return "provider_failure"
	}
}

func aiGenerateSanitizeString(value string) string {
	value = strings.ToValidUTF8(value, "")
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if chars := []rune(value); len(chars) > 1024 {
		value = string(chars[:1024])
	}
	return value
}

func aiGenerateWriteUpstreamError(w http.ResponseWriter, status int, raw []byte) {
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	out := map[string]any{"error": aiGenerateDefaultError(status)}
	for _, key := range []string{"error", "reason", "code", "message"} {
		if value, ok := body[key].(string); ok {
			if clean := aiGenerateSanitizeString(value); clean != "" {
				out[key] = clean
			}
		}
	}
	writeJSON(w, status, out)
}

func aiGenerateBoundedString(value string, max int) (string, bool) {
	value = strings.TrimSpace(value)
	return value, value != "" && len([]byte(value)) <= max
}

func aiGenerateNormalizeDraft(wire aiGenerateDraftWire) (dictNewRuleArgs, bool) {
	if wire.Priority == nil || *wire.Priority < 0 || *wire.Priority > 100 {
		return dictNewRuleArgs{}, false
	}
	args, ok := aiGenerateBoundedFields(wire)
	if !ok || !aiGenerateDraftFieldsValid(args) {
		return dictNewRuleArgs{}, false
	}
	args.Priority = *wire.Priority
	if !aiGenerateApplyDecisionFields(wire, &args) {
		return dictNewRuleArgs{}, false
	}
	return args, true
}

func aiGenerateApplyDecisionFields(wire aiGenerateDraftWire, args *dictNewRuleArgs) bool {
	switch args.Decision {
	case "block":
		return wire.Prompt == nil && wire.Substitute == nil
	case "ask":
		if wire.Substitute != nil {
			return false
		}
		prompt, ok := aiGenerateAskPrompt(wire.Prompt, args.Name)
		if !ok {
			return false
		}
		args.Prompt = &prompt
	case "force":
		if wire.Prompt != nil || wire.Substitute == nil {
			return false
		}
		substitute, ok := aiGenerateBoundedString(*wire.Substitute, 2048)
		if !ok {
			return false
		}
		args.Substitute = &substitute
	}
	return true
}

func aiGenerateBoundedFields(wire aiGenerateDraftWire) (args dictNewRuleArgs, ok bool) {
	ok = true
	take := func(dst *string, value string, max int) {
		trimmed, good := aiGenerateBoundedString(value, max)
		*dst = trimmed
		ok = ok && good
	}
	take(&args.Name, wire.Name, 64)
	take(&args.Decision, wire.Decision, 16)
	take(&args.Target, wire.Target, 16)
	take(&args.Field, wire.Field, 64)
	take(&args.Operator, wire.Operator, 32)
	take(&args.Value, wire.Value, 2048)
	take(&args.Message, wire.Message, 1024)
	take(&args.Severity, wire.Severity, 16)
	return args, ok
}

func aiGenerateDraftFieldsValid(args dictNewRuleArgs) bool {
	return len(args.Name) >= 3 && dictReRuleName().MatchString(args.Name) &&
		aiGenerateDecisionKnown(args.Decision) &&
		dictIsTarget(args.Target) && dictIsField(args.Field) &&
		dictIsOperator(args.Operator) && dictIsSeverity(args.Severity)
}

func aiGenerateDecisionKnown(decision string) bool {
	return decision == "block" || decision == "ask" || decision == "force"
}

func aiGenerateAskPrompt(given *string, name string) (string, bool) {
	prompt := `Rule "` + name + `" requires approval.`
	if given == nil {
		return prompt, true
	}
	return aiGenerateBoundedString(*given, 1024)
}

func aiGenerateRenderDraft(args dictNewRuleArgs) (string, error) {
	decision, ok := dictDecisionToDSL(args.Decision)
	if !ok {
		return "", errors.New("invalid decision")
	}
	lines := []string{
		"rule " + args.Name + " {",
		"  priority " + strconv.Itoa(args.Priority),
		"  severity " + args.Severity,
		"  " + decision + " " + args.Target,
		"  IF " + args.Field + " " + args.Operator + " " + strconv.Quote(args.Value),
		"  MESSAGE " + strconv.Quote(args.Message),
	}
	if args.Prompt != nil {
		lines = append(lines, "  PROMPT "+strconv.Quote(*args.Prompt))
	}
	if args.Substitute != nil {
		lines = append(lines, "  SUBSTITUTE "+strconv.Quote(*args.Substitute))
	}
	lines = append(lines, "}", "")
	return strings.Join(lines, "\n"), nil
}

func aiGenerateDraftMatchesAST(args dictNewRuleArgs, parsed []rules.ParsedRule) bool {
	if len(parsed) != 1 {
		return false
	}
	rule := parsed[0]
	if !aiGenerateRuleScalarsMatch(rule, args) || !aiGenerateRuleHasNoExtras(rule) ||
		len(rule.Groups) != 1 || len(rule.Groups[0].Conditions) != 1 {
		return false
	}
	condition := rule.Groups[0].Conditions[0]
	return condition.Field == args.Field && condition.Operator == args.Operator &&
		condition.Value == args.Value && !condition.Negate
}

func aiGenerateOptString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func aiGenerateRuleScalarsMatch(rule rules.ParsedRule, args dictNewRuleArgs) bool {
	return rule.ID == args.Name && rule.Priority == args.Priority &&
		rule.Severity == args.Severity && rule.Decision == args.Decision &&
		rule.Target == args.Target && rule.Message == args.Message &&
		rule.Prompt == aiGenerateOptString(args.Prompt) &&
		rule.Substitute == aiGenerateOptString(args.Substitute)
}

func aiGenerateRuleHasNoExtras(rule rules.ParsedRule) bool {
	return rule.Context == "" && rule.Run == "" && rule.Webhook == "" &&
		rule.Category == "" && len(rule.Tags) == 0 && !rule.Ambient && rule.Enabled
}

func aiGenerateValidateDraft(raw []byte) (dictNewRuleArgs, bool) {
	var wire aiGenerateDraftWire
	if err := aiGenerateDecodeStrict(raw, &wire); err != nil {
		return dictNewRuleArgs{}, false
	}
	args, ok := aiGenerateNormalizeDraft(wire)
	if !ok {
		return dictNewRuleArgs{}, false
	}
	dsl, err := aiGenerateRenderDraft(args)
	if err != nil {
		return dictNewRuleArgs{}, false
	}
	parsed, err := rules.ParseRulesTextStrict(dsl, "<ai-generate>")
	return args, err == nil && aiGenerateDraftMatchesAST(args, parsed)
}

func (r *Router) handleAIGenerate(w http.ResponseWriter, req *http.Request) {
	if govguard.BuildAPIRejected() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "url_rejected"})
		return
	}
	if aiGenerateAPIBase() == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "not_configured"})
		return
	}
	prompt, err := aiGenerateReadRequest(req)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_prompt"})
		return
	}

	body, err := json.Marshal(aiGenerateRequest{Prompt: prompt})
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_prompt"})
		return
	}
	outbound, err := http.NewRequestWithContext(req.Context(), http.MethodPost, aiGenerateEndpoint(), bytes.NewReader(body))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream_failure"})
		return
	}
	outbound.Header.Set("Content-Type", "application/json")

	response, err := aiGenerateHTTPClient.Do(outbound)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		writeJSON(w, status, map[string]string{"error": aiGenerateDefaultError(status)})
		return
	}
	defer func() { _ = response.Body.Close() }()
	aiGenerateRelayResponse(w, response)
}

func aiGenerateRelayResponse(w http.ResponseWriter, response *http.Response) {
	raw, err := io.ReadAll(io.LimitReader(response.Body, aiGenerateMaxResponse+1))
	if err != nil || len(raw) > aiGenerateMaxResponse {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream_response_too_large"})
		return
	}
	if aiGenerateAllowedErrorStatus(response.StatusCode) {
		aiGenerateWriteUpstreamError(w, response.StatusCode, raw)
		return
	}
	if response.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "provider_failure"})
		return
	}

	draft, ok := aiGenerateValidateDraft(raw)
	if !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_draft"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"draft": draft})
}
