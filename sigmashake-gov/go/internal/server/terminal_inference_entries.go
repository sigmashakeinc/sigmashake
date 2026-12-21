package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	credentialsPath    = "/api/terminal/inference/credentials"
	anthropicTestWait  = 8 * time.Second
	anthropicTestReply = 64 * 1024
	anthropicKeyOKText = "Key accepted. Credit is not checked."
	anthropicKeyBadMsg = "Anthropic refused this key: check that it was copied in full and has not been revoked."
	vertexMsgAPIKeyOff = "Google API keys are not supported for Vertex in SS Terminal: switch this entry to gcloud login (Application Default Credentials) or a service-account key file."
)

var anthropicTestBase = "https://api.anthropic.com"

var anthropicTestClient = &http.Client{
	Timeout:       anthropicTestWait,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (r *Router) registerTerminalInferenceCredentials() {
	r.mux.HandleFunc("POST "+credentialsPath, r.handleCredentialCreate)
	r.mux.HandleFunc("PUT "+credentialsPath+"/order", r.handleCredentialOrder)
	r.mux.HandleFunc("PATCH "+credentialsPath+"/{id}", r.handleCredentialPatch)
	r.mux.HandleFunc("DELETE "+credentialsPath+"/{id}", r.handleCredentialDelete)
	r.mux.HandleFunc("POST "+credentialsPath+"/{id}/test", r.handleCredentialTest)
	r.mux.HandleFunc("POST "+credentialsPath+"/{id}/reset-health", r.handleCredentialResetHealth)
}

type credHealthJSON struct {
	State         string `json:"state"`
	Kind          string `json:"kind"`
	Until         string `json:"until"`
	LastRefusalAt string `json:"last_refusal_at"`
}

type credAnthropicJSON struct {
	SharesSpendWith     []string                `json:"shares_spend_with"`
	APIKeyLast4         string                  `json:"api_key_last4"`
	AdminKeyLast4       string                  `json:"admin_key_last4"`
	Spend               *terminal.SpendSnapshot `json:"spend"`
	BudgetMonthlyMicros int64                   `json:"budget_monthly_micros"`
	APIKeySet           bool                    `json:"api_key_set"`
	AdminKeySet         bool                    `json:"admin_key_set"`
	OverBudget          bool                    `json:"over_budget"`
	BudgetBlocks        bool                    `json:"budget_blocks"`
}

type credVertexJSON struct {
	VertexProjectID       string `json:"vertex_project_id"`
	VertexRegion          string `json:"vertex_region"`
	VertexAuth            string `json:"vertex_auth"`
	VertexCredentialsPath string `json:"vertex_credentials_path"`
	VertexModel           string `json:"vertex_model"`
}

type credentialView struct {
	ID     string         `json:"id"`
	Kind   string         `json:"kind"`
	Label  string         `json:"label"`
	Health credHealthJSON `json:"health"`
	*credAnthropicJSON
	*credVertexJSON
	Order           int  `json:"order"`
	Enabled         bool `json:"enabled"`
	LegacyShared    bool `json:"legacy_shared"`
	UnsupportedAuth bool `json:"unsupported_auth"`
}

func credTimeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func credHealthView(c terminal.Credential, now time.Time) credHealthJSON {
	h := terminal.CredentialHealthView(c, now)
	out := credHealthJSON{State: h.State, Kind: h.Kind, LastRefusalAt: credTimeText(h.LastRefusalAt)}
	if h.State == "cooling" {
		out.Until = credTimeText(h.Until)
	}
	return out
}

func sharedAdminIDs(list []terminal.Credential, c terminal.Credential) []string {
	ids := []string{}
	if c.AdminKey == "" {
		return ids
	}
	for _, o := range list {
		if o.ID != c.ID && o.Kind == terminal.CredKindAnthropic && o.AdminKey == c.AdminKey {
			ids = append(ids, o.ID)
		}
	}
	return ids
}

func credAnthropicView(list []terminal.Credential, c terminal.Credential, spends map[string]terminal.SpendSnapshot) *credAnthropicJSON {
	a := &credAnthropicJSON{
		APIKeySet:           c.APIKey != "",
		APIKeyLast4:         terminal.InferenceKeyLast4(c.APIKey),
		AdminKeySet:         c.AdminKey != "",
		AdminKeyLast4:       terminal.InferenceKeyLast4(c.AdminKey),
		BudgetMonthlyMicros: c.BudgetMonthlyMicros,
		SharesSpendWith:     sharedAdminIDs(list, c),
	}
	if sp, ok := spends[c.AdminKey]; ok {
		a.Spend = &sp
		a.OverBudget, a.BudgetBlocks = terminal.BudgetState(c.BudgetMonthlyMicros, sp)
	}
	return a
}

func credVertexView(c terminal.Credential) *credVertexJSON {
	set := terminal.InferenceSettings{VertexRegion: c.VertexRegion, VertexAuth: c.VertexAuth, VertexModel: c.VertexModel}
	return &credVertexJSON{
		VertexProjectID:       c.VertexProjectID,
		VertexRegion:          set.VertexRegionOrDefault(),
		VertexAuth:            set.VertexAuthOrDefault(),
		VertexCredentialsPath: c.VertexCredentialsPath,
		VertexModel:           set.VertexModelOrDefault(),
	}
}

func buildCredentialViews(list []terminal.Credential, spends map[string]terminal.SpendSnapshot, now time.Time) []credentialView {
	out := make([]credentialView, 0, len(list))
	for i, c := range list {
		v := credentialView{
			ID: c.ID, Kind: c.Kind, Label: c.Label, Enabled: c.Enabled, Order: i + 1,
			LegacyShared: c.LegacyShared, UnsupportedAuth: c.UnsupportedAuth(), Health: credHealthView(c, now),
		}
		if c.Kind == terminal.CredKindVertex {
			v.credVertexJSON = credVertexView(c)
		} else {
			v.credAnthropicJSON = credAnthropicView(list, c, spends)
		}
		out = append(out, v)
	}
	return out
}

func inferenceSpendKeys(s terminal.InferenceSettings, list []terminal.Credential) []string {
	seen := map[string]bool{}
	var keys []string
	add := func(k string) {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	add(s.AdminKey)
	for _, c := range list {
		if c.Kind == terminal.CredKindAnthropic {
			add(c.AdminKey)
		}
	}
	return keys
}

func fetchInferenceSpends(ctx context.Context, s terminal.InferenceSettings, list []terminal.Credential) map[string]terminal.SpendSnapshot {
	if s.Provider != terminal.ProviderHybrid && s.Provider != terminal.ProviderAPIKey {
		return nil
	}
	keys := inferenceSpendKeys(s, list)
	out := make(map[string]terminal.SpendSnapshot, len(keys))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sctx, cancel := context.WithTimeout(ctx, inferenceSpendWait)
	defer cancel()
	for _, k := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sp := terminal.CurrentSpend(sctx, k)
			mu.Lock()
			out[k] = sp
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

type credentialResponse struct {
	inferenceView
	CredentialID string `json:"credential_id,omitempty"`
}

func writeCredentialResponse(w http.ResponseWriter, req *http.Request, status int, id string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, credentialResponse{inferenceView: buildInferenceView(req.Context()), CredentialID: id})
}

func decodeCredentialBody(w http.ResponseWriter, req *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, inferenceBodyMax))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		return true
	}
	status := http.StatusBadRequest
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		status = http.StatusRequestEntityTooLarge
	}
	writeJSON(w, status, map[string]any{"ok": false, "code": "bad_body", "error": "The body must be a JSON object that holds only the documented fields, with values of the right type."})
	return false
}

