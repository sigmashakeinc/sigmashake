package cli

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

const hubHostsSection = "hub"

var errHubDiscontinued = errors.New("no hub server is configured. To use a hub server that you run, set SSG_HUB_API_URL")

func hubAPIBase() string {
	return os.Getenv("SSG_HUB_API_URL")
}

func hubAPIConfigured() bool {
	return hubAPIBase() != ""
}

const hubRulesMonorepo = "sigmashakeinc/rules"

func hubManifestURL() string {
	if v := os.Getenv("SSG_RULES_MANIFEST_URL"); v != "" {
		return v
	}
	return "https://raw.githubusercontent.com/" + hubRulesMonorepo + "/main/manifest.json"
}

func hubRulesRawBase() string {
	if v := os.Getenv("SSG_RULES_RAW_BASE"); v != "" {
		return v
	}
	return "https://raw.githubusercontent.com/" + hubRulesMonorepo + "/main"
}

const (
	hubAPITimeout       = 5 * time.Second
	hubManifestCacheTTL = 5 * time.Minute
	hubUserAgent        = "ssg-cli"
	hubGenesisInput     = "sigmashake-transparency-genesis"
)

var hubRulesetIDRe = lazyRe(`(?i)^[a-z0-9][a-z0-9-]{0,62}$`)

func hubManifestCachePath() string { return config.Path("rules-manifest.json") }

func hubPinsPath() string { return config.Path("hub-pins.json") }

func hubHostsPath() string { return config.Path("hosts.toml") }

func hubDefaultRulesDir() string {
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Join(cwd, ".sigmashake", "rules")
	}
	return filepath.Join(".sigmashake", "rules")
}

func hubConfiguredOrigin() string {
	u, err := url.Parse(hubAPIBase())
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func hubStripCredentialsOnRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req == nil || req.URL == nil || req.URL.Scheme+"://"+req.URL.Host != hubConfiguredOrigin() {
		if req != nil {
			req.Header.Del("Authorization")
		}
	}
	return nil
}

func hubHTTPClient() *http.Client {
	return &http.Client{Timeout: hubAPITimeout, CheckRedirect: hubStripCredentialsOnRedirect}
}

func hubGet(rawURL string, extraHeaders map[string]string) (*http.Response, error) {
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return nil, errHubDiscontinued
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", hubUserAgent)
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	return hubHTTPClient().Do(req)
}

func hubReadAuthToken() string {
	if envKey := os.Getenv("SSG_API_KEY"); envKey != "" {
		return envKey
	}

	data, err := os.ReadFile(hubHostsPath())
	if err != nil {
		return ""
	}

	return hubParseHostsCreds(string(data)).pick()
}

type hubHostsCreds struct {
	ssoToken, oauthToken, apiKey, ssoExpiresAt string
}

func hubParseHostsCreds(data string) hubHostsCreds {
	var creds hubHostsCreds
	inSection := false
	for _, rawLine := range strings.Split(data, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if in, ok := hubHostsSectionHeader(line); ok {
				inSection = in
			}
			continue
		}
		if !inSection {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		creds.set(key, hubParseTOMLValue(strings.TrimSpace(line[eq+1:])))
	}
	return creds
}

func hubHostsSectionHeader(line string) (in, ok bool) {
	end := strings.IndexByte(line, ']')
	if end < 0 {
		return false, false
	}
	section := strings.TrimSpace(line[1:end])
	return section == hubHostsSection, true
}

func (c *hubHostsCreds) set(key, val string) {
	switch key {
	case "sso_token":
		c.ssoToken = val
	case "oauth_token":
		c.oauthToken = val
	case "api_key":
		c.apiKey = val
	case "sso_expires_at":
		c.ssoExpiresAt = val
	}
}

func (c hubHostsCreds) pick() string {
	if c.ssoToken != "" && !c.ssoExpired() {
		return c.ssoToken
	}
	if c.oauthToken != "" {
		return c.oauthToken
	}
	return c.apiKey
}

func (c hubHostsCreds) ssoExpired() bool {
	if c.ssoExpiresAt == "" {
		return false
	}
	exp, perr := strconv.ParseInt(c.ssoExpiresAt, 10, 64)
	if perr != nil {
		return false
	}
	return time.Now().UnixMilli() > exp
}

func hubParseTOMLValue(raw string) string {
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') {
		q := raw[0]
		if i := strings.IndexByte(raw[1:], q); i >= 0 {
			return raw[1 : 1+i]
		}
	}
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(raw)
}

func hubSHA256Hex(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func hubVerifyEd25519(content, signatureHex, publicKeyHex string) (bool, error) {
	pubRaw, err := hex.DecodeString(publicKeyHex)
	if err != nil {
		return false, fmt.Errorf("public key is not valid hex: %w", err)
	}
	sig, err := hex.DecodeString(signatureHex)
	if err != nil {
		return false, fmt.Errorf("signature is not valid hex: %w", err)
	}

	var pub ed25519.PublicKey
	switch {
	case len(pubRaw) == ed25519.PublicKeySize:
		pub = ed25519.PublicKey(pubRaw)
	case len(pubRaw) > ed25519.PublicKeySize:
		pub = ed25519.PublicKey(pubRaw[len(pubRaw)-ed25519.PublicKeySize:])
	default:
		return false, fmt.Errorf("public key has unexpected length %d", len(pubRaw))
	}
	if len(sig) != ed25519.SignatureSize {
		return false, fmt.Errorf("signature has unexpected length %d", len(sig))
	}
	return ed25519.Verify(pub, []byte(content), sig), nil
}

type hubManifestSigningKey struct {
	Fingerprint  string `json:"fingerprint"`
	Alg          string `json:"alg"`
	PublicKeyHex string `json:"public_key_hex"`
}

type hubManifestRuleset struct {
	ID               string   `json:"id"`
	Path             string   `json:"path"`
	RulesPath        string   `json:"rules_path"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Technologies     []string `json:"technologies"`
	RuleCount        int      `json:"rule_count"`
	ContentHash      string   `json:"content_hash"`
	ContentSignature string   `json:"content_signature"`
	RequiredTier     string   `json:"required_tier"`
	Kind             string   `json:"kind"`
	UpdatedAt        string   `json:"updated_at"`
}

type hubManifest struct {
	Version           int                   `json:"version"`
	UpdatedAt         string                `json:"updated_at"`
	Repo              string                `json:"repo"`
	Ref               string                `json:"ref"`
	SigningKey        hubManifestSigningKey `json:"signing_key"`
	Rulesets          []hubManifestRuleset  `json:"rulesets"`
	EnvelopeSignature string                `json:"envelope_signature"`
}

func hubIsManifest(m *hubManifest) bool {
	if m == nil {
		return false
	}
	if m.SigningKey.Fingerprint == "" || m.SigningKey.PublicKeyHex == "" {
		return false
	}
	for _, rs := range m.Rulesets {
		if rs.ID == "" || rs.RulesPath == "" || rs.ContentHash == "" || rs.ContentSignature == "" {
			return false
		}
	}
	return true
}

type hubCachedManifest struct {
	FetchedAt int64        `json:"fetched_at"`
	Manifest  *hubManifest `json:"manifest"`
}

func hubReadManifestCache() *hubCachedManifest {
	data, err := os.ReadFile(hubManifestCachePath())
	if err != nil {
		return nil
	}
	var probe struct {
		FetchedAt json.Number  `json:"fetched_at"`
		Manifest  *hubManifest `json:"manifest"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil
	}
	fetchedAt, perr := probe.FetchedAt.Int64()
	if probe.FetchedAt == "" || perr != nil {
		return nil
	}
	if probe.Manifest == nil || !hubIsManifest(probe.Manifest) {
		return nil
	}
	return &hubCachedManifest{FetchedAt: fetchedAt, Manifest: probe.Manifest}
}

func hubWriteManifestCache(m *hubManifest) {
	_ = os.MkdirAll(filepath.Dir(hubManifestCachePath()), 0o755)
	entry := hubCachedManifest{FetchedAt: time.Now().UnixMilli(), Manifest: m}
	if data, err := json.Marshal(entry); err == nil {
		_ = os.WriteFile(hubManifestCachePath(), data, 0o644)
	}
}

