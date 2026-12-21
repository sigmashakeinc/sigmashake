package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/hostguard"
)

const DefaultClaudeAccountID = "default"

const (
	claudeRegistryVersion        = 1
	defaultClaudeContinuePrompt  = "continue"
	maxClaudeContinuePromptBytes = 500
	maxClaudeAccountLabelBytes   = 64
	claudeAccountDefaultLabel    = "Default"
	claudeSettingsFile           = "settings.json"
)

var claudeAccountIDPattern = lazyRe(`^[a-z0-9][a-z0-9-]{0,31}$`)

func ValidClaudeAccountID(id string) bool { return claudeAccountIDPattern().MatchString(id) }

var (
	ErrClaudeAccountNotFound   = errors.New("claude account not found")
	ErrClaudeAccountExists     = errors.New("claude account already exists")
	ErrClaudeAccountInvalid    = errors.New("invalid claude account request")
	ErrClaudeAccountDefault    = errors.New("operation not allowed on the default claude account")
	ErrClaudeAccountUngoverned = errors.New("claude account is not governed")
)

var claudeSharedEntries = []string{
	claudeSettingsFile, "CLAUDE.md", "skills", "agents", "commands", "plugins",
	"hooks", "output-styles", "projects", "todos", "file-history", "plans",
	"shell-snapshots", "session-env",
}

var (
	claudeSymlink     = os.Symlink
	claudeKeychain    = ccusage.KeychainPlan
	claudeUsageLookup = func(configDir string) ccusage.Detail {
		return ccusage.ForConfigDir(configDir).DetailAsync()
	}
	claudeUsageCachedLookup = func(configDir string) ccusage.Detail {
		return ccusage.ForConfigDir(configDir).Cached()
	}
)

func SetClaudeKeychainForTest(f func(configDir string) (found bool, plan string)) (restore func()) {
	prev := claudeKeychain
	claudeKeychain = f
	return func() { claudeKeychain = prev }
}

//goperf:ignore GP001 wire key order
type ClaudeAccount struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	ConfigDir      string `json:"configDir"`
	Enabled        bool   `json:"enabled"`
	Order          int    `json:"order"`
	ExhaustedUntil int64  `json:"exhaustedUntil,omitempty"`
	LastLimitAt    int64  `json:"lastLimitAt,omitempty"`
	ExhaustedKind  string `json:"exhaustedKind,omitempty"`
	LastPrimeAt    int64  `json:"lastPrimeAt,omitempty"`
	PrimeFailedAt  int64  `json:"primeFailedAt,omitempty"`
	LastResort     bool   `json:"lastResort,omitempty"`
}

type ClaudeAccountSettings struct {
	AutoSwitch         bool                      `json:"autoSwitch"`
	ContinuePrompt     string                    `json:"continuePrompt"`
	DefaultAccount     string                    `json:"defaultAccount"`
	Stagger            ClaudeStaggerSettings     `json:"stagger"`
	Rebalance          ClaudeRebalanceSettings   `json:"rebalance"`
	AgentBudget        ClaudeAgentBudgetSettings `json:"agentBudget"`
	NewSessionDefaults ClaudeNewSessionDefaults  `json:"newSessionDefaults"`
	WatchdogRepair     *bool                     `json:"watchdogRepair,omitempty"`
	Advisor            *string                   `json:"advisor,omitempty"`
}

func (s ClaudeAccountSettings) WatchdogRepairOn() bool {
	return s.WatchdogRepair == nil || *s.WatchdogRepair
}

type ClaudeAccountPatch struct {
	Label      *string `json:"label"`
	Enabled    *bool   `json:"enabled"`
	Order      *int    `json:"order"`
	LastResort *bool   `json:"lastResort"`
}

type ClaudeAccountIdentity struct {
	SignedIn bool   `json:"signedIn"`
	Email    string `json:"email,omitempty"`
	Plan     string `json:"plan,omitempty"`
}

