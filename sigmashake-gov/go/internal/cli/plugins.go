package cli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/safefs"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

func pluginsHubURL() string {
	return strings.TrimSuffix(strings.TrimSuffix(hubAPIBase(), "/"), "/api")
}

var pluginsSlugRE = lazyRe(`^[a-z0-9][a-z0-9-]{1,39}$`)

var pluginsSemverRE = lazyRe(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

var pluginsHex64RE = lazyRe(`^[0-9a-f]{64}$`)

var pluginsHexRE = lazyRe(`^[0-9a-f]+$`)

var pluginsNavQueryKeyRE = lazyRe(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
var pluginsNavQueryValueRE = lazyRe(`^[A-Za-z0-9._~:+-]{1,255}$`)

const (
	pluginsNavMaxEntries = 1024
	pluginsNavMaxLabel   = 128
	pluginsNavMaxSection = 64
	pluginsNavMaxOrder   = 10_000
)

var pluginsValidCategories = []string{
	"tools",
	"observability",
	"productivity",
	"integrations",
	"developer",
}

const pluginsMaxArtifactBytes = 50 * 1024 * 1024

const pluginsPublishShort = "Build + push source to GitHub + create a release; opens a submit form only when SSG_HUB_API_URL names a hub server that you run"

const pluginsReleaseAssetPrefix = "https://github.com/sigmashakeinc/sigmashake/releases/download/plugins/"

var pluginsManifestURLAllow = []string{
	"https://raw.githubusercontent.com/",
	pluginsReleaseAssetPrefix,
}

var pluginsPushExclude = map[string]bool{
	"node_modules": true,
	".git":         true,
	".ssg-stage":   true,
	".DS_Store":    true,
}

var errPluginsExit = errors.New("plugins command failed (see message above)")

var pluginsHTTPClientFunc = func() *http.Client {
	return &http.Client{Timeout: 30 * time.Second}
}

func pluginsHTTPClient() *http.Client { return pluginsHTTPClientFunc() }

func pluginsHTTPClientForHubPack(apiBase string) *http.Client {
	base := pluginsHTTPClient()
	client := *base
	origCheckRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if req != nil && req.URL != nil {
			baseURL, err := url.Parse(apiBase)
			if err != nil || req.URL.Scheme+"://"+req.URL.Host != baseURL.Scheme+"://"+baseURL.Host {
				req.Header.Del("Authorization")
			}
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		return nil
	}
	return &client
}

func pluginsRoot() string {
	if v := os.Getenv("SSG_PLUGINS_DIR"); v != "" {
		return v
	}
	return config.Path("plugins")
}

func pluginsStagingRoot() string { return filepath.Join(pluginsRoot(), pluginsStagingDirName) }

func pluginsDir(id string) string { return filepath.Join(pluginsRoot(), id) }

func pluginsPathInsideRoot(root, dir string, foldCase bool) bool {
	if foldCase {
		root, dir = strings.ToLower(root), strings.ToLower(dir)
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

var (
	pluginsRename        = os.Rename
	pluginsRenameGOOS    = runtime.GOOS
	pluginsRenameBackoff = 100 * time.Millisecond
)

const pluginsRenameTries = 5

const (
	winErrorAccessDenied     syscall.Errno = 5
	winErrorSharingViolation syscall.Errno = 32
	winErrorLockViolation    syscall.Errno = 33
)

func pluginsRenameBusy(goos string, err error) bool {
	var errno syscall.Errno
	if goos != "windows" || !errors.As(err, &errno) {
		return false
	}
	return errno == winErrorAccessDenied || errno == winErrorSharingViolation || errno == winErrorLockViolation
}

func pluginsRenameRetry(from, to string) error {
	err := pluginsRename(from, to)
	for try := 1; err != nil && try < pluginsRenameTries && pluginsRenameBusy(pluginsRenameGOOS, err); try++ {
		time.Sleep(pluginsRenameBackoff)
		err = pluginsRename(from, to)
	}
	return err
}

func pluginsReservedBuiltinID(id string) bool {
	return id == "workspace" || id == "terminal" || id == "sigma"
}

func pluginsIsBundledNeverHub(id string) bool {
	return id == "terminal" || id == "sigma" || id == "strike"
}

const (
	pluginsWorkspaceOwner     = config.WorkspacePluginOwner
	pluginsWorkspaceSignerEnv = "SSG_WORKSPACE_PLUGIN_SIGNING_FINGERPRINT"
)

func pluginsReviewedID(id string) bool {
	switch id {
	case "workspace", "agent-os", "thinktrace", "traffic", "vitals", "worktrees", "openrig", "voice-dictation", "factory", "sigmashake-scion":
		return true
	default:
		return false
	}
}

var pluginsSigningFingerprintRE = lazyRe(`^[0-9a-f]{64,512}$`)

func pluginsWorkspaceSignerPin() string {
	pin := strings.TrimSpace(os.Getenv(pluginsWorkspaceSignerEnv))
	if !pluginsSigningFingerprintRE().MatchString(pin) {
		return ""
	}
	return pin
}

func pluginsValidateBuiltinHubIdentity(packID, manifestID string) error {
	if pluginsIsBundledNeverHub(packID) || pluginsIsBundledNeverHub(manifestID) {
		bundled := packID
		if !pluginsIsBundledNeverHub(packID) {
			bundled = manifestID
		}
		return fmt.Errorf("plugin '%s' is bundled with ssg and cannot be installed or updated from the Hub", bundled)
	}
	if packID != manifestID {
		if pluginsReviewedID(packID) || pluginsReviewedID(manifestID) {
			return fmt.Errorf("reserved plugin identity mismatch: Hub pack '%s' must have the same plugin id as its signed manifest '%s'", packID, manifestID)
		}
		return fmt.Errorf("Hub pack '%s' must have the same plugin id as its signed manifest '%s'", packID, manifestID)
	}
	return nil
}

func pluginsManifestPath(id string) string { return filepath.Join(pluginsDir(id), "plugin.json") }

func pluginsInstallRecordPath(id string) string {
	return filepath.Join(pluginsDir(id), ".installed.json")
}

const pluginsStagingDirName = ".staging"

func pluginsRealRoot() (string, error) {
	real, err := filepath.EvalSymlinks(pluginsRoot())
	if err != nil {
		return "", fmt.Errorf("plugins root cannot be resolved: %v", err)
	}
	return real, nil
}

func pluginsCheckStagingMode(fi os.FileInfo) error {
	switch {
	case safefs.IsLink(fi.Mode()):
		return fmt.Errorf("refusing staging dir %s: it is a symbolic link", pluginsStagingRoot())
	case !fi.IsDir():
		return fmt.Errorf("refusing staging dir %s: it is not a directory", pluginsStagingRoot())
	case runtime.GOOS != "windows" && fi.Mode().Perm()&0o022 != 0:
		return fmt.Errorf("refusing staging dir %s: it is writable by group or others", pluginsStagingRoot())
	}
	return nil
}

func pluginsEnsureRoots() error {
	if err := os.MkdirAll(pluginsRoot(), 0o755); err != nil {
		return err
	}
	real, err := pluginsRealRoot()
	if err != nil {
		return err
	}
	fi, err := safefs.StatUnderRoot(real, pluginsStagingDirName)
	switch {
	case err == nil:
		if err = pluginsCheckStagingMode(fi); err != nil {
			return err
		}
	case errors.Is(err, safefs.ErrSymlink):
		return fmt.Errorf("refusing staging dir %s: %v", pluginsStagingRoot(), err)
	case !os.IsNotExist(err):
		return err
	default:
		if err = os.Mkdir(filepath.Join(real, pluginsStagingDirName), 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	if _, err = safefs.DirUnderRoot(real, pluginsStagingDirName); err != nil {
		return fmt.Errorf("refusing staging dir %s: %v", pluginsStagingRoot(), err)
	}
	return nil
}

func pluginsMakeStaging(prefix string) (string, error) {
	if err := pluginsEnsureRoots(); err != nil {
		return "", err
	}
	real, err := pluginsRealRoot()
	if err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(pluginsStagingRoot(), prefix)
	if err != nil {
		return "", err
	}
	if _, err = safefs.DirUnderRoot(real, filepath.Join(pluginsStagingDirName, filepath.Base(staging))); err != nil {
		_ = os.RemoveAll(staging)
		return "", fmt.Errorf("staging dir %s is not below the plugins root: %v", staging, err)
	}
	return staging, nil
}

func pluginsListInstalledIDs() []string {
	root := pluginsRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		dir := filepath.Join(root, name)
		fi, serr := os.Stat(dir)
		if serr != nil || !fi.IsDir() {
			continue
		}
		if _, ferr := os.Stat(filepath.Join(dir, "plugin.json")); ferr == nil {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

type pluginsNavEntry struct {
	Label   string `json:"label"`
	Path    string `json:"path"`
	Section string `json:"section,omitempty"`
	Order   *int   `json:"order,omitempty"`
}

type pluginsManifest struct {
	ID                 string               `json:"id"`
	Version            string               `json:"version"`
	Name               string               `json:"name"`
	Description        string               `json:"description"`
	Entry              string               `json:"entry"`
	ArtifactURL        string               `json:"artifact_url"`
	ArtifactSHA256     string               `json:"artifact_sha256"`
	ArtifactSignature  string               `json:"artifact_signature"`
	SigningFingerprint string               `json:"signing_fingerprint"`
	MinSSGVersion      string               `json:"min_ssg_version"`
	Nav                []pluginsNavEntry    `json:"nav"`
	Icon               string               `json:"icon,omitempty"`
	Capabilities       *pluginsCapabilities `json:"capabilities,omitempty"`
}

type pluginsCapabilities struct {
	API     []string `json:"api,omitempty"`
	Connect []string `json:"connect,omitempty"`
}

type pluginsInstallRecord struct {
	ID                 string  `json:"id"`
	Version            string  `json:"version"`
	InstalledAt        string  `json:"installed_at"`
	SourcePackID       *string `json:"source_pack_id"`
	SourceRepo         *string `json:"source_repo"`
	ContentHash        string  `json:"content_hash"`
	SigningFingerprint string  `json:"signing_fingerprint"`
	Enabled            bool    `json:"enabled"`
	Category           *string `json:"category"`
	AuthorGithub       *string `json:"author_github"`
	HomepageURL        *string `json:"homepage_url"`
	RepoURL            *string `json:"repo_url"`
	Source             string  `json:"source,omitempty"`
}

const pluginsSourceLocal = "local"

type pluginsLoaded struct {
	manifest pluginsManifest
	install  pluginsInstallRecord
}

func pluginsCanonicalNavPath(pluginID, value string) bool {
	prefix := "/plugins/" + pluginID + "/"
	queryAt := strings.IndexByte(value, '?')
	pathname := value
	query := ""
	if queryAt >= 0 {
		pathname = value[:queryAt]
		query = value[queryAt+1:]
	}
	if !pluginsNavShapeOK(pluginID, pathname, value, prefix) || !pluginsNavCharsOK(value) ||
		!pluginsNavSegmentsOK(pathname, prefix) {
		return false
	}
	if queryAt >= 0 && !pluginsNavQueryOK(query) {
		return false
	}
	return pluginsNavURLOK(value, pathname, query)
}

func pluginsNavShapeOK(pluginID, pathname, value, prefix string) bool {
	return pluginID != "" && strings.HasPrefix(pathname, prefix) && len(value) <= 512 &&
		!strings.ContainsAny(value, `%\#`)
}

func pluginsNavCharsOK(value string) bool {
	for _, char := range value {
		if char <= 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

func pluginsNavSegmentsOK(pathname, prefix string) bool {
	for _, segment := range strings.Split(pathname, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	suffix := strings.TrimPrefix(pathname, prefix)
	if suffix == "" {
		return true
	}
	for _, segment := range strings.Split(suffix, "/") {
		if segment == "" {
			return false
		}
	}
	return true
}

func pluginsNavQueryOK(query string) bool {
	if query == "" {
		return false
	}
	for _, pair := range strings.Split(query, "&") {
		key, valuePart, found := strings.Cut(pair, "=")
		if !found || !pluginsNavQueryKeyRE().MatchString(key) || !pluginsNavQueryValueRE().MatchString(valuePart) {
			return false
		}
	}
	return true
}

func pluginsNavURLOK(value, pathname, query string) bool {
	parsed, err := url.ParseRequestURI(value)
	return err == nil && parsed.Scheme == "" && parsed.Host == "" &&
		parsed.Path == pathname && parsed.RawQuery == query && parsed.Fragment == ""
}

func pluginsValidateNavEntry(raw map[string]any, pluginIDs ...string) (pluginsNavEntry, error) {
	label, err := pluginsNavStringField(raw, "label")
	if err != nil {
		return pluginsNavEntry{}, err
	}
	path, err := pluginsNavStringField(raw, "path")
	if err != nil {
		return pluginsNavEntry{}, err
	}
	if len(label) > pluginsNavMaxLabel {
		return pluginsNavEntry{}, fmt.Errorf("nav entry 'label' must contain 1..%d characters", pluginsNavMaxLabel)
	}
	pluginID := ""
	if len(pluginIDs) > 0 {
		pluginID = pluginIDs[0]
	} else {
		parts := strings.Split(path, "/")
		if len(parts) > 2 {
			pluginID = parts[2]
		}
	}
	if !pluginsCanonicalNavPath(pluginID, path) {
		return pluginsNavEntry{}, fmt.Errorf("nav entry path must be canonical and stay under /plugins/%s/: got '%s'", pluginID, path)
	}
	entry := pluginsNavEntry{Label: label, Path: path}
	if err := pluginsNavSection(raw, &entry); err != nil {
		return pluginsNavEntry{}, err
	}
	if err := pluginsNavOrder(raw, &entry); err != nil {
		return pluginsNavEntry{}, err
	}
	return entry, nil
}

func pluginsNavStringField(raw map[string]any, key string) (string, error) {
	v, ok := raw[key].(string)
	if !ok || v == "" {
		return "", fmt.Errorf("nav entry: field '%s': expected non-empty string", key)
	}
	return v, nil
}

func pluginsNavSection(raw map[string]any, entry *pluginsNavEntry) error {
	s, present := raw["section"]
	if !present {
		return nil
	}
	sv, sok := s.(string)
	if !sok {
		return errors.New("nav entry 'section': expected string")
	}
	if len(sv) > pluginsNavMaxSection {
		return fmt.Errorf("nav entry 'section' must contain at most %d characters", pluginsNavMaxSection)
	}
	entry.Section = sv
	return nil
}

func pluginsNavOrder(raw map[string]any, entry *pluginsNavEntry) error {
	o, present := raw["order"]
	if !present {
		return nil
	}
	of, ook := o.(float64)
	if !ook || math.Trunc(of) != of || of < -pluginsNavMaxOrder || of > pluginsNavMaxOrder {
		return errors.New("nav entry 'order' must be an integer from -10000 to 10000")
	}
	oi := int(of)
	entry.Order = &oi
	return nil
}

func pluginsParseManifest(raw []byte) (pluginsManifest, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return pluginsManifest{}, fmt.Errorf("invalid JSON: %w", err)
	}

	m, err := pluginsParseManifestCore(obj)
	if err != nil {
		return pluginsManifest{}, err
	}
	if err := pluginsParseManifestArtifact(obj, &m); err != nil {
		return pluginsManifest{}, err
	}
	if err := pluginsParseManifestMinVer(obj, &m); err != nil {
		return pluginsManifest{}, err
	}
	nav, err := pluginsParseManifestNav(obj, m.ID)
	if err != nil {
		return pluginsManifest{}, err
	}
	m.Nav = nav
	if v, present := obj["icon"]; present {
		s, sok := v.(string)
		if !sok {
			return pluginsManifest{}, errors.New("field 'icon': expected string")
		}
		m.Icon = s
	}
	caps, cerr := pluginsParseCapabilities(obj["capabilities"], obj)
	if cerr != nil {
		return pluginsManifest{}, cerr
	}
	m.Capabilities = caps
	return m, nil
}

func pluginsObjStr(obj map[string]any, key string) (string, error) {
	v, present := obj[key]
	if !present {
		return "", fmt.Errorf("field '%s': missing", key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("field '%s': expected string", key)
	}
	return s, nil
}

func pluginsObjOptStr(obj map[string]any, key string) (string, bool, error) {
	v, present := obj[key]
	if !present {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, fmt.Errorf("field '%s': expected string", key)
	}
	return s, true, nil
}

func pluginsParseManifestCore(obj map[string]any) (pluginsManifest, error) {
	id, err := pluginsObjStr(obj, "id")
	if err != nil {
		return pluginsManifest{}, err
	}
	if !pluginsSlugRE().MatchString(id) {
		return pluginsManifest{}, fmt.Errorf("field 'id': must match slug (got '%s')", id)
	}
	version, err := pluginsObjStr(obj, "version")
	if err != nil {
		return pluginsManifest{}, err
	}
	if !pluginsSemverRE().MatchString(version) {
		return pluginsManifest{}, fmt.Errorf("field 'version': expected semver (got '%s')", version)
	}
	name, err := pluginsObjStr(obj, "name")
	if err != nil {
		return pluginsManifest{}, err
	}
	description, err := pluginsObjStr(obj, "description")
	if err != nil {
		return pluginsManifest{}, err
	}
	entry, err := pluginsParseManifestEntry(obj)
	if err != nil {
		return pluginsManifest{}, err
	}
	return pluginsManifest{
		ID:          id,
		Version:     version,
		Name:        name,
		Description: description,
		Entry:       entry,
	}, nil
}

func pluginsParseManifestEntry(obj map[string]any) (string, error) {
	entry := "index.html"
	if v, present := obj["entry"]; present {
		s, ok := v.(string)
		if !ok {
			return "", errors.New("field 'entry': expected string")
		}
		entry = s
	}
	if strings.Contains(entry, "..") || strings.HasPrefix(entry, "/") {
		return "", fmt.Errorf("field 'entry': must be a relative path (got '%s')", entry)
	}
	return entry, nil
}

type pluginsArtifactField struct {
	key string
	re  func() *regexp.Regexp
	msg string
	dst func(m *pluginsManifest) *string
}

func pluginsArtifactFields() []pluginsArtifactField {
	return []pluginsArtifactField{
		{"artifact_sha256", pluginsHex64RE, "field 'artifact_sha256': expected 64 lowercase hex chars",
			func(m *pluginsManifest) *string { return &m.ArtifactSHA256 }},
		{"artifact_signature", pluginsHexRE, "field 'artifact_signature': expected lowercase hex",
			func(m *pluginsManifest) *string { return &m.ArtifactSignature }},
		{"signing_fingerprint", pluginsHexRE, "field 'signing_fingerprint': expected lowercase hex",
			func(m *pluginsManifest) *string { return &m.SigningFingerprint }},
	}
}

func pluginsParseManifestArtifact(obj map[string]any, m *pluginsManifest) error {
	artifactURL, hasArtifactURL, err := pluginsObjOptStr(obj, "artifact_url")
	if err != nil {
		return err
	}
	m.ArtifactURL = artifactURL
	if hasArtifactURL {
		return pluginsParseArtifactHub(obj, artifactURL, m)
	}
	return pluginsParseArtifactLocal(obj, m)
}

func pluginsParseArtifactHub(obj map[string]any, artifactURL string, m *pluginsManifest) error {
	if !strings.HasPrefix(artifactURL, "https://") {
		return errors.New("field 'artifact_url': must be https://")
	}
	for _, f := range pluginsArtifactFields() {
		s, err := pluginsObjStr(obj, f.key)
		if err != nil {
			return err
		}
		if !f.re().MatchString(s) {
			return errors.New(f.msg)
		}
		*f.dst(m) = s
	}
	return nil
}

func pluginsParseArtifactLocal(obj map[string]any, m *pluginsManifest) error {
	for _, f := range pluginsArtifactFields() {
		s, present, err := pluginsObjOptStr(obj, f.key)
		if err != nil {
			return err
		}
		if present && s != "" && !f.re().MatchString(s) {
			return errors.New(f.msg)
		}
		*f.dst(m) = s
	}
	return nil
}

func pluginsParseManifestMinVer(obj map[string]any, m *pluginsManifest) error {
	minVer, hasMinVer, err := pluginsObjOptStr(obj, "min_ssg_version")
	if err != nil {
		return err
	}
	if hasMinVer && minVer != "" && !pluginsSemverRE().MatchString(minVer) {
		return errors.New("field 'min_ssg_version': expected semver")
	}
	m.MinSSGVersion = minVer
	return nil
}

func pluginsParseManifestNav(obj map[string]any, id string) ([]pluginsNavEntry, error) {
	navRaw, present := obj["nav"]
	if !present {
		return nil, errors.New("field 'nav': expected array")
	}
	navSlice, ok := navRaw.([]any)
	if !ok {
		return nil, errors.New("field 'nav': expected array")
	}
	if len(navSlice) > pluginsNavMaxEntries {
		return nil, fmt.Errorf("field 'nav': at most %d entries", pluginsNavMaxEntries)
	}
	nav := make([]pluginsNavEntry, 0, len(navSlice))
	seenNavPaths := make(map[string]struct{}, len(navSlice))
	for _, el := range navSlice {
		m, mok := el.(map[string]any)
		if !mok {
			return nil, errors.New("nav entry: expected object")
		}
		ne, nerr := pluginsValidateNavEntry(m, id)
		if nerr != nil {
			return nil, nerr
		}
		if _, dup := seenNavPaths[ne.Path]; dup {
			return nil, fmt.Errorf("nav entry: duplicate path '%s'", ne.Path)
		}
		seenNavPaths[ne.Path] = struct{}{}
		nav = append(nav, ne)
	}
	return nav, nil
}

const pluginsCapabilityListMax = 64

func pluginsParseCapabilities(raw any, obj map[string]any) (*pluginsCapabilities, error) {
	if _, present := obj["capabilities"]; !present {
		return nil, nil
	}
	if raw == nil {
		return nil, nil
	}
	block, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("field 'capabilities': expected object")
	}
	out := &pluginsCapabilities{}
	api, err := pluginsCapabilityList(block, "api")
	if err != nil {
		return nil, err
	}
	connect, err := pluginsCapabilityList(block, "connect")
	if err != nil {
		return nil, err
	}
	out.API, out.Connect = api, connect
	if len(out.API) == 0 && len(out.Connect) == 0 {
		return nil, nil
	}
	return out, nil
}

func pluginsCapabilityList(block map[string]any, key string) ([]string, error) {
	v, present := block[key]
	if !present || v == nil {
		return nil, nil
	}
	arr, aok := v.([]any)
	if !aok {
		return nil, fmt.Errorf("field 'capabilities.%s': expected array of strings", key)
	}
	if len(arr) > pluginsCapabilityListMax {
		return nil, fmt.Errorf("field 'capabilities.%s': at most %d entries", key, pluginsCapabilityListMax)
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, sok := item.(string)
		if !sok || s == "" || len(s) > 256 {
			return nil, fmt.Errorf("field 'capabilities.%s': expected non-empty strings (max 256 chars)", key)
		}
		out = append(out, s)
	}
	return out, nil
}

func pluginsParseInstallRecord(raw []byte) (pluginsInstallRecord, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return pluginsInstallRecord{}, fmt.Errorf("invalid JSON: %w", err)
	}
	optStr := func(key string) *string {
		if v, ok := obj[key].(string); ok {
			return &v
		}
		return nil
	}

	req, err := pluginsObjStrs(obj, "id", "version", "installed_at", "content_hash", "signing_fingerprint")
	if err != nil {
		return pluginsInstallRecord{}, err
	}
	enabled := true
	if b, ok := obj["enabled"].(bool); ok {
		enabled = b
	}
	source, _ := obj["source"].(string)
	return pluginsInstallRecord{
		ID:                 req[0],
		Version:            req[1],
		InstalledAt:        req[2],
		SourcePackID:       optStr("source_pack_id"),
		SourceRepo:         optStr("source_repo"),
		ContentHash:        req[3],
		SigningFingerprint: req[4],
		Enabled:            enabled,
		Category:           optStr("category"),
		AuthorGithub:       optStr("author_github"),
		HomepageURL:        optStr("homepage_url"),
		RepoURL:            optStr("repo_url"),
		Source:             source,
	}, nil
}

func pluginsObjStrs(obj map[string]any, keys ...string) ([]string, error) {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		s, err := pluginsObjStr(obj, key)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func pluginsListInstalled() []pluginsLoaded {
	var out []pluginsLoaded
	for _, id := range pluginsListInstalledIDs() {
		l, ok := pluginsLoadOne(id)
		if ok {
			out = append(out, l)
		}
	}
	return out
}

func pluginsLoadOne(id string) (pluginsLoaded, bool) {
	mRaw, err := os.ReadFile(pluginsManifestPath(id))
	if err != nil {
		return pluginsLoaded{}, false
	}
	manifest, merr := pluginsParseManifest(mRaw)
	if merr != nil || manifest.ID != id {
		return pluginsLoaded{}, false
	}
	iRaw, err := os.ReadFile(pluginsInstallRecordPath(id))
	if err != nil {
		return pluginsLoaded{}, false
	}
	install, ierr := pluginsParseInstallRecord(iRaw)
	if ierr != nil || install.ID != id {
		return pluginsLoaded{}, false
	}
	return pluginsLoaded{manifest: manifest, install: install}, true
}

type pluginsTomlValue struct {
	kind    string
	str     string
	num     int
	boolean bool
	arr     []string
}

type pluginsTomlKV struct {
	key string
	val pluginsTomlValue
}

type pluginsParsedToml struct {
	root   []pluginsTomlKV
	tables map[string][]pluginsTomlKV
	arrays map[string][][]pluginsTomlKV
}

type pluginsNavConfig struct {
	label   string
	path    string
	section string
	order   int
	hasSec  bool
	hasOrd  bool
}

type pluginsConfig struct {
	id            string
	version       string
	name          string
	description   string
	category      string
	entry         string
	minSSGVersion string
	icon          string
	buildCommand  string
	artifactURL   string
	nav           []pluginsNavConfig
	capabilities  *pluginsCapabilities
	hasIcon       bool
	hasBuildCmd   bool
}

var pluginsTomlNameRE = lazyRe(`^[a-zA-Z0-9_-]+$`)

func pluginsStripComment(line string) string {
	var inStr byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inStr != 0 {
			if ch == '\\' {
				i++
				continue
			}
			if ch == inStr {
				inStr = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inStr = ch
			continue
		}
		if ch == '#' {
			return line[:i]
		}
	}
	return line
}

func pluginsUnescapeString(s string) string {
	s = strings.ReplaceAll(s, `\\`, " ")
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\t`, "\t")
	s = strings.ReplaceAll(s, `\r`, "\r")
	s = strings.ReplaceAll(s, "\x00", `\`)
	return s
}

func pluginsTokenizeValue(raw string, lineNum int) (pluginsTomlValue, error) {
	s := strings.TrimSpace(raw)
	if len(s) == 0 {
		return pluginsTomlValue{}, fmt.Errorf("line %d: empty value", lineNum)
	}
	if v, ok := pluginsTokenizeBare(s); ok {
		return v, nil
	}
	if v, ok := pluginsTokenizeQuoted(s); ok {
		return v, nil
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		arr, err := pluginsParseArray(s, lineNum)
		if err != nil {
			return pluginsTomlValue{}, err
		}
		return pluginsTomlValue{kind: "array", arr: arr}, nil
	}
	return pluginsTomlValue{}, fmt.Errorf("line %d: unrecognized value: %s", lineNum, s)
}

func pluginsTokenizeBare(s string) (pluginsTomlValue, bool) {
	if s == "true" {
		return pluginsTomlValue{kind: "bool", boolean: true}, true
	}
	if s == "false" {
		return pluginsTomlValue{kind: "bool", boolean: false}, true
	}
	if matched, _ := regexp.MatchString(`^-?\d+$`, s); matched {
		n, _ := strconv.Atoi(s)
		return pluginsTomlValue{kind: "int", num: n}, true
	}
	return pluginsTomlValue{}, false
}

func pluginsTokenizeQuoted(s string) (pluginsTomlValue, bool) {
	if len(s) < 2 {
		return pluginsTomlValue{}, false
	}
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		return pluginsTomlValue{kind: "string", str: pluginsUnescapeString(s[1 : len(s)-1])}, true
	}
	if strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'") {
		return pluginsTomlValue{kind: "string", str: s[1 : len(s)-1]}, true
	}
	return pluginsTomlValue{}, false
}

func pluginsParseArray(s string, lineNum int) ([]string, error) {
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if len(inner) == 0 {
		return []string{}, nil
	}
	parts := pluginsSplitArrayElems(inner)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		v, err := pluginsTokenizeValue(p, lineNum)
		if err != nil {
			return nil, err
		}
		if v.kind != "string" {
			return nil, fmt.Errorf("line %d: arrays of non-strings are not supported", lineNum)
		}
		out = append(out, v.str)
	}
	return out, nil
}

func pluginsSplitArrayElems(inner string) []string {
	var parts []string
	var cur strings.Builder
	var inStr byte
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if inStr != 0 {
			i = pluginsArrayStringByte(&cur, inner, i, &inStr)
			continue
		}
		if ch == '"' || ch == '\'' {
			inStr = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if strings.TrimSpace(cur.String()) != "" {
		parts = append(parts, cur.String())
	}
	return parts
}

func pluginsArrayStringByte(cur *strings.Builder, inner string, i int, inStr *byte) int {
	ch := inner[i]
	cur.WriteByte(ch)
	if ch == '\\' {
		if i+1 < len(inner) {
			cur.WriteByte(inner[i+1])
			i++
		}
		return i
	}
	if ch == *inStr {
		*inStr = 0
	}
	return i
}

func pluginsParseTomlRaw(text string) (pluginsParsedToml, error) {
	p := &pluginsTomlParser{
		out: pluginsParsedToml{
			tables: map[string][]pluginsTomlKV{},
			arrays: map[string][][]pluginsTomlKV{},
		},
		kind: "root",
	}

	lines := strings.Split(text, "\n")
	for i, rawLine := range lines {
		lineNum := i + 1
		line := strings.TrimSpace(pluginsStripComment(rawLine))
		if len(line) == 0 {
			continue
		}
		if err := p.parseLine(line, lineNum); err != nil {
			return pluginsParsedToml{}, err
		}
	}
	return p.out, nil
}

type pluginsTomlParser struct {
	out  pluginsParsedToml
	kind string
	name string
}

func (p *pluginsTomlParser) parseLine(line string, lineNum int) error {
	if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
		return p.arrayHeader(line, lineNum)
	}
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
		return p.tableHeader(line, lineNum)
	}
	return p.keyValue(line, lineNum)
}

func (p *pluginsTomlParser) arrayHeader(line string, lineNum int) error {
	name := strings.TrimSpace(line[2 : len(line)-2])
	if !pluginsTomlNameRE().MatchString(name) {
		return fmt.Errorf("line %d: invalid array-of-tables name '%s'", lineNum, name)
	}
	p.out.arrays[name] = append(p.out.arrays[name], []pluginsTomlKV{})
	p.kind, p.name = "array", name
	return nil
}

func (p *pluginsTomlParser) tableHeader(line string, lineNum int) error {
	name := strings.TrimSpace(line[1 : len(line)-1])
	if !pluginsTomlNameRE().MatchString(name) {
		return fmt.Errorf("line %d: invalid table name '%s'", lineNum, name)
	}
	if _, ok := p.out.tables[name]; !ok {
		p.out.tables[name] = []pluginsTomlKV{}
	}
	p.kind, p.name = "table", name
	return nil
}

func (p *pluginsTomlParser) keyValue(line string, lineNum int) error {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return fmt.Errorf("line %d: expected 'key = value', got: %s", lineNum, line)
	}
	key := strings.TrimSpace(line[:eq])
	rawVal := strings.TrimSpace(line[eq+1:])
	if !pluginsTomlNameRE().MatchString(key) {
		return fmt.Errorf("line %d: invalid key '%s'", lineNum, key)
	}
	val, err := pluginsTokenizeValue(rawVal, lineNum)
	if err != nil {
		return err
	}
	kv := pluginsTomlKV{key: key, val: val}

	switch p.kind {
	case "root":
		p.out.root = append(p.out.root, kv)
	case "table":
		p.out.tables[p.name] = append(p.out.tables[p.name], kv)
	case "array":
		entries := p.out.arrays[p.name]
		if len(entries) == 0 {
			return fmt.Errorf("line %d: array-of-tables not initialized", lineNum)
		}
		entries[len(entries)-1] = append(entries[len(entries)-1], kv)
		p.out.arrays[p.name] = entries
	}
	return nil
}

func pluginsFindKV(kvs []pluginsTomlKV, key string) (pluginsTomlKV, bool) {
	for _, kv := range kvs {
		if kv.key == key {
			return kv, true
		}
	}
	return pluginsTomlKV{}, false
}

func pluginsRequireString(kvs []pluginsTomlKV, key, where string) (string, error) {
	kv, ok := pluginsFindKV(kvs, key)
	if !ok {
		return "", fmt.Errorf("%s: missing required key '%s'", where, key)
	}
	if kv.val.kind != "string" {
		return "", fmt.Errorf("%s.%s: expected string", where, key)
	}
	return kv.val.str, nil
}

func pluginsOptionalString(kvs []pluginsTomlKV, key, where string) (string, bool, error) {
	kv, ok := pluginsFindKV(kvs, key)
	if !ok {
		return "", false, nil
	}
	if kv.val.kind != "string" {
		return "", false, fmt.Errorf("%s.%s: expected string", where, key)
	}
	return kv.val.str, true, nil
}

func pluginsOptionalNumber(kvs []pluginsTomlKV, key, where string) (int, bool, error) {
	kv, ok := pluginsFindKV(kvs, key)
	if !ok {
		return 0, false, nil
	}
	if kv.val.kind != "int" {
		return 0, false, fmt.Errorf("%s.%s: expected number", where, key)
	}
	return kv.val.num, true, nil
}

func pluginsParseToml(text string) (pluginsConfig, error) {
	parsed, err := pluginsParseTomlRaw(text)
	if err != nil {
		return pluginsConfig{}, err
	}

	fields := append([]pluginsTomlKV{}, parsed.root...)
	fields = append(fields, parsed.tables["plugin"]...)

	cfg, err := pluginsTomlHead(fields)
	if err != nil {
		return pluginsConfig{}, err
	}
	if err := pluginsTomlOptionalFields(fields, &cfg); err != nil {
		return pluginsConfig{}, err
	}

	buildKvs := parsed.tables["build"]
	buildCmd, hasBuildCmd, err := pluginsOptionalString(buildKvs, "command", "build")
	if err != nil {
		return pluginsConfig{}, err
	}
	if hasBuildCmd {
		cfg.buildCommand = buildCmd
		cfg.hasBuildCmd = true
	}

	capabilities, err := pluginsCapabilitiesFromToml(parsed.tables["capabilities"])
	if err != nil {
		return pluginsConfig{}, err
	}

	nav, err := pluginsTomlNav(parsed.arrays["nav"], cfg.id)
	if err != nil {
		return pluginsConfig{}, err
	}
	cfg.nav = nav
	cfg.capabilities = capabilities
	return cfg, nil
}

func pluginsRequireStrings(kvs []pluginsTomlKV, where string, keys ...string) ([]string, error) {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		s, err := pluginsRequireString(kvs, key, where)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func pluginsTomlHead(fields []pluginsTomlKV) (pluginsConfig, error) {
	req, err := pluginsRequireStrings(fields, "plugin", "id", "version", "name", "description", "category")
	if err != nil {
		return pluginsConfig{}, err
	}
	category := req[4]
	if !pluginsCategoryValid(category) {
		return pluginsConfig{}, fmt.Errorf(
			"plugin.category: must be one of %s (got '%s')",
			strings.Join(pluginsValidCategories, ", "), category)
	}
	minVer, err := pluginsRequireString(fields, "min_ssg_version", "plugin")
	if err != nil {
		return pluginsConfig{}, err
	}
	return pluginsConfig{
		id:            req[0],
		version:       req[1],
		name:          req[2],
		description:   req[3],
		category:      category,
		entry:         "index.html",
		minSSGVersion: minVer,
	}, nil
}

func pluginsTomlOptionalFields(fields []pluginsTomlKV, cfg *pluginsConfig) error {
	entry, hasEntry, err := pluginsOptionalString(fields, "entry", "plugin")
	if err != nil {
		return err
	}
	icon, hasIcon, err := pluginsOptionalString(fields, "icon", "plugin")
	if err != nil {
		return err
	}
	artifactURL, hasArtifactURL, err := pluginsOptionalString(fields, "artifact_url", "plugin")
	if err != nil {
		return err
	}
	setURL := hasArtifactURL && artifactURL != ""
	if setURL && !strings.HasPrefix(artifactURL, "https://") {
		return errors.New("plugin.artifact_url: must be https://")
	}
	if hasEntry {
		cfg.entry = entry
	}
	if hasIcon {
		cfg.icon = icon
		cfg.hasIcon = true
	}
	if setURL {
		cfg.artifactURL = artifactURL
	}
	return nil
}

func pluginsTomlNav(navArr [][]pluginsTomlKV, id string) ([]pluginsNavConfig, error) {
	if len(navArr) == 0 {
		return nil, errors.New("at least one [[nav]] entry is required (label + path)")
	}
	if len(navArr) > pluginsNavMaxEntries {
		return nil, fmt.Errorf("at most %d [[nav]] entries are allowed", pluginsNavMaxEntries)
	}
	nav := make([]pluginsNavConfig, 0, len(navArr))
	seenNavPaths := make(map[string]struct{}, len(navArr))
	for _, entryKvs := range navArr {
		nc, err := pluginsTomlNavEntry(entryKvs, id, seenNavPaths)
		if err != nil {
			return nil, err
		}
		nav = append(nav, nc)
	}
	return nav, nil
}

func pluginsTomlNavEntry(entryKvs []pluginsTomlKV, id string, seenNavPaths map[string]struct{}) (pluginsNavConfig, error) {
	label, lerr := pluginsRequireString(entryKvs, "label", "[[nav]]")
	if lerr != nil {
		return pluginsNavConfig{}, lerr
	}
	if len(label) == 0 || len(label) > pluginsNavMaxLabel {
		return pluginsNavConfig{}, errors.New("[[nav]].label must contain 1..128 characters")
	}
	path, perr := pluginsRequireString(entryKvs, "path", "[[nav]]")
	if perr != nil {
		return pluginsNavConfig{}, perr
	}
	if !pluginsCanonicalNavPath(id, path) {
		return pluginsNavConfig{}, fmt.Errorf("[[nav]].path must be canonical and stay under /plugins/%s/ (got '%s')", id, path)
	}
	if _, dup := seenNavPaths[path]; dup {
		return pluginsNavConfig{}, fmt.Errorf("[[nav]].path is duplicated (got '%s')", path)
	}
	seenNavPaths[path] = struct{}{}
	nc := pluginsNavConfig{label: label, path: path}
	if err := pluginsTomlNavSectionOrder(entryKvs, &nc); err != nil {
		return pluginsNavConfig{}, err
	}
	return nc, nil
}

func pluginsTomlNavSectionOrder(entryKvs []pluginsTomlKV, nc *pluginsNavConfig) error {
	section, hasSec, serr := pluginsOptionalString(entryKvs, "section", "[[nav]]")
	if serr != nil {
		return serr
	}
	if hasSec && (len(section) == 0 || len(section) > pluginsNavMaxSection) {
		return errors.New("[[nav]].section must contain 1..64 characters")
	}
	order, hasOrd, oerr := pluginsOptionalNumber(entryKvs, "order", "[[nav]]")
	if oerr != nil {
		return oerr
	}
	if hasOrd && (order < -pluginsNavMaxOrder || order > pluginsNavMaxOrder) {
		return errors.New("[[nav]].order must be from -10000 to 10000")
	}
	nc.section, nc.hasSec = section, hasSec
	nc.order, nc.hasOrd = order, hasOrd
	return nil
}

func pluginsCapabilitiesFromToml(kvs []pluginsTomlKV) (*pluginsCapabilities, error) {
	if len(kvs) == 0 {
		return nil, nil
	}
	api, err := pluginsTomlCapList(kvs, "api")
	if err != nil {
		return nil, err
	}
	connect, err := pluginsTomlCapList(kvs, "connect")
	if err != nil {
		return nil, err
	}
	if len(api) == 0 && len(connect) == 0 {
		return nil, nil
	}
	return &pluginsCapabilities{API: api, Connect: connect}, nil
}

func pluginsTomlCapList(kvs []pluginsTomlKV, key string) ([]string, error) {
	kv, ok := pluginsFindKV(kvs, key)
	if !ok {
		return nil, nil
	}
	if kv.val.kind != "array" {
		return nil, fmt.Errorf("capabilities.%s: expected array of strings", key)
	}
	if len(kv.val.arr) > pluginsCapabilityListMax {
		return nil, fmt.Errorf("capabilities.%s: at most %d entries", key, pluginsCapabilityListMax)
	}
	for _, item := range kv.val.arr {
		if item == "" || len(item) > 256 {
			return nil, fmt.Errorf("capabilities.%s: expected non-empty strings (max 256 chars)", key)
		}
	}
	return kv.val.arr, nil
}

func pluginsCategoryValid(c string) bool {
	for _, v := range pluginsValidCategories {
		if v == c {
			return true
		}
	}
	return false
}

func pluginsConfigToNav(nav []pluginsNavConfig) []pluginsNavEntry {
	out := make([]pluginsNavEntry, 0, len(nav))
	for _, n := range nav {
		e := pluginsNavEntry{Label: n.label, Path: n.path}
		if n.hasSec {
			e.Section = n.section
		}
		if n.hasOrd {
			o := n.order
			e.Order = &o
		}
		out = append(out, e)
	}
	return out
}

func pluginsKeyDir() string         { return config.Path("keys") }
func pluginsPrivateKeyPath() string { return filepath.Join(pluginsKeyDir(), "signing.key") }
func pluginsPublicKeyPath() string  { return filepath.Join(pluginsKeyDir(), "signing.pub") }

func pluginsSignContent(content string) (string, error) {
	raw, err := os.ReadFile(pluginsPrivateKeyPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", errors.New("No signing key found. Run: ssg keys generate")
		}
		return "", fmt.Errorf("Signing failed: %v", err)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return "", fmt.Errorf("Signing failed: %v", err)
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return "", errors.New("Signing failed: key is not Ed25519")
	}
	sig := ed25519.Sign(priv, []byte(content))
	return hex.EncodeToString(sig), nil
}

func pluginsLoadPublicKey() (string, error) {
	raw, err := os.ReadFile(pluginsPublicKeyPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", errors.New("No public key found. Run: ssg keys generate")
		}
		return "", fmt.Errorf("Failed to load public key: %v", err)
	}
	return hex.EncodeToString(raw), nil
}

func pluginsSHA256Hex(bytes []byte) string {
	sum := sha256.Sum256(bytes)
	return hex.EncodeToString(sum[:])
}

func pluginsTitleCase(slug string) string {
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

func pluginsFormatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
}

func pluginsTarBinary() string {
	if runtime.GOOS == "windows" {
		native := `C:\Windows\System32\tar.exe`
		if _, err := os.Stat(native); err == nil {
			return native
		}
	}
	return "tar"
}

func pluginsCopyDir(src, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		from := filepath.Join(src, e.Name())
		to := filepath.Join(dest, e.Name())
		if e.IsDir() {
			if err := pluginsCopyDir(from, to); err != nil {
				return err
			}
			continue
		}
		data, rerr := os.ReadFile(from)
		if rerr != nil {
			return rerr
		}
		if werr := os.WriteFile(to, data, 0o644); werr != nil {
			return werr
		}
	}
	return nil
}

func pluginsSemverGTE(a, b string) bool {
	if a == "0.0.0-dev" || strings.HasPrefix(a, "0.0.0-dev+") {
		return true
	}
	parse := func(v string) [3]int {
		core := v
		if i := strings.IndexByte(v, '-'); i >= 0 {
			core = v[:i]
		}
		parts := strings.Split(core, ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			out[i], _ = strconv.Atoi(parts[i])
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return true
		}
		if pa[i] < pb[i] {
			return false
		}
	}
	return true
}

func pluginsMinVersionOK(version, minVer string) (ok bool, devSkip bool) {
	if strings.HasPrefix(version, "0.0.0-dev") {
		return true, true
	}
	return pluginsSemverGTE(version, minVer), false
}

func pluginsCheckMinSSG(minVer string) error {
	ok, devSkip := pluginsMinVersionOK(Version, minVer)
	if devSkip {
		fmt.Fprintf(os.Stderr, "[ssg] dev build: min_ssg_version %s not checked\n", minVer)
	}
	if !ok {
		return fmt.Errorf("plugin requires SSG >= %s but this build is %s", minVer, Version)
	}
	return nil
}

func pluginsSemverGT(a, b string) bool {
	parse := func(v string) [3]int {
		core := v
		if i := strings.IndexByte(v, '-'); i >= 0 {
			core = v[:i]
		}
		parts := strings.Split(core, ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			out[i], _ = strconv.Atoi(parts[i])
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return true
		}
		if pa[i] < pb[i] {
			return false
		}
	}
	return false
}

func pluginsRunCmd(name string, args []string, cwd string) (stdout, stderr string, code int) {
	cmd := exec.Command(name, args...)
	winhide.Hide(cmd)
	if cwd != "" {
		cmd.Dir = cwd
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code = 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return strings.TrimSpace(outBuf.String()), strings.TrimSpace(errBuf.String()), code
}

func pluginsOpenBrowser(target string) (bool, string) {
	if reason := pluginsBrowserSkipReason(); reason != "" {
		return false, reason
	}
	name, args := pluginsBrowserCommand(target)
	if _, err := lookPath(name); err != nil {
		return false, name + " not found"
	}
	cmd := exec.Command(name, args...)
	winhide.Hide(cmd)
	if err := browserStart(cmd); err != nil {
		return false, err.Error()
	}
	go func() { _ = cmd.Wait() }()
	return true, ""
}

func pluginsBrowserSkipReason() string {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return "remote session (SSH)"
	}
	if os.Getenv("SSG_NO_BROWSER") == "1" {
		return "SSG_NO_BROWSER=1"
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return "no display"
	}
	return ""
}

func pluginsBrowserCommand(target string) (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		return "open", []string{target}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", target}
	default:
		return "xdg-open", []string{target}
	}
}

func pluginsManifestToOrderedJSON(m pluginsManifest) ([]byte, error) {
	navBytes, err := json.MarshalIndent(m.Nav, "  ", "  ")
	if err != nil {
		return nil, err
	}
	type field struct {
		key string
		val any
	}
	fields := []field{
		{"id", m.ID},
		{"version", m.Version},
		{"name", m.Name},
		{"description", m.Description},
		{"entry", m.Entry},
	}
	if m.ArtifactURL != "" {
		fields = append(fields, field{"artifact_url", m.ArtifactURL})
	}
	fields = append(fields,
		field{"artifact_sha256", m.ArtifactSHA256},
		field{"artifact_signature", m.ArtifactSignature},
		field{"signing_fingerprint", m.SigningFingerprint},
		field{"min_ssg_version", m.MinSSGVersion},
		field{"nav", json.RawMessage(navBytes)},
	)
	if m.Icon != "" {
		fields = append(fields, field{"icon", m.Icon})
	}
	if m.Capabilities != nil {
		capBytes, cerr := json.MarshalIndent(m.Capabilities, "  ", "  ")
		if cerr != nil {
			return nil, cerr
		}
		fields = append(fields, field{"capabilities", json.RawMessage(capBytes)})
	}
	var buf bytes.Buffer
	buf.WriteString("{\n")
	for i, f := range fields {
		kb, _ := json.Marshal(f.key)
		var vb []byte
		if rm, ok := f.val.(json.RawMessage); ok {
			vb = []byte(rm)
		} else {
			vb, _ = json.Marshal(f.val)
		}
		buf.WriteString("  ")
		buf.Write(kb)
		buf.WriteString(": ")
		buf.Write(vb)
		if i < len(fields)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("}")
	return buf.Bytes(), nil
}

func newPluginsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugins <subcommand>",
		Short: "Author, install, and manage SSG dashboard plugins",
		RunE:  unknownSubcommandRunE,
		Long: `ssg plugins — Plugin authoring and management

Authoring:
  ssg plugins init <name>          Scaffold a new plugin project
                                     --dir=<path>: parent directory (default: cwd)
  ssg plugins build [path]         Build + sign the plugin in <path> (default: .)
                                     Produces dist/<id>-<version>.tar.gz + plugin.json
  ssg plugins publish [path]       Build + create GitHub release; submit form needs SSG_HUB_API_URL
                                     --repo=<owner/name>: target repo (default: derive)
                                     --public / --private: visibility
                                     --yes: skip the public-exposure confirmation
                                     --no-browser: don't open browser

Management:
  ssg plugins list [--json]        List installed plugins on this machine
  ssg plugins install <pack-id>    Install a plugin from the hub
  ssg plugins update [id]          Update one plugin (or all) to the latest hub version
  ssg plugins uninstall <id>       Remove an installed plugin
  ssg plugins info <id>            Show metadata for an installed plugin

Trust:
  Plugins are signed with the publisher's Ed25519 key (~/.sigmashake/keys/).
  Run 'ssg keys generate' once before publishing your first plugin.

Docs: https://docs.sigmashake.com/plugins/getting-started`,
	}
	cmd.AddCommand(
		newPluginsInitCmd(),
		newPluginsBuildCmd(),
		newPluginsPublishCmd(),
		newPluginsListCmd(),
		newPluginsForkCmd(),
		newPluginsInstallCmd(),
		newPluginsUpdateCmd(),
		newPluginsUninstallCmd(),
		newPluginsInfoCmd(),
		newPluginsEmitCmd(),
	)
	return cmd
}

func newPluginsInitCmd() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "init <name>",
		Short: "Scaffold a new plugin project (plugin.toml + src/ template)",
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return pluginsRunInit(name, dir)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "parent directory for the new plugin project (default: cwd)")
	return cmd
}

func newPluginsBuildCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "build [path]",
		Short: "Bundle src/ → dist/ tar.gz, Ed25519-sign, and write plugin.json",
		RunE: func(_ *cobra.Command, args []string) error {
			path := "."
			if len(args) > 0 {
				path = args[0]
			}
			return pluginsRunBuild(path)
		},
	}
	return cmd
}

func newPluginsPublishCmd() *cobra.Command {
	var (
		repo      string
		noBrowser bool
		public    bool
		private   bool
		yes       bool
	)
	cmd := &cobra.Command{
		Use:   "publish [path]",
		Short: pluginsPublishShort,
		RunE: func(_ *cobra.Command, args []string) error {
			path := "."
			if len(args) > 0 {
				path = args[0]
			}
			return pluginsRunPublish(path, repo, noBrowser, public, private, yes)
		},
	}
	f := cmd.Flags()
	f.StringVar(&repo, "repo", "", "target GitHub repo in owner/name form (default: derive from id)")
	f.BoolVar(&noBrowser, "no-browser", false, "skip opening the browser after publish")
	f.BoolVar(&public, "public", false, "force public repo visibility")
	f.BoolVar(&private, "private", false, "force private repo visibility")
	f.BoolVarP(&yes, "yes", "y", false, "skip the public-exposure confirmation prompt")
	return cmd
}

func newPluginsListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List installed plugins on this machine",
		RunE: func(_ *cobra.Command, _ []string) error {
			return pluginsRunList(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newPluginsForkCmd() *cobra.Command {
	var (
		id   string
		name string
		dir  string
	)
	cmd := &cobra.Command{
		Use:    "fork <hub-plugin-id>",
		Short:  "Clone a hub plugin's source repo into an editable local project",
		Hidden: true,
		RunE: func(_ *cobra.Command, args []string) error {
			hubID := ""
			if len(args) > 0 {
				hubID = args[0]
			}
			return pluginsRunFork(hubID, id, name, dir)
		},
	}
	f := cmd.Flags()
	f.StringVar(&id, "id", "", "new plugin id (default: <source-id>-fork)")
	f.StringVar(&name, "name", "", "new display name (default: '<source name> (fork)')")
	f.StringVar(&dir, "dir", "", "parent directory (default: cwd)")
	return cmd
}

func newPluginsInstallCmd() *cobra.Command {
	var from string
	var force bool
	cmd := &cobra.Command{
		Use:   "install <pack-id> | --from <path>",
		Short: "Install a plugin from the hub (or a local build with --from)",
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			if strings.TrimSpace(from) != "" {
				if id != "" {
					fmt.Fprintln(os.Stderr, "Pass either a hub <pack-id> or --from <path>, not both.")
					return errPluginsExit
				}
				return pluginsRunInstallLocal(from, force)
			}
			if force {
				fmt.Fprintln(os.Stderr, "--force applies to --from installs; use 'ssg plugins update' for hub plugins.")
				return errPluginsExit
			}
			return pluginsRunInstall(id)
		},
	}
	f := cmd.Flags()
	f.StringVar(&from, "from", "", "install from a local built plugin directory or .tar.gz (UNSIGNED); use the dist/ directory from `ssg plugins build`")
	f.BoolVar(&force, "force", false, "with --from: replace an already-installed plugin of the same id")
	return cmd
}

func newPluginsUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update [id]",
		Short: "Update one plugin (or all) to the latest hub version",
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return pluginsRunUpdate(id)
		},
	}
	return cmd
}

func newPluginsUninstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "uninstall <id>",
		Aliases: []string{"remove"},
		Short:   "Remove an installed plugin",
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return pluginsRunUninstall(id)
		},
	}
	return cmd
}

func newPluginsInfoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "info <id>",
		Short: "Show metadata for an installed plugin",
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return pluginsRunInfo(id)
		},
	}
	return cmd
}

func pluginsRunInit(name, dirFlag string) error {
	if name == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg plugins init <name>")
		fmt.Fprintln(os.Stderr, "Example: ssg plugins init my-cool-tool")
		return errPluginsExit
	}
	if !pluginsSlugRE().MatchString(name) {
		fmt.Fprintf(os.Stderr,
			"Invalid plugin name '%s'. Use lowercase letters, digits, and dashes; 2–40 chars; must start with a letter or digit.\n",
			name)
		return errPluginsExit
	}
	parent, err := os.Getwd()
	if err != nil {
		parent = "."
	}
	if dirFlag != "" {
		if abs, aerr := filepath.Abs(dirFlag); aerr == nil {
			parent = abs
		} else {
			parent = dirFlag
		}
	}
	target := filepath.Join(parent, name)
	if _, serr := os.Stat(target); serr == nil {
		fmt.Fprintf(os.Stderr, "Directory already exists: %s\n", target)
		return errPluginsExit
	}

	if err := pluginsInitScaffold(target, name); err != nil {
		return err
	}

	fmt.Printf("✓ Created plugin scaffold at %s\n\n", target)
	fmt.Println("Next steps:")
	fmt.Printf("  cd %s\n", name)
	fmt.Println("  # edit plugin.toml + src/ to taste")
	fmt.Println("  ssg plugins build      # produces dist/<id>-<version>.tar.gz")
	fmt.Println("  ssg plugins publish    # push to GitHub; submit form needs SSG_HUB_API_URL")
	fmt.Println("")
	fmt.Println("Docs: https://docs.sigmashake.com/plugins/getting-started")
	return nil
}