func hubFetchManifestFrom(rawURL string) *hubManifest {
	resp, err := hubGet(rawURL, nil)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	var m hubManifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil
	}
	if !hubIsManifest(&m) {
		return nil
	}
	return &m
}

func hubLoadManifest() *hubManifest {
	if cached := hubReadManifestCache(); cached != nil {
		if time.Now().UnixMilli()-cached.FetchedAt < hubManifestCacheTTL.Milliseconds() {
			return cached.Manifest
		}
	}
	if m := hubFetchManifestFrom(hubManifestURL()); m != nil {
		hubWriteManifestCache(m)
		return m
	}
	if hubAPIConfigured() {
		if m := hubFetchManifestFrom(hubAPIBase() + "/manifest"); m != nil {
			hubWriteManifestCache(m)
			return m
		}
	}
	if stale := hubReadManifestCache(); stale != nil {
		return stale.Manifest
	}
	return nil
}

func hubCanonicalJSON(value any) string {
	switch v := value.(type) {
	case []any:
		var sb strings.Builder
		sb.WriteByte('[')
		for i, el := range v {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(hubCanonicalJSON(el))
		}
		sb.WriteByte(']')
		return sb.String()
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var sb strings.Builder
		sb.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(hubJSONStringify(k))
			sb.WriteByte(':')
			sb.WriteString(hubCanonicalJSON(v[k]))
		}
		sb.WriteByte('}')
		return sb.String()
	default:
		return hubJSONStringify(v)
	}
}

func hubJSONStringify(value any) string {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		b, _ := json.Marshal(value)
		return string(b)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func hubVerifyManifestEnvelope(m *hubManifest) (bool, error) {
	full, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	var generic map[string]any
	if err := json.Unmarshal(full, &generic); err != nil {
		return false, err
	}
	delete(generic, "envelope_signature")
	content := hubCanonicalJSON(generic)
	return hubVerifyEd25519(content, m.EnvelopeSignature, m.SigningKey.PublicKeyHex)
}

type hubFetchedRule struct {
	filename string
	content  string
}

var hubGithubAPIBase = "https://api.github.com"

func hubListDirOnGitHub(rulesPath string) []string {
	apiURL := hubGithubAPIBase + "/repos/sigmashakeinc/rules/contents/" + rulesPath
	resp, err := hubGet(apiURL, map[string]string{"Accept": "application/vnd.github+json"})
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	var items []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		if it.Type == "file" && strings.HasSuffix(it.Name, ".rules") {
			out = append(out, it.Name)
		}
	}
	return out
}

func hubFetchRawFile(filePath string) (string, bool) {
	resp, err := hubGet(hubRulesRawBase()+"/"+filePath, nil)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", false
	}
	return string(body), true
}

func hubFetchRulesetFiles(entry hubManifestRuleset) []hubFetchedRule {
	filenames := hubListDirOnGitHub(entry.RulesPath)
	if len(filenames) == 0 {
		return nil
	}
	var results []hubFetchedRule
	for _, fn := range filenames {
		content, ok := hubFetchRawFile(entry.RulesPath + "/" + fn)
		if !ok {
			return nil
		}
		results = append(results, hubFetchedRule{filename: fn, content: content})
	}
	return results
}

type hubParsedRule struct {
	ruleName string
	rawText  string
}

var hubRuleHeaderRe = lazyRe(`^rule\s+([a-zA-Z0-9_-]+)\s*\{$`)

func hubParseRules(source string) []hubParsedRule {
	var out []hubParsedRule
	lines := strings.Split(source, "\n")
	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])
		i++
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := hubRuleHeaderRe().FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		raw := []string{line}
		for i < len(lines) {
			body := lines[i]
			raw = append(raw, body)
			i++
			if strings.TrimSpace(body) == "}" {
				break
			}
		}
		if name != "" {
			out = append(out, hubParsedRule{ruleName: name, rawText: strings.TrimSpace(strings.Join(raw, "\n"))})
		}
	}
	return out
}

func hubRulesFromFiles(files []hubFetchedRule) []hubParsedRule {
	out := make([]hubParsedRule, 0, len(files))
	for _, f := range files {
		out = append(out, hubParseRules(f.content)...)
	}
	return out
}

func hubBuildSigningContent(rules []hubParsedRule) string {
	sorted := make([]hubParsedRule, len(rules))
	copy(sorted, rules)
	sort.SliceStable(sorted, func(a, b int) bool { return sorted[a].ruleName < sorted[b].ruleName })
	parts := make([]string, len(sorted))
	for i, r := range sorted {
		parts[i] = r.rawText
	}
	return strings.Join(parts, "\n---\n")
}

type hubRule struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Technology string  `json:"technology"`
	Capability *string `json:"capability"`
	Severity   string  `json:"severity"`
	Decision   string  `json:"decision"`
	Message    string  `json:"message"`
	RawText    string  `json:"raw_text"`
}

type hubRuleset struct {
	ID               string    `json:"id"`
	Title            string    `json:"title"`
	Author           string    `json:"author"`
	GithubRepo       string    `json:"github_repo"`
	RuleCount        int       `json:"rule_count"`
	Technologies     []string  `json:"technologies"`
	Version          int       `json:"version"`
	ContentHash      *string   `json:"content_hash"`
	ContentSignature *string   `json:"content_signature"`
	AuthorPublicKey  *string   `json:"author_public_key"`
	Rules            []hubRule `json:"rules"`
}

func hubIsRuleset(r *hubRuleset) bool {
	if r == nil {
		return false
	}
	if r.ID == "" || r.Title == "" || r.Author == "" {
		return false
	}
	for _, rule := range r.Rules {
		if rule.ID == "" || rule.Name == "" || rule.Technology == "" {
			return false
		}
	}
	return true
}

type hubSearchItem struct {
	ID            string   `json:"id"`
	Title         string   `json:"title,omitempty"`
	Author        string   `json:"author,omitempty"`
	Technologies  []string `json:"technologies,omitempty"`
	RuleCount     int      `json:"rule_count,omitempty"`
	DownloadCount int      `json:"download_count,omitempty"`
}

type hubSearchResponse struct {
	Data []hubSearchItem `json:"data"`
}

func hubComputeDownloadedHash(rules []hubRule) string {
	sorted := make([]hubRule, len(rules))
	copy(sorted, rules)
	sort.SliceStable(sorted, func(a, b int) bool { return sorted[a].Name < sorted[b].Name })
	parts := make([]string, len(sorted))
	for i, r := range sorted {
		parts[i] = r.RawText
	}
	return hubSHA256Hex(strings.Join(parts, "\n---\n"))
}

type hubInstallEntry struct {
	Path        string   `json:"path"`
	Files       []string `json:"files"`
	InstalledAt int64    `json:"installed_at"`
}

type hubPin struct {
	Hash     string            `json:"hash"`
	Installs []hubInstallEntry `json:"installs"`
}

type hubPinsMap map[string]hubPin

func hubReadPinsRaw() map[string]json.RawMessage {
	data, err := os.ReadFile(hubPinsPath())
	if err != nil {
		return map[string]json.RawMessage{}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return map[string]json.RawMessage{}
	}
	return raw
}

func hubIsSyntheticLegacyEntry(e hubInstallEntry) bool {
	return len(e.Files) == 0 && e.InstalledAt == 0
}

func hubNormalizeOne(value json.RawMessage) hubPin {
	var s string
	if err := json.Unmarshal(value, &s); err == nil {
		return hubPin{Hash: s, Installs: nil}
	}
	var obj struct {
		Hash     string            `json:"hash"`
		Installs []hubInstallEntry `json:"installs"`
	}
	if err := json.Unmarshal(value, &obj); err != nil {
		return hubPin{Hash: "", Installs: nil}
	}
	installs := make([]hubInstallEntry, 0, len(obj.Installs))
	for _, e := range obj.Installs {
		if e.Path == "" {
			continue
		}
		if hubIsSyntheticLegacyEntry(e) {
			continue
		}
		installs = append(installs, e)
	}
	return hubPin{Hash: obj.Hash, Installs: installs}
}