func credentialErrorStatus(code string) int {
	switch code {
	case "credential_not_found":
		return http.StatusNotFound
	case "credential_limit", "duplicate_key":
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

var credentialPlainErrors = []struct {
	err  error
	code string
}{
	{terminal.ErrBadAPIKey, "bad_api_key"},
	{terminal.ErrBadAdminKey, "bad_admin_key"},
	{terminal.ErrBadBudget, "bad_budget"},
	{terminal.ErrCredOrder, "bad_credential_order"},
}

func writeCredentialError(w http.ResponseWriter, err error) {
	if code := terminal.CredErrorCode(err); code != "" {
		writeJSON(w, credentialErrorStatus(code), map[string]any{"ok": false, "code": code, "error": err.Error()})
		return
	}
	if code := vertexErrorCode(err); code != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": code, "error": err.Error()})
		return
	}
	for _, e := range credentialPlainErrors {
		if errors.Is(err, e.err) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": e.code, "error": err.Error()})
			return
		}
	}
	log.Printf("[terminal/inference] credential write failed")
	writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "code": "credential_write_failed", "error": "The credential could not be saved."})
}

type credentialCreateBody struct {
	Kind                  string `json:"kind"`
	Label                 string `json:"label"`
	Enabled               *bool  `json:"enabled"`
	APIKey                string `json:"api_key"`
	AdminKey              string `json:"admin_key"`
	BudgetMonthlyMicros   int64  `json:"budget_monthly_micros"`
	VertexProjectID       string `json:"vertex_project_id"`
	VertexRegion          string `json:"vertex_region"`
	VertexAuth            string `json:"vertex_auth"`
	VertexCredentialsPath string `json:"vertex_credentials_path"`
	VertexModel           string `json:"vertex_model"`
}

