package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	inferenceBodyMax       = 4 * 1024
	inferenceGatewayWait   = 3 * time.Second
	inferenceGatewayMaxRaw = 64 * 1024
	inferenceSpendWait     = 4 * time.Second
)

var inferenceHTTP = &http.Client{
	Timeout:       inferenceGatewayWait,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (r *Router) registerTerminalInference() {
	r.mux.HandleFunc("GET /api/terminal/inference", r.handleTerminalInferenceGet)
	r.mux.HandleFunc("PUT /api/terminal/inference", r.handleTerminalInferencePut)
	r.registerTerminalInferenceCredentials()
	r.registerTerminalSessionAPIUsage()
}

type inferenceHosted struct {
	Enabled          bool   `json:"enabled"`
	BalanceMicros    int64  `json:"balance_micros"`
	MonthSpendMicros int64  `json:"month_spend_micros"`
	MonthlyCapMicros int64  `json:"monthly_cap_micros"`
	Error            string `json:"error"`
}

//goperf:ignore GP001 wire key order
type inferenceView struct {
	Provider        string                     `json:"provider"`
	APIKeySet       bool                       `json:"api_key_set"`
	APIKeyLast4     string                     `json:"api_key_last4"`
	APIUsageEnabled bool                       `json:"api_usage_enabled"`
	APILimit        *terminal.APILimitEvent    `json:"api_limit"`
	Hosted          inferenceHosted            `json:"hosted"`
	Engines         []terminal.InferenceEngine `json:"engines"`
	Credentials     []credentialView           `json:"credentials"`

	APIFallbackOnLimits bool                    `json:"api_fallback_on_limits"`
	AdminKeySet         bool                    `json:"admin_key_set"`
	AdminKeyLast4       string                  `json:"admin_key_last4"`
	BudgetMonthlyMicros int64                   `json:"budget_monthly_micros"`
	Spend               *terminal.SpendSnapshot `json:"spend"`
	OverBudget          bool                    `json:"over_budget"`
	BudgetBlocks        bool                    `json:"budget_blocks"`

	APIBackend            string   `json:"api_backend"`
	VertexProjectID       string   `json:"vertex_project_id"`
	VertexRegion          string   `json:"vertex_region"`
	VertexAuth            string   `json:"vertex_auth"`
	VertexCredentialsPath string   `json:"vertex_credentials_path"`
	VertexAPIKeySet       bool     `json:"vertex_api_key_set"`
	VertexAPIKeyLast4     string   `json:"vertex_api_key_last4"`
	VertexModel           string   `json:"vertex_model"`
	VertexModels          []string `json:"vertex_models"`
}

func fetchHostedCredits(ctx context.Context) inferenceHosted {
	jwt := terminal.InferenceGatewayToken()
	if jwt == "" {
		return inferenceHosted{}
	}
	base, err := terminal.InferenceGatewayURL()
	if errors.Is(err, terminal.ErrInferenceURLNotSet) {
		return inferenceHosted{}
	}
	if err != nil {
		return inferenceHosted{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, inferenceGatewayWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/credits", nil)
	if err != nil {
		return inferenceHosted{Error: "The gateway URL is not valid."}
	}
	req.Header.Set("x-api-key", jwt)
	resp, err := inferenceHTTP.Do(req)
	if err != nil {
		return inferenceHosted{Error: "The inference gateway is not reachable."}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return inferenceHosted{Error: "The inference gateway answered HTTP " + http.StatusText(resp.StatusCode) + "."}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, inferenceGatewayMaxRaw))
	var c inferenceHosted
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return inferenceHosted{Error: "The inference gateway answered with a bad body."}
	}
	c.Error = ""
	return c
}

func buildInferenceView(ctx context.Context) inferenceView {
	s := terminal.LoadInferenceSettings()
	list := s.Credentials
	spends := fetchInferenceSpends(ctx, s, list)
	v := inferenceView{
		Provider:        s.Provider,
		APIKeySet:       s.APIKey != "",
		APIKeyLast4:     terminal.InferenceKeyLast4(s.APIKey),
		APIUsageEnabled: s.APIUsageEnabled(),
		Hosted:          fetchHostedCredits(ctx),
		Engines:         terminal.InferenceEngines(),
		Credentials:     buildCredentialViews(list, spends, time.Now()),

		APIFallbackOnLimits: s.APIFallbackEnabled(),
		AdminKeySet:         s.AdminKey != "",
		AdminKeyLast4:       terminal.InferenceKeyLast4(s.AdminKey),
		BudgetMonthlyMicros: s.BudgetMonthlyMicros,

		APIBackend:            terminal.APIBackendAnthropic,
		VertexProjectID:       s.VertexProjectID,
		VertexRegion:          s.VertexRegionOrDefault(),
		VertexAuth:            s.VertexAuthOrDefault(),
		VertexCredentialsPath: s.VertexCredentialsPath,
		VertexAPIKeySet:       s.VertexAPIKey != "",
		VertexAPIKeyLast4:     terminal.InferenceKeyLast4(s.VertexAPIKey),
		VertexModel:           s.VertexModelOrDefault(),
		VertexModels:          terminal.VertexModels(),
	}
	if sp, ok := spends[s.AdminKey]; ok {
		v.Spend = &sp
		v.OverBudget, v.BudgetBlocks = terminal.BudgetState(s.BudgetMonthlyMicros, sp)
	}
	if ev, ok := terminal.LastAPILimit(); ok {
		v.APILimit = &ev
	}
	return v
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (r *Router) handleTerminalInferenceGet(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, buildInferenceView(req.Context()))
}

func (r *Router) handleTerminalInferencePut(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Provider        *string `json:"provider"`
		APIKey          *string `json:"api_key"`
		APIUsageEnabled *bool   `json:"api_usage_enabled"`

		APIFallbackOnLimits *bool   `json:"api_fallback_on_limits"`
		AdminKey            *string `json:"admin_key"`
		BudgetMonthlyMicros *int64  `json:"budget_monthly_micros"`

		APIBackend            *string `json:"api_backend"`
		VertexProjectID       *string `json:"vertex_project_id"`
		VertexRegion          *string `json:"vertex_region"`
		VertexAuth            *string `json:"vertex_auth"`
		VertexCredentialsPath *string `json:"vertex_credentials_path"`
		VertexAPIKey          *string `json:"vertex_api_key"`
		VertexModel           *string `json:"vertex_model"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, inferenceBodyMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		code := http.StatusBadRequest
		if errors.As(err, &tooBig) {
			code = http.StatusRequestEntityTooLarge
		}
		writeJSON(w, code, map[string]any{"ok": false, "error": "The body must be a JSON object with provider, api_key, api_usage_enabled, and api_fallback_on_limits. The switches must be true or false."})
		return
	}
	after, before, err := terminal.UpdateInferenceSettingsOpts(terminal.InferenceUpdate{
		Provider: body.Provider, APIKey: body.APIKey, APIUsage: body.APIUsageEnabled, APIFallback: body.APIFallbackOnLimits,
		AdminKey: body.AdminKey, BudgetMonthlyMicros: body.BudgetMonthlyMicros,
		APIBackend: body.APIBackend, VertexProjectID: body.VertexProjectID, VertexRegion: body.VertexRegion,
		VertexAuth: body.VertexAuth, VertexCredentialsPath: body.VertexCredentialsPath,
		VertexAPIKey: body.VertexAPIKey, VertexModel: body.VertexModel,
	})
	if code := vertexErrorCode(err); code != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": code, "error": err.Error()})
		return
	}
	if errors.Is(err, terminal.ErrBadAdminKey) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "bad_admin_key", "error": err.Error()})
		return
	}
	if errors.Is(err, terminal.ErrBadBudget) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "bad_budget", "error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if now := after.APIUsageEnabled(); now != before {
		log.Printf("[terminal/inference] API usage changed: %s -> %s", onOff(before), onOff(now))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, buildInferenceView(req.Context()))
}

var vertexErrorCodes = []struct {
	err  error
	code string
}{
	{terminal.ErrBadAPIBackend, "bad_api_backend"},
	{terminal.ErrBadVertexProject, "bad_vertex_project"},
	{terminal.ErrBadVertexRegion, "bad_vertex_region"},
	{terminal.ErrBadVertexAuth, "bad_vertex_auth"},
	{terminal.ErrBadVertexCredentialsPath, "bad_vertex_credentials_path"},
	{terminal.ErrBadVertexModel, "bad_vertex_model"},
	{terminal.ErrBadVertexAPIKey, "bad_vertex_api_key"},
}

func vertexErrorCode(err error) string {
	for _, e := range vertexErrorCodes {
		if errors.Is(err, e.err) {
			return e.code
		}
	}
	return ""
}