func hubPinIDOf(key string) string {
	if at := strings.IndexByte(key, '@'); at >= 0 {
		return key[:at]
	}
	return key
}

func hubPinVersionOf(key string) string {
	if at := strings.IndexByte(key, '@'); at >= 0 {
		return key[at+1:]
	}
	return ""
}

var hubVersionRankRe = lazyRe(`^v(\d+)$`)

func hubVersionRank(version string) int {
	if m := hubVersionRankRe().FindStringSubmatch(version); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return -1
}

func hubDedupeInstalls(installs []hubInstallEntry) []hubInstallEntry {
	byPath := map[string]hubInstallEntry{}
	for _, inst := range installs {
		abs := hubResolvePath(inst.Path)
		prev, ok := byPath[abs]
		if !ok || inst.InstalledAt >= prev.InstalledAt {
			cp := inst
			cp.Path = abs
			byPath[abs] = cp
		}
	}
	keys := make([]string, 0, len(byPath))
	for k := range byPath {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]hubInstallEntry, 0, len(keys))
	for _, k := range keys {
		out = append(out, byPath[k])
	}
	return out
}

func hubResolvePath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

func hubCollapsePins(raw map[string]json.RawMessage) hubPinsMap {
	type acc struct {
		key  string
		rank int
		pin  hubPin
	}
	byID := map[string]*acc{}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		id := hubPinIDOf(key)
		rank := hubVersionRank(hubPinVersionOf(key))
		pin := hubNormalizeOne(raw[key])
		existing := byID[id]
		if existing == nil {
			byID[id] = &acc{key: key, rank: rank, pin: pin}
			continue
		}
		merged := append([]hubInstallEntry{}, existing.pin.Installs...)
		merged = append(merged, pin.Installs...)
		existing.pin.Installs = hubDedupeInstalls(merged)
		if rank > existing.rank {
			existing.key = key
			existing.rank = rank
			existing.pin.Hash = pin.Hash
		}
	}

	out := hubPinsMap{}
	for _, a := range byID {
		installs := hubDedupeInstalls(a.pin.Installs)
		if len(installs) == 0 {
			continue
		}
		out[a.key] = hubPin{Hash: a.pin.Hash, Installs: installs}
	}
	return out
}

func hubPinsAreCanonical(raw map[string]json.RawMessage) bool {
	seenIDs := map[string]bool{}
	for key, value := range raw {
		if !hubPinEntryCanonical(key, value, seenIDs) {
			return false
		}
	}
	return true
}

func hubPinEntryCanonical(key string, value json.RawMessage, seenIDs map[string]bool) bool {
	var s string
	if err := json.Unmarshal(value, &s); err == nil {
		return false
	}
	id := hubPinIDOf(key)
	if seenIDs[id] {
		return false
	}
	seenIDs[id] = true

	if !hubPinRawInstallsClean(value) {
		return false
	}
	installs := hubNormalizeOne(value).Installs
	paths := map[string]bool{}
	for _, i := range installs {
		paths[hubResolvePath(i.Path)] = true
	}
	return len(paths) == len(installs)
}

func hubPinRawInstallsClean(value json.RawMessage) bool {
	var obj struct {
		Installs []hubInstallEntry `json:"installs"`
	}
	if err := json.Unmarshal(value, &obj); err != nil {
		return true
	}
	rawInstalls := make([]hubInstallEntry, 0, len(obj.Installs))
	for _, e := range obj.Installs {
		if e.Path != "" {
			rawInstalls = append(rawInstalls, e)
		}
	}
	for _, e := range rawInstalls {
		if hubIsSyntheticLegacyEntry(e) {
			return false
		}
	}
	return len(rawInstalls) != 0
}

var hubHealAttempted = false

func hubLoadPins() hubPinsMap {
	raw := hubReadPinsRaw()
	collapsed := hubCollapsePins(raw)
	if !hubHealAttempted {
		hubHealAttempted = true
		if len(raw) > 0 && !hubPinsAreCanonical(raw) {
			_ = hubSavePins(collapsed)
		}
	}
	return collapsed
}

func hubSavePins(pins hubPinsMap) error {
	if err := os.MkdirAll(filepath.Dir(hubPinsPath()), 0o755); err != nil {
		return err
	}
	normalized := hubPinsMap{}
	for k, v := range pins {
		if v.Installs == nil {
			v.Installs = []hubInstallEntry{}
		}
		normalized[k] = v
	}
	data, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(hubPinsPath(), data, 0o644)
}

func hubFindPinKey(pins hubPinsMap, id string) string {
	for k := range pins {
		if k == id || strings.HasPrefix(k, id+"@") {
			return k
		}
	}
	return ""
}

func hubRecordInstall(id string, version int, local bool, hash, path string, files []string) error {
	pins := hubLoadPins()
	verLabel := "local"
	if !local {
		verLabel = fmt.Sprintf("v%d", version)
	}
	pinKey := id + "@" + verLabel

	existingKey := hubFindPinKey(pins, id)
	var carry *hubPin
	if existingKey != "" {
		c := pins[existingKey]
		carry = &c
	}
	if existingKey != "" && existingKey != pinKey {
		delete(pins, existingKey)
	}

	var current hubPin
	if carry != nil {
		h := hash
		if h == "" {
			h = carry.Hash
		}
		current = hubPin{Hash: h, Installs: append([]hubInstallEntry{}, carry.Installs...)}
	} else {
		current = hubPin{Hash: hash, Installs: nil}
	}

	abs := hubResolvePath(path)
	entry := hubInstallEntry{Path: abs, Files: files, InstalledAt: time.Now().UnixMilli()}
	replaced := false
	for i := range current.Installs {
		if current.Installs[i].Path == abs {
			current.Installs[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		current.Installs = append(current.Installs, entry)
	}
	pins[pinKey] = current
	return hubSavePins(pins)
}

func hubRemoveInstall(id, path string) []hubInstallEntry {
	pins := hubLoadPins()
	key := hubFindPinKey(pins, id)
	if key == "" {
		return nil
	}
	pin := pins[key]
	var removed []hubInstallEntry
	if path != "" {
		abs := hubResolvePath(path)
		var kept []hubInstallEntry
		for _, i := range pin.Installs {
			if i.Path == abs {
				removed = append(removed, i)
			} else {
				kept = append(kept, i)
			}
		}
		pin.Installs = kept
	} else {
		removed = append(removed, pin.Installs...)
		pin.Installs = nil
	}
	if len(pin.Installs) == 0 {
		delete(pins, key)
	} else {
		pins[key] = pin
	}
	_ = hubSavePins(pins)
	return removed
}

func hubDeleteInstalledRulesetFiles(dir string, files []string) []string {
	root := hubResolvePath(dir)
	var removed []string
	for _, f := range files {
		full := hubResolvePath(filepath.Join(root, f))
		if !strings.HasPrefix(full, root+string(os.PathSeparator)) {
			continue
		}
		if !strings.HasSuffix(full, ".rules") {
			continue
		}
		if _, err := os.Stat(full); err != nil {
			continue
		}
		if err := os.Remove(full); err == nil {
			removed = append(removed, full)
		}
	}
	return removed
}

type hubSyncStatus struct {
	inSync      bool
	driftReason string
}

func hubCheckLocalSync(install hubInstallEntry) hubSyncStatus {
	if _, err := os.Stat(install.Path); err != nil {
		return hubSyncStatus{inSync: false, driftReason: "rules directory missing"}
	}
	if len(install.Files) == 0 {
		return hubSyncStatus{inSync: true}
	}
	for _, f := range install.Files {
		full := filepath.Join(install.Path, f)
		fi, err := os.Stat(full)
		if err != nil {
			if os.IsNotExist(err) {
				return hubSyncStatus{inSync: false, driftReason: f + " missing on disk"}
			}
			return hubSyncStatus{inSync: false, driftReason: "cannot stat " + f}
		}
		if fi.Size() == 0 {
			return hubSyncStatus{inSync: false, driftReason: f + " is empty"}
		}
	}
	return hubSyncStatus{inSync: true}
}

type hubFlatInstall struct {
	ID          string   `json:"id"`
	Version     string   `json:"version"`
	Hash        string   `json:"hash"`
	Path        string   `json:"path"`
	Files       []string `json:"files"`
	InstalledAt int64    `json:"installed_at"`
	InSync      bool     `json:"in_sync"`
	DriftReason string   `json:"drift_reason,omitempty"`
}

func hubFlattenInstalls() []hubFlatInstall {
	pins := hubLoadPins()
	keys := make([]string, 0, len(pins))
	for k := range pins {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]hubFlatInstall, 0, len(keys))
	for _, key := range keys {
		pin := pins[key]
		at := strings.IndexByte(key, '@')
		id := key
		version := ""
		if at >= 0 {
			id = key[:at]
			version = key[at+1:]
		}
		for _, inst := range pin.Installs {
			sync := hubCheckLocalSync(inst)
			files := inst.Files
			if files == nil {
				files = []string{}
			}
			out = append(out, hubFlatInstall{
				ID:          id,
				Version:     version,
				Hash:        pin.Hash,
				Path:        inst.Path,
				Files:       files,
				InstalledAt: inst.InstalledAt,
				InSync:      sync.inSync,
				DriftReason: sync.driftReason,
			})
		}
	}
	return out
}

func newHubCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hub <subcommand>",
		Short: "Hub rule-marketplace integration (pull/search/list/update/uninstall/audit)",
		Long: `Hub ruleset marketplace integration.

Subcommands:
  ssg hub pull <ruleset-id>                Install a ruleset from the rules repository
  ssg hub search [query]                   Search for rulesets by technology or name
  ssg hub list [--json]                    List installed rulesets
  ssg hub update [--apply]                 Check installed rulesets for updates
  ssg hub uninstall <ruleset-id> [--path]  Remove an installed ruleset
  ssg hub prune [--yes]                    Remove installs whose recorded path is gone
  ssg hub audit <ruleset-id>               Verify transparency log chain integrity
  ssg hub unpublish <ruleset-id> --yes     Remove a ruleset you pushed from the Hub

'list', 'uninstall', 'remove', and 'prune' are local-only and auth-exempt.
'pull', 'search', 'update', 'audit', and 'unpublish' need a hub API (SSG_HUB_API_URL). Without one they answer that no hub server is configured.`,
	}
	cmd.AddCommand(
		newHubPullCmd(),
		newHubSearchCmd(),
		newHubListCmd(),
		newHubUpdateCmd(),
		newHubUninstallCmd(),
		newHubRemoveCmd(),
		newHubPruneCmd(),
		newHubAuditCmd(),
		newHubUnpublishCmd(),
	)
	return cmd
}

