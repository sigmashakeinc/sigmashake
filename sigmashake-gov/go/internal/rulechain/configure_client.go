package rulechain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/govguard"
	"github.com/sigmashakeinc/ssg-go/internal/nfaregex"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	ConfigureVersion           = 1
	ConfigureMaxRequestBytes   = 16 << 10
	ConfigureMaxResponseBytes  = 64 << 10
	ConfigureTimeout           = 150 * time.Second
	ConfigureMaxRulesFiles     = 3
	ConfigureMaxRulesFileBytes = 12 << 10

	configureAuthHeader = "Authorization"
	configureMaxSummary = 600
	configureMaxWhy     = 200
	configureMaxNote    = 200
	configureMaxNotes   = 5
	configureMaxPresets = 2
	configureMaxHosts   = 20
)

var ConfigureManifestAllowlist = []string{
	"package.json", "bun.lock", "pnpm-lock.yaml", "go.mod", "Cargo.toml",
	"pyproject.toml", "requirements.txt", "Pipfile", "Gemfile", "pom.xml",
	"build.gradle", "build.gradle.kts", "composer.json", "mix.exs",
	"Dockerfile", "docker-compose.yml", "Makefile", "wrangler.toml",
	"terraform.tf", ".terraform.lock.hcl", "deno.json", "Package.swift",
	"*.csproj",
}

var configureRulesFileNameRe = regexp.MustCompile(`^ai-[a-z0-9-]{1,40}\.rules$`)

type ConfigureLanguage struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
}

type ConfigureProfile struct {
	OS                string              `json:"os"`
	Languages         []ConfigureLanguage `json:"languages"`
	Manifests         []string            `json:"manifests"`
	AgentHosts        []string            `json:"agent_hosts"`
	ExistingRuleIDs   []string            `json:"existing_rule_ids"`
	ExistingRuleFiles []string            `json:"existing_rule_files"`
}

type ConfigureRequest struct {
	Version int              `json:"version"`
	Goal    string           `json:"goal,omitempty"`
	Profile ConfigureProfile `json:"profile"`
}

type ConfigureRulesFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
	Why  string `json:"why"`
}

type ConfigureSetting struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

type ConfigureUsage struct {
	Calls        int   `json:"calls"`
	CostMicroUSD int64 `json:"cost_microusd"`
}

type ConfigureResponse struct {
	Version    int                  `json:"version"`
	Status     string               `json:"status"`
	RunID      string               `json:"run_id"`
	Summary    string               `json:"summary"`
	Presets    []string             `json:"presets"`
	AgentHosts []string             `json:"agent_hosts"`
	RulesFiles []ConfigureRulesFile `json:"rules_files"`
	Config     []ConfigureSetting   `json:"config"`
	Notes      []string             `json:"notes"`
	Usage      ConfigureUsage       `json:"usage"`
}

type ConfigureErrorKind string

const (
	ConfigureNoCredential        ConfigureErrorKind = "no_credential"
	ConfigureTooLarge            ConfigureErrorKind = "too_large"
	ConfigureBadRequest          ConfigureErrorKind = "bad_request"
	ConfigureRateLimited         ConfigureErrorKind = "rate_limited"
	ConfigureBudgetExhausted     ConfigureErrorKind = "budget_exhausted"
	ConfigureProviderUnavailable ConfigureErrorKind = "provider_unavailable"
	ConfigureTransport           ConfigureErrorKind = "transport"
	ConfigureBadResponse         ConfigureErrorKind = "bad_response"
	ConfigureNotConfigured       ConfigureErrorKind = "not_configured"
)

type ConfigureError struct {
	Kind   ConfigureErrorKind
	Scope  string
	Status int
	Err    error
}

func (e *ConfigureError) Error() string {
	msg := "configure: " + string(e.Kind)
	if e.Scope != "" {
		msg += " (scope " + e.Scope + ")"
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *ConfigureError) Unwrap() error { return e.Err }

func ConfigureAPIBase() string { return govguard.BuildAPIBase() }

type ConfigureClient struct {
	Endpoint   string
	Credential Credential
	HTTPClient *http.Client
}

func NewConfigureClient(cred Credential) *ConfigureClient {
	return &ConfigureClient{Credential: cred}
}

func (c *ConfigureClient) endpoint() string {
	if c.Endpoint != "" {
		return c.Endpoint
	}
	base := ConfigureAPIBase()
	if base == "" {
		return ""
	}
	return base + "/daemon/configure"
}

func (c *ConfigureClient) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Timeout: ConfigureTimeout,
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			req.Header.Del(configureAuthHeader)
			return errors.New("redirects are not allowed")
		},
	}
}