//goperf:ignore GP001 wire key order
type claudeAccountRecord struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Enabled        bool   `json:"enabled"`
	Order          int    `json:"order"`
	ExhaustedUntil int64  `json:"exhaustedUntil,omitempty"`
	LastLimitAt    int64  `json:"lastLimitAt,omitempty"`
	ExhaustedKind  string `json:"exhaustedKind,omitempty"`
	LastPrimeAt    int64  `json:"lastPrimeAt,omitempty"`
	PrimeFailedAt  int64  `json:"primeFailedAt,omitempty"`
	LastResort     bool   `json:"lastResort,omitempty"`
}

type claudeRegistryFile struct {
	Version  int                    `json:"version"`
	Accounts []claudeAccountRecord  `json:"accounts"`
	Settings *ClaudeAccountSettings `json:"settings,omitempty"`
}

func defaultClaudeAccountSettings() *ClaudeAccountSettings {
	off := false
	return &ClaudeAccountSettings{AutoSwitch: true, ContinuePrompt: defaultClaudeContinuePrompt, Stagger: ClaudeStaggerSettings{Enabled: &off}, Rebalance: ClaudeRebalanceSettings{}.normalized(), AgentBudget: ClaudeAgentBudgetSettings{}.normalized()}
}

func defaultClaudeRecord() claudeAccountRecord {
	return claudeAccountRecord{ID: DefaultClaudeAccountID, Enabled: true}
}

type ClaudeAccountStore struct {
	mu             sync.Mutex
	registryPath   string
	accountsRoot   string
	claudeHome     string
	homeClaudeJSON string
	goos           string
	now            func() time.Time
}

func NewClaudeAccountStore(registryPath, accountsRoot, claudeHome, homeClaudeJSON string) *ClaudeAccountStore {
	for _, p := range []string{registryPath, accountsRoot, claudeHome, homeClaudeJSON} {
		hostguard.Check(p)
	}
	return &ClaudeAccountStore{
		registryPath:   registryPath,
		accountsRoot:   accountsRoot,
		claudeHome:     claudeHome,
		homeClaudeJSON: homeClaudeJSON,
		goos:           runtime.GOOS,
		now:            time.Now,
	}
}

var (
	defaultClaudeStoreMu sync.Mutex
	defaultClaudeStore   *ClaudeAccountStore
)

func DefaultClaudeAccountStore() *ClaudeAccountStore {
	defaultClaudeStoreMu.Lock()
	defer defaultClaudeStoreMu.Unlock()
	if defaultClaudeStore == nil {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			home = config.Home()
		}
		defaultClaudeStore = NewClaudeAccountStore(
			filepath.Join(config.Dir(), "terminal", "claude-accounts.json"),
			filepath.Join(config.Dir(), "claude-accounts"),
			filepath.Join(home, ".claude"),
			filepath.Join(home, ".claude.json"),
		)
	}
	return defaultClaudeStore
}

func cleanClaudeText(field, s string, maxBytes int) (string, error) {
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("%w: %s must be valid UTF-8", ErrClaudeAccountInvalid, field)
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return "", fmt.Errorf("%w: %s must not contain control characters", ErrClaudeAccountInvalid, field)
		}
	}
	t := strings.TrimSpace(s)
	if t == "" || len(t) > maxBytes {
		return "", fmt.Errorf("%w: %s must be 1-%d bytes", ErrClaudeAccountInvalid, field, maxBytes)
	}
	return t, nil
}

func freshClaudeRegistry() claudeRegistryFile {
	return claudeRegistryFile{
		Version:  claudeRegistryVersion,
		Accounts: []claudeAccountRecord{defaultClaudeRecord()},
		Settings: defaultClaudeAccountSettings(),
	}
}

func parseClaudeRegistry(data []byte) (claudeRegistryFile, error) {
	var reg claudeRegistryFile
	if err := json.Unmarshal(data, &reg); err != nil {
		return reg, err
	}
	if reg.Version != claudeRegistryVersion {
		return reg, fmt.Errorf("unsupported registry version %d", reg.Version)
	}
	seen, err := parseClaudeRegistryAccounts(&reg)
	if err != nil {
		return reg, err
	}
	if !seen[DefaultClaudeAccountID] {
		reg.Accounts = append([]claudeAccountRecord{defaultClaudeRecord()}, reg.Accounts...)
	}
	parseClaudeRegistrySettings(&reg)
	return reg, nil
}