func pluginsInitScaffold(target, name string) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("plugins init: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(target, "src"), 0o755); err != nil {
		return fmt.Errorf("plugins init: %w", err)
	}

	for _, tf := range pluginsTemplateFiles {
		full := filepath.Join(target, tf.path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return fmt.Errorf("plugins init: %w", err)
		}
		stamped := tf.content
		stamped = strings.ReplaceAll(stamped, "__PLUGIN_ID__", name)
		stamped = strings.ReplaceAll(stamped, "__PLUGIN_NAME__", pluginsTitleCase(name))
		stamped = strings.ReplaceAll(stamped, "__SSG_VERSION__", Version)
		if err := os.WriteFile(full, []byte(stamped), 0o644); err != nil {
			return fmt.Errorf("plugins init: %w", err)
		}
	}
	return nil
}

type pluginsBuildResult struct {
	config       pluginsConfig
	artifactPath string
	manifestPath string
	sha256       string
	signature    string
	publicKey    string
}

func pluginsLoadConfig(pluginRoot string) (pluginsConfig, error) {
	tomlPath := filepath.Join(pluginRoot, "plugin.toml")
	raw, err := os.ReadFile(tomlPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Not a plugin project: missing %s\n", tomlPath)
		fmt.Fprintln(os.Stderr, "Run `ssg plugins init <name>` to scaffold one.")
		return pluginsConfig{}, errPluginsExit
	}
	cfg, perr := pluginsParseToml(string(raw))
	if perr != nil {
		fmt.Fprintf(os.Stderr, "Invalid plugin.toml: %s\n", perr.Error())
		return pluginsConfig{}, errPluginsExit
	}
	if !pluginsSlugRE().MatchString(cfg.id) {
		fmt.Fprintf(os.Stderr,
			"Invalid plugin id '%s': must match slug (lowercase, dashes, 2–40 chars).\n", cfg.id)
		return pluginsConfig{}, errPluginsExit
	}
	if !pluginsSemverRE().MatchString(cfg.version) {
		fmt.Fprintf(os.Stderr, "Invalid version '%s': expected semver (e.g. 0.1.0).\n", cfg.version)
		return pluginsConfig{}, errPluginsExit
	}
	if !pluginsSemverRE().MatchString(cfg.minSSGVersion) {
		fmt.Fprintf(os.Stderr, "Invalid min_ssg_version '%s': expected semver (e.g. 0.29.0).\n", cfg.minSSGVersion)
		return pluginsConfig{}, errPluginsExit
	}
	return cfg, nil
}