func newHubPullCmd() *cobra.Command {
	var (
		path           string
		noManifest     bool
		forceReinstall bool
	)
	cmd := &cobra.Command{
		Use:   "pull <ruleset-id>",
		Short: "Download, verify (SHA-256 + Ed25519), and install a ruleset",
		Long: `Install a ruleset from the rules repository.

The fast path verifies and installs canonical rulesets directly from the signed
monorepo (sigmashakeinc/rules); --no-manifest forces the legacy hub API flow.
Installs are pinned (trust-on-first-use) and a silent content-hash change is
refused unless --force-reinstall is passed.`,
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return hubRunPull(id, path, noManifest, forceReinstall)
		},
	}
	f := cmd.Flags()
	f.StringVar(&path, "path", "", "output directory (overrides the default rules dir)")
	f.BoolVar(&noManifest, "no-manifest", false, "skip the manifest fast-path; use the legacy hub API directly")
	f.BoolVar(&forceReinstall, "force-reinstall", false, "bypass the TOFU hash-pin check and update the pin")
	return cmd
}

func newHubSearchCmd() *cobra.Command {
	var (
		jsonOut bool
		kind    string
	)
	cmd := &cobra.Command{
		Use:   "search [query]",
		Short: "Search hub rulesets by name or technology",
		RunE: func(_ *cobra.Command, args []string) error {
			query := ""
			if len(args) > 0 {
				query = args[0]
			}
			return hubRunSearch(query, jsonOut, kind)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output (raw registry items)")
	f.StringVar(&kind, "kind", "", "Hub v2 kind filter (passed through to the server)")
	return cmd
}

func newHubListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List installed hub rulesets (local, auth-exempt)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return hubRunList(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newHubUpdateCmd() *cobra.Command {
	var (
		apply   bool
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Check installed rulesets for newer versions",
		RunE: func(_ *cobra.Command, _ []string) error {
			return hubRunUpdate(apply, jsonOut)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&apply, "apply", false, "install available updates (default: report only)")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newHubUninstallCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:     "uninstall <ruleset-id>",
		Aliases: []string{"remove"},
		Short:   "Remove an installed ruleset (local, auth-exempt)",
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return hubRunUninstall(id, path)
		},
	}
	cmd.Flags().StringVar(&path, "path", "", "target install directory (optional; scopes the removal)")
	return cmd
}

func newHubRemoveCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:    "remove <ruleset-id>",
		Short:  "Alias for 'uninstall' — remove an installed ruleset",
		Hidden: true,
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return hubRunUninstall(id, path)
		},
	}
	cmd.Flags().StringVar(&path, "path", "", "target install directory (optional; scopes the removal)")
	return cmd
}

func newHubAuditCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "audit <ruleset-id>",
		Short: "Verify a ruleset's transparency-log chain integrity",
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return hubRunAudit(id)
		},
	}
	return cmd
}

func hubRunSearch(query string, jsonOut bool, kind string) error {
	u, err := url.Parse(hubAPIBase() + "/search")
	if err != nil {
		return fmt.Errorf("hub search: %w", err)
	}
	q := u.Query()
	q.Set("format", "json")
	if query != "" {
		q.Set("q", query)
	}
	if kind != "" {
		q.Set("kind", kind)
	}
	u.RawQuery = q.Encode()

	sr, err := hubSearchFetch(u.String())
	if err != nil {
		return err
	}

	if jsonOut {
		b, _ := json.Marshal(sr.Data)
		fmt.Fprintf(os.Stdout, "%s\n", string(b))
		return nil
	}

	if len(sr.Data) == 0 {
		fmt.Printf("No rulesets found matching '%s'.\n", query)
		return nil
	}

	fmt.Printf("\nRegistry Matches (%d):\n", len(sr.Data))
	for _, r := range sr.Data {
		hubPrintSearchMatch(r)
	}
	return nil
}

func hubSearchFetch(searchURL string) (*hubSearchResponse, error) {
	resp, err := hubGet(searchURL, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg hub search: network error: %s\n", err)
		return nil, errHubExit
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "ssg hub search: hub returned HTTP %d\n", resp.StatusCode)
		return nil, errHubExit
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssg hub search: invalid JSON in hub response")
		return nil, errHubExit
	}
	var sr hubSearchResponse
	if err := json.Unmarshal(body, &sr); err != nil || sr.Data == nil {
		fmt.Fprintln(os.Stderr, "ssg hub search: unexpected response structure from hub")
		return nil, errHubExit
	}
	return &sr, nil
}

func hubPrintSearchMatch(r hubSearchItem) {
	title := r.Title
	if title == "" {
		title = r.ID
	}
	author := r.Author
	if author == "" {
		author = "unknown"
	}
	fmt.Printf("  ■ %s (@%s)\n", title, author)
	fmt.Printf("    ID: %s\n", r.ID)
	if len(r.Technologies) > 0 {
		fmt.Printf("    Tech: %s\n", strings.Join(r.Technologies, ", "))
	}
	fmt.Printf("    Rules: %d | Downloads: %d\n", r.RuleCount, r.DownloadCount)
	fmt.Println("")
}

