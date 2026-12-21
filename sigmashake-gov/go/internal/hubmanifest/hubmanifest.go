package hubmanifest

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const RulesMonorepo = "sigmashakeinc/rules"

const (
	apiTimeout       = 5 * time.Second
	manifestCacheTTL = 5 * time.Minute
	userAgent        = "ssg"
)

func apiBase() string {
	return os.Getenv("SSG_HUB_API_URL")
}

func manifestURL() string {
	if v := os.Getenv("SSG_RULES_MANIFEST_URL"); v != "" {
		return v
	}
	return "https://raw.githubusercontent.com/" + RulesMonorepo + "/main/manifest.json"
}

func rulesRawBase() string {
	if v := os.Getenv("SSG_RULES_RAW_BASE"); v != "" {
		return v
	}
	return "https://raw.githubusercontent.com/" + RulesMonorepo + "/main"
}

func contentsAPIBase() string {
	if v := os.Getenv("SSG_RULES_CONTENTS_API"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://api.github.com/repos/" + RulesMonorepo + "/contents"
}

func manifestCachePath() string { return config.Path("rules-manifest.json") }

var httpClient = &http.Client{Timeout: apiTimeout}

func get(rawURL string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return httpClient.Do(req)
}

type SigningKey struct {
	Fingerprint  string `json:"fingerprint"`
	Alg          string `json:"alg"`
	PublicKeyHex string `json:"public_key_hex"`
}

type Ruleset struct {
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

type Manifest struct {
	Version           int        `json:"version"`
	UpdatedAt         string     `json:"updated_at"`
	Repo              string     `json:"repo"`
	Ref               string     `json:"ref"`
	SigningKey        SigningKey `json:"signing_key"`
	Rulesets          []Ruleset  `json:"rulesets"`
	EnvelopeSignature string     `json:"envelope_signature"`
}

type FetchedFile struct {
	Filename string
	Content  string
}

type Resolved struct {
	Entry       Ruleset
	Files       []FetchedFile
	ContentHash string
	Manifest    *Manifest
}

var ErrNoManifest = errors.New("hubmanifest: manifest unavailable")

var ErrNotInManifest = errors.New("hubmanifest: ruleset not in signed manifest")

var ErrNoFiles = errors.New("hubmanifest: ruleset .rules files unavailable")

type VerifyError struct {
	Kind     string
	Detail   string
	Expected string
	Computed string
}

func (e *VerifyError) Error() string {
	switch e.Kind {
	case "hash":
		return fmt.Sprintf("hubmanifest: content hash mismatch (expected %s, computed %s)", e.Expected, e.Computed)
	case "envelope":
		return "hubmanifest: manifest envelope signature invalid"
	case "signature":
		return "hubmanifest: ruleset signature verification failed"
	default:
		return "hubmanifest: verification failed: " + e.Detail
	}
}

func SHA256Hex(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func VerifyEd25519(content, signatureHex, publicKeyHex string) (bool, error) {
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

func isManifest(m *Manifest) bool {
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

type cachedManifest struct {
	FetchedAt int64     `json:"fetched_at"`
	Manifest  *Manifest `json:"manifest"`
}

func readCache() *cachedManifest {
	data, err := os.ReadFile(manifestCachePath())
	if err != nil {
		return nil
	}
	var probe struct {
		FetchedAt json.Number `json:"fetched_at"`
		Manifest  *Manifest   `json:"manifest"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil
	}
	fetchedAt, perr := probe.FetchedAt.Int64()
	if probe.FetchedAt == "" || perr != nil {
		return nil
	}
	if probe.Manifest == nil || !isManifest(probe.Manifest) {
		return nil
	}
	return &cachedManifest{FetchedAt: fetchedAt, Manifest: probe.Manifest}
}

func writeCache(m *Manifest) {
	_ = os.MkdirAll(filepath.Dir(manifestCachePath()), 0o755)
	entry := cachedManifest{FetchedAt: time.Now().UnixMilli(), Manifest: m}
	if data, err := json.Marshal(entry); err == nil {
		_ = os.WriteFile(manifestCachePath(), data, 0o644)
	}
}

func fetchManifestFrom(rawURL string) *Manifest {
	resp, err := get(rawURL, nil)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil
	}
	if !isManifest(&m) {
		return nil
	}
	return &m
}

func Load() *Manifest {
	if cached := readCache(); cached != nil {
		if time.Now().UnixMilli()-cached.FetchedAt < manifestCacheTTL.Milliseconds() {
			return cached.Manifest
		}
	}
	if m := fetchManifestFrom(manifestURL()); m != nil {
		writeCache(m)
		return m
	}
	if base := apiBase(); base != "" {
		if m := fetchManifestFrom(base + "/manifest"); m != nil {
			writeCache(m)
			return m
		}
	}
	if stale := readCache(); stale != nil {
		return stale.Manifest
	}
	return nil
}

func canonicalJSON(value any) string {
	switch v := value.(type) {
	case []any:
		var sb strings.Builder
		sb.WriteByte('[')
		for i, el := range v {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(canonicalJSON(el))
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
			sb.WriteString(jsonStringify(k))
			sb.WriteByte(':')
			sb.WriteString(canonicalJSON(v[k]))
		}
		sb.WriteByte('}')
		return sb.String()
	default:
		return jsonStringify(v)
	}
}

func jsonStringify(value any) string {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		b, _ := json.Marshal(value)
		return string(b)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func VerifyEnvelope(m *Manifest) (bool, error) {
	full, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	var generic map[string]any
	if err := json.Unmarshal(full, &generic); err != nil {
		return false, err
	}
	delete(generic, "envelope_signature")
	content := canonicalJSON(generic)
	return VerifyEd25519(content, m.EnvelopeSignature, m.SigningKey.PublicKeyHex)
}

func listDirOnGitHub(rulesPath string) []string {
	apiURL := contentsAPIBase() + "/" + rulesPath
	resp, err := get(apiURL, map[string]string{"Accept": "application/vnd.github+json"})
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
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

func fetchRawFile(filePath string) (string, bool) {
	resp, err := get(rulesRawBase()+"/"+filePath, nil)
	if err != nil {
		return "", false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", false
	}
	return string(body), true
}

func FetchFiles(entry Ruleset) []FetchedFile {
	filenames := listDirOnGitHub(entry.RulesPath)
	if len(filenames) == 0 {
		return nil
	}
	var results []FetchedFile
	for _, fn := range filenames {
		content, ok := fetchRawFile(entry.RulesPath + "/" + fn)
		if !ok {
			return nil
		}
		results = append(results, FetchedFile{Filename: fn, Content: content})
	}
	return results
}

type parsedRule struct {
	ruleName string
	rawText  string
}

var ruleHeaderRe = regexp.MustCompile(`^rule\s+([a-zA-Z0-9_-]+)\s*\{$`)

func parseRules(source string) []parsedRule {
	var out []parsedRule
	lines := strings.Split(source, "\n")
	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])
		i++
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := ruleHeaderRe.FindStringSubmatch(line)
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
			out = append(out, parsedRule{ruleName: name, rawText: strings.TrimSpace(strings.Join(raw, "\n"))})
		}
	}
	return out
}

func rulesFromFiles(files []FetchedFile) []parsedRule {
	var out []parsedRule
	if len(files) > 0 {
		out = make([]parsedRule, 0, len(files))
	}
	for _, f := range files {
		out = append(out, parseRules(f.Content)...)
	}
	return out
}

type RuleBlock struct {
	Name    string
	RawText string
}

func RuleBlocks(content string) []RuleBlock {
	parsed := parseRules(content)
	out := make([]RuleBlock, 0, len(parsed))
	for _, p := range parsed {
		out = append(out, RuleBlock{Name: p.ruleName, RawText: p.rawText})
	}
	return out
}

func BuildSigningContent(files []FetchedFile) string {
	rules := rulesFromFiles(files)
	sorted := make([]parsedRule, len(rules))
	copy(sorted, rules)
	sort.SliceStable(sorted, func(a, b int) bool { return sorted[a].ruleName < sorted[b].ruleName })
	parts := make([]string, len(sorted))
	for i, r := range sorted {
		parts[i] = r.rawText
	}
	return strings.Join(parts, "\n---\n")
}

func FindEntry(m *Manifest, id string) *Ruleset {
	if m == nil {
		return nil
	}
	for i := range m.Rulesets {
		if m.Rulesets[i].ID == id {
			return &m.Rulesets[i]
		}
	}
	return nil
}

func Resolve(id string) (*Resolved, error) {
	manifest := Load()
	if manifest == nil {
		return nil, ErrNoManifest
	}
	entry := FindEntry(manifest, id)
	if entry == nil {
		return nil, ErrNotInManifest
	}

	envelopeOk, _ := VerifyEnvelope(manifest)
	if !envelopeOk {
		return nil, &VerifyError{Kind: "envelope"}
	}

	files := FetchFiles(*entry)
	if len(files) == 0 {
		return nil, ErrNoFiles
	}
	signingContent := BuildSigningContent(files)
	if signingContent == "" {
		return nil, ErrNoFiles
	}

	computedHash := SHA256Hex(signingContent)
	if computedHash != entry.ContentHash {
		return nil, &VerifyError{Kind: "hash", Expected: entry.ContentHash, Computed: computedHash}
	}

	sigValid, _ := VerifyEd25519(signingContent, entry.ContentSignature, manifest.SigningKey.PublicKeyHex)
	if !sigValid {
		return nil, &VerifyError{Kind: "signature"}
	}

	return &Resolved{Entry: *entry, Files: files, ContentHash: computedHash, Manifest: manifest}, nil
}