func pluginsBuildCore(pluginRoot string) (pluginsBuildResult, error) {
	cfg, err := pluginsLoadConfig(pluginRoot)
	if err != nil {
		return pluginsBuildResult{}, err
	}
	srcDir := filepath.Join(pluginRoot, "src")
	if err := pluginsBuildCheckSources(cfg, srcDir); err != nil {
		return pluginsBuildResult{}, err
	}

	distDir := filepath.Join(pluginRoot, "dist")
	_ = os.RemoveAll(distDir)
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		return pluginsBuildResult{}, fmt.Errorf("plugins build: %w", err)
	}

	if err := pluginsBuildProduceDist(cfg, pluginRoot, srcDir, distDir); err != nil {
		return pluginsBuildResult{}, err
	}

	artifactPath, err := pluginsBuildTarball(cfg, pluginRoot, distDir)
	if err != nil {
		return pluginsBuildResult{}, err
	}

	sha, sig, pub, err := pluginsBuildSign(artifactPath)
	if err != nil {
		return pluginsBuildResult{}, err
	}

	manifestPath, err := pluginsBuildWriteManifest(cfg, pluginRoot, sha, sig, pub)
	if err != nil {
		return pluginsBuildResult{}, err
	}

	return pluginsBuildResult{
		config:       cfg,
		artifactPath: artifactPath,
		manifestPath: manifestPath,
		sha256:       sha,
		signature:    sig,
		publicKey:    pub,
	}, nil
}

func pluginsBuildCheckSources(cfg pluginsConfig, srcDir string) error {
	if cfg.hasBuildCmd {
		return nil
	}
	if _, serr := os.Stat(srcDir); serr != nil {
		fmt.Fprintf(os.Stderr, "Missing src/ directory at %s\n", srcDir)
		return errPluginsExit
	}
	entryPath := filepath.Join(srcDir, cfg.entry)
	if _, eerr := os.Stat(entryPath); eerr != nil {
		fmt.Fprintf(os.Stderr,
			"Entry file %s not found in src/. Set [build] entry in plugin.toml or add src/%s.\n",
			cfg.entry, cfg.entry)
		return errPluginsExit
	}
	return nil
}

func pluginsBuildProduceDist(cfg pluginsConfig, pluginRoot, srcDir, distDir string) error {
	if cfg.hasBuildCmd {
		fmt.Printf("→ %s\n", cfg.buildCommand)
		stdout, stderr, code := pluginsRunCmd("sh", []string{"-c", cfg.buildCommand}, pluginRoot)
		if code != 0 {
			fmt.Fprintf(os.Stderr, "Build command failed:\n%s\n", stderr)
			return errPluginsExit
		}
		if stdout != "" {
			fmt.Println(stdout)
		}
	} else {
		if cerr := pluginsCopyDir(srcDir, distDir); cerr != nil {
			return fmt.Errorf("plugins build: %w", cerr)
		}
	}

	if _, derr := os.Stat(filepath.Join(distDir, cfg.entry)); derr != nil {
		fmt.Fprintf(os.Stderr,
			"Build did not produce dist/%s. Adjust [build] command or entry in plugin.toml.\n", cfg.entry)
		return errPluginsExit
	}
	return nil
}

func pluginsBuildTarball(cfg pluginsConfig, pluginRoot, distDir string) (string, error) {
	tarStaging := filepath.Join(pluginRoot, ".ssg-stage")
	_ = os.RemoveAll(tarStaging)
	if err := os.MkdirAll(tarStaging, 0o755); err != nil {
		return "", fmt.Errorf("plugins build: %w", err)
	}
	if cerr := pluginsCopyDir(distDir, filepath.Join(tarStaging, "dist")); cerr != nil {
		return "", fmt.Errorf("plugins build: %w", cerr)
	}

	artifactName := fmt.Sprintf("%s-%s.tar.gz", cfg.id, cfg.version)
	artifactPath := filepath.Join(pluginRoot, "dist", artifactName)
	_, tarErr, tarCode := pluginsRunCmd(pluginsTarBinary(),
		[]string{"-czf", artifactPath, "-C", tarStaging, "dist"}, "")
	if tarCode != 0 {
		fmt.Fprintf(os.Stderr, "tar failed: %s\n", tarErr)
		return "", errPluginsExit
	}
	_ = os.RemoveAll(tarStaging)
	return artifactPath, nil
}