func hubRunList(jsonOut bool) error {
	installs := hubFlattenInstalls()

	if jsonOut {
		b, err := json.MarshalIndent(installs, "", "  ")
		if err != nil {
			return fmt.Errorf("hub list: %w", err)
		}
		fmt.Println(string(b))
		return nil
	}

	if len(installs) == 0 {
		fmt.Println("No hub rulesets installed.")
		fmt.Println("  Search:  ssg hub search [query]")
		fmt.Println("  Install: ssg hub pull <ruleset-id>")
		return nil
	}

	fmt.Printf("\nInstalled rulesets (%d):\n\n", len(installs))
	for _, i := range installs {
		ver := ""
		if i.Version != "" {
			ver = "  " + i.Version
		}
		fmt.Printf("  ■ %s%s\n", i.ID, ver)
		fmt.Printf("    Path:  %s\n", i.Path)
		filesStr := "(not tracked — legacy install)"
		if len(i.Files) > 0 {
			filesStr = strings.Join(i.Files, ", ")
		}
		fmt.Printf("    Files: %s\n", filesStr)
		if !i.InSync {
			reason := i.DriftReason
			if reason == "" {
				reason = "out of sync"
			}
			fmt.Printf("    \x1b[33m⚠ %s\x1b[0m\n", reason)
		}
		fmt.Println("")
	}
	fmt.Println("Uninstall:  ssg hub uninstall <ruleset-id> [--path=<dir>]")
	return nil
}

var errHubExit = errors.New("hub command failed (see message above)")

func hubRunPull(id, path string, noManifest, forceReinstall bool) error {
	if !runningUnderGoTest() {
		if err := requireHumanGovernance(false, "pull hub rulesets into live SSG rules"); err != nil {
			return err
		}
	}
	if id == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg hub pull <ruleset-id>")
		fmt.Fprintln(os.Stderr, "Example: ssg hub pull rules-typescript")
		return errHubExit
	}

	if !noManifest && os.Getenv("SSG_HUB_GITHUB_FASTPATH") == "1" {
		done, err := hubTryPullFromManifest(id, path, forceReinstall)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}

	return hubPullLegacy(id, path, forceReinstall)
}

func hubTryPullFromManifest(id, path string, forceReinstall bool) (bool, error) {
	manifest := hubLoadManifest()
	if manifest == nil {
		return false, nil
	}

	entry := hubFindManifestEntry(manifest, id)
	if entry == nil {
		return false, nil
	}

	fmt.Printf("Fetching %s from %s@%s...\n", id, manifest.Repo, manifest.Ref)

	if err := hubCheckManifestEnvelope(manifest); err != nil {
		return false, err
	}

	files, parsed, ok := hubFetchManifestRules(entry)
	if !ok {
		return false, nil
	}

	computedHash, err := hubVerifyManifestContent(id, manifest, entry, parsed)
	if err != nil {
		return false, err
	}

	if err := hubCheckHashPin(id, computedHash, forceReinstall); err != nil {
		return false, err
	}

	outDir, writtenNames, err := hubWriteManifestFiles(path, files)
	if err != nil {
		return false, err
	}

	hubRecordRulesetInstall(id, 0, true, computedHash, outDir, writtenNames)

	hubBestEffortDownload(id)

	hubPrintManifestInstalled(id, entry, computedHash, outDir, files)
	return true, nil
}

func hubFindManifestEntry(manifest *hubManifest, id string) *hubManifestRuleset {
	for i := range manifest.Rulesets {
		if manifest.Rulesets[i].ID == id {
			return &manifest.Rulesets[i]
		}
	}
	return nil
}

func hubCheckManifestEnvelope(manifest *hubManifest) error {
	fmt.Print("Verifying manifest envelope... ")
	envelopeOk, _ := hubVerifyManifestEnvelope(manifest)
	if !envelopeOk {
		fmt.Print("FAILED\n\n")
		fmt.Fprintln(os.Stderr, "ssg hub pull: MANIFEST SIGNATURE INVALID")
		fmt.Fprintln(os.Stderr, "  The signed envelope on manifest.json failed Ed25519 verification.")
		fmt.Fprintln(os.Stderr, "  This may indicate tampering or a key rotation we have not picked up.")
		fmt.Fprintln(os.Stderr, "  Refusing to install. Report to security@sigmashake.com")
		return errHubExit
	}
	fmt.Print("OK\n")
	return nil
}

func hubFetchManifestRules(entry *hubManifestRuleset) (files []hubFetchedRule, parsed []hubParsedRule, ok bool) {
	files = hubFetchRulesetFiles(*entry)
	if files == nil {
		fmt.Printf("  Could not fetch .rules files from %s; falling back to hub API.\n", entry.RulesPath)
		return nil, nil, false
	}

	parsed = hubRulesFromFiles(files)
	if len(parsed) == 0 {
		fmt.Println("  Manifest entry produced 0 parsed rules; falling back to hub API.")
		return nil, nil, false
	}
	return files, parsed, true
}

func hubVerifyManifestContent(id string, manifest *hubManifest, entry *hubManifestRuleset, parsed []hubParsedRule) (string, error) {
	signingContent := hubBuildSigningContent(parsed)

	fmt.Print("Verifying content hash... ")
	computedHash := hubSHA256Hex(signingContent)
	if computedHash != entry.ContentHash {
		fmt.Print("FAILED\n\n")
		fmt.Fprintln(os.Stderr, "ssg hub pull: CONTENT HASH MISMATCH")
		fmt.Fprintf(os.Stderr, "  expected: %s\n", entry.ContentHash)
		fmt.Fprintf(os.Stderr, "  computed: %s\n\n", computedHash)
		fmt.Fprintln(os.Stderr, "  The fetched .rules files do not match the manifest. Refusing to install.")
		return "", errHubExit
	}
	fmt.Printf("OK (sha256:%s...)\n", hubTrunc(computedHash, 16))

	fmt.Print("Verifying Ed25519 signature... ")
	sigValid, _ := hubVerifyEd25519(signingContent, entry.ContentSignature, manifest.SigningKey.PublicKeyHex)
	if !sigValid {
		fmt.Print("FAILED\n\n")
		fmt.Fprintln(os.Stderr, "ssg hub pull: SIGNATURE VERIFICATION FAILED")
		fmt.Fprintf(os.Stderr, "  Ruleset: %s\n", id)
		fmt.Fprintf(os.Stderr, "  Signing key fingerprint: %s\n", manifest.SigningKey.Fingerprint)
		fmt.Fprintln(os.Stderr, "  Refusing to install. Report to security@sigmashake.com")
		return "", errHubExit
	}
	fmt.Printf("OK (key %s...)\n", hubTrunc(manifest.SigningKey.Fingerprint, 16))
	return computedHash, nil
}

func hubWriteManifestFiles(path string, files []hubFetchedRule) (string, []string, error) {
	outDir := path
	if outDir == "" {
		outDir = hubDefaultRulesDir()
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("hub pull: %w", err)
	}

	writtenNames := make([]string, 0, len(files))
	for _, f := range files {
		dest := filepath.Join(outDir, f.filename)
		if err := atomicWrite(dest, f.content); err != nil {
			return "", nil, fmt.Errorf("hub pull: writing %s: %w", dest, err)
		}
		writtenNames = append(writtenNames, f.filename)
	}
	return outDir, writtenNames, nil
}

func hubPrintManifestInstalled(id string, entry *hubManifestRuleset, computedHash, outDir string, files []hubFetchedRule) {
	title := entry.Title
	if title == "" {
		title = id
	}
	fmt.Printf("\nInstalled: %s\n", title)
	fmt.Printf("  Integrity: sha256:%s... VERIFIED\n", hubTrunc(computedHash, 16))
	fmt.Printf("  Technologies: %s\n", strings.Join(entry.Technologies, ", "))
	fmt.Println("  Files written:")
	for _, f := range files {
		fmt.Printf("    %s\n", filepath.Join(outDir, f.filename))
	}
	fmt.Println("\nRun 'ssg sync' to load the new rules into the evaluation engine.")
}