func (c *ConfigureClient) Configure(ctx context.Context, req ConfigureRequest) (*ConfigureResponse, error) {
	if c.endpoint() == "" {
		return nil, &ConfigureError{Kind: ConfigureNotConfigured, Err: errors.New("no service URL is set")}
	}
	cred := c.Credential
	pm := &ProxyModel{Credential: cred}
	token, err := pm.bearerToken()
	if err != nil {
		return nil, &ConfigureError{Kind: ConfigureNoCredential, Err: errors.New("no API key is set")}
	}
	req.Version = ConfigureVersion
	fillNilSlices(&req.Profile)
	body, err := json.Marshal(req)
	if err != nil {
		return nil, &ConfigureError{Kind: ConfigureBadRequest, Err: err}
	}
	if len(body) > ConfigureMaxRequestBytes {
		return nil, &ConfigureError{Kind: ConfigureTooLarge, Err: fmt.Errorf("request is %d bytes, limit %d", len(body), ConfigureMaxRequestBytes)}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(body))
	if err != nil {
		return nil, &ConfigureError{Kind: ConfigureTransport, Err: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(configureAuthHeader, "Bearer "+token)

	resp, err := c.client().Do(httpReq)
	if err != nil {
		return nil, &ConfigureError{Kind: ConfigureTransport, Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ConfigureMaxResponseBytes+1))
	if err != nil {
		return nil, &ConfigureError{Kind: ConfigureTransport, Status: resp.StatusCode, Err: err}
	}
	if len(raw) > ConfigureMaxResponseBytes {
		return nil, &ConfigureError{Kind: ConfigureBadResponse, Status: resp.StatusCode, Err: errors.New("response is too large")}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, configureStatusError(resp.StatusCode, raw)
	}
	var out ConfigureResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, &ConfigureError{Kind: ConfigureBadResponse, Status: resp.StatusCode, Err: fmt.Errorf("invalid JSON answer: %w", err)}
	}
	return &out, nil
}

func fillNilSlices(p *ConfigureProfile) {
	if p.Languages == nil {
		p.Languages = []ConfigureLanguage{}
	}
	if p.Manifests == nil {
		p.Manifests = []string{}
	}
	if p.AgentHosts == nil {
		p.AgentHosts = []string{}
	}
	if p.ExistingRuleIDs == nil {
		p.ExistingRuleIDs = []string{}
	}
	if p.ExistingRuleFiles == nil {
		p.ExistingRuleFiles = []string{}
	}
}

func configureStatusError(status int, raw []byte) error {
	var body struct {
		Error string `json:"error"`
		Scope string `json:"scope"`
	}
	_ = json.Unmarshal(raw, &body)
	e := &ConfigureError{Status: status}
	switch status {
	case http.StatusBadRequest:
		e.Kind = ConfigureBadRequest
	case http.StatusRequestEntityTooLarge:
		e.Kind = ConfigureTooLarge
	case http.StatusTooManyRequests:
		e.Kind = ConfigureRateLimited
		if body.Error == "budget_exhausted" {
			e.Kind = ConfigureBudgetExhausted
			e.Scope = body.Scope
		}
	case http.StatusServiceUnavailable:
		e.Kind = ConfigureProviderUnavailable
	default:
		e.Kind = ConfigureBadResponse
		e.Err = fmt.Errorf("unexpected status %d", status)
	}
	return e
}

type ConfigurePlanError struct {
	Check  string
	Detail string
}

func (e *ConfigurePlanError) Error() string {
	return "plan rejected, check " + e.Check + ": " + e.Detail
}

func planFail(check, format string, args ...any) error {
	return &ConfigurePlanError{Check: check, Detail: fmt.Sprintf(format, args...)}
}

type ConfigureInstalled struct {
	IDs      []string
	KernelID func(id string) bool

	floor govguard.ShadowFloor
}

func NewConfigureInstalled(kernelID func(string) bool) ConfigureInstalled {
	return ConfigureInstalled{KernelID: kernelID, floor: govguard.NewShadowFloor()}
}

func (c *ConfigureInstalled) MarkUnknown() { c.floor.Known = false }

func (c *ConfigureInstalled) AddRules(parsed []rules.ParsedRule) {
	for _, pr := range parsed {
		c.IDs = append(c.IDs, pr.ID)
		c.floor.LowerRule(pr)
	}
}

func (c *ConfigureInstalled) AddRow(id, decision, groupsJSON string, priority int, enabled bool) {
	branches, ok := configureRowBranches(groupsJSON)
	if !ok {
		c.MarkUnknown()
	}
	c.addFloor(id, priority, enabled, append([]string{decision}, branches...))
}

func configureRowBranches(groupsJSON string) ([]string, bool) {
	if groupsJSON == "" {
		return nil, true
	}
	var groups []struct {
		Branch *struct {
			Decision string `json:"decision"`
		} `json:"branch"`
	}
	if json.Unmarshal([]byte(groupsJSON), &groups) != nil {
		return nil, false
	}
	var decisions []string
	for _, g := range groups {
		if g.Branch != nil {
			decisions = append(decisions, g.Branch.Decision)
		}
	}
	return decisions, true
}

func (c *ConfigureInstalled) addFloor(id string, priority int, gates bool, decisions []string) {
	c.IDs = append(c.IDs, id)
	if gates {
		c.floor.Lower(priority, decisions)
	}
}

func (c ConfigureInstalled) shadows(dec string, p int) string {
	sh, bad := c.floor.Check(dec, p)
	switch {
	case !bad:
		return ""
	case sh.Unknown:
		return "the installed rules cannot all be read, so it cannot be checked"
	}
	return fmt.Sprintf("priority %d can hide installed rules with priority %d or below (the lowest is %d)", sh.Priority, sh.Priority, sh.Floor)
}

func ValidateConfigurePlan(req ConfigureRequest, resp ConfigureResponse, installed ConfigureInstalled) ([]int, error) {
	if err := validatePlanHeader(resp); err != nil {
		return nil, err
	}
	if resp.Status == "refused" {
		if len(resp.Presets)+len(resp.AgentHosts)+len(resp.RulesFiles)+len(resp.Config) != 0 {
			return nil, planFail("refused", "a refused answer must carry no actions")
		}
		return nil, nil
	}
	if err := validatePlanLists(req, resp); err != nil {
		return nil, err
	}
	counts, err := validatePlanFiles(req, resp.RulesFiles, installed)
	if err != nil {
		return nil, err
	}
	if err := validatePlanConfig(resp.Config); err != nil {
		return nil, err
	}
	return counts, nil
}

func validatePlanHeader(resp ConfigureResponse) error {
	if resp.Version != ConfigureVersion {
		return planFail("version", "version %d, want %d", resp.Version, ConfigureVersion)
	}
	if resp.Status != "ok" && resp.Status != "refused" {
		return planFail("status", "status %q is not ok or refused", resp.Status)
	}
	if utf8.RuneCountInString(resp.Summary) > configureMaxSummary {
		return planFail("summary", "summary is longer than %d characters", configureMaxSummary)
	}
	if len(resp.Notes) > configureMaxNotes {
		return planFail("notes", "more than %d notes", configureMaxNotes)
	}
	for _, n := range resp.Notes {
		if utf8.RuneCountInString(n) > configureMaxNote {
			return planFail("notes", "a note is longer than %d characters", configureMaxNote)
		}
	}
	return nil
}

func validatePlanLists(req ConfigureRequest, resp ConfigureResponse) error {
	if len(resp.Presets) > configureMaxPresets {
		return planFail("presets", "more than %d presets", configureMaxPresets)
	}
	seen := map[string]bool{}
	for _, p := range resp.Presets {
		if (p != "minimal" && p != "strict") || seen[p] {
			return planFail("presets", "preset %q is unknown or repeated", p)
		}
		seen[p] = true
	}
	if len(resp.AgentHosts) > configureMaxHosts {
		return planFail("agent_hosts", "more than %d agent hosts", configureMaxHosts)
	}
	detected := map[string]bool{}
	for _, h := range req.Profile.AgentHosts {
		detected[h] = true
	}
	for _, h := range resp.AgentHosts {
		if !detected[h] {
			return planFail("agent_hosts", "agent host %q was not detected on this machine", h)
		}
	}
	return nil
}

func validatePlanFiles(req ConfigureRequest, files []ConfigureRulesFile, installed ConfigureInstalled) ([]int, error) {
	if len(files) > ConfigureMaxRulesFiles {
		return nil, planFail("rules_files", "more than %d rules files", ConfigureMaxRulesFiles)
	}
	ids := make(map[string]bool, len(installed.IDs)+len(req.Profile.ExistingRuleIDs))
	for _, id := range append(append([]string{}, installed.IDs...), req.Profile.ExistingRuleIDs...) {
		ids[id] = true
	}
	names := map[string]bool{}
	for _, n := range req.Profile.ExistingRuleFiles {
		names[n] = true
	}
	counts := make([]int, 0, len(files))
	for _, f := range files {
		if err := validatePlanFileMeta(f, names); err != nil {
			return nil, err
		}
		names[f.Name] = true
		n, err := validatePlanRules(f, ids, installed)
		if err != nil {
			return nil, err
		}
		counts = append(counts, n)
	}
	return counts, nil
}

func validatePlanFileMeta(f ConfigureRulesFile, names map[string]bool) error {
	switch {
	case !configureRulesFileNameRe.MatchString(f.Name):
		return planFail("file_name", "file name %q does not match ai-<name>.rules", f.Name)
	case names[f.Name]:
		return planFail("file_name", "file %q exists or is repeated", f.Name)
	case len(f.Text) > ConfigureMaxRulesFileBytes:
		return planFail("file_size", "%s is longer than %d bytes", f.Name, ConfigureMaxRulesFileBytes)
	case utf8.RuneCountInString(f.Why) > configureMaxWhy:
		return planFail("file_why", "the reason of %s is longer than %d characters", f.Name, configureMaxWhy)
	case !utf8.ValidString(f.Text):
		return planFail("rules_text", "%s is not valid UTF-8", f.Name)
	}
	return nil
}

func validatePlanRules(f ConfigureRulesFile, ids map[string]bool, installed ConfigureInstalled) (int, error) {
	_, _, parsed := Diagnose(f.Text, f.Name)
	for _, pr := range parsed {
		if err := validatePlanRegexes(f.Name, pr); err != nil {
			return 0, err
		}
	}
	if problems := ValidateRulesText(f.Text); len(problems) > 0 {
		return 0, planFail("rules_text", "%s: %s", f.Name, problems[0])
	}
	for _, pr := range parsed {
		if err := validatePlanRule(f.Name, pr, installed); err != nil {
			return 0, err
		}
		if ids[pr.ID] {
			return 0, planFail("rule_id", "%s: rule id %q is already in use", f.Name, pr.ID)
		}
		ids[pr.ID] = true
	}
	return len(parsed), nil
}

func validatePlanRegexes(file string, pr rules.ParsedRule) error {
	for _, group := range pr.Groups {
		for _, cond := range group.Conditions {
			op := patternOperator(cond)
			if op != "REGEX" && op != "LINE_REGEX" {
				continue
			}
			if why := configureRegexProblem(cond.Value); why != "" {
				return planFail("rule_regex", "%s: rule %q has a %s pattern %q that the engine cannot run as written (%s)",
					file, pr.ID, op, truncatePattern(cond.Value), why)
			}
		}
	}
	return nil
}

func configureRegexProblem(pattern string) string {
	compiled, err := nfaregex.Compile(pattern)
	switch {
	case err != nil:
		if why := nfaregex.UnsafeReason(pattern); why != "" {
			return why
		}
		return err.Error()
	case compiled == nil || compiled.IsFailSecure():
		return "the engine runs it fail secure"
	}
	return configureEscapeProblem(pattern)
}

func configureEscapeProblem(pattern string) string {
	operand := false
	for i := 0; i < len(pattern); {
		var why string
		i, operand, why = configureScanStep(pattern, i, operand)
		if why != "" {
			return why
		}
	}
	return ""
}

func configureScanStep(pattern string, i int, operand bool) (next int, nextOperand bool, why string) {
	switch ch := pattern[i]; ch {
	case '\\':
		if i+1 < len(pattern) {
			why = configureEscapeWhy(pattern[i+1], false)
		}
		return i + 2, true, why
	case '[':
		next, why = configureClassProblem(pattern, i)
		return next, true, why
	case '{':
		return configureBraceStep(pattern, i, operand)
	case '*', '+', '?':
		if !operand {
			return i + 1, false, configureLoneRepeatWhy(ch)
		}
		return i + 1, false, ""
	case '(':
		return configureGroupOpen(pattern, i), false, ""
	case '|':
		return i + 1, false, ""
	}
	return i + 1, true, ""
}

func configureBraceStep(pattern string, i int, operand bool) (next int, nextOperand bool, why string) {
	next, repeat := braceRepeat(pattern, i)
	switch {
	case !repeat:
		return next, false, `the engine drops a "{...}" that is not {n}, {n,} or {n,m} (or reads a "{" with nothing before it as a literal): escape the brace as \{`
	case !operand:
		return next, false, configureLoneRepeatWhy('{')
	}
	return next, false, ""
}

func configureGroupOpen(pattern string, i int) int {
	i++
	if i < len(pattern) && pattern[i] == '?' {
		i += 2
		if i-1 < len(pattern) && pattern[i-1] == 's' {
			i++
		}
	}
	return i
}

func configureLoneRepeatWhy(op byte) string {
	return `the engine reads a "` + string(op) + `" that has nothing to repeat (a lazy form such as a+? ` +
		`or a doubled operator) as the literal character, not as a repeat: remove it or escape it`
}

func configureClassProblem(pattern string, start int) (int, string) {
	i := start + 1
	if i < len(pattern) && pattern[i] == '!' {
		return len(pattern), `the engine negates a class that starts with "[!"`
	}
	if i < len(pattern) && pattern[i] == '^' {
		i++
	}
	for first := true; i < len(pattern); first = false {
		next, done, why := configureClassStep(pattern, i, first)
		if why != "" {
			return len(pattern), why
		}
		if done {
			return next, ""
		}
		i = next
	}
	return len(pattern), ""
}

func configureClassStep(pattern string, i int, first bool) (next int, done bool, why string) {
	switch {
	case pattern[i] == ']' && !first:
		return i + 1, true, ""
	case pattern[i] == '[' && i+1 < len(pattern) && pattern[i+1] == ':':
		return i, false, `the engine has no "[:alpha:]" class: it reads "[:" as plain members`
	}
	next, why = configureClassMember(pattern, i)
	return next, false, why
}

func configureClassMember(pattern string, i int) (next int, why string) {
	lo, next := configureClassByte(pattern, i)
	if why := configureClassEscapeWhy(pattern, i); why != "" {
		return next, why
	}
	if configureIsShorthandAt(pattern, i) || !configureRangeDashAt(pattern, next) {
		return next, ""
	}
	hi, after := configureClassByte(pattern, next+1)
	if why := configureClassEscapeWhy(pattern, next+1); why != "" {
		return after, why
	}
	if lo > hi {
		return after, `the engine keeps the reversed class range "` + pattern[i:after] +
			`" as a class that never matches: write the range low to high`
	}
	return after, ""
}

func configureIsShorthandAt(pattern string, i int) bool {
	return pattern[i] == '\\' && i+1 < len(pattern) && strings.IndexByte("sSwWdD", pattern[i+1]) >= 0
}

func configureRangeDashAt(pattern string, i int) bool {
	return i+1 < len(pattern) && pattern[i] == '-' && pattern[i+1] != ']'
}

func configureClassByte(pattern string, i int) (b byte, next int) {
	if pattern[i] != '\\' || i+1 >= len(pattern) {
		return pattern[i], i + 1
	}
	switch pattern[i+1] {
	case 'n':
		return '\n', i + 2
	case 'r':
		return '\r', i + 2
	case 't':
		return '\t', i + 2
	}
	return pattern[i+1], i + 2
}

func configureClassEscapeWhy(pattern string, i int) string {
	if pattern[i] != '\\' || i+1 >= len(pattern) {
		return ""
	}
	return configureEscapeWhy(pattern[i+1], true)
}

func configureEscapeWhy(b byte, inClass bool) string {
	if configureEscapeAllowed(b, inClass) {
		return ""
	}
	if b >= '1' && b <= '9' {
		return `the engine has no backreference: it reads \` + string(b) + ` as the literal digit ` + string(b)
	}
	where := "outside a class"
	if inClass {
		where = "in a class"
	}
	return fmt.Sprintf(`the engine does not read \%c as an escape %s: it reads a plain letter or digit`, b, where)
}

func configureEscapeAllowed(b byte, inClass bool) bool {
	if strings.IndexByte("nrtsSwWdD", b) >= 0 {
		return true
	}
	if b == 'b' {
		return !inClass
	}
	isAlnum := b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	return b >= ' ' && b <= '~' && !isAlnum
}

func validatePlanRule(file string, pr rules.ParsedRule, installed ConfigureInstalled) error {
	if installed.KernelID != nil && installed.KernelID(pr.ID) {
		return planFail("rule_id", "%s: rule id %q is a sealed kernel rule id", file, pr.ID)
	}
	if pr.Ambient || pr.Context != "" {
		return planFail("rule_context", "%s: rule %q puts text in the agent session (AMBIENT or CONTEXT)", file, pr.ID)
	}
	if err := validatePlanRuleExec(file, pr); err != nil {
		return err
	}
	if err := validatePlanRuleActions(file, pr); err != nil {
		return err
	}
	return validateRuleShadow(file, pr, installed)
}

func validatePlanRuleExec(file string, pr rules.ParsedRule) error {
	if pr.Run != "" || pr.Webhook != "" || pr.Substitute != "" {
		return planFail("rule_exec", "%s: rule %q runs a command, calls a webhook or substitutes input", file, pr.ID)
	}
	for _, b := range pr.Branches {
		if b.Substitute != "" {
			return planFail("rule_exec", "%s: rule %q substitutes input", file, pr.ID)
		}
	}
	return nil
}

func validatePlanRuleActions(file string, pr rules.ParsedRule) error {
	for _, d := range govguard.RuleDecisions(pr) {
		if !configureDecisionOK(d) {
			return planFail("rule_action", "%s: rule %q has the action %q (only DENY, ASK and LOG are allowed)", file, pr.ID, d)
		}
	}
	return nil
}

func validateRuleShadow(file string, pr rules.ParsedRule, installed ConfigureInstalled) error {
	for _, d := range govguard.RuleDecisions(pr) {
		if why := installed.shadows(d, pr.Priority); why != "" {
			return planFail("rule_shadow", "%s: rule %q (%s): %s", file, pr.ID, d, why)
		}
	}
	return nil
}

func CheckConfigureShadowFloor(text, file string, installed ConfigureInstalled) error {
	errs, _, parsed := Diagnose(text, file)
	if len(errs) > 0 {
		return planFail("rules_text", "%s: %s", file, errs[0].Error())
	}
	if len(parsed) == 0 {
		return planFail("rules_text", "%s: no rules were produced", file)
	}
	for _, pr := range parsed {
		if err := validateRuleShadow(file, pr, installed); err != nil {
			return err
		}
	}
	return nil
}

func configureDecisionOK(decision string) bool {
	return decision == "block" || decision == "ask" || decision == "log"
}

func validatePlanConfig(settings []ConfigureSetting) error {
	if len(settings) > len(configureAllowedKeys) {
		return planFail("config_key", "more than %d config changes", len(configureAllowedKeys))
	}
	seen := map[string]bool{}
	for _, s := range settings {
		valueOK, known := configureAllowedKeys[s.Key]
		if !known || seen[s.Key] {
			return planFail("config_key", "config key %q is not allowed or is repeated", s.Key)
		}
		seen[s.Key] = true
		if !valueOK(s.Value) {
			return planFail("config_value", "the value of %s is not allowed", s.Key)
		}
	}
	return nil
}

func configureOneOf(v any, allowed ...string) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	for _, a := range allowed {
		if s == a {
			return true
		}
	}
	return false
}

func configureIsBool(v any) bool {
	_, ok := v.(bool)
	return ok
}

var configureAllowedKeys = map[string]func(any) bool{
	"hook.ask_mode":               func(v any) bool { return configureOneOf(v, "native", "tty", "dashboard") },
	"hook.session_banner":         configureIsBool,
	"hook.rule_write_enforcement": func(v any) bool { b, ok := v.(bool); return ok && b },
	"autopilot.trust_tier":        func(v any) bool { return configureOneOf(v, "certified-signed", "official-only") },
	"autopilot.insights":          configureIsBool,
}