func pluginsBuildSign(artifactPath string) (sha, sig, pub string, err error) {
	artifactBytes, rerr := os.ReadFile(artifactPath)
	if rerr != nil {
		return "", "", "", fmt.Errorf("plugins build: %w", rerr)
	}
	sha = pluginsSHA256Hex(artifactBytes)

	sig, serr := pluginsSignContent(sha)
	if serr != nil {
		fmt.Fprintf(os.Stderr, "Signing failed: %s\n", serr.Error())
		fmt.Fprintln(os.Stderr, "Run `ssg keys generate` once before publishing.")
		return "", "", "", errPluginsExit
	}
	pub, perr := pluginsLoadPublicKey()
	if perr != nil {
		fmt.Fprintf(os.Stderr, "Could not read public key: %s\n", perr.Error())
		return "", "", "", errPluginsExit
	}
	return sha, sig, pub, nil
}

func pluginsBuildWriteManifest(cfg pluginsConfig, pluginRoot, sha, sig, pub string) (string, error) {
	manifest := pluginsManifest{
		ID:                 cfg.id,
		Version:            cfg.version,
		Name:               cfg.name,
		Description:        cfg.description,
		Entry:              cfg.entry,
		ArtifactURL:        cfg.artifactURL,
		ArtifactSHA256:     sha,
		ArtifactSignature:  sig,
		SigningFingerprint: pub,
		MinSSGVersion:      cfg.minSSGVersion,
		Nav:                pluginsConfigToNav(cfg.nav),
	}
	if cfg.hasIcon {
		manifest.Icon = cfg.icon
	}
	manifest.Capabilities = cfg.capabilities

	roundBytes, _ := pluginsManifestToOrderedJSON(manifest)
	if _, rverr := pluginsParseManifest(roundBytes); rverr != nil {
		fmt.Fprintf(os.Stderr, "Generated manifest failed validation: %s\n", rverr.Error())
		return "", errPluginsExit
	}

	manifestPath := filepath.Join(pluginRoot, "dist", "plugin.json")
	manifestBytes, merr := pluginsManifestToOrderedJSON(manifest)
	if merr != nil {
		return "", fmt.Errorf("plugins build: %w", merr)
	}
	manifestBytes = append(manifestBytes, '\n')
	if werr := os.WriteFile(manifestPath, manifestBytes, 0o644); werr != nil {
		return "", fmt.Errorf("plugins build: %w", werr)
	}
	return manifestPath, nil
}

func pluginsRunBuild(path string) error {
	root, err := filepath.Abs(path)
	if err != nil {
		root = path
	}
	result, berr := pluginsBuildCore(root)
	if berr != nil {
		return berr
	}
	var size int64
	if fi, ferr := os.Stat(result.artifactPath); ferr == nil {
		size = fi.Size()
	}
	fmt.Printf("✓ Built %s v%s\n", result.config.id, result.config.version)
	fmt.Printf("  Artifact: %s (%s)\n", result.artifactPath, pluginsFormatBytes(size))
	fmt.Printf("  Manifest: %s\n", result.manifestPath)
	fmt.Printf("  SHA-256:  %s\n", result.sha256)
	fmt.Printf("  Signed by: %s…\n", pluginsTruncate(result.publicKey, 32))
	fmt.Println("")
	fmt.Printf(pluginsBuildInstallHint, filepath.Dir(result.manifestPath))
	fmt.Println(pluginsBuildNextHint)
	return nil
}

const pluginsBuildNextHint = "Next: `ssg plugins publish` to push to GitHub and create a release."

const pluginsBuildInstallHint = "Install this build here: `ssg plugins install --from %s`\n"

func pluginsTruncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func pluginsReleaseTag(id, version string) string { return id + "-v" + version }

func pluginsArtifactAssetName(id, version string) string {
	return id + "-v" + version + ".tar.gz"
}

func pluginsManifestURLFor(fullRepo, id string) string {
	return fmt.Sprintf("https://raw.githubusercontent.com/%s/main/plugins/%s/plugin.json", fullRepo, id)
}

func pluginsRunPublish(path, repoFlag string, noBrowser, public, private, yes bool) error {
	root, err := filepath.Abs(path)
	if err != nil {
		root = path
	}

	ghUser, err := pluginsPublishPreflight()
	if err != nil {
		return err
	}

	visibility := pluginsPublishVisibility(public, private)
	fmt.Println("\nPublishing plugin")
	if !pluginsConfirmVisibility(visibility, yes) {
		fmt.Println("Aborted — nothing was published.")
		return errPluginsExit
	}

	build, berr := pluginsBuildCore(root)
	if berr != nil {
		return berr
	}
	cfg := build.config

	fullRepo, repoURL := pluginsPublishRepo(repoFlag, ghUser, cfg.id)

	if err := pluginsPublishEnsureRepo(fullRepo, repoURL, visibility, cfg); err != nil {
		return err
	}

	tag := pluginsReleaseTag(cfg.id, cfg.version)
	artifactName := pluginsArtifactAssetName(cfg.id, cfg.version)
	artifactURL := fmt.Sprintf("%s/releases/download/%s/%s", repoURL, tag, artifactName)
	manifestURL := pluginsManifestURLFor(fullRepo, cfg.id)

	if err := pluginsPublishManifest(build, cfg, artifactURL, repoURL); err != nil {
		return err
	}

	if err := pluginsPublishRelease(tag, fullRepo, cfg, build, artifactName); err != nil {
		return err
	}

	submitURL := pluginsPublishSubmitURL(cfg, build, repoURL, manifestURL, artifactURL, visibility)
	pluginsPublishSummary(repoURL, tag, manifestURL, artifactURL, visibility)
	pluginsPublishNextSteps(visibility, submitURL, noBrowser)
	return nil
}

func pluginsPublishPreflight() (string, error) {
	if !pluginsGhInstalled() {
		fmt.Fprintln(os.Stderr, strings.Join([]string{
			"ssg plugins publish requires the GitHub CLI (gh).",
			"",
			"Install: brew install gh   |   winget install GitHub.cli",
			"Then:    gh auth login",
		}, "\n"))
		return "", errPluginsExit
	}
	ghUser := pluginsGhCurrentUser()
	if ghUser == "" {
		fmt.Fprintln(os.Stderr, "Not authenticated with GitHub. Run: gh auth login")
		return "", errPluginsExit
	}
	return ghUser, nil
}

func pluginsPublishVisibility(public, private bool) string {
	visibility := "public"
	if private {
		visibility = "private"
	} else if public {
		visibility = "public"
	}
	return visibility
}

func pluginsPublishRepo(repoFlag, ghUser, id string) (fullRepo, repoURL string) {
	repoOwner := ghUser
	repoName := "ssg-plugin-" + id
	if repoFlag != "" {
		if strings.Contains(repoFlag, "/") {
			parts := strings.SplitN(repoFlag, "/", 2)
			if parts[0] != "" {
				repoOwner = parts[0]
			}
			if len(parts) > 1 && parts[1] != "" {
				repoName = parts[1]
			}
		} else {
			repoName = repoFlag
		}
	}
	fullRepo = repoOwner + "/" + repoName
	return fullRepo, "https://github.com/" + fullRepo
}

func pluginsPublishEnsureRepo(fullRepo, repoURL, visibility string, cfg pluginsConfig) error {
	checkOut, _, checkCode := pluginsRunCmd("gh",
		[]string{"repo", "view", fullRepo, "--json", "name,visibility"}, "")
	if checkCode != 0 {
		return pluginsPublishCreateRepo(fullRepo, repoURL, visibility, cfg)
	}
	actual := ""
	var vinfo struct {
		Visibility string `json:"visibility"`
	}
	if json.Unmarshal([]byte(checkOut), &vinfo) == nil {
		actual = strings.ToLower(vinfo.Visibility)
	}
	suffix := ""
	if actual != "" {
		suffix = " (" + actual + ")"
	}
	fmt.Printf("  ✓ Repo exists: %s%s\n", repoURL, suffix)
	if actual != "" && actual != visibility {
		fmt.Printf("  ⚠ Repo visibility (%s) differs from your selection (%s).\n", actual, visibility)
		fmt.Printf("    Flip it: gh repo edit %s --visibility %s --accept-visibility-change-consequences\n",
			fullRepo, visibility)
	}
	return nil
}

func pluginsPublishCreateRepo(fullRepo, repoURL, visibility string, cfg pluginsConfig) error {
	fmt.Printf("Creating GitHub repo: %s (%s) …\n", repoURL, visibility)
	desc := cfg.description
	if desc == "" {
		desc = "SSG dashboard plugin — " + cfg.name
	}
	visFlag := "--private"
	if visibility == "public" {
		visFlag = "--public"
	}
	_, createErr, createCode := pluginsRunCmd("gh",
		[]string{"repo", "create", fullRepo, visFlag, "--description=" + desc}, "")
	if createCode != 0 {
		fmt.Fprintf(os.Stderr, "Failed to create repo: %s\n", createErr)
		return errPluginsExit
	}
	fmt.Printf("  ✓ Created %s\n", repoURL)
	return nil
}

func pluginsPublishManifest(build pluginsBuildResult, cfg pluginsConfig, artifactURL, repoURL string) error {
	raw, rerr := os.ReadFile(build.manifestPath)
	if rerr != nil {
		return fmt.Errorf("plugins publish: %w", rerr)
	}
	m, merr := pluginsParseManifest(raw)
	if merr != nil {
		m = pluginsManifest{
			ID:                 cfg.id,
			Version:            cfg.version,
			Name:               cfg.name,
			Description:        cfg.description,
			Entry:              cfg.entry,
			ArtifactSHA256:     build.sha256,
			ArtifactSignature:  build.signature,
			SigningFingerprint: build.publicKey,
			MinSSGVersion:      cfg.minSSGVersion,
			Nav:                pluginsConfigToNav(cfg.nav),
		}
		if cfg.hasIcon {
			m.Icon = cfg.icon
		}
	}
	m.ArtifactURL = artifactURL
	out, _ := pluginsManifestToOrderedJSON(m)
	out = append(out, '\n')
	if werr := os.WriteFile(build.manifestPath, out, 0o644); werr != nil {
		return fmt.Errorf("plugins publish: %w", werr)
	}

	return pluginsPushManifest(build.manifestPath, repoURL, cfg)
}

func pluginsPublishRelease(tag, fullRepo string, cfg pluginsConfig, build pluginsBuildResult, artifactName string) error {
	fmt.Printf("\nCreating release %s …\n", tag)
	_, _, viewCode := pluginsRunCmd("gh", []string{"release", "view", tag, "--repo", fullRepo}, "")
	if viewCode == 0 {
		fmt.Printf("  ⚠ Release %s already exists — uploading assets with --clobber.\n", tag)
	} else {
		_, createErr, createCode := pluginsRunCmd("gh", []string{
			"release", "create", tag, "--repo", fullRepo,
			"--title", fmt.Sprintf("%s %s", cfg.name, tag),
			"--notes", cfg.description,
		}, "")
		if createCode != 0 {
			fmt.Fprintf(os.Stderr, "Failed to create release: %s\n", createErr)
			return errPluginsExit
		}
	}
	return pluginsPublishUploadAssets(tag, fullRepo, build, artifactName)
}

func pluginsPublishUploadAssets(tag, fullRepo string, build pluginsBuildResult, artifactName string) error {
	uploadArtifact := filepath.Join(filepath.Dir(build.artifactPath), artifactName)
	if uploadArtifact != build.artifactPath {
		if cerr := pluginsCopyFile(build.artifactPath, uploadArtifact); cerr != nil {
			fmt.Fprintf(os.Stderr, "Failed to stage release asset: %s\n", cerr)
			return errPluginsExit
		}
	}
	_, upErr, upCode := pluginsRunCmd("gh", []string{
		"release", "upload", tag, uploadArtifact, build.manifestPath,
		"--repo", fullRepo, "--clobber",
	}, "")
	if upCode != 0 {
		fmt.Fprintf(os.Stderr, "Failed to upload release assets: %s\n", upErr)
		return errPluginsExit
	}
	fmt.Println("  ✓ Uploaded artifact + plugin.json to release")
	return nil
}

func pluginsPublishSubmitURL(cfg pluginsConfig, build pluginsBuildResult, repoURL, manifestURL, artifactURL, visibility string) *url.URL {
	if pluginsHubURL() == "" {
		return nil
	}
	submitURL, _ := url.Parse(pluginsHubURL() + "/submit-plugin")
	q := submitURL.Query()
	q.Set("id", cfg.id)
	q.Set("name", cfg.name)
	q.Set("description", cfg.description)
	q.Set("category", cfg.category)
	q.Set("repo_url", repoURL)
	q.Set("manifest_url", manifestURL)
	q.Set("artifact_url", artifactURL)
	q.Set("artifact_sha256", build.sha256)
	q.Set("signing_fingerprint", build.publicKey)
	q.Set("version", cfg.version)
	q.Set("min_ssg_version", cfg.minSSGVersion)
	q.Set("visibility", visibility)
	submitURL.RawQuery = q.Encode()
	return submitURL
}

func pluginsPublishSummary(repoURL, tag, manifestURL, artifactURL, visibility string) {
	fmt.Printf("\n%s\n", strings.Repeat("─", 60))
	fmt.Println("✓ Plugin built, signed, and pushed to GitHub.")
	fmt.Println("")
	fmt.Printf("  Repo:        %s\n", repoURL)
	fmt.Printf("  Release:     %s/releases/tag/%s\n", repoURL, tag)
	fmt.Printf("  Manifest:    %s\n", manifestURL)
	fmt.Printf("  Artifact:    %s\n", artifactURL)
	visLabel := "🔒 private"
	if visibility == "public" {
		visLabel = "🌐 public"
	}
	fmt.Printf("  Visibility:  %s\n", visLabel)
	fmt.Println("")
}

func pluginsPublishNextSteps(visibility string, submitURL *url.URL, noBrowser bool) {
	if visibility != "public" {
		fmt.Println("This plugin is PRIVATE — it is not shared publicly.")
		fmt.Println("  • Source + signed artifact live in your private GitHub repo above.")
		fmt.Println("  • To share it publicly later:  ssg plugins publish --public")
		fmt.Println(strings.Repeat("─", 60))
		return
	}
	if submitURL == nil {
		fmt.Println("No hub server is configured. Share the GitHub repo and the release link above.")
		fmt.Println(strings.Repeat("─", 60))
		return
	}
	fmt.Println("Next step: submit to your hub server so other users can install it.")
	fmt.Printf("  %s\n", submitURL.String())
	fmt.Println(strings.Repeat("─", 60))
	if !noBrowser {
		opened, reason := pluginsOpenBrowser(submitURL.String())
		if !opened && reason != "" {
			fmt.Printf("  Open this URL manually (%s): %s\n", reason, submitURL.String())
		}
	}
}

func pluginsConfirmVisibility(visibility string, assumeYes bool) bool {
	if visibility == "public" {
		fmt.Println("  🌐 Visibility: PUBLIC — anyone can view, install, and fork this plugin.")
	} else {
		fmt.Println("  🔒 Visibility: PRIVATE — kept to you; not shared publicly.")
	}
	if visibility != "public" {
		return true
	}
	if assumeYes {
		return true
	}
	return true
}

func pluginsCopyFile(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if mkErr := os.MkdirAll(filepath.Dir(dest), 0o755); mkErr != nil {
		return mkErr
	}
	return os.WriteFile(dest, data, 0o644)
}