func hubPullLegacy(id, path string, forceReinstall bool) error {
	fmt.Printf("Fetching ruleset %s from hub...\n", id)

	ruleset, err := hubPullLegacyFetch(id)
	if err != nil {
		return err
	}

	version := ruleset.Version
	if version == 0 {
		version = 1
	}
	fmt.Printf("  %s v%d by @%s — %d rules\n", ruleset.Title, version, ruleset.Author, ruleset.RuleCount)
	fmt.Printf("  github.com/%s\n", ruleset.GithubRepo)

	if err := hubPullLegacyIntegrity(id, ruleset, forceReinstall); err != nil {
		return err
	}
	if err := hubPullLegacySignature(id, ruleset); err != nil {
		return err
	}

	outDir, written, writtenNames, err := hubPullLegacyWrite(ruleset, path)
	if err != nil {
		return err
	}

	hash := ""
	if ruleset.ContentHash != nil {
		hash = *ruleset.ContentHash
	}
	hubRecordRulesetInstall(id, version, false, hash, outDir, writtenNames)

	hubBestEffortDownload(id)

	hubPrintLegacyInstalled(ruleset, version, written)
	return nil
}

func hubPullLegacyFetch(id string) (*hubRuleset, error) {
	headers := map[string]string{}
	if token := hubReadAuthToken(); token != "" {
		headers["Authorization"] = "Bearer " + token
	}

	resp, err := hubGet(hubAPIBase()+"/rulesets/"+id, headers)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg hub pull: network error: %s\n", err)
		return nil, errHubExit
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, hubPullLegacyStatusError(resp, id)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssg hub pull: invalid JSON in hub response")
		return nil, errHubExit
	}
	var ruleset hubRuleset
	if err := json.Unmarshal(body, &ruleset); err != nil || !hubIsRuleset(&ruleset) {
		fmt.Fprintln(os.Stderr, "ssg hub pull: unexpected response structure from hub")
		return nil, errHubExit
	}
	return &ruleset, nil
}

func hubPullLegacyStatusError(resp *http.Response, id string) error {
	switch resp.StatusCode {
	case http.StatusNotFound:
		hubPullNotFound(id)
	case http.StatusUnauthorized, http.StatusForbidden:
		hubPullAccessDenied(resp)
	default:
		fmt.Fprintf(os.Stderr, "ssg hub pull: hub returned HTTP %d\n", resp.StatusCode)
	}
	return errHubExit
}

func hubPullNotFound(id string) {
	fmt.Fprintf(os.Stderr, "ssg hub pull: ruleset not found: %s\n", id)
	sr := hubBestEffortSearch(id)
	if len(sr) == 0 {
		return
	}
	n := len(sr)
	if n > 3 {
		n = 3
	}
	suggestions := make([]string, n)
	for i := 0; i < n; i++ {
		suggestions[i] = sr[i].ID
	}
	fmt.Fprintf(os.Stderr, "\nDid you mean one of these: %s?\n", strings.Join(suggestions, ", "))
}

func hubPullAccessDenied(resp *http.Response) {
	var errJSON struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	body, _ := io.ReadAll(resp.Body)
	if json.Unmarshal(body, &errJSON) != nil || (errJSON.Message == "" && errJSON.Error == "") {
		fmt.Fprintf(os.Stderr, "ssg hub pull: hub returned HTTP %d\n", resp.StatusCode)
		return
	}
	detail := errJSON.Message
	if detail == "" {
		detail = errJSON.Error
	}
	fmt.Fprintln(os.Stderr, "\nssg hub pull: Access Denied")
	fmt.Fprintf(os.Stderr, "  %s\n", detail)
}

func hubPullLegacyIntegrity(id string, ruleset *hubRuleset, forceReinstall bool) error {
	if ruleset.ContentHash == nil || *ruleset.ContentHash == "" {
		fmt.Println("  (no content hash stored — skipping verification)")
		return nil
	}
	fmt.Print("Verifying integrity... ")
	computed := hubComputeDownloadedHash(ruleset.Rules)
	if computed != *ruleset.ContentHash {
		fmt.Print("FAILED\n\n")
		fmt.Fprintln(os.Stderr, "ssg hub pull: INTEGRITY CHECK FAILED")
		fmt.Fprintf(os.Stderr, "  expected: %s\n", *ruleset.ContentHash)
		fmt.Fprintf(os.Stderr, "  computed: %s\n\n", computed)
		fmt.Fprintln(os.Stderr, "The downloaded content does not match the hub-stored hash.")
		fmt.Fprintln(os.Stderr, "This may indicate tampering or data corruption in transit.")
		fmt.Fprintln(os.Stderr, "Do NOT install this ruleset. Report to security@sigmashake.com")
		return errHubExit
	}
	fmt.Printf("OK (sha256:%s...)\n", hubTrunc(computed, 16))

	return hubCheckHashPin(id, *ruleset.ContentHash, forceReinstall)
}

func hubPullLegacySignature(id string, ruleset *hubRuleset) error {
	if ruleset.ContentSignature == nil || *ruleset.ContentSignature == "" ||
		ruleset.AuthorPublicKey == nil || *ruleset.AuthorPublicKey == "" {
		fmt.Fprintln(os.Stderr, "\nssg hub pull: UNSIGNED RULESET")
		fmt.Fprintf(os.Stderr, "  Ruleset %s has no Ed25519 content signature.\n", id)
		fmt.Fprintln(os.Stderr, "  Unsigned rulesets cannot be installed.")
		fmt.Fprintln(os.Stderr, "  Ask the ruleset author to sign and re-publish.")
		return errHubExit
	}

	fmt.Print("Verifying Ed25519 signature... ")
	sorted := make([]hubRule, len(ruleset.Rules))
	copy(sorted, ruleset.Rules)
	sort.SliceStable(sorted, func(a, b int) bool { return sorted[a].Name < sorted[b].Name })
	parts := make([]string, len(sorted))
	for i, r := range sorted {
		parts[i] = r.RawText
	}
	sigContent := strings.Join(parts, "\n---\n")
	sigValid, sigErr := hubVerifyEd25519(sigContent, *ruleset.ContentSignature, *ruleset.AuthorPublicKey)
	if sigErr != nil {
		fmt.Print("ERROR\n\n")
		fmt.Fprintf(os.Stderr, "ssg hub pull: signature verification error: %s\n", sigErr)
		return errHubExit
	}
	if !sigValid {
		fmt.Print("FAILED\n\n")
		fmt.Fprintln(os.Stderr, "ssg hub pull: SIGNATURE VERIFICATION FAILED")
		fmt.Fprintf(os.Stderr, "  Ruleset: %s\n", id)
		fmt.Fprintf(os.Stderr, "  Author:  @%s\n", ruleset.Author)
		fmt.Fprintln(os.Stderr, "  The Ed25519 signature does not match the content.")
		fmt.Fprintln(os.Stderr, "  This may indicate tampering. Do NOT install this ruleset.")
		fmt.Fprintln(os.Stderr, "  Report to security@sigmashake.com")
		return errHubExit
	}
	fmt.Printf("OK (signed by @%s)\n", ruleset.Author)
	return nil
}

func hubPullLegacyWrite(ruleset *hubRuleset, path string) (outDir string, written, writtenNames []string, err error) {
	outDir = path
	if outDir == "" {
		outDir = hubDefaultRulesDir()
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", nil, nil, fmt.Errorf("hub pull: %w", err)
	}

	techOrder := []string{}
	byTech := map[string][]string{}
	for _, rule := range ruleset.Rules {
		if _, ok := byTech[rule.Technology]; !ok {
			techOrder = append(techOrder, rule.Technology)
		}
		byTech[rule.Technology] = append(byTech[rule.Technology], rule.RawText)
	}

	for _, tech := range techOrder {
		base := tech + ".rules"
		dest := filepath.Join(outDir, base)
		content := strings.Join(byTech[tech], "\n\n") + "\n"
		if err := atomicWrite(dest, content); err != nil {
			return "", nil, nil, fmt.Errorf("hub pull: writing %s: %w", dest, err)
		}
		written = append(written, dest)
		writtenNames = append(writtenNames, base)
	}
	return outDir, written, writtenNames, nil
}