func (r *Router) handleCredentialCreate(w http.ResponseWriter, req *http.Request) {
	var body credentialCreateBody
	if !decodeCredentialBody(w, req, &body) {
		return
	}
	c, err := terminal.AddCredential(terminal.CredentialInput{
		Kind: body.Kind, Label: body.Label, Enabled: body.Enabled,
		APIKey: body.APIKey, AdminKey: body.AdminKey, BudgetMonthlyMicros: body.BudgetMonthlyMicros,
		VertexProjectID: body.VertexProjectID, VertexRegion: body.VertexRegion, VertexAuth: body.VertexAuth,
		VertexCredentialsPath: body.VertexCredentialsPath, VertexModel: body.VertexModel,
	})
	if err != nil {
		writeCredentialError(w, err)
		return
	}
	log.Printf("[terminal/inference] credential added: id=%s kind=%s label=%q", c.ID, c.Kind, c.Label)
	writeCredentialResponse(w, req, http.StatusCreated, c.ID)
}

type credentialPatchBody struct {
	Label                 *string `json:"label"`
	Enabled               *bool   `json:"enabled"`
	APIKey                *string `json:"api_key"`
	AdminKey              *string `json:"admin_key"`
	BudgetMonthlyMicros   *int64  `json:"budget_monthly_micros"`
	VertexProjectID       *string `json:"vertex_project_id"`
	VertexRegion          *string `json:"vertex_region"`
	VertexAuth            *string `json:"vertex_auth"`
	VertexCredentialsPath *string `json:"vertex_credentials_path"`
	VertexModel           *string `json:"vertex_model"`
}

func (r *Router) handleCredentialPatch(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	var body credentialPatchBody
	if !decodeCredentialBody(w, req, &body) {
		return
	}
	c, err := terminal.PatchCredential(id, terminal.CredentialPatch{
		Label: body.Label, Enabled: body.Enabled, APIKey: body.APIKey, AdminKey: body.AdminKey,
		BudgetMonthlyMicros: body.BudgetMonthlyMicros, VertexProjectID: body.VertexProjectID,
		VertexRegion: body.VertexRegion, VertexAuth: body.VertexAuth,
		VertexCredentialsPath: body.VertexCredentialsPath, VertexModel: body.VertexModel,
	})
	if err != nil {
		writeCredentialError(w, err)
		return
	}
	log.Printf("[terminal/inference] credential changed: id=%s kind=%s label=%q enabled=%s", c.ID, c.Kind, c.Label, onOff(c.Enabled))
	writeCredentialResponse(w, req, http.StatusOK, c.ID)
}

func (r *Router) handleCredentialDelete(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if err := terminal.DeleteCredential(id); err != nil {
		writeCredentialError(w, err)
		return
	}
	log.Printf("[terminal/inference] credential deleted: id=%s", id)
	writeCredentialResponse(w, req, http.StatusOK, "")
}