func pluginsPushManifest(manifestPath, repoURL string, cfg pluginsConfig) error {
	tmpDir := filepath.Join(os.TempDir(), fmt.Sprintf("ssg-plugin-%s-%d", cfg.id, time.Now().UnixMilli()))
	defer func() { _ = os.RemoveAll(tmpDir) }()

	_, _, cloneCode := pluginsRunCmd("git", []string{"clone", repoURL + ".git", tmpDir}, "")
	if cloneCode != 0 {
		if err := os.MkdirAll(tmpDir, 0o755); err != nil {
			return fmt.Errorf("plugins publish: %w", err)
		}
		pluginsRunCmd("git", []string{"init", "-q", "-b", "main"}, tmpDir)
		pluginsRunCmd("git", []string{"remote", "add", "origin", repoURL + ".git"}, tmpDir)
	}

	relManifest := filepath.Join("plugins", cfg.id, "plugin.json")
	if cerr := pluginsCopyFile(manifestPath, filepath.Join(tmpDir, relManifest)); cerr != nil {
		return fmt.Errorf("plugins publish: %w", cerr)
	}

	pluginsRunCmd("git", []string{"config", "user.email", "ssg@local"}, tmpDir)
	pluginsRunCmd("git", []string{"config", "user.name", "ssg plugins"}, tmpDir)

	pluginsRunCmd("git", []string{"add", relManifest}, tmpDir)

	statusOut, _, _ := pluginsRunCmd("git", []string{"status", "--porcelain"}, tmpDir)
	if len(statusOut) > 0 {
		_, commitErr, commitCode := pluginsRunCmd("git",
			[]string{"commit", "-q", "-m", fmt.Sprintf("chore(plugins): %s v%s manifest", cfg.id, cfg.version)}, tmpDir)
		if commitCode != 0 {
			fmt.Fprintf(os.Stderr, "git commit failed: %s\n", commitErr)
			return errPluginsExit
		}
		_, pushErr, pushCode := pluginsRunCmd("git", []string{"push", "-u", "origin", "main"}, tmpDir)
		if pushCode != 0 {
			fmt.Fprintf(os.Stderr, "git push failed: %s\n", pushErr)
			return errPluginsExit
		}
		fmt.Printf("  ✓ Published manifest → %s/%s\n", repoURL, relManifest)
	} else {
		fmt.Printf("  ✓ Manifest already up to date at %s/%s\n", repoURL, relManifest)
	}
	return nil
}

func pluginsCopySourceForPush(srcRoot, destRoot string) error {
	entries, err := os.ReadDir(srcRoot)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if pluginsPushExclude[name] || name == "dist" {
			continue
		}
		from := filepath.Join(srcRoot, name)
		to := filepath.Join(destRoot, name)
		if err := pluginsCopyPushEntry(from, to, e.IsDir()); err != nil {
			return err
		}
	}
	return nil
}

func pluginsCopyPushEntry(from, to string, isDir bool) error {
	if isDir {
		if err := os.MkdirAll(to, 0o755); err != nil {
			return err
		}
		return pluginsCopyDir(from, to)
	}
	data, rerr := os.ReadFile(from)
	if rerr != nil {
		return rerr
	}
	return os.WriteFile(to, data, 0o644)
}

func pluginsGhInstalled() bool {
	_, _, code := pluginsRunCmd("gh", []string{"--version"}, "")
	return code == 0
}

func pluginsGhCurrentUser() string {
	out, _, code := pluginsRunCmd("gh", []string{"api", "user", "--jq", ".login"}, "")
	if code != 0 {
		return ""
	}
	return out
}

func pluginsRunList(jsonOut bool) error {
	installed := pluginsListInstalled()

	if jsonOut {
		type row struct {
			ID      string `json:"id"`
			Version string `json:"version"`
			Enabled bool   `json:"enabled"`
			Name    string `json:"name"`
			Source  string `json:"source,omitempty"`
		}
		rows := make([]row, 0, len(installed))
		for _, p := range installed {
			rows = append(rows, row{
				ID:      p.manifest.ID,
				Version: p.manifest.Version,
				Enabled: p.install.Enabled,
				Name:    p.manifest.Name,
				Source:  p.install.Source,
			})
		}
		b, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			return fmt.Errorf("plugins list: %w", err)
		}
		fmt.Println(string(b))
		return nil
	}

	if len(installed) == 0 {
		fmt.Println("No plugins installed.")
		return nil
	}
	fmt.Printf("%d plugin(s) installed:\n\n", len(installed))
	for _, p := range installed {
		flag := "·"
		if p.install.Enabled {
			flag = "✓"
		}
		suffix := ""
		if p.install.Source == pluginsSourceLocal {
			suffix = "  [local · unsigned]"
		}
		fmt.Printf("  %s %s v%s  %s%s\n", flag, padRight(p.manifest.ID, 28), p.manifest.Version, p.manifest.Name, suffix)
	}
	return nil
}

type pluginsHubPackLite struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Category    string  `json:"category"`
	RepoURL     *string `json:"repo_url"`
}

func pluginsReassignTomlKey(toml, key, value string) string {
	re := regexp.MustCompile(`(?m)^(\s*)` + regexp.QuoteMeta(key) + `\s*=.*$`)
	if !re.MatchString(toml) {
		return toml
	}
	escaped := strings.ReplaceAll(value, `"`, `\"`)
	return re.ReplaceAllString(toml, `${1}`+key+` = "`+escaped+`"`)
}

func pluginsRunFork(hubID, idFlag, nameFlag, dirFlag string) error {
	if hubID == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg plugins fork <hub-plugin-id>")
		fmt.Fprintln(os.Stderr, "Example: ssg plugins fork workspace --id=my-workspace")
		return errPluginsExit
	}

	if pluginsHubURL() == "" {
		fmt.Fprintf(os.Stderr, "ssg plugins fork: %s\n", errHubDiscontinued)
		return errPluginsExit
	}
	detailURL := pluginsHubURL() + "/api/plugins/" + url.PathEscape(hubID)
	pack, ferr := pluginsFetchPackLite(detailURL, hubID)
	if ferr != nil {
		return ferr
	}

	repoURL := ""
	if pack.RepoURL != nil {
		repoURL = *pack.RepoURL
	}
	if repoURL == "" {
		fmt.Fprintln(os.Stderr, strings.Join([]string{
			fmt.Sprintf("Plugin '%s' has no public source repository on record, so it can't be forked.", hubID),
			fmt.Sprintf("Install it as-is instead:  ssg plugins install %s", hubID),
		}, "\n"))
		return errPluginsExit
	}

	newID := hubID + "-fork"
	if strings.TrimSpace(idFlag) != "" {
		newID = strings.TrimSpace(idFlag)
	}
	if !pluginsSlugRE().MatchString(newID) {
		fmt.Fprintf(os.Stderr,
			"Invalid new id '%s'. Use lowercase letters, digits, and dashes; 2–40 chars.\n", newID)
		return errPluginsExit
	}
	dest := filepath.Join(pluginsForkParentDir(dirFlag), newID)
	if _, serr := os.Stat(dest); serr == nil {
		fmt.Fprintf(os.Stderr, "Directory already exists: %s\n", dest)
		return errPluginsExit
	}

	fmt.Printf("Forking %s → %s\n", hubID, newID)
	fmt.Printf("  Cloning %s …\n", repoURL)
	_, cloneErr, cloneCode := pluginsRunCmd("git", []string{"clone", "--depth", "1", repoURL, dest}, "")
	if cloneCode != 0 {
		fmt.Fprintf(os.Stderr, "git clone failed: %s\n", cloneErr)
		fmt.Fprintln(os.Stderr,
			"The source repo may be private or removed. Try `ssg plugins install` instead.")
		return errPluginsExit
	}

	_ = os.RemoveAll(filepath.Join(dest, ".git"))
	_ = os.RemoveAll(filepath.Join(dest, "dist"))

	pluginsForkRehomeToml(dest, hubID, newID, nameFlag, pack.Name)

	pluginsRunCmd("git", []string{"init", "-q", "-b", "main"}, dest)

	fmt.Printf("  ✓ Forked into %s\n\n", dest)
	fmt.Println("Next steps:")
	fmt.Printf("  cd %s\n", newID)
	fmt.Println("  # edit plugin.toml + src/ to taste")
	fmt.Println("  ssg plugins build")
	fmt.Println("  ssg plugins publish    # --public/--private to choose")
	return nil
}

func pluginsForkParentDir(dirFlag string) string {
	parent, gerr := os.Getwd()
	if gerr != nil {
		parent = "."
	}
	if dirFlag != "" {
		if abs, aerr := filepath.Abs(dirFlag); aerr == nil {
			parent = abs
		} else {
			parent = dirFlag
		}
	}
	return parent
}

func pluginsForkRehomeToml(dest, hubID, newID, nameFlag, packName string) {
	tomlPath := filepath.Join(dest, "plugin.toml")
	if _, terr := os.Stat(tomlPath); terr != nil {
		fmt.Println("  ⚠ No plugin.toml at the repo root — edit the source manually.")
		return
	}
	base := hubID
	if packName != "" {
		base = packName
	}
	newName := fmt.Sprintf("%s (fork)", base)
	if strings.TrimSpace(nameFlag) != "" {
		newName = strings.TrimSpace(nameFlag)
	}
	raw, _ := os.ReadFile(tomlPath)
	toml := string(raw)
	toml = pluginsReassignTomlKey(toml, "id", newID)
	toml = pluginsReassignTomlKey(toml, "name", newName)
	toml = strings.ReplaceAll(toml, "/plugins/"+hubID+"/", "/plugins/"+newID+"/")
	toml = strings.ReplaceAll(toml, "/plugins/"+hubID+`"`, "/plugins/"+newID+`"`)
	_ = os.WriteFile(tomlPath, []byte(toml), 0o644)
	if _, perr := pluginsParseToml(toml); perr != nil {
		fmt.Printf("  ⚠ plugin.toml needs a manual touch-up: %s\n", perr.Error())
	}
}

func pluginsFetchPackLite(detailURL, id string) (pluginsHubPackLite, error) {
	req, err := http.NewRequest(http.MethodGet, detailURL, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not reach the hub: %s\n", err.Error())
		return pluginsHubPackLite{}, errPluginsExit
	}
	req.Header.Set("Accept", "application/json")
	resp, err := pluginsHTTPClient().Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not reach the hub: %s\n", err.Error())
		return pluginsHubPackLite{}, errPluginsExit
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		fmt.Fprintf(os.Stderr, "Plugin '%s' not found on the hub.\n", id)
		return pluginsHubPackLite{}, errPluginsExit
	}
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "Could not reach the hub: HTTP %d\n", resp.StatusCode)
		return pluginsHubPackLite{}, errPluginsExit
	}
	body, rerr := io.ReadAll(resp.Body)
	if rerr != nil {
		fmt.Fprintf(os.Stderr, "Could not reach the hub: %s\n", rerr.Error())
		return pluginsHubPackLite{}, errPluginsExit
	}
	var pack pluginsHubPackLite
	if jerr := json.Unmarshal(body, &pack); jerr != nil {
		fmt.Fprintf(os.Stderr, "Could not reach the hub: %s\n", jerr.Error())
		return pluginsHubPackLite{}, errPluginsExit
	}
	return pack, nil
}

type pluginsPack struct {
	ID                 string
	Name               string
	Description        string
	Version            string
	AuthorGithub       string
	Category           string
	ManifestURL        string
	ArtifactURL        string
	ArtifactSHA256     string
	SigningFingerprint string
	AuthorPublicKey    *string
	MinSSGVersion      string
	Platforms          []string
	HomepageURL        *string
	RepoURL            *string
}

func pluginsCurrentPlatformToken() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "windows":
		return "windows"
	default:
		return "linux"
	}
}

func pluginsIsAllowedManifestURL(u string) bool {
	if !strings.HasPrefix(u, "https://") {
		return false
	}
	for _, prefix := range pluginsManifestURLAllow {
		if strings.HasPrefix(u, prefix) {
			return true
		}
	}
	return false
}

func pluginsRunInstall(packID string) error {
	if packID == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg plugins install <pack-id>")
		return errPluginsExit
	}
	fmt.Printf("Installing plugin '%s' …\n", packID)
	result, err := pluginsInstall(packID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Install failed: %s\n", err.Error())
		return errPluginsExit
	}
	fmt.Printf("✓ Installed %s v%s\n", result.manifest.ID, result.manifest.Version)
	fmt.Println("  Open the dashboard → Plugins to enable.")
	return nil
}

func pluginsRunInstallLocal(path string, force bool) error {
	fmt.Printf("Installing plugin from '%s' …\n", path)
	result, err := pluginsInstallLocal(path, force)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Install failed: %s\n", err.Error())
		return errPluginsExit
	}
	fmt.Printf("✓ Installed %s v%s (local, unsigned)\n", result.manifest.ID, result.manifest.Version)
	fmt.Fprintf(os.Stderr,
		"[ssg] WARNING: '%s' was installed from a local path. It is UNSIGNED — no hub pack, no\n"+
			"      verified publisher, no signature. It is denied every privileged built-in scope,\n"+
			"      and it will not receive 'ssg plugins update'. Reinstall from the hub for a\n"+
			"      verified copy.\n", result.manifest.ID)
	fmt.Println("  Restart or reload the dashboard to pick it up.")
	return nil
}

func pluginsRunUpdate(id string) error {
	if id != "" {
		return pluginsUpdateOne(id)
	}
	return pluginsUpdateAll()
}

func pluginsUpdateOne(id string) error {
	if pluginsIsBundledNeverHub(id) {
		fmt.Printf("'%s' is bundled with ssg — it ships with the binary and is not managed by the Hub. Nothing to update.\n", id)
		return nil
	}
	fmt.Printf("Updating plugin '%s' …\n", id)
	result, err := pluginsInstallForce(id, true)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Update failed: %s\n", err.Error())
		return errPluginsExit
	}
	fmt.Printf("✓ Updated %s → v%s\n", result.manifest.ID, result.manifest.Version)
	return nil
}

func pluginsUpdateAll() error {
	installed := pluginsListInstalled()
	if len(installed) == 0 {
		fmt.Println("No plugins installed.")
		return nil
	}
	failures := 0
	for _, p := range installed {
		if pluginsIsBundledNeverHub(p.manifest.ID) {
			fmt.Printf("'%s' — bundled with ssg, skipped\n", p.manifest.ID)
			continue
		}
		packID := p.manifest.ID
		if p.install.SourcePackID != nil && *p.install.SourcePackID != "" {
			packID = *p.install.SourcePackID
		}
		fmt.Printf("Updating '%s' (pack %s) … ", p.manifest.ID, packID)
		result, err := pluginsInstallForce(packID, true)
		if err != nil {
			failures++
			fmt.Printf("failed: %s\n", err.Error())
			continue
		}
		fmt.Printf("✓ v%s\n", result.manifest.Version)
	}
	if failures > 0 {
		return errPluginsExit
	}
	return nil
}

func pluginsInstall(packID string) (pluginsLoaded, error) {
	return pluginsInstallForce(packID, false)
}

func pluginsInstallForce(packID string, force bool) (pluginsLoaded, error) {
	apiBase := hubAPIBase()
	if apiBase == "" {
		return pluginsLoaded{}, errHubDiscontinued
	}

	pack, manifest, err := pluginsHubFetchPackAndManifest(apiBase, packID)
	if err != nil {
		return pluginsLoaded{}, err
	}
	if err := pluginsHubCheckIdentity(pack, manifest); err != nil {
		return pluginsLoaded{}, err
	}
	if err := pluginsCheckMinSSG(manifest.MinSSGVersion); err != nil {
		return pluginsLoaded{}, err
	}
	if err := pluginsHubCheckPublisherKey(pack, manifest); err != nil {
		return pluginsLoaded{}, err
	}

	artifact, err := pluginsHubVerifyArtifact(manifest)
	if err != nil {
		return pluginsLoaded{}, err
	}

	finalDir, alreadyInstalled, err := pluginsHubOverwriteGuard(manifest, force)
	if err != nil {
		return pluginsLoaded{}, err
	}

	staging, err := pluginsHubStageTree(manifest, artifact)
	if err != nil {
		return pluginsLoaded{}, err
	}

	backup, err := pluginsSwapIntoPlace(staging, finalDir, alreadyInstalled)
	if err != nil {
		return pluginsLoaded{}, err
	}

	record := pluginsInstallRecord{
		ID:                 manifest.ID,
		Version:            manifest.Version,
		InstalledAt:        time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		SourcePackID:       pluginsStrPtr(pack.ID),
		SourceRepo:         pack.RepoURL,
		ContentHash:        manifest.ArtifactSHA256,
		SigningFingerprint: manifest.SigningFingerprint,
		Enabled:            true,
		Category:           pluginsStrPtrOrNil(pack.Category),
		AuthorGithub:       pluginsStrPtrOrNil(pack.AuthorGithub),
		HomepageURL:        pack.HomepageURL,
		RepoURL:            pack.RepoURL,
	}
	if werr := pluginsCommitInstall(manifest.ID, backup, record); werr != nil {
		return pluginsLoaded{}, werr
	}
	return pluginsLoaded{manifest: manifest, install: record}, nil
}