func hubPrintLegacyInstalled(ruleset *hubRuleset, version int, written []string) {
	fmt.Printf("\nInstalled: %s v%d\n", ruleset.Title, version)
	if ruleset.ContentHash != nil && *ruleset.ContentHash != "" {
		fmt.Printf("  Integrity: sha256:%s... VERIFIED\n", hubTrunc(*ruleset.ContentHash, 16))
	}
	fmt.Printf("  Technologies: %s\n", strings.Join(ruleset.Technologies, ", "))
	fmt.Println("  Files written:")
	for _, f := range written {
		fmt.Printf("    %s\n", f)
	}
	fmt.Println("\nRun 'ssg sync' to load the new rules into the evaluation engine.")
}

func hubCheckHashPin(id, computedHash string, forceReinstall bool) error {
	pins := hubLoadPins()
	key := hubFindPinKey(pins, id)
	pinnedHash := ""
	if key != "" {
		pinnedHash = pins[key].Hash
	}
	if pinnedHash == "" || pinnedHash == computedHash {
		return nil
	}
	if forceReinstall {
		fmt.Println("  Warning: content hash changed — pin updated (--force-reinstall).")
		return nil
	}
	fmt.Fprintln(os.Stderr, "\nssg hub pull: HASH PIN MISMATCH")
	fmt.Fprintf(os.Stderr, "  Ruleset: %s\n", id)
	fmt.Fprintf(os.Stderr, "  Pinned:  %s\n", pinnedHash)
	fmt.Fprintf(os.Stderr, "  Current: %s\n\n", computedHash)
	fmt.Fprintln(os.Stderr, "  The content has changed since you first installed this ruleset.")
	fmt.Fprintln(os.Stderr, "  This may indicate tampering. Use --force-reinstall to override.")
	fmt.Fprintln(os.Stderr, "  Report unexpected changes to security@sigmashake.com")
	return errHubExit
}

func hubRecordRulesetInstall(id string, version int, local bool, hash, path string, files []string) {
	if err := hubRecordInstall(id, version, local, hash, path, files); err != nil {
		fmt.Printf("  Warning: could not record install for uninstall tracking: %s\n", err)
	}
}

func hubBestEffortDownload(id string) {
	if !hubAPIConfigured() {
		return
	}
	req, err := http.NewRequest(http.MethodPost, hubAPIBase()+"/downloads/"+id, nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", hubUserAgent)
	resp, err := hubHTTPClient().Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

func hubBestEffortSearch(query string) []hubSearchItem {
	u := hubAPIBase() + "/search?format=json&q=" + url.QueryEscape(query)
	resp, err := hubGet(u, nil)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	var sr hubSearchResponse
	if json.Unmarshal(body, &sr) != nil {
		return nil
	}
	return sr.Data
}

type hubUpdateResult struct {
	ID             string `json:"id"`
	CurrentVersion int    `json:"current_version"`
	LatestVersion  int    `json:"latest_version"`
}

func hubRunUpdate(apply, jsonOut bool) error {
	pins := hubLoadPins()
	pinKeys := make([]string, 0, len(pins))
	for k := range pins {
		pinKeys = append(pinKeys, k)
	}
	sort.Strings(pinKeys)

	if len(pinKeys) == 0 {
		hubUpdateNoPins(jsonOut)
		return nil
	}

	if !jsonOut {
		fmt.Printf("Checking %d installed ruleset%s for updates...\n\n", len(pinKeys), hubPluralS(len(pinKeys)))
	}

	keyRe := regexp.MustCompile(`^(.+)@v(\d+)$`)
	var updates []hubUpdateResult

	for _, pinKey := range pinKeys {
		if u := hubCheckPinForUpdate(pinKey, keyRe, jsonOut); u != nil {
			updates = append(updates, *u)
		}
	}

	if jsonOut && !apply {
		hubPrintUpdateJSON(len(pinKeys), updates)
		return nil
	}

	if len(updates) == 0 {
		fmt.Println("\nAll rulesets are up to date.")
		return nil
	}

	fmt.Printf("\n%d update%s available.\n", len(updates), hubPluralS(len(updates)))

	if apply {
		return hubApplyUpdates(updates)
	}
	fmt.Println("Run \x1b[36mssg hub update --apply\x1b[0m to install updates.")
	return nil
}

func hubPluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func hubUpdateNoPins(jsonOut bool) {
	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{
			"ok":      true,
			"checked": 0,
			"updates": []any{},
		}, "", "  ")
		fmt.Println(string(b))
		return
	}
	fmt.Println("No installed rulesets found. Run: ssg hub pull <id>")
}

func hubPrintUpdateJSON(checked int, updates []hubUpdateResult) {
	if updates == nil {
		updates = []hubUpdateResult{}
	}
	b, _ := json.MarshalIndent(map[string]any{
		"ok":      true,
		"checked": checked,
		"updates": updates,
	}, "", "  ")
	fmt.Println(string(b))
}

func hubApplyUpdates(updates []hubUpdateResult) error {
	fmt.Print("Applying updates...\n\n")
	for _, u := range updates {
		if err := hubRunPull(u.ID, "", false, true); err != nil {
			return err
		}
	}
	fmt.Println("\nDone. Run: ssg sync")
	return nil
}

func hubCheckPinForUpdate(pinKey string, keyRe *regexp.Regexp, jsonOut bool) *hubUpdateResult {
	m := keyRe.FindStringSubmatch(pinKey)
	if m == nil {
		return nil
	}
	id := m[1]
	currentVersion, _ := strconv.Atoi(m[2])

	resp, err := hubGet(hubAPIBase()+"/rulesets/"+id, nil)
	if err != nil {
		if !jsonOut {
			fmt.Printf("  %s: \x1b[33m⚠ network error: %s\x1b[0m\n", id, err)
		}
		return nil
	}
	defer resp.Body.Close()
	return hubUpdateFromResponse(resp, id, currentVersion, jsonOut)
}

func hubUpdateFromResponse(resp *http.Response, id string, currentVersion int, jsonOut bool) *hubUpdateResult {
	if resp.StatusCode != http.StatusOK {
		if !jsonOut {
			fmt.Printf("  %s: \x1b[33m⚠ could not check (HTTP %d)\x1b[0m\n", id, resp.StatusCode)
		}
		return nil
	}
	body, rerr := io.ReadAll(resp.Body)
	if rerr != nil {
		return nil
	}
	var data struct {
		Version int    `json:"version"`
		Title   string `json:"title"`
	}
	if json.Unmarshal(body, &data) != nil {
		return nil
	}
	latestVersion := data.Version
	if latestVersion == 0 {
		latestVersion = 1
	}
	title := data.Title
	if title == "" {
		title = id
	}
	if latestVersion > currentVersion {
		if !jsonOut {
			fmt.Printf("  %s: \x1b[33mv%d → v%d available\x1b[0m\n", title, currentVersion, latestVersion)
		}
		return &hubUpdateResult{ID: id, CurrentVersion: currentVersion, LatestVersion: latestVersion}
	}
	if !jsonOut {
		fmt.Printf("  %s: \x1b[32mv%d up to date ✓\x1b[0m\n", title, currentVersion)
	}
	return nil
}

func hubRunUninstall(id, pathFlag string) error {
	if id == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg hub uninstall <ruleset-id> [--path=<dir>]")
		fmt.Fprintln(os.Stderr, "Example: ssg hub uninstall rules-typescript")
		fmt.Fprintln(os.Stderr, "Run 'ssg hub list' to see installed rulesets.")
		return errHubExit
	}
	if !hubRulesetIDRe().MatchString(id) {
		fmt.Fprintf(os.Stderr, "ssg hub uninstall: invalid ruleset id '%s'\n", id)
		return errHubExit
	}

	var all []hubFlatInstall
	for _, i := range hubFlattenInstalls() {
		if i.ID == id {
			all = append(all, i)
		}
	}
	if len(all) == 0 {
		fmt.Fprintf(os.Stderr, "ssg hub uninstall: '%s' is not installed.\n", id)
		fmt.Fprintln(os.Stderr, "  Run 'ssg hub list' to see installed rulesets.")
		return errHubExit
	}

	targetPath := ""
	if strings.TrimSpace(pathFlag) != "" {
		targetPath = hubResolvePath(strings.TrimSpace(pathFlag))
	}

	targeted := all
	if targetPath != "" {
		var err error
		targeted, err = hubTargetedInstalls(id, all, targetPath)
		if err != nil {
			return err
		}
	}

	removed := hubRemoveInstalledFiles(id, targeted)

	hubRemoveInstall(id, targetPath)

	hubPrintUninstalled(id, removed)
	return nil
}