func (r *Router) handleCredentialOrder(w http.ResponseWriter, req *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decodeCredentialBody(w, req, &body) {
		return
	}
	if err := terminal.ReorderCredentials(body.IDs); err != nil {
		writeCredentialError(w, err)
		return
	}
	log.Printf("[terminal/inference] credential order changed: %d entries", len(body.IDs))
	writeCredentialResponse(w, req, http.StatusOK, "")
}

func findCredential(w http.ResponseWriter, id string) (terminal.Credential, bool) {
	for _, c := range terminal.ListCredentials() {
		if c.ID == id {
			return c, true
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "code": "credential_not_found", "error": terminal.ErrCredNotFound.Error()})
	return terminal.Credential{}, false
}

func (r *Router) handleCredentialResetHealth(w http.ResponseWriter, req *http.Request) {
	c, ok := findCredential(w, req.PathValue("id"))
	if !ok {
		return
	}
	terminal.ResetCredentialHealth(c.ID)
	log.Printf("[terminal/inference] credential health reset: id=%s", c.ID)
	writeCredentialResponse(w, req, http.StatusOK, c.ID)
}

type credentialTestResult struct {
	OK        bool   `json:"ok"`
	Status    int    `json:"status"`
	ErrorCode string `json:"error_code"`
	Message   string `json:"message"`
}

func (r *Router) handleCredentialTest(w http.ResponseWriter, req *http.Request) {
	c, ok := findCredential(w, req.PathValue("id"))
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if c.Kind == terminal.CredKindVertex {
		writeJSON(w, http.StatusOK, vertexRunCredentialTest(req.Context(), c))
		return
	}
	writeJSON(w, http.StatusOK, anthropicRunTest(req.Context(), c))
}

func anthropicRunTest(ctx context.Context, c terminal.Credential) credentialTestResult {
	if c.APIKey == "" {
		return credentialTestResult{ErrorCode: "api_key_missing", Message: "Set the API key first."}
	}
	ctx, cancel := context.WithTimeout(ctx, anthropicTestWait)
	defer cancel()
	up, err := http.NewRequestWithContext(ctx, http.MethodGet, anthropicTestBase+"/v1/models?limit=1", nil)
	if err != nil {
		return credentialTestResult{ErrorCode: "network_error", Message: "Anthropic is not reachable from this machine."}
	}
	up.Header.Set("x-api-key", c.APIKey)
	up.Header.Set("anthropic-version", "2023-06-01")
	resp, err := anthropicTestClient.Do(up)
	if err != nil {
		return credentialTestResult{ErrorCode: "network_error", Message: "Anthropic is not reachable from this machine."}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, anthropicTestReply))
	res := credentialTestResult{Status: resp.StatusCode}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		res.OK, res.Message = true, anthropicKeyOKText
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		res.ErrorCode, res.Message = "anthropic_refused_key", anthropicKeyBadMsg
	case resp.StatusCode == http.StatusTooManyRequests:
		res.ErrorCode, res.Message = "rate_limited", "Anthropic is rate limiting this key (HTTP 429)."
	default:
		res.ErrorCode, res.Message = "upstream_error", "Anthropic answered HTTP "+http.StatusText(resp.StatusCode)+"."
	}
	return res
}

func vertexConfigFromCredential(c terminal.Credential) vertexConfig {
	cfg := vertexConfig{Project: c.VertexProjectID, Region: c.VertexRegion, Auth: c.VertexAuth, CredentialsPath: c.VertexCredentialsPath, APIKey: c.VertexAPIKey}
	if cfg.Region == "" {
		cfg.Region = "global"
	}
	if cfg.Auth == "" {
		cfg.Auth = "adc"
	}
	return cfg
}

func vertexRunCredentialTest(ctx context.Context, c terminal.Credential) vertexTestResult {
	return vertexRunTestCfg(ctx, vertexConfigFromCredential(c), terminal.GeminiCredentialModel(c))
}

func fillSessionInferenceBackend(row *terminalSessionJSON, s *terminal.Session) {
	row.InferenceBackend, row.InferenceModel = s.InferenceBackendSnapshot()
	if row.InferenceBackend == terminal.APIBackendAnthropic || row.InferenceBackend == terminal.APIBackendVertex {
		_, row.InferenceCred = s.InferenceCredentialSnapshot()
	}
}