func parseClaudeRegistryAccounts(reg *claudeRegistryFile) (map[string]bool, error) {
	seen := make(map[string]bool, len(reg.Accounts))
	for i := range reg.Accounts {
		r := &reg.Accounts[i]
		if !ValidClaudeAccountID(r.ID) {
			return seen, fmt.Errorf("invalid account id %q", r.ID)
		}
		if seen[r.ID] {
			return seen, fmt.Errorf("duplicate account id %q", r.ID)
		}
		seen[r.ID] = true
		if r.ID == DefaultClaudeAccountID {
			r.Label = ""
			continue
		}
		label, err := cleanClaudeText("label", r.Label, maxClaudeAccountLabelBytes)
		if err != nil {
			return seen, fmt.Errorf("account %q: %w", r.ID, err)
		}
		r.Label = label
	}
	return seen, nil
}

func parseClaudeRegistrySettings(reg *claudeRegistryFile) {
	if reg.Settings == nil {
		reg.Settings = defaultClaudeAccountSettings()
	} else if p, err := cleanClaudeText("continuePrompt", reg.Settings.ContinuePrompt, maxClaudeContinuePromptBytes); err != nil {
		reg.Settings.ContinuePrompt = defaultClaudeContinuePrompt
	} else {
		reg.Settings.ContinuePrompt = p
	}
	if reg.Settings.DefaultAccount != "" && indexOfClaudeRecord(reg.Accounts, reg.Settings.DefaultAccount) < 0 {
		reg.Settings.DefaultAccount = ""
	}
	reg.Settings.Stagger = reg.Settings.Stagger.normalized()
	if !validStaggerGap(reg.Settings.Stagger.GapMinutes) {
		reg.Settings.Stagger.GapMinutes = 0
	}
	reg.Settings.Rebalance = reg.Settings.Rebalance.normalized()
	reg.Settings.AgentBudget = reg.Settings.AgentBudget.normalized()
	reg.Settings.NewSessionDefaults = reg.Settings.NewSessionDefaults.normalized()
	normalizeStoredAdvisor(reg.Settings)
}

func (s *ClaudeAccountStore) load() (claudeRegistryFile, error) {
	data, err := os.ReadFile(s.registryPath)
	if os.IsNotExist(err) {
		return freshClaudeRegistry(), nil
	}
	if err != nil {
		return claudeRegistryFile{}, fmt.Errorf("claude accounts: read registry: %w", err)
	}
	reg, perr := parseClaudeRegistry(data)
	if perr == nil {
		return reg, nil
	}
	bad := fmt.Sprintf("%s.corrupt-%d", s.registryPath, s.now().UnixNano())
	if err := os.Rename(s.registryPath, bad); err != nil {
		return claudeRegistryFile{}, fmt.Errorf("claude accounts: registry corrupt (%v) and could not be quarantined: %w", perr, err)
	}
	log.Printf("[terminal/claude-accounts] registry unreadable (%v) — quarantined to %s, starting fresh", perr, bad)
	return freshClaudeRegistry(), nil
}

func (s *ClaudeAccountStore) save(reg claudeRegistryFile) error {
	reg.Version = claudeRegistryVersion
	data, _ := json.MarshalIndent(reg, "", "  ")
	return writeClaudeFileAtomic(s.registryPath, append(data, '\n'))
}

func writeClaudeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("claude accounts: create %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("claude accounts: write tmp: %w", err)
	}
	if _, err := fileWrite(f, data); err != nil {
		_ = fileClose(f)
		_ = os.Remove(tmp)
		return fmt.Errorf("claude accounts: write tmp: %w", err)
	}
	if err := fileSync(f); err != nil {
		_ = fileClose(f)
		_ = os.Remove(tmp)
		return fmt.Errorf("claude accounts: fsync tmp: %w", err)
	}
	if err := fileClose(f); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("claude accounts: close tmp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("claude accounts: rename registry: %w", err)
	}
	syncManifestDir(dir)
	return nil
}