func hubTargetedInstalls(id string, all []hubFlatInstall, targetPath string) ([]hubFlatInstall, error) {
	var targeted []hubFlatInstall
	for _, i := range all {
		if i.Path == targetPath {
			targeted = append(targeted, i)
		}
	}
	if len(targeted) == 0 {
		fmt.Fprintf(os.Stderr, "ssg hub uninstall: '%s' is not installed at %s\n", id, targetPath)
		fmt.Fprintln(os.Stderr, "  Installed at:")
		for _, i := range all {
			fmt.Fprintf(os.Stderr, "    %s\n", i.Path)
		}
		return nil, errHubExit
	}
	return targeted, nil
}

func hubRemoveInstalledFiles(id string, targeted []hubFlatInstall) []string {
	removed := make([]string, 0, len(targeted))
	for _, inst := range targeted {
		files := inst.Files
		if len(files) == 0 {
			if derived := hubDeriveRulesetFiles(id); derived != nil {
				files = derived
			}
		}
		removed = append(removed, hubDeleteInstalledRulesetFiles(inst.Path, files)...)
	}
	return removed
}

func hubPrintUninstalled(id string, removed []string) {
	fmt.Printf("\nUninstalled %s\n", id)
	if len(removed) > 0 {
		fmt.Println("  Files removed:")
		for _, f := range removed {
			fmt.Printf("    %s\n", f)
		}
	} else {
		fmt.Println("  No .rules files found on disk — pin entry pruned.")
	}
	fmt.Println("\nRun 'ssg sync' to drop the rules from the evaluation engine.")
}

func hubDeriveRulesetFiles(id string) []string {
	resp, err := hubGet(hubAPIBase()+"/rulesets/"+id, nil)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	var ruleset hubRuleset
	if json.Unmarshal(body, &ruleset) != nil || !hubIsRuleset(&ruleset) {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range ruleset.Rules {
		if !seen[r.Technology] {
			seen[r.Technology] = true
			out = append(out, r.Technology+".rules")
		}
	}
	return out
}

type hubTransparencyEntry struct {
	ID               int     `json:"id"`
	EventType        string  `json:"event_type"`
	ContentHash      string  `json:"content_hash"`
	ContentSignature *string `json:"content_signature"`
	AuthorGithub     string  `json:"author_github"`
	PrevHash         string  `json:"prev_hash"`
	EntryHash        string  `json:"entry_hash"`
	CreatedAt        int64   `json:"created_at"`
}

type hubTransparencyResponse struct {
	RulesetID   string                 `json:"ruleset_id"`
	Entries     []hubTransparencyEntry `json:"entries"`
	ChainLength int                    `json:"chain_length"`
	Verified    bool                   `json:"verified"`
}

func hubComputeAuditEntryHash(prevHash, eventType, contentHash, author string, timestamp int64) string {
	return hubSHA256Hex(fmt.Sprintf("%s|%s|%s|%s|%d", prevHash, eventType, contentHash, author, timestamp))
}

func hubGenesisHash() string { return hubSHA256Hex(hubGenesisInput) }

func hubRunAudit(id string) error {
	if id == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg hub audit <ruleset-id>")
		fmt.Fprintln(os.Stderr, "Example: ssg hub audit rules-typescript")
		return errHubExit
	}

	fmt.Printf("Fetching transparency log for %s...\n", id)

	tlog, err := hubAuditFetch(id)
	if err != nil {
		return err
	}

	fmt.Printf("\nTransparency audit: %s\n", id)
	entryWord := "entries"
	if tlog.ChainLength == 1 {
		entryWord = "entry"
	}
	fmt.Printf("  Chain length: %d %s\n", tlog.ChainLength, entryWord)

	if len(tlog.Entries) == 0 {
		fmt.Println("  No log entries found. Ruleset may predate transparency log feature.")
		return nil
	}

	hubAuditPrintEnds(tlog)

	fmt.Print("  Verifying chain locally... ")

	brokenEntry, brokenReason := hubAuditFindBroken(tlog.Entries)
	if brokenEntry != nil {
		fmt.Print("BROKEN\n\n")
		fmt.Fprintf(os.Stderr, "  Chain integrity: BROKEN at entry #%d\n", brokenEntry.ID)
		fmt.Fprintf(os.Stderr, "    %s\n\n", brokenReason)
		fmt.Fprintln(os.Stderr, "  WARNING: This ruleset's transparency log has been tampered with.")
		fmt.Fprintln(os.Stderr, "  Report to security@sigmashake.com")
		return errHubExit
	}

	fmt.Print("VALID\n")
	fmt.Println("  Chain integrity: VALID ✓")
	return nil
}

func hubAuditFetch(id string) (*hubTransparencyResponse, error) {
	headers := map[string]string{}
	token := hubReadAuthToken()
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}

	resp, err := hubGet(hubAPIBase()+"/rulesets/"+url.PathEscape(id)+"/transparency", headers)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg hub audit: network error: %s\n", err)
		return nil, errHubExit
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		fmt.Fprintf(os.Stderr, "ssg hub audit: ruleset not found: %s\n", id)
		if token == "" {
			fmt.Fprintln(os.Stderr, "  A private org ruleset needs a key. Set SSG_API_KEY.")
		}
		return nil, errHubExit
	}
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "ssg hub audit: hub returned HTTP %d\n", resp.StatusCode)
		return nil, errHubExit
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssg hub audit: invalid JSON in hub response")
		return nil, errHubExit
	}
	var tlog hubTransparencyResponse
	if err := json.Unmarshal(body, &tlog); err != nil || tlog.RulesetID == "" {
		fmt.Fprintln(os.Stderr, "ssg hub audit: unexpected response structure from hub")
		return nil, errHubExit
	}
	return &tlog, nil
}

func hubAuditPrintEnds(tlog *hubTransparencyResponse) {
	first := tlog.Entries[0]
	last := tlog.Entries[len(tlog.Entries)-1]
	fmtDate := func(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02") }
	fmt.Printf("  First entry:  %s (%s by @%s)\n", fmtDate(first.CreatedAt), first.EventType, first.AuthorGithub)
	if tlog.ChainLength > 1 {
		fmt.Printf("  Last entry:   %s (%s by @%s)\n", fmtDate(last.CreatedAt), last.EventType, last.AuthorGithub)
	}
}

func hubAuditFindBroken(entries []hubTransparencyEntry) (*hubTransparencyEntry, string) {
	genesis := hubGenesisHash()
	for i := range entries {
		entry := entries[i]
		expectedPrev := genesis
		if i > 0 {
			expectedPrev = entries[i-1].EntryHash
		}
		if entry.PrevHash != expectedPrev {
			return &entries[i], fmt.Sprintf("prev_hash mismatch\n    Expected: sha256:%s...\n    Got:      sha256:%s...",
				hubTrunc(expectedPrev, 32), hubTrunc(entry.PrevHash, 32))
		}
		computed := hubComputeAuditEntryHash(entry.PrevHash, entry.EventType, entry.ContentHash, entry.AuthorGithub, entry.CreatedAt)
		if computed != entry.EntryHash {
			return &entries[i], fmt.Sprintf("entry_hash mismatch\n    Expected: sha256:%s...\n    Got:      sha256:%s...",
				hubTrunc(computed, 32), hubTrunc(entry.EntryHash, 32))
		}
	}
	return nil, ""
}

func hubTrunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