func pluginsHubFetchPackAndManifest(apiBase, packID string) (pluginsPack, pluginsManifest, error) {
	pack, err := pluginsFetchPack(apiBase, packID)
	if err != nil {
		return pluginsPack{}, pluginsManifest{}, err
	}

	if !pluginsIsAllowedManifestURL(pack.ManifestURL) {
		return pluginsPack{}, pluginsManifest{}, fmt.Errorf(
			"manifest_url '%s' is not allowed — must start with https://raw.githubusercontent.com/ or %s",
			pack.ManifestURL, pluginsReleaseAssetPrefix)
	}

	if len(pack.Platforms) > 0 &&
		!pluginsContains(pack.Platforms, "all") &&
		!pluginsContains(pack.Platforms, pluginsCurrentPlatformToken()) {
		return pluginsPack{}, pluginsManifest{}, fmt.Errorf(
			"plugin does not support this platform (%s) — supported: %s",
			pluginsCurrentPlatformToken(), strings.Join(pack.Platforms, ", "))
	}

	manifest, merr := pluginsFetchManifest(pack.ManifestURL)
	if merr != nil {
		return pluginsPack{}, pluginsManifest{}, merr
	}
	return pack, manifest, nil
}

func pluginsHubCheckIdentity(pack pluginsPack, manifest pluginsManifest) error {
	if identityErr := pluginsValidateBuiltinHubIdentity(pack.ID, manifest.ID); identityErr != nil {
		return identityErr
	}
	if pluginsReviewedID(manifest.ID) && pack.AuthorGithub != pluginsWorkspaceOwner {
		return fmt.Errorf("reviewed plugin '%s' must be owned by '%s'", manifest.ID, pluginsWorkspaceOwner)
	}
	if manifest.ID == "workspace" {
		return pluginsHubCheckWorkspace(pack, manifest)
	}
	return nil
}

func pluginsHubCheckWorkspace(pack pluginsPack, manifest pluginsManifest) error {
	pin := pluginsWorkspaceSignerPin()
	if pin == "" {
		return fmt.Errorf("reserved plugin 'workspace' requires a valid independent %s pin", pluginsWorkspaceSignerEnv)
	}
	if pack.AuthorGithub != pluginsWorkspaceOwner {
		return fmt.Errorf("reserved plugin 'workspace' must be owned by '%s'", pluginsWorkspaceOwner)
	}
	if pack.AuthorPublicKey == nil || *pack.AuthorPublicKey != pin || manifest.SigningFingerprint != pin {
		return errors.New("reserved plugin 'workspace' signer does not match the independently pinned canonical signer")
	}
	return nil
}

func pluginsHubCheckPublisherKey(pack pluginsPack, manifest pluginsManifest) error {
	if manifest.ID == "workspace" && pack.AuthorPublicKey == nil {
		return errors.New("reserved plugin 'workspace' requires a Hub-pinned publisher key")
	}
	if pack.AuthorPublicKey == nil {
		if os.Getenv("SSG_ALLOW_UNVERIFIED_PLUGIN") != "1" {
			return fmt.Errorf(
				"pack '%s' has no hub-registered publisher key — its signature cannot be anchored to a "+
					"known author, so it is unverified. Refusing to install. Set SSG_ALLOW_UNVERIFIED_PLUGIN=1 "+
					"to override (this trusts the manifest's self-asserted key and provides no authorship "+
					"guarantee — NOT recommended).", pack.ID)
		}
		fmt.Fprintf(os.Stderr,
			"[ssg] WARNING: installing plugin '%s' WITHOUT a verified publisher key "+
				"(SSG_ALLOW_UNVERIFIED_PLUGIN=1). The signature is self-asserted by the manifest "+
				"and does not prove who authored it.\n", pack.ID)
		return nil
	}
	if *pack.AuthorPublicKey != manifest.SigningFingerprint {
		return fmt.Errorf(
			"signing fingerprint mismatch — hub-registered publisher key (%s) does not match the "+
				"manifest's signing key (%s). The plugin must be re-signed with the hub-registered "+
				"publisher key before it can be installed",
			*pack.AuthorPublicKey, manifest.SigningFingerprint)
	}
	return nil
}

func pluginsHubVerifyArtifact(manifest pluginsManifest) ([]byte, error) {
	artifact, aerr := pluginsDownloadArtifact(manifest.ArtifactURL)
	if aerr != nil {
		return nil, aerr
	}

	sha := pluginsSHA256Hex(artifact)
	if sha != manifest.ArtifactSHA256 {
		return nil, fmt.Errorf(
			"artifact SHA-256 mismatch — expected %s, got %s", manifest.ArtifactSHA256, sha)
	}

	valid, sverr := hubVerifyEd25519(manifest.ArtifactSHA256, manifest.ArtifactSignature, manifest.SigningFingerprint)
	if sverr != nil {
		return nil, fmt.Errorf("signature verify: %v", sverr)
	}
	if !valid {
		return nil, errors.New("Ed25519 signature is invalid")
	}
	return artifact, nil
}

func pluginsHubOverwriteGuard(manifest pluginsManifest, force bool) (string, bool, error) {
	finalDir := pluginsDir(manifest.ID)
	_, statErr := os.Stat(finalDir)
	alreadyInstalled := statErr == nil
	if alreadyInstalled && !force {
		return "", false, fmt.Errorf(
			"plugin '%s' already installed at %s — uninstall first", manifest.ID, finalDir)
	}
	if eerr := pluginsEnsureRoots(); eerr != nil {
		return "", false, fmt.Errorf("could not create plugins root: %v", eerr)
	}
	return finalDir, alreadyInstalled, nil
}

func pluginsHubStageTree(manifest pluginsManifest, artifact []byte) (string, error) {
	staging, terr := pluginsMakeStaging(manifest.ID + "-")
	if terr != nil {
		return "", fmt.Errorf("could not create staging dir: %v", terr)
	}
	if xerr := pluginsExtractTarball(artifact, staging); xerr != nil {
		_ = os.RemoveAll(staging)
		return "", xerr
	}

	if _, serr := os.Stat(filepath.Join(staging, "dist", manifest.Entry)); serr != nil {
		_ = os.RemoveAll(staging)
		return "", fmt.Errorf(
			"extracted tarball missing dist/%s — manifest 'entry' does not match bundle", manifest.Entry)
	}
	if _, serr := os.Stat(filepath.Join(staging, "plugin.json")); serr != nil {
		mb, _ := pluginsManifestToOrderedJSON(manifest)
		_ = os.WriteFile(filepath.Join(staging, "plugin.json"), mb, 0o644)
	}
	return staging, nil
}

func pluginsSwapIntoPlace(staging, finalDir string, alreadyInstalled bool) (string, error) {
	if !alreadyInstalled {
		if rerr := pluginsRenameRetry(staging, finalDir); rerr != nil {
			_ = os.RemoveAll(staging)
			return "", fmt.Errorf("atomic rename failed: %v", rerr)
		}
		return "", nil
	}
	backup := finalDir + ".old"
	_ = os.RemoveAll(backup)
	if rerr := pluginsRenameRetry(finalDir, backup); rerr != nil {
		_ = os.RemoveAll(staging)
		return "", fmt.Errorf("could not move existing install aside: %v", rerr)
	}
	if rerr := pluginsRenameRetry(staging, finalDir); rerr != nil {
		_ = pluginsRenameRetry(backup, finalDir)
		_ = os.RemoveAll(staging)
		return "", fmt.Errorf("atomic rename failed: %v", rerr)
	}
	return backup, nil
}

var pluginsBeforeRecordWrite func()

func pluginsWriteRecordSafe(id string, data []byte) error {
	if pluginsBeforeRecordWrite != nil {
		pluginsBeforeRecordWrite()
	}
	real, err := pluginsRealRoot()
	if err != nil {
		return err
	}
	return safefs.WriteUnderRoot(real, filepath.Join(id, ".installed.json"), data, 0o644)
}

