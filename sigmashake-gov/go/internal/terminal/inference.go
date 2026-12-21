package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	ProviderSubscription = "subscription"
	ProviderAPIKey       = "api_key"
	ProviderHosted       = "hosted"
	ProviderHybrid       = "hybrid"
)

const EnvInferenceURL = "SSG_INFERENCE_URL"

const (
	HostedGatewayURL = "{gateway}"
	HostedToken      = "{token}"
)

const InferenceAPIKeyPrefix = "sk-ant-"

const inferenceAPIKeyMax = 512

const InferenceAdminKeyPrefix = "sk-ant-admin"

const MaxBudgetMonthlyMicros int64 = 1_000_000_000_000

var (
	ErrBadAdminKey = errors.New("admin_key must start with " + InferenceAdminKeyPrefix)
	ErrBadBudget   = errors.New("budget_monthly_micros must be between 0 and 1000000000000")
)

func ValidInferenceAdminKey(k string) bool {
	if !strings.HasPrefix(k, InferenceAdminKeyPrefix) || len(k) > inferenceAPIKeyMax {
		return false
	}
	for _, r := range k {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

var ErrInferenceHostedUnavailable = errors.New("Hosted inference is not configured. Use your own API key in Terminal settings > Inference.")

var ErrInferenceURLNotSet = errors.New(EnvInferenceURL + " is not set")

var ErrInferenceClaudeHosted = errors.New("Claude Code runs only on your own Claude plan or API key. Pick another agent for hosted inference, or change Terminal settings > Inference.")

type InferenceSettings struct {
	Provider            string `json:"provider"`
	APIKey              string `json:"api_key,omitempty"`
	APIUsage            *bool  `json:"api_usage,omitempty"`
	APIFallback         *bool  `json:"api_fallback_on_limits,omitempty"`
	AdminKey            string `json:"-"`
	BudgetMonthlyMicros int64  `json:"budget_monthly_micros,omitempty"`

	APIBackend            string `json:"api_backend,omitempty"`
	VertexProjectID       string `json:"vertex_project_id,omitempty"`
	VertexRegion          string `json:"vertex_region,omitempty"`
	VertexAuth            string `json:"vertex_auth,omitempty"`
	VertexCredentialsPath string `json:"vertex_credentials_path,omitempty"`
	VertexAPIKey          string `json:"-"`
	VertexModel           string `json:"vertex_model,omitempty"`

	Credentials []Credential `json:"-"`
}

func (s InferenceSettings) APIUsageEnabled() bool { return s.APIUsage == nil || *s.APIUsage }

func (s InferenceSettings) APIFallbackEnabled() bool { return s.APIFallback == nil || *s.APIFallback }

func (s InferenceSettings) EffectiveProvider() string {
	if (s.Provider == ProviderAPIKey || s.Provider == ProviderHosted) && !s.APIUsageEnabled() {
		return ProviderSubscription
	}
	return s.Provider
}

var inferenceMu sync.Mutex

func inferencePath() string { return config.Path("terminal", "inference.json") }

func ValidInferenceProvider(p string) bool {
	return p == ProviderSubscription || p == ProviderAPIKey || p == ProviderHosted || p == ProviderHybrid
}

func ValidInferenceAPIKey(k string) bool {
	if !strings.HasPrefix(k, InferenceAPIKeyPrefix) || strings.HasPrefix(k, InferenceAdminKeyPrefix) || len(k) > inferenceAPIKeyMax {
		return false
	}
	for _, r := range k {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func InferenceKeyLast4(k string) string {
	if len(k) < 8 {
		return ""
	}
	return k[len(k)-4:]
}

func loadInferenceLocked() InferenceSettings {
	var f inferenceFile
	raw, err := os.ReadFile(inferencePath())
	if err != nil || json.Unmarshal(raw, &f) != nil {
		return InferenceSettings{Provider: ProviderSubscription, APIKey: f.key()}
	}
	var s InferenceSettings
	if f.isV2() {
		s = InferenceSettings{Provider: f.Provider, APIUsage: f.APIUsage, APIFallback: f.APIFallback, Credentials: f.decodeCredentials()}
	} else {
		s = settingsFromLegacyFile(f)
		s.Credentials = migrateLegacy(s)
	}
	migrated := migrateVertexModelsToGemini(&s, raw)
	s.deriveLegacy()
	s.APIBackend = ""
	if !ValidInferenceProvider(s.Provider) {
		s.Provider = ProviderSubscription
	}
	if f.needsSealing() || migrated {
		noteResealFailure(writeInferenceLocked(s))
	}
	return s
}

func writeInferenceLocked(s InferenceSettings) error {
	raw, err := encodeInferenceFile(s)
	if err != nil {
		return err
	}
	p := inferencePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	backupLegacyFileLocked(p)
	if err := writeFileAtomic0600(p, raw); err != nil {
		return errors.New("could not write the inference setting")
	}
	pruneCostClients(adminKeysOf(s.effectiveCredentials()))
	reconcileCredHealth(s.effectiveCredentials())
	return nil
}

func LoadInferenceSettings() InferenceSettings {
	inferenceMu.Lock()
	defer inferenceMu.Unlock()
	return loadInferenceLocked()
}

func UpdateInferenceSettings(provider, apiKey *string) (InferenceSettings, error) {
	s, _, err := UpdateInferenceSettingsAll(provider, apiKey, nil)
	return s, err
}

func UpdateInferenceSettingsAll(provider, apiKey *string, apiUsage *bool) (InferenceSettings, bool, error) {
	return UpdateInferenceSettingsOpts(InferenceUpdate{Provider: provider, APIKey: apiKey, APIUsage: apiUsage})
}

type InferenceUpdate struct {
	Provider            *string
	APIKey              *string
	APIUsage            *bool
	APIFallback         *bool
	AdminKey            *string
	BudgetMonthlyMicros *int64

	APIBackend            *string
	VertexProjectID       *string
	VertexRegion          *string
	VertexAuth            *string
	VertexCredentialsPath *string
	VertexAPIKey          *string
	VertexModel           *string
}

func UpdateInferenceSettingsOpts(u InferenceUpdate) (InferenceSettings, bool, error) {
	inferenceMu.Lock()
	defer inferenceMu.Unlock()
	s := loadInferenceLocked()
	before := s.APIUsageEnabled()
	if err := u.validate(); err != nil {
		return s, before, err
	}
	u.APIBackend = nil
	u.applyTo(&s)
	if err := s.foldLegacyUpdate(u, APIBackendAnthropic); err != nil {
		return s, before, err
	}
	s.APIBackend = ""
	if err := writeInferenceLocked(s); err != nil {
		return s, before, err
	}
	return s, before, nil
}

func badSecret(p *string, valid func(string) bool) bool {
	return p != nil && *p != "" && !valid(*p)
}

func badBudget(p *int64) bool {
	return p != nil && (*p < 0 || *p > MaxBudgetMonthlyMicros)
}

func (u InferenceUpdate) validate() error {
	if u.Provider != nil && !ValidInferenceProvider(*u.Provider) {
		return fmt.Errorf("provider must be %q, %q, %q, or %q", ProviderSubscription, ProviderAPIKey, ProviderHosted, ProviderHybrid)
	}
	if badSecret(u.APIKey, ValidInferenceAPIKey) {
		return ErrBadAPIKey
	}
	if badSecret(u.AdminKey, ValidInferenceAdminKey) {
		return ErrBadAdminKey
	}
	if badBudget(u.BudgetMonthlyMicros) {
		return ErrBadBudget
	}
	return u.validateVertex()
}

func (u InferenceUpdate) applyTo(s *InferenceSettings) {
	if u.Provider != nil {
		s.Provider = *u.Provider
	}
	if u.APIKey != nil {
		s.APIKey = *u.APIKey
	}
	if u.AdminKey != nil {
		s.AdminKey = *u.AdminKey
	}
	if u.BudgetMonthlyMicros != nil {
		s.BudgetMonthlyMicros = *u.BudgetMonthlyMicros
	}
	u.applyVertexTo(s)
	if u.APIUsage != nil {
		v := *u.APIUsage
		s.APIUsage = &v
	}
	if u.APIFallback != nil {
		v := *u.APIFallback
		s.APIFallback = &v
	}
}

const EnvInferenceToken = "SSG_INFERENCE_GATEWAY_TOKEN"

func InferenceGatewayToken() string {
	return strings.TrimSpace(os.Getenv(EnvInferenceToken))
}

func InferenceGatewayURL() (string, error) {
	raw := strings.TrimSpace(os.Getenv(EnvInferenceURL))
	if raw == "" {
		return "", ErrInferenceURLNotSet
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%s is not a valid URL", EnvInferenceURL)
	}
	host := u.Hostname()
	loopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", fmt.Errorf("%s must use https", EnvInferenceURL)
	}
	return strings.TrimRight(raw, "/"), nil
}

func (a Agent) HostedCapable() bool { return a.HostedInference && len(a.HostedEnv) > 0 }

type InferenceEngine struct {
	ID            string `json:"id"`
	HostedCapable bool   `json:"hosted_capable"`
}

func InferenceEngines() []InferenceEngine {
	out := make([]InferenceEngine, 0, len(knownAgents))
	for _, a := range knownAgents {
		out = append(out, InferenceEngine{ID: a.ID, HostedCapable: a.HostedCapable()})
	}
	return out
}

type inferencePlan struct {
	set        []string
	drop       []string
	dropPrefix string

	dropGovModels bool

	gemini geminiSettingsFile
}

var claudeAdminEnv = []string{"ANTHROPIC_ADMIN_KEY", "ANTHROPIC_ADMIN_API_KEY"}

var claudeAPIEnv = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_ADMIN_KEY", "ANTHROPIC_ADMIN_API_KEY"}

func planInference(a Agent, s InferenceSettings, jwt, gateway string) (inferencePlan, error) {
	return planInferenceWith(a, s, jwt, gateway)
}

func planInferenceFor(a Agent, st inferenceState) (inferencePlan, error) {
	if a.ID == geminiAgentID {
		return planGemini(st.gemini, st.settings.APIUsageEnabled())
	}
	return planInferenceWith(a, st.claudeKeyView(a.ID), st.jwt, st.gateway)
}

func (st inferenceState) claudeKeyView(agentID string) InferenceSettings {
	s := st.settings
	if agentID == claudeAgentID && st.selected {
		s.APIKey = ""
		if st.pick != nil {
			s.APIKey = st.pick.APIKey
		}
	}
	return s
}

func planInferenceWith(a Agent, s InferenceSettings, jwt, gateway string) (inferencePlan, error) {
	if a.ID == geminiAgentID {
		return planGemini(pickGeminiCredential(s), s.APIUsageEnabled())
	}
	claude := a.ID == "claude"
	switch s.EffectiveProvider() {
	case ProviderHosted:
		return planHostedInference(a, jwt, gateway)
	case ProviderAPIKey:
		return planAPIKeyInference(claude, s)
	}
	var p inferencePlan
	if claude {
		p.drop = claudeSubscriptionDrop()
		p.dropGovModels = true
	}
	return p, nil
}

func planHostedInference(a Agent, jwt, gateway string) (inferencePlan, error) {
	var p inferencePlan
	if a.ID == "claude" {
		return p, ErrInferenceClaudeHosted
	}
	if jwt == "" {
		return p, ErrInferenceHostedUnavailable
	}
	if !a.HostedCapable() {
		return p, InferenceRefusal(a.Label + " cannot use hosted inference yet. Pick another agent, or change Terminal settings > Inference.")
	}
	if gateway == "" {
		return p, ErrInferenceURLNotSet
	}
	for k, v := range a.HostedEnv {
		v = strings.ReplaceAll(v, HostedGatewayURL, gateway)
		v = strings.ReplaceAll(v, HostedToken, jwt)
		p.set = append(p.set, k+"="+v)
	}
	p.dropPrefix = "ANTHROPIC_"
	return p, nil
}

func planAPIKeyInference(claude bool, s InferenceSettings) (inferencePlan, error) {
	var p inferencePlan
	if s.APIKey == "" {
		return p, InferenceRefusal("No API key is stored. Add one in Terminal settings > Inference, or pick another provider.")
	}
	p.set = []string{"ANTHROPIC_API_KEY=" + s.APIKey}
	if claude {
		p.drop = append(append([]string{"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"}, claudeAdminEnv...), vertexSetupEnv...)
		p.dropGovModels = true
	}
	return p, nil
}

func envKeyIs(kv, name string) bool {
	return len(kv) > len(name) && kv[len(name)] == '=' && strings.EqualFold(kv[:len(name)], name)
}

func envKeyInList(kv string, names []string) bool {
	for _, k := range names {
		if envKeyIs(kv, k) {
			return true
		}
	}
	return false
}

func envEntryHasPrefix(kv, prefix string) bool {
	return prefix != "" && len(kv) >= len(prefix) && strings.EqualFold(kv[:len(prefix)], prefix)
}

func applyInferencePlan(env []string, p inferencePlan) []string {
	setKeys := make([]string, 0, len(p.set))
	for _, kv := range p.set {
		setKeys = append(setKeys, kv[:strings.IndexByte(kv, '=')])
	}
	if p.dropGovModels {
		env = dropGovPinnedModels(env)
	}
	out := make([]string, 0, len(env)+len(p.set))
	for _, kv := range env {
		if envKeyInList(kv, p.drop) || envKeyInList(kv, setKeys) || envEntryHasPrefix(kv, p.dropPrefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, p.set...)
}

func applyInferenceEnv(env []string, agentID string) ([]string, inferenceShell, error) {
	return applyInferenceEnvFor(env, agentID, false)
}

func applyInferenceEnvFor(env []string, agentID string, sessionAPIUsage bool) ([]string, inferenceShell, error) {
	return applyInferenceEnvPref(env, agentID, sessionAPIUsage, "")
}

func applyInferenceEnvPref(env []string, agentID string, sessionAPIUsage bool, prefer string) ([]string, inferenceShell, error) {
	a, ok := AgentByID(agentID)
	if !ok {
		return env, inferenceShell{}, nil
	}
	st, err := currentInferenceStateAgent(sessionAPIUsage, prefer, agentID)
	if err != nil {
		return nil, inferenceShell{}, err
	}
	p, err := planInferenceFor(a, st)
	if err != nil {
		return nil, inferenceShell{}, err
	}
	if p.gemini.path != "" {
		if err := writeGeminiSettings(p.gemini.path, p.gemini.data); err != nil {
			return nil, inferenceShell{}, InferenceRefusal("Gemini on Vertex AI cannot start: its settings file could not be written.")
		}
	}
	return applyInferencePlan(env, p), newInferenceShell(agentID, st), nil
}

type InferenceRefusal string

func (e InferenceRefusal) Error() string { return string(e) }

var ErrInferenceRestart = errors.New("Restart this pane to apply the new inference setting.")

type inferenceShell struct {
	agent   string
	sig     string
	unknown bool
	backend string
	model   string
	cred    string
	label   string
}

type inferenceState struct {
	settings InferenceSettings
	jwt      string
	gateway  string

	gate     *budgetGate
	selected bool
	pick     *Credential
	other    *Credential
	gemini   *Credential
}

func currentInferenceState() (inferenceState, error) { return currentInferenceStateFor(false) }

func currentInferenceStateFor(sessionAPIUsage bool) (inferenceState, error) {
	return currentInferenceStatePref(sessionAPIUsage, "")
}

func currentInferenceStatePref(sessionAPIUsage bool, prefer string) (inferenceState, error) {
	return currentInferenceStateAgent(sessionAPIUsage, prefer, "")
}

func currentInferenceStateAgent(sessionAPIUsage bool, prefer, agentID string) (inferenceState, error) {
	set := LoadInferenceSettings()
	st := inferenceState{settings: set, gate: newBudgetGate(context.Background())}
	st.gemini = pickGeminiCredential(set)
	if agentID == geminiAgentID {
		return st, nil
	}
	st.gate.prefer = prefer
	st.settings.Provider = set.EffectiveProvider()
	if st.settings.Provider == ProviderHybrid {
		st.settings.Provider = ProviderSubscription
		if inject, _ := st.gate.decideHybrid(set, sessionAPIUsage); inject {
			st.settings.Provider = ProviderAPIKey
		}
	}
	if st.settings.Provider == ProviderAPIKey {
		st.selectCredentials(set)
	}
	if st.settings.Provider == ProviderHosted {
		var err error
		if st.gateway, err = InferenceGatewayURL(); err != nil && !errors.Is(err, ErrInferenceURLNotSet) {
			return st, err
		}
		st.jwt = InferenceGatewayToken()
	}
	return st, nil
}

func (st *inferenceState) selectCredentials(set InferenceSettings) {
	pick, skips := st.gate.selectFor(set, true)
	var other *Credential
	if pick == nil || pick.Kind != CredKindAnthropic {
		other, _ = st.gate.selectFor(set, false)
	} else {
		other = pick
	}
	if budget, cooling := credDynamicSkips(skips); pick == nil && budget+cooling > 0 {
		st.settings.Provider = ProviderSubscription
		return
	}
	st.settings = st.settings.withPick(pick, other)
	st.selected, st.pick, st.other = true, pick, other
}

func (st inferenceState) sig() string {
	h := sha256.New()
	prov := st.settings.EffectiveProvider()
	h.Write([]byte(prov))
	switch prov {
	case ProviderAPIKey:
		h.Write([]byte{0})
		h.Write([]byte(st.settings.APIKey))
	case ProviderHosted:
		h.Write([]byte{0})
		h.Write([]byte(st.gateway))
		h.Write([]byte{0})
		h.Write([]byte(st.jwt))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (have inferencePlan) covers(need inferencePlan) bool {
	for _, kv := range need.set {
		if !containsString(have.set, kv) {
			return false
		}
	}
	for _, k := range need.drop {
		if !have.removes(k) {
			return false
		}
	}
	return need.dropPrefix == "" || have.dropPrefix == need.dropPrefix
}

func containsString(list []string, v string) bool {
	for _, h := range list {
		if h == v {
			return true
		}
	}
	return false
}

func (have inferencePlan) removes(k string) bool {
	if have.dropPrefix != "" && strings.HasPrefix(strings.ToUpper(k), strings.ToUpper(have.dropPrefix)) {
		return true
	}
	for _, h := range have.drop {
		if strings.EqualFold(h, k) {
			return true
		}
	}
	return false
}

func checkInferenceShell(sh inferenceShell, pid int, targetID string) error {
	return checkInferenceShellFor(sh, pid, targetID, false)
}

func checkInferenceShellFor(sh inferenceShell, pid int, targetID string, sessionAPIUsage bool) error {
	target, ok := AgentByID(targetID)
	if !ok {
		return nil
	}
	st, err := currentInferenceStateAgent(sessionAPIUsage, "", targetID)
	if err != nil {
		return err
	}
	need, err := planInferenceFor(target, st)
	if err != nil {
		return err
	}
	if targetID == geminiAgentID {
		if sh.unknown || sh.agent != geminiAgentID || sh.sig != st.sigForGemini() {
			return ErrInferenceRestart
		}
		return nil
	}
	if sh.unknown {
		return checkUnknownShellEnv(pid, need)
	}
	if sh == (inferenceShell{}) {
		return nil
	}
	if sh.sig != st.sigForShell(sh) {
		return restartOrCheckEnv(target, pid, need)
	}
	var have inferencePlan
	if built, ok := AgentByID(sh.agent); ok {
		if have, err = planInferenceFor(built, st); err != nil {
			return restartOrCheckEnv(target, pid, need)
		}
	}
	if !have.covers(need) {
		return restartOrCheckEnv(target, pid, need)
	}
	return nil
}

func restartOrCheckEnv(target Agent, pid int, need inferencePlan) error {
	if target.ID != claudeAgentID {
		return ErrInferenceRestart
	}
	return checkUnknownShellEnv(pid, need)
}

func (s *Session) shellInference() inferenceShell {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.shellInf
}

func (s *Session) checkShellInference(targetID string) error {
	return checkInferenceShellHybrid(s.shellInference(), s.inferenceShellPid(), targetID, s.APIUsageSnapshot())
}

func checkInferenceShellHybrid(sh inferenceShell, pid int, targetID string, sessionAPIUsage bool) error {
	err := checkInferenceShellFor(sh, pid, targetID, sessionAPIUsage)
	if !errors.Is(err, ErrInferenceRestart) || LoadInferenceSettings().EffectiveProvider() != ProviderHybrid {
		return err
	}
	if checkInferenceShellFor(sh, pid, targetID, !sessionAPIUsage) == nil {
		return nil
	}
	return err
}