func indexOfClaudeRecord(recs []claudeAccountRecord, id string) int {
	for i := range recs {
		if recs[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *ClaudeAccountStore) account(r claudeAccountRecord) ClaudeAccount {
	a := ClaudeAccount{
		ID: r.ID, Label: r.Label, Enabled: r.Enabled, Order: r.Order,
		ExhaustedUntil: r.ExhaustedUntil, LastLimitAt: r.LastLimitAt, ExhaustedKind: r.ExhaustedKind,
		LastPrimeAt: r.LastPrimeAt, PrimeFailedAt: r.PrimeFailedAt,
		LastResort: r.LastResort,
	}
	if r.ID == DefaultClaudeAccountID {
		a.Label = claudeAccountDefaultLabel
		if id := s.Identity(a); id.SignedIn && id.Email != "" {
			a.Label = id.Email
		}
		return a
	}
	a.ConfigDir = filepath.Join(s.accountsRoot, r.ID)
	return a
}

func (s *ClaudeAccountStore) List() ([]ClaudeAccount, error) {
	s.mu.Lock()
	reg, err := s.load()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make([]ClaudeAccount, 0, len(reg.Accounts))
	for _, r := range reg.Accounts {
		out = append(out, s.account(r))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *ClaudeAccountStore) Get(id string) (ClaudeAccount, error) {
	s.mu.Lock()
	reg, err := s.load()
	s.mu.Unlock()
	if err != nil {
		return ClaudeAccount{}, err
	}
	i := indexOfClaudeRecord(reg.Accounts, id)
	if i < 0 {
		return ClaudeAccount{}, fmt.Errorf("%w: %q", ErrClaudeAccountNotFound, id)
	}
	return s.account(reg.Accounts[i]), nil
}

func (s *ClaudeAccountStore) Add(id, label string) (ClaudeAccount, error) {
	if !ValidClaudeAccountID(id) {
		return ClaudeAccount{}, fmt.Errorf("%w: id must match ^[a-z0-9][a-z0-9-]{0,31}$", ErrClaudeAccountInvalid)
	}
	if id == DefaultClaudeAccountID {
		return ClaudeAccount{}, fmt.Errorf("%w: %w: %q is reserved", ErrClaudeAccountExists, ErrClaudeAccountDefault, id)
	}
	label, err := cleanClaudeText("label", label, maxClaudeAccountLabelBytes)
	if err != nil {
		return ClaudeAccount{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.load()
	if err != nil {
		return ClaudeAccount{}, err
	}
	if indexOfClaudeRecord(reg.Accounts, id) >= 0 {
		return ClaudeAccount{}, fmt.Errorf("%w: %q", ErrClaudeAccountExists, id)
	}
	next := 0
	for _, r := range reg.Accounts {
		if r.Order > next {
			next = r.Order
		}
	}
	if err := s.provision(id); err != nil {
		return ClaudeAccount{}, err
	}
	rec := claudeAccountRecord{ID: id, Label: label, Enabled: true, Order: next + 1}
	reg.Accounts = append(reg.Accounts, rec)
	if err := s.save(reg); err != nil {
		return ClaudeAccount{}, err
	}
	return s.account(rec), nil
}

func (s *ClaudeAccountStore) mutate(id string, fn func(*claudeAccountRecord) error) (claudeAccountRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.load()
	if err != nil {
		return claudeAccountRecord{}, err
	}
	i := indexOfClaudeRecord(reg.Accounts, id)
	if i < 0 {
		return claudeAccountRecord{}, fmt.Errorf("%w: %q", ErrClaudeAccountNotFound, id)
	}
	if err := fn(&reg.Accounts[i]); err != nil {
		return claudeAccountRecord{}, err
	}
	if err := s.save(reg); err != nil {
		return claudeAccountRecord{}, err
	}
	return reg.Accounts[i], nil
}

func (s *ClaudeAccountStore) Update(id string, p ClaudeAccountPatch) (ClaudeAccount, error) {
	label, err := cleanClaudePatchLabel(p)
	if err != nil {
		return ClaudeAccount{}, err
	}
	if p.Order != nil && *p.Order < 0 {
		return ClaudeAccount{}, fmt.Errorf("%w: order must be >= 0", ErrClaudeAccountInvalid)
	}
	rec, err := s.mutate(id, func(r *claudeAccountRecord) error {
		return applyClaudeAccountPatch(r, p, label)
	})
	if err != nil {
		return ClaudeAccount{}, err
	}
	return s.account(rec), nil
}

func cleanClaudePatchLabel(p ClaudeAccountPatch) (string, error) {
	if p.Label == nil {
		return "", nil
	}
	return cleanClaudeText("label", *p.Label, maxClaudeAccountLabelBytes)
}

func applyClaudeAccountPatch(r *claudeAccountRecord, p ClaudeAccountPatch, label string) error {
	if p.Label != nil {
		if r.ID == DefaultClaudeAccountID {
			return fmt.Errorf("%w: its label is the signed-in email", ErrClaudeAccountDefault)
		}
		r.Label = label
	}
	if p.Enabled != nil {
		r.Enabled = *p.Enabled
	}
	if p.Order != nil {
		r.Order = *p.Order
	}
	if p.LastResort != nil {
		r.LastResort = *p.LastResort
	}
	return nil
}

func (s *ClaudeAccountStore) Delete(id string) error {
	if id == DefaultClaudeAccountID {
		return fmt.Errorf("%w: it cannot be deleted", ErrClaudeAccountDefault)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.load()
	if err != nil {
		return err
	}
	i := indexOfClaudeRecord(reg.Accounts, id)
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrClaudeAccountNotFound, id)
	}
	reg.Accounts = append(reg.Accounts[:i], reg.Accounts[i+1:]...)
	if reg.Settings != nil && reg.Settings.DefaultAccount == id {
		reg.Settings.DefaultAccount = ""
	}
	return s.save(reg)
}

func (s *ClaudeAccountStore) MarkExhausted(id string, until, at time.Time) error {
	return s.markExhausted(id, until, at, false)
}

func (s *ClaudeAccountStore) MarkExhaustedFallback(id string, until, at time.Time) error {
	return s.markExhausted(id, until, at, true)
}

func (s *ClaudeAccountStore) markExhausted(id string, until, at time.Time, fallback bool) error {
	if until.IsZero() {
		return fmt.Errorf("%w: exhausted-until must be set", ErrClaudeAccountInvalid)
	}
	ref := at
	if ref.IsZero() {
		ref = s.now()
	}
	apply := func(r *claudeAccountRecord) error {
		return markExhaustedApply(r, until, at, ref, fallback)
	}
	if _, err := s.mutate(id, apply); err != nil {
		return err
	}
	for _, twin := range s.sameEmailIDs(id) {
		if _, err := s.mutate(twin, apply); err != nil {
			log.Printf("[terminal/claude-accounts] mark twin %q of %q exhausted: %v", twin, id, err)
		}
	}
	return nil
}

func markExhaustedApply(r *claudeAccountRecord, until, at, ref time.Time, fallback bool) error {
	markExhaustedLegacyKind(r)
	if !fallback || r.ExhaustedUntil <= ref.UnixMilli() {
		r.ExhaustedUntil = until.UnixMilli()
		r.ExhaustedKind = claudeMarkReal
		if fallback {
			r.ExhaustedKind = claudeMarkFallback
		}
	}
	if !at.IsZero() {
		r.LastLimitAt = at.UnixMilli()
	}
	return nil
}

func markExhaustedLegacyKind(r *claudeAccountRecord) {
	if r.ExhaustedKind == "" && r.ExhaustedUntil != 0 {
		r.ExhaustedKind = claudeMarkReal
		if r.LastLimitAt != 0 && r.ExhaustedUntil-r.LastLimitAt == claudeExhaustedFallback.Milliseconds() {
			r.ExhaustedKind = claudeMarkFallback
		}
	}
}

func claudeEmailKey(id ClaudeAccountIdentity) string {
	if !id.SignedIn {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(id.Email))
}

func (s *ClaudeAccountStore) sameEmailIDs(id string) []string {
	accts, err := s.List()
	if err != nil {
		return nil
	}
	keys := make(map[string]string, len(accts))
	for _, a := range accts {
		keys[a.ID] = claudeEmailKey(s.Identity(a))
	}
	var out []string
	for _, a := range accts {
		if a.ID != id && keys[id] != "" && keys[a.ID] == keys[id] {
			out = append(out, a.ID)
		}
	}
	return out
}

func (s *ClaudeAccountStore) ClearExhausted(id string) error {
	_, err := s.mutate(id, func(r *claudeAccountRecord) error {
		r.ExhaustedUntil, r.ExhaustedKind = 0, ""
		return nil
	})
	return err
}

func (s *ClaudeAccountStore) Settings() (ClaudeAccountSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.load()
	if err != nil {
		return ClaudeAccountSettings{}, err
	}
	return *reg.Settings, nil
}

func (st *ClaudeAccountSettings) normalizeTuning() error {
	if err := st.Rebalance.validate(); err != nil {
		return err
	}
	st.Rebalance = st.Rebalance.normalized()
	if err := st.AgentBudget.validate(); err != nil {
		return err
	}
	st.AgentBudget = st.AgentBudget.normalized()
	if err := st.validateAdvisor(); err != nil {
		return err
	}
	return st.NewSessionDefaults.validate()
}

func (s *ClaudeAccountStore) SetSettings(st ClaudeAccountSettings) error {
	prompt, err := cleanClaudeText("continuePrompt", st.ContinuePrompt, maxClaudeContinuePromptBytes)
	if err != nil {
		return err
	}
	if CheckPromptForPOSIXTyping(prompt) != nil {
		return fmt.Errorf("%w: continuePrompt must not have a backslash directly before a single quote, or at its end", ErrClaudeAccountInvalid)
	}
	st.ContinuePrompt = prompt
	if st.DefaultAccount == DefaultClaudeAccountID {
		st.DefaultAccount = ""
	}
	if st.DefaultAccount != "" && !ValidClaudeAccountID(st.DefaultAccount) {
		return fmt.Errorf("%w: invalid default account id", ErrClaudeAccountInvalid)
	}
	if !validStaggerGap(st.Stagger.GapMinutes) {
		return fmt.Errorf("%w: stagger gapMinutes must be 0 (auto) or %d-%d", ErrClaudeAccountInvalid, staggerMinGapMinutes, staggerPeriodMinutes)
	}
	st.Stagger = st.Stagger.normalized()
	if err := st.normalizeTuning(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.load()
	if err != nil {
		return err
	}
	if st.DefaultAccount != "" && indexOfClaudeRecord(reg.Accounts, st.DefaultAccount) < 0 {
		return fmt.Errorf("%w: default account %q is not registered", ErrClaudeAccountInvalid, st.DefaultAccount)
	}
	reg.Settings = &st
	return s.save(reg)
}

func (s *ClaudeAccountStore) accountDir(a ClaudeAccount) (dir string, ok bool) {
	if a.ID == DefaultClaudeAccountID {
		return "", true
	}
	if !ValidClaudeAccountID(a.ID) {
		return "", false
	}
	return filepath.Join(s.accountsRoot, a.ID), true
}

func (s *ClaudeAccountStore) Provision(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.provision(id)
}

func (s *ClaudeAccountStore) provision(id string) error {
	if id == DefaultClaudeAccountID {
		return nil
	}
	if !ValidClaudeAccountID(id) {
		return fmt.Errorf("%w: id must match ^[a-z0-9][a-z0-9-]{0,31}$", ErrClaudeAccountInvalid)
	}
	dir := filepath.Join(s.accountsRoot, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("claude accounts: create %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("claude accounts: chmod %s: %w", dir, err)
	}
	var settingsErr error
	for _, name := range claudeSharedEntries {
		err := linkClaudeSharedEntry(filepath.Join(s.claudeHome, name), filepath.Join(dir, name))
		if err == nil {
			continue
		}
		if name == claudeSettingsFile {
			settingsErr = fmt.Errorf("claude accounts: %q: %w", id, err)
			continue
		}
		log.Printf("[terminal/claude-accounts] %s: %v (left as-is)", id, err)
	}
	s.seedClaudeJSON(dir)
	return settingsErr
}

func claudeLinkPointsTo(dst, src string) bool {
	fi, err := os.Lstat(dst)
	if err != nil {
		return false
	}
	if fi.Mode().IsRegular() {
		si, serr := os.Stat(src)
		return serr == nil && os.SameFile(fi, si)
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
		return false
	}
	a, errA := filepath.EvalSymlinks(dst)
	b, errB := filepath.EvalSymlinks(src)
	return errA == nil && errB == nil && a == b
}

func linkClaudeSharedEntry(src, dst string) error {
	if _, err := os.Lstat(src); err != nil {
		return nil
	}
	if claudeLinkPointsTo(dst, src) || (claudeLinkFallback && claudeSameFile(src, dst)) {
		return nil
	}
	if claudeLinkFallback {
		moveStaleClaudeSettingsCopy(src, dst)
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists and is not a link to %s; left untouched", dst, src)
	}
	if err := claudeSymlink(src, dst); err != nil {
		return linkClaudeSharedFailure(src, dst, err)
	}
	return nil
}

func linkClaudeSharedFailure(src, dst string, err error) error {
	if claudeLinkPointsTo(dst, src) {
		return nil
	}
	if !claudeLinkFallback {
		return fmt.Errorf("symlink %s: %w", dst, err)
	}
	if ferr := linkClaudeFallback(src, dst); ferr != nil {
		return fmt.Errorf("symlink %s: %v; fallback: %w", dst, err, ferr)
	}
	return nil
}

func moveStaleClaudeSettingsCopy(src, dst string) {
	fi, err := os.Lstat(dst)
	if err != nil || filepath.Base(dst) != claudeSettingsFile || !fi.Mode().IsRegular() || claudeSameFile(src, dst) {
		return
	}
	if err := os.Rename(dst, dst+".ssg-stale"); err != nil {
		log.Printf("[terminal/claude-accounts] cannot move the stale %s: %v", dst, err)
	}
}

type claudeSeed struct {
	HasCompletedOnboarding *bool                         `json:"hasCompletedOnboarding,omitempty"`
	Theme                  *string                       `json:"theme,omitempty"`
	MCPServers             json.RawMessage               `json:"mcpServers,omitempty"`
	Projects               map[string]*claudeSeedProject `json:"projects,omitempty"`
}

type claudeSeedProject struct {
	HasTrustDialogAccepted        *bool `json:"hasTrustDialogAccepted,omitempty"`
	HasCompletedProjectOnboarding *bool `json:"hasCompletedProjectOnboarding,omitempty"`
}

func (s *ClaudeAccountStore) seedClaudeJSON(dir string) {
	dst := filepath.Join(dir, ".claude.json")
	if _, err := os.Lstat(dst); err == nil {
		return
	}
	data, err := os.ReadFile(s.homeClaudeJSON)
	if err != nil {
		return
	}
	var seed claudeSeed
	if err := json.Unmarshal(data, &seed); err != nil {
		return
	}
	pruneClaudeSeed(&seed)
	if seed.HasCompletedOnboarding == nil && seed.Theme == nil && seed.MCPServers == nil && seed.Projects == nil {
		return
	}
	out, _ := json.Marshal(seed)
	writeClaudeSeed(dst, out)
}

func pruneClaudeSeed(seed *claudeSeed) {
	if t := bytes.TrimSpace(seed.MCPServers); len(t) == 0 || t[0] != '{' {
		seed.MCPServers = nil
	}
	for path, p := range seed.Projects {
		if p == nil || (p.HasTrustDialogAccepted == nil && p.HasCompletedProjectOnboarding == nil) {
			delete(seed.Projects, path)
		}
	}
	if len(seed.Projects) == 0 {
		seed.Projects = nil
	}
}

func writeClaudeSeed(dst string, out []byte) {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if !os.IsExist(err) {
			log.Printf("[terminal/claude-accounts] seed %s: %v", dst, err)
		}
		return
	}
	_, werr := f.Write(out)
	if cerr := f.Close(); werr != nil || cerr != nil {
		_ = os.Remove(dst)
		log.Printf("[terminal/claude-accounts] seed %s: write failed (%v / %v)", dst, werr, cerr)
	}
}

func (s *ClaudeAccountStore) VerifyGoverned(a ClaudeAccount) error {
	if a.ID == DefaultClaudeAccountID {
		return nil
	}
	dir, ok := s.accountDir(a)
	if !ok {
		return fmt.Errorf("%w: invalid account id %q", ErrClaudeAccountInvalid, a.ID)
	}
	src := filepath.Join(s.claudeHome, claudeSettingsFile)
	dst := filepath.Join(dir, claudeSettingsFile)
	fix := fmt.Sprintf("%s must symlink to %s — re-provision via ssg terminal settings → Claude accounts", dst, src)
	want, err := filepath.EvalSymlinks(src)
	if err != nil {
		return fmt.Errorf("%w: claude account %q is not governed: %s is unreadable (%v); %s", ErrClaudeAccountUngoverned, a.ID, src, err, fix)
	}
	got, err := filepath.EvalSymlinks(dst)
	if err != nil || (got != want && !(claudeLinkFallback && claudeSameFile(want, got))) {
		return fmt.Errorf("%w: claude account %q is not governed: %s", ErrClaudeAccountUngoverned, a.ID, fix)
	}
	return nil
}

type claudeIdentityJSON struct {
	OAuthAccount *struct {
		EmailAddress string `json:"emailAddress"`
	} `json:"oauthAccount"`
}

type claudeCredsJSON struct {
	ClaudeAiOauth *struct {
		SubscriptionType string `json:"subscriptionType"`
	} `json:"claudeAiOauth"`
}

func readClaudeJSONFile(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func (s *ClaudeAccountStore) Identity(a ClaudeAccount) ClaudeAccountIdentity {
	dir, ok := s.accountDir(a)
	if !ok {
		return ClaudeAccountIdentity{}
	}
	claudeJSON, creds := s.homeClaudeJSON, filepath.Join(s.claudeHome, ".credentials.json")
	if a.ID != DefaultClaudeAccountID {
		claudeJSON, creds = filepath.Join(dir, ".claude.json"), filepath.Join(dir, ".credentials.json")
	}
	var cfg claudeIdentityJSON
	hasOAuth := readClaudeJSONFile(claudeJSON, &cfg) == nil && cfg.OAuthAccount != nil
	fi, statErr := os.Stat(creds)
	hasCreds := statErr == nil && fi.Mode().IsRegular()

	id := ClaudeAccountIdentity{SignedIn: hasCreds}
	fileHasLogin := false
	if hasCreds {
		fileHasLogin = claudeCredsFilePlan(creds, &id)
	}
	if s.goos == "darwin" {
		claudeDarwinSignedIn(dir, hasCreds, hasOAuth, fileHasLogin, &id)
	}
	if !id.SignedIn {
		return id
	}
	if hasOAuth {
		id.Email = cfg.OAuthAccount.EmailAddress
	}
	return id
}

func claudeCredsFilePlan(creds string, id *ClaudeAccountIdentity) bool {
	var cj claudeCredsJSON
	if readClaudeJSONFile(creds, &cj) != nil || cj.ClaudeAiOauth == nil {
		return false
	}
	id.Plan = cj.ClaudeAiOauth.SubscriptionType
	return true
}

func claudeDarwinSignedIn(dir string, hasCreds, hasOAuth, fileHasLogin bool, id *ClaudeAccountIdentity) {
	if !fileHasLogin {
		found, plan := claudeKeychain(dir)
		if found {
			hasCreds = true
			id.Plan = plan
		}
	}
	id.SignedIn = hasCreds || hasOAuth
}

func (s *ClaudeAccountStore) Usage(a ClaudeAccount) ccusage.Detail {
	dir, ok := s.accountDir(a)
	if !ok {
		return ccusage.Detail{}
	}
	return claudeUsageLookup(dir)
}

func (s *ClaudeAccountStore) UsageCached(a ClaudeAccount) ccusage.Detail {
	dir, ok := s.accountDir(a)
	if !ok {
		return ccusage.Detail{}
	}
	return claudeUsageCachedLookup(dir)
}