func pluginsCommitInstall(id, backup string, record pluginsInstallRecord) error {
	rb, _ := json.MarshalIndent(record, "", "  ")
	finalDir := pluginsDir(id)
	if werr := pluginsWriteRecordSafe(id, rb); werr != nil {
		_ = os.RemoveAll(finalDir)
		if backup != "" {
			_ = pluginsRenameRetry(backup, finalDir)
		}
		return fmt.Errorf("failed to write install record: %v", werr)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func pluginsStripArtifactFields(raw []byte) []byte {
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return raw
	}
	delete(obj, "artifact_url")
	delete(obj, "artifact_sha256")
	delete(obj, "artifact_signature")
	stripped, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return stripped
}

func pluginsResolveBuildOutput(dir string) (tarPath string, manifestRaw []byte, ok bool) {
	for _, d := range []string{dir, filepath.Join(dir, "dist")} {
		mb, err := os.ReadFile(filepath.Join(d, "plugin.json"))
		if err != nil {
			continue
		}
		m, perr := pluginsParseManifest(pluginsStripArtifactFields(mb))
		if perr != nil {
			continue
		}
		if _, serr := os.Stat(filepath.Join(d, "dist", m.Entry)); serr == nil {
			return "", nil, false
		}
		tp := filepath.Join(d, m.ID+"-"+m.Version+".tar.gz")
		if _, serr := os.Stat(tp); serr == nil {
			return tp, mb, true
		}
	}
	return "", nil, false
}

func pluginsInstallLocal(srcPath string, force bool) (pluginsLoaded, error) {
	src, err := pluginsLocalReadSource(srcPath)
	if err != nil {
		return pluginsLoaded{}, err
	}

	if err := pluginsEnsureRoots(); err != nil {
		return pluginsLoaded{}, fmt.Errorf("could not create plugins root: %v", err)
	}
	staging, terr := pluginsMakeStaging("local-")
	if terr != nil {
		return pluginsLoaded{}, fmt.Errorf("could not create staging dir: %v", terr)
	}

	manifest, err := pluginsLocalPrepareStaging(src, staging)
	if err != nil {
		_ = os.RemoveAll(staging)
		return pluginsLoaded{}, err
	}

	finalDir := pluginsDir(manifest.ID)
	_, statErr := os.Stat(finalDir)
	alreadyInstalled := statErr == nil
	if alreadyInstalled && !force {
		_ = os.RemoveAll(staging)
		return pluginsLoaded{}, fmt.Errorf(
			"plugin '%s' already installed at %s — pass --force to replace it", manifest.ID, finalDir)
	}

	backup, err := pluginsSwapIntoPlace(staging, finalDir, alreadyInstalled)
	if err != nil {
		return pluginsLoaded{}, err
	}

	record := pluginsInstallRecord{
		ID:                 manifest.ID,
		Version:            manifest.Version,
		InstalledAt:        time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		SourcePackID:       nil,
		ContentHash:        "",
		SigningFingerprint: "",
		Enabled:            true,
		Source:             pluginsSourceLocal,
	}
	if werr := pluginsCommitInstall(manifest.ID, backup, record); werr != nil {
		return pluginsLoaded{}, werr
	}
	return pluginsLoaded{manifest: manifest, install: record}, nil
}

type pluginsLocalSource struct {
	abs         string
	manifestRaw []byte
	tarBytes    []byte
	sidecar     []byte
	fromTar     bool
}

func pluginsLocalReadSource(srcPath string) (*pluginsLocalSource, error) {
	abs, aerr := filepath.Abs(strings.TrimSpace(srcPath))
	if aerr != nil {
		return nil, fmt.Errorf("could not resolve path '%s': %v", srcPath, aerr)
	}
	info, serr := os.Stat(abs)
	if serr != nil {
		return nil, fmt.Errorf("no such path: %s", abs)
	}

	src := &pluginsLocalSource{abs: abs, fromTar: !info.IsDir()}
	if info.IsDir() {
		return src, pluginsLocalReadDir(src)
	}
	tb, rerr := os.ReadFile(abs)
	if rerr != nil {
		return nil, fmt.Errorf("could not read '%s': %v", abs, rerr)
	}
	src.tarBytes = tb
	src.sidecar, _ = os.ReadFile(filepath.Join(filepath.Dir(abs), "plugin.json"))
	return src, nil
}

func pluginsLocalReadDir(src *pluginsLocalSource) error {
	if tp, mb, ok := pluginsResolveBuildOutput(src.abs); ok {
		tb, rerr := os.ReadFile(tp)
		if rerr != nil {
			return fmt.Errorf("could not read '%s': %v", tp, rerr)
		}
		src.tarBytes, src.sidecar, src.fromTar = tb, mb, true
		return nil
	}
	mb, merr := os.ReadFile(filepath.Join(src.abs, "plugin.json"))
	if merr != nil {
		return fmt.Errorf(
			"'%s' is not a built plugin — expected %s/plugin.json. Run 'ssg plugins build' first",
			src.abs, src.abs)
	}
	src.manifestRaw = mb
	return nil
}

func pluginsLocalPrepareStaging(src *pluginsLocalSource, staging string) (pluginsManifest, error) {
	manifestRaw, err := pluginsLocalFillStaging(src, staging)
	if err != nil {
		return pluginsManifest{}, err
	}

	manifest, perr := pluginsParseManifest(pluginsStripArtifactFields(manifestRaw))
	if perr != nil {
		return pluginsManifest{}, fmt.Errorf("plugin.json: %v", perr)
	}
	if pluginsIsBundledNeverHub(manifest.ID) {
		return pluginsManifest{}, fmt.Errorf(
			"plugin '%s' is bundled with ssg and cannot be installed from a local path", manifest.ID)
	}
	if server.AgenticIsSeededID(manifest.ID) {
		return pluginsManifest{}, fmt.Errorf(
			"plugin '%s' is seeded by ssg and cannot be installed from a local path", manifest.ID)
	}
	if err := pluginsCheckMinSSG(manifest.MinSSGVersion); err != nil {
		return pluginsManifest{}, err
	}
	if _, err := os.Stat(filepath.Join(staging, "dist", manifest.Entry)); err != nil {
		return pluginsManifest{}, fmt.Errorf(
			"staged tree missing dist/%s — manifest 'entry' does not match the bundle", manifest.Entry)
	}

	normalized, merr := pluginsManifestToOrderedJSON(manifest)
	if merr != nil {
		return pluginsManifest{}, fmt.Errorf("could not re-serialize manifest: %v", merr)
	}
	if werr := os.WriteFile(filepath.Join(staging, "plugin.json"), normalized, 0o644); werr != nil {
		return pluginsManifest{}, fmt.Errorf("could not write normalized manifest: %v", werr)
	}
	return manifest, nil
}

func pluginsLocalFillStaging(src *pluginsLocalSource, staging string) ([]byte, error) {
	if !src.fromTar {
		if cerr := pluginsCopyDir(src.abs, staging); cerr != nil {
			return nil, fmt.Errorf("could not stage '%s': %v", src.abs, cerr)
		}
		return src.manifestRaw, nil
	}
	if xerr := pluginsExtractTarball(src.tarBytes, staging); xerr != nil {
		return nil, xerr
	}
	mb, merr := os.ReadFile(filepath.Join(staging, "plugin.json"))
	if merr != nil {
		if src.sidecar == nil {
			return nil, errors.New(
				"tarball has no plugin.json at its root, and no plugin.json sits beside it")
		}
		mb = src.sidecar
	}
	return mb, nil
}

func pluginsStrPtr(s string) *string { return &s }

func pluginsStrPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func pluginsContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func pluginsFetchPack(apiBase, packID string) (pluginsPack, error) {
	u := apiBase + "/plugins/" + url.PathEscape(packID)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return pluginsPack{}, fmt.Errorf("hub fetch failed: %v", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := pluginsHTTPClientForHubPack(apiBase).Do(req)
	if err != nil {
		return pluginsPack{}, fmt.Errorf("hub fetch failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return pluginsPack{}, fmt.Errorf("hub returned HTTP %d", resp.StatusCode)
	}
	body, rerr := io.ReadAll(resp.Body)
	if rerr != nil {
		return pluginsPack{}, fmt.Errorf("hub returned invalid JSON: %v", rerr)
	}
	var o map[string]any
	if jerr := json.Unmarshal(body, &o); jerr != nil {
		return pluginsPack{}, fmt.Errorf("hub returned invalid JSON: %v", jerr)
	}
	return pluginsPackFromJSON(o), nil
}

func pluginsPackFromJSON(o map[string]any) pluginsPack {
	str := func(key string) string {
		if v, ok := o[key].(string); ok {
			return v
		}
		return ""
	}
	optStr := func(key string) *string {
		if v, ok := o[key].(string); ok {
			return &v
		}
		return nil
	}
	minVer := str("min_ssg_version")
	if minVer == "" {
		minVer = "0.0.0"
	}
	return pluginsPack{
		ID:                 str("id"),
		Name:               str("name"),
		Description:        str("description"),
		Version:            str("version"),
		AuthorGithub:       str("author_github"),
		Category:           str("category"),
		ManifestURL:        str("manifest_url"),
		ArtifactURL:        str("artifact_url"),
		ArtifactSHA256:     str("artifact_sha256"),
		SigningFingerprint: str("signing_fingerprint"),
		AuthorPublicKey:    optStr("author_public_key"),
		MinSSGVersion:      minVer,
		Platforms:          pluginsJSONStrList(o, "platforms"),
		HomepageURL:        optStr("homepage_url"),
		RepoURL:            optStr("repo_url"),
	}
}

func pluginsJSONStrList(o map[string]any, key string) []string {
	var out []string
	if arr, ok := o[key].([]any); ok {
		for _, el := range arr {
			if s, sok := el.(string); sok {
				out = append(out, s)
			}
		}
	}
	return out
}

func pluginsNotPublishedError(u string) error {
	return fmt.Errorf("this plugin is not published yet: %s returned 404. Release assets of the plugins tag are the only source", u)
}

func pluginsFetchManifest(u string) (pluginsManifest, error) {
	if !strings.HasPrefix(u, "https://") {
		return pluginsManifest{}, errors.New("manifest URL must be https")
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return pluginsManifest{}, fmt.Errorf("manifest fetch failed: %v", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := pluginsHTTPClient().Do(req)
	if err != nil {
		return pluginsManifest{}, fmt.Errorf("manifest fetch failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && strings.HasPrefix(u, pluginsReleaseAssetPrefix) {
		return pluginsManifest{}, pluginsNotPublishedError(u)
	}
	if resp.StatusCode != http.StatusOK {
		return pluginsManifest{}, fmt.Errorf("manifest HTTP %d", resp.StatusCode)
	}
	body, rerr := io.ReadAll(resp.Body)
	if rerr != nil {
		return pluginsManifest{}, fmt.Errorf("manifest read failed: %v", rerr)
	}
	return pluginsParseManifest(body)
}

func pluginsDownloadArtifact(u string) ([]byte, error) {
	if !strings.HasPrefix(u, "https://") {
		return nil, errors.New("artifact URL must be https")
	}
	resp, err := pluginsHTTPClient().Get(u)
	if err != nil {
		return nil, fmt.Errorf("artifact fetch failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && strings.HasPrefix(u, pluginsReleaseAssetPrefix) {
		return nil, pluginsNotPublishedError(u)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artifact HTTP %d", resp.StatusCode)
	}
	if cl := resp.Header.Get("content-length"); cl != "" {
		if n, perr := strconv.Atoi(cl); perr == nil && n > pluginsMaxArtifactBytes {
			return nil, fmt.Errorf("artifact exceeds %d byte limit (Content-Length %d)", pluginsMaxArtifactBytes, n)
		}
	}
	limited := io.LimitReader(resp.Body, int64(pluginsMaxArtifactBytes)+1)
	buf, rerr := io.ReadAll(limited)
	if rerr != nil {
		return nil, fmt.Errorf("artifact read failed: %v", rerr)
	}
	if len(buf) > pluginsMaxArtifactBytes {
		return nil, fmt.Errorf("artifact exceeds %d byte limit", pluginsMaxArtifactBytes)
	}
	return buf, nil
}

func pluginsValidateTarballSafety(tarPath string) error {
	nameOut, _, nameCode := pluginsRunCmd(pluginsTarBinary(), []string{"-tzf", tarPath}, "")
	if nameCode != 0 {
		return errors.New("could not list tarball contents for safety check — ssg needs a tar that supports -tzf and -tvzf (GNU tar or bsdtar; ssg refuses busybox tar)")
	}
	if err := pluginsCheckTarNames(nameOut); err != nil {
		return err
	}
	vOut, _, vCode := pluginsRunCmd(pluginsTarBinary(), []string{"-tvzf", tarPath}, "")
	if vCode != 0 {
		return errors.New("could not list tarball members for the symlink check — ssg needs a tar that supports -tvzf (GNU tar or bsdtar; ssg refuses busybox tar)")
	}
	return pluginsCheckTarMembers(vOut)
}

func pluginsCheckTarNames(nameOut string) error {
	for _, raw := range strings.Split(nameOut, "\n") {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || pluginsDriveAbsRE().MatchString(name) {
			return fmt.Errorf("tarball contains an absolute path: '%s'", pluginsTruncate(name, 80))
		}
		for _, comp := range regexp.MustCompile(`[\\/]+`).Split(name, -1) {
			if comp == ".." {
				return fmt.Errorf("tarball contains a '..' path component: '%s'", pluginsTruncate(name, 80))
			}
		}
	}
	return nil
}

func pluginsCheckTarMembers(vOut string) error {
	for _, raw := range strings.Split(vOut, "\n") {
		line := strings.TrimLeft(raw, " \t")
		if line == "" {
			continue
		}
		typeChar := line[0]
		if typeChar == 'l' || typeChar == 'h' ||
			strings.Contains(line, " -> ") || strings.Contains(line, " link to ") {
			return errors.New("tarball contains a symlink/hardlink member — refusing to extract")
		}
	}
	return nil
}

var pluginsDriveAbsRE = lazyRe(`^[A-Za-z]:[\\/]`)

func pluginsExtractTarball(tarBytes []byte, destDir string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	destDir = filepath.Clean(destDir)
	if err := safefs.WriteUnderRoot(destDir, "plugin.tar.gz", tarBytes, 0o644); err != nil {
		return err
	}
	tarPath := filepath.Join(destDir, "plugin.tar.gz")
	if serr := pluginsValidateTarballSafety(tarPath); serr != nil {
		_ = os.Remove(tarPath)
		return serr
	}
	_, errText, code := pluginsRunCmd(pluginsTarBinary(), []string{"-xzf", tarPath, "-C", destDir}, "")
	_ = os.Remove(tarPath)
	if code != 0 {
		return fmt.Errorf("tar extraction failed: %s", pluginsTruncate(errText, 300))
	}
	return nil
}

func pluginsRunUninstall(id string) error {
	if id == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg plugins uninstall <id>")
		return errPluginsExit
	}
	if err := pluginsUninstall(id); err != nil {
		fmt.Fprintf(os.Stderr, "Uninstall failed: %s\n", err.Error())
		return errPluginsExit
	}
	fmt.Printf("✓ Uninstalled %s\n", id)
	return nil
}

func pluginsUninstallRefusal(id string) error {
	if pluginsReservedBuiltinID(id) {
		return fmt.Errorf("plugin '%s' is a reserved first-party plugin and cannot be uninstalled", id)
	}
	if id == "discord" {
		return fmt.Errorf("plugin '%s' is a first-party plugin and cannot be uninstalled; disable it instead", id)
	}
	return nil
}

func pluginsUninstall(id string) error {
	if err := pluginsUninstallRefusal(id); err != nil {
		return err
	}
	dir := pluginsDir(id)
	if !pluginsPathInsideRoot(pluginsRoot(), dir, runtime.GOOS == "windows") {
		return errors.New("refusing to uninstall outside plugins root")
	}
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("plugin '%s' not installed", id)
	}
	if _, err := os.Stat(pluginsManifestPath(id)); err != nil {
		return fmt.Errorf("'%s' does not look like a plugin install — missing plugin.json", id)
	}
	if id == "" || id == "." || id == ".." || strings.Contains(id, "/") {
		return errors.New("invalid plugin id")
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove failed: %v", err)
	}
	return nil
}

func pluginsRunInfo(id string) error {
	if id == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg plugins info <id>")
		return errPluginsExit
	}
	mRaw, mErr := os.ReadFile(pluginsManifestPath(id))
	iRaw, iErr := os.ReadFile(pluginsInstallRecordPath(id))
	if mErr != nil || iErr != nil {
		fmt.Fprintf(os.Stderr, "No plugin '%s' installed.\n", id)
		return errPluginsExit
	}
	manifest, mParseErr := pluginsParseManifest(mRaw)
	install, iParseErr := pluginsParseInstallRecord(iRaw)
	if mParseErr != nil || iParseErr != nil || manifest.ID != id || install.ID != id {
		fmt.Fprintf(os.Stderr, "No plugin '%s' installed.\n", id)
		return errPluginsExit
	}
	out := map[string]any{"manifest": manifest, "install": install}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("plugins info: %w", err)
	}
	fmt.Println(string(b))
	return nil
}

type pluginsTemplateFile struct {
	path    string
	content string
}

var pluginsTemplateFiles = []pluginsTemplateFile{
	{"plugin.toml", pluginsTmplToml},
	{"README.md", pluginsTmplReadme},
	{".gitignore", pluginsTmplGitignore},
	{"src/index.html", pluginsTmplIndexHTML},
	{"src/app.js", pluginsTmplAppJS},
	{"src/style.css", pluginsTmplStyleCSS},
}

const pluginsTmplToml = `id              = "__PLUGIN_ID__"
version         = "0.1.0"
name            = "__PLUGIN_NAME__"
description     = "A short, one-line description of what this plugin does."
category        = "tools"
entry           = "index.html"
min_ssg_version = "__SSG_VERSION__"

[[nav]]
label   = "__PLUGIN_NAME__"
path    = "/plugins/__PLUGIN_ID__/"
section = "tools"
order   = 100

`

const pluginsTmplReadme = `# __PLUGIN_NAME__

A SigmaShake plugin for the [SSG](https://sigmashake.com) dashboard.

## Develop

` + "```bash" + `
ssg plugins build         # bundle src/ → dist/<id>-<version>.tar.gz + plugin.json
` + "```" + `

To test locally, point your dashboard at the built dist/ directory:

` + "```bash" + `
# Symlink the plugin into your local SSG plugins root
mkdir -p ~/.sigmashake/plugins/__PLUGIN_ID__
ln -sf "$PWD/dist" ~/.sigmashake/plugins/__PLUGIN_ID__/dist
cp dist/plugin.json ~/.sigmashake/plugins/__PLUGIN_ID__/plugin.json
ssg serve                 # open http://127.0.0.1:5599/plugins/__PLUGIN_ID__/
` + "```" + `

## Publish

Once you're happy:

` + "```bash" + `
ssg plugins publish       # build + push to GitHub + create a release
` + "```" + `

This creates a GitHub repo for your plugin, attaches the signed tarball as a
GitHub release asset. It opens a submission form only when SSG_HUB_API_URL names a hub server that you run.

## Trust model

Every install verifies the SHA-256 of the artifact AND an Ed25519 signature over
that hash against the publisher's public key. Run ` + "`ssg keys generate`" + ` once
before your first publish; the same key signs everything you publish.

See [docs.sigmashake.com/plugins/trust-model](https://docs.sigmashake.com/plugins/trust-model).
`

const pluginsTmplGitignore = `dist/
.ssg-stage/
node_modules/
.DS_Store
`

const pluginsTmplIndexHTML = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>__PLUGIN_NAME__</title>
  <link rel="stylesheet" href="style.css">
</head>
<body>
  <header class="ssg-plugin-header">
    <h1>__PLUGIN_NAME__</h1>
    <p class="muted">A SigmaShake dashboard plugin.</p>
  </header>

  <main class="ssg-plugin-main">
    <section class="card">
      <h2>Hello from your plugin</h2>
      <p>
        This page is served from <code>~/.sigmashake/plugins/__PLUGIN_ID__/dist/</code>
        and mounted at <code>/plugins/__PLUGIN_ID__/</code>.
      </p>
      <p>
        The host SSG daemon injects boot config into
        <code>window.__SSG_PLUGIN_CONFIG__</code> — daemon port, dashboard
        token, and origin. You can call any
        <code>/api/json/*</code> endpoint with that token.
      </p>

      <h3>Daemon snapshot</h3>
      <pre id="daemon-output">Loading…</pre>

      <button id="reload" class="btn">Reload</button>
    </section>
  </main>

  <script src="app.js"></script>
</body>
</html>
`

const pluginsTmplAppJS = `const cfg = window.__SSG_PLUGIN_CONFIG__ || {origin: '', token: ''};

async function refresh() {
  const out = document.getElementById('daemon-output');
  out.textContent = 'Fetching…';
  try {
    const res = await fetch(` + "`${cfg.origin}/api/json/status`" + `, {
      headers: cfg.token ? {Authorization: ` + "`Bearer ${cfg.token}`" + `} : {},
    });
    const body = await res.json();
    out.textContent = JSON.stringify(body, null, 2);
  } catch (e) {
    out.textContent = ` + "`Error: ${e && e.message ? e.message : e}`" + `;
  }
}

document.getElementById('reload').addEventListener('click', refresh);
refresh();
`

const pluginsTmplStyleCSS = `:root {
  color-scheme: light dark;
  --bg: #0e1116;
  --fg: #e6e6e6;
  --muted: #99a;
  --card: #161a22;
  --border: #232936;
  --accent: #7c5cff;
}

@media (prefers-color-scheme: light) {
  :root {
    --bg: #f7f8fb;
    --fg: #1b1f27;
    --muted: #5a6478;
    --card: #ffffff;
    --border: #e3e6ee;
  }
}

body {
  margin: 0;
  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
  background: var(--bg);
  color: var(--fg);
}

.ssg-plugin-header {
  padding: 28px 32px 12px;
  border-bottom: 1px solid var(--border);
}

.ssg-plugin-header h1 {
  margin: 0 0 4px;
  font-size: 22px;
  font-weight: 600;
}

.muted {
  color: var(--muted);
  font-size: 13px;
}

.ssg-plugin-main {
  padding: 24px 32px;
}

.card {
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 20px 24px;
  max-width: 720px;
}

.card h2 {
  margin: 0 0 8px;
  font-size: 16px;
}

.card h3 {
  font-size: 13px;
  margin: 16px 0 6px;
  color: var(--muted);
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.card pre {
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 12px 14px;
  font-size: 12.5px;
  overflow-x: auto;
}

.btn {
  margin-top: 12px;
  background: var(--accent);
  color: #fff;
  border: 0;
  border-radius: 6px;
  padding: 8px 14px;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
}

.btn:hover { filter: brightness(1.05); }
`
