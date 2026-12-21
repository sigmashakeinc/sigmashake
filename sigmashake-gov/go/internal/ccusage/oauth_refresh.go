package ccusage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	oauthTokenURL = "https://platform.claude.com/v1/oauth/token"
	oauthClientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"

	refreshTimeout        = 30 * time.Second
	refreshSkewMs   int64 = 5 * 60_000
	refreshRetryMs  int64 = 10 * 60_000
	maxRefreshBytes       = 1 << 20

	skipLogEveryMs int64 = 30 * 60_000

	keychainCheckMs int64 = 60_000
	psTimeout             = 5 * time.Second
	ucommTimeout          = 1 * time.Second

	reasonChanged = "credentials changed during refresh; result discarded"
	reasonTooLong = "keychain credential too long to write back; refresh skipped"
	reasonNoWrite = "credentials dir not writable; refresh skipped"

	keychainRefreshEnv = "SSG_CCUSAGE_KEYCHAIN_REFRESH"
)

func keychainRefreshEnabled() bool { return os.Getenv(keychainRefreshEnv) == "1" }

type tokenRefreshState struct {
	client      HTTPClient
	url         string
	timeout     time.Duration
	inUse       func(configDir string) bool
	who         func(configDir string) (procRef, bool)
	failedAt    int64
	kcCheckedAt int64
	skipLogAt   int64
	failed      bool
	skipLogged  bool
}

func (s *tokenRefreshState) tokenURL() string {
	if s.url != "" {
		return s.url
	}
	return oauthTokenURL
}

func (s *tokenRefreshState) httpClient() HTTPClient {
	if s.client != nil {
		return s.client
	}
	return &http.Client{Timeout: refreshTimeout}
}

func (s *tokenRefreshState) exchangeTimeout() time.Duration {
	if s.timeout > 0 {
		return s.timeout
	}
	return refreshTimeout
}

func (s *tokenRefreshState) configDirUse(dir string) (procRef, bool) {
	if s.who != nil {
		return s.who(dir)
	}
	if s.inUse != nil {
		return procRef{}, s.inUse(dir)
	}
	return configDirUser(dir)
}

func (s *tokenRefreshState) logSkipInUse(id string, who procRef, now int64) {
	if !s.skipDue(now) {
		return
	}
	if who.pid == 0 {
		log.Printf("ccusage: token refresh account=%s: skipped, config dir in use (process not identified)", id)
		return
	}
	name := who.name
	if name == "" {
		name = resolveProcName(who.pid)
	}
	if !validProcName(name) {
		name = "unknown"
	}
	log.Printf("ccusage: token refresh account=%s: skipped, config dir in use by pid %d (%s)", id, who.pid, name)
}

func (s *tokenRefreshState) skipDue(now int64) bool {
	if s.skipLogged && now >= s.skipLogAt && now-s.skipLogAt < skipLogEveryMs {
		return false
	}
	s.skipLogged = true
	s.skipLogAt = now
	return true
}

func (s *tokenRefreshState) logSkipKeychainOff(id string, now int64) {
	if !s.skipDue(now) {
		return
	}
	log.Printf("ccusage: token refresh account=%s: skipped, keychain refresh is off (%s)", id, keychainRefreshEnv)
}

var switchLogOnce = new(sync.Once)

func logRefreshSwitchOnce() {
	switchLogOnce.Do(func() {
		state := "off"
		if keychainRefreshEnabled() {
			state = "on"
		}
		log.Printf("ccusage: keychain token refresh is %s (%s)", state, keychainRefreshEnv)
	})
}

type oauthSnapshot struct {
	top          map[string]json.RawMessage
	oauth        map[string]json.RawMessage
	refreshToken string
	scopes       []string
	expiresAt    int64
	hasExpiry    bool
}

func tokenFieldsEqual(a, b *oauthSnapshot) bool {
	for _, k := range []string{"accessToken", "refreshToken", "expiresAt"} {
		if !bytes.Equal(a.oauth[k], b.oauth[k]) {
			return false
		}
	}
	return true
}

func readOAuthSnapshot(path string) (*oauthSnapshot, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return parseOAuthSnapshot(data)
}

func parseOAuthSnapshot(data []byte) (*oauthSnapshot, bool) {
	snap := &oauthSnapshot{}
	if err := json.Unmarshal(data, &snap.top); err != nil {
		return nil, false
	}
	if err := json.Unmarshal(snap.top["claudeAiOauth"], &snap.oauth); err != nil || snap.oauth == nil {
		return nil, false
	}
	_ = json.Unmarshal(snap.oauth["refreshToken"], &snap.refreshToken)
	_ = json.Unmarshal(snap.oauth["scopes"], &snap.scopes)
	var exp float64
	if err := json.Unmarshal(snap.oauth["expiresAt"], &exp); err == nil && exp > 0 {
		snap.expiresAt = int64(exp)
		snap.hasExpiry = true
	}
	return snap, true
}

func isDefaultConfigDir(dir string) bool {
	if dir == "" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return true
	}
	def := filepath.Join(home, ".claude")
	if filepath.Clean(dir) == def {
		return true
	}
	return sameResolvedDir(dir, def)
}

func sameResolvedDir(dir, def string) bool {
	realDir, errDir := filepath.EvalSymlinks(dir)
	realDef, errDef := filepath.EvalSymlinks(def)
	if errDir == nil && errDef == nil {
		return sameRealPath(realDir, realDef)
	}
	if errors.Is(errDir, fs.ErrNotExist) || errors.Is(errDef, fs.ErrNotExist) {
		return false
	}
	return true
}

func sameRealPath(realDir, realDef string) bool {
	if filepath.Clean(realDir) == filepath.Clean(realDef) {
		return true
	}
	a, errA := os.Stat(realDir)
	b, errB := os.Stat(realDef)
	return errA != nil || errB != nil || os.SameFile(a, b)
}

func (f *Fetcher) loadOAuthSnapshot(now int64) (snap *oauthSnapshot, fromKeychain, ok bool) {
	data, err := os.ReadFile(f.credPath())
	if err == nil && !lacksClaudeOAuth(data) {
		snap, ok = parseOAuthSnapshot(data)
		return snap, false, ok
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, false, false
	}
	if !keychainRefreshEnabled() {
		return nil, true, false
	}
	if f.oauth.kcCheckedAt != 0 && now-f.oauth.kcCheckedAt < keychainCheckMs {
		return nil, true, false
	}
	f.oauth.kcCheckedAt = now
	snap, ok = parseOAuthSnapshot(keychainCredential(f.ConfigDir))
	return snap, true, ok
}

func (f *Fetcher) maybeRefreshToken() {
	logRefreshSwitchOnce()
	if !f.refreshEligible() {
		return
	}
	now := f.nowMs()
	if f.oauth.failed && now-f.oauth.failedAt < refreshRetryMs {
		return
	}
	snap, fromKeychain, ok := f.loadOAuthSnapshot(now)
	if !ok && fromKeychain && !keychainRefreshEnabled() {
		f.logSkipKeychainOffIfLimited(now)
		return
	}
	if !refreshDue(snap, ok, now) {
		return
	}
	id := filepath.Base(f.ConfigDir)
	if who, busy := f.oauth.configDirUse(f.ConfigDir); busy {
		f.oauth.logSkipInUse(id, who, now)
		return
	}

	reason := f.exchangeAndStore(snap, fromKeychain, now)
	f.finishRefresh(id, reason, now)
}

func (f *Fetcher) refreshEligible() bool {
	return !(f.ConfigDir == "" || f.CredPath != "" || isDefaultConfigDir(f.ConfigDir))
}

func (f *Fetcher) logSkipKeychainOffIfLimited(now int64) {
	f.mu.Lock()
	rateLimited := f.lastErr == errRateLimited
	f.mu.Unlock()
	if rateLimited {
		f.oauth.logSkipKeychainOff(filepath.Base(f.ConfigDir), now)
	}
}

func refreshDue(snap *oauthSnapshot, ok bool, now int64) bool {
	return !(!ok || snap.refreshToken == "" || !snap.hasExpiry || snap.expiresAt > now+refreshSkewMs)
}

func (f *Fetcher) exchangeAndStore(snap *oauthSnapshot, fromKeychain bool, now int64) string {
	var resp tokenResponse
	var reason string
	if fromKeychain && !keychainWriteFits(f.ConfigDir, snap) {
		reason = reasonTooLong
	} else if !fromKeychain && !credsDirWritable(f.credPath()) {
		reason = reasonNoWrite
	} else {
		resp, reason = f.exchangeRefreshToken(snap)
	}
	if reason == "" {
		if fromKeychain {
			reason = f.storeRefreshedKeychain(snap, resp, now)
		} else {
			reason = f.storeRefreshed(f.credPath(), snap, resp, now)
		}
	}
	return reason
}

func (f *Fetcher) finishRefresh(id, reason string, now int64) {
	switch reason {
	case "":
		f.oauth.failed = false
		f.mu.Lock()
		f.backoffUntil = 0
		f.cachedAt = 0
		f.mu.Unlock()
		log.Printf("ccusage: token refresh account=%s: refreshed", id)
	case reasonChanged:
		log.Printf("ccusage: token refresh account=%s: %s", id, reason)
	default:
		f.oauth.failed = true
		f.oauth.failedAt = now
		log.Printf("ccusage: token refresh account=%s: %s", id, reason)
	}
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

func (f *Fetcher) exchangeRefreshToken(snap *oauthSnapshot) (tokenResponse, string) {
	var out tokenResponse
	body, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": snap.refreshToken,
		"client_id":     oauthClientID,
		"scope":         strings.Join(snap.scopes, " "),
	})
	ctx, cancel := context.WithTimeout(context.Background(), f.oauth.exchangeTimeout())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.oauth.tokenURL(), bytes.NewReader(body))
	if err != nil {
		return out, "request build failed"
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.oauth.httpClient().Do(req)
	if err != nil {
		return out, "transport error"
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return out, "token endpoint answered non-200"
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRefreshBytes))
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return tokenResponse{}, "unreadable token response"
	}
	if out.AccessToken == "" || out.ExpiresIn <= 0 {
		return tokenResponse{}, "incomplete token response"
	}
	return out, ""
}

func applyRefresh(cur *oauthSnapshot, resp tokenResponse, nowMs int64) []byte {
	cur.oauth["accessToken"], _ = json.Marshal(resp.AccessToken)
	if resp.RefreshToken != "" {
		cur.oauth["refreshToken"], _ = json.Marshal(resp.RefreshToken)
	}
	cur.oauth["expiresAt"], _ = json.Marshal(nowMs + resp.ExpiresIn*1000)
	if fields := strings.Fields(resp.Scope); len(fields) > 0 {
		cur.oauth["scopes"], _ = json.Marshal(fields)
	}
	cur.top["claudeAiOauth"], _ = json.Marshal(cur.oauth)
	data, _ := json.Marshal(cur.top)
	return data
}

func (f *Fetcher) storeRefreshed(path string, before *oauthSnapshot, resp tokenResponse, nowMs int64) string {
	cur, ok := readOAuthSnapshot(path)
	if !ok {
		return "credentials unreadable before write"
	}
	if !tokenFieldsEqual(before, cur) {
		return reasonChanged
	}
	if err := writeCredsAtomic(path, applyRefresh(cur, resp, nowMs)); err != nil {
		return "credentials write failed"
	}
	return ""
}

func (f *Fetcher) storeRefreshedKeychain(before *oauthSnapshot, resp tokenResponse, nowMs int64) string {
	cur, ok := parseOAuthSnapshot(keychainCredential(f.ConfigDir))
	if !ok {
		return "credentials unreadable before write"
	}
	if !tokenFieldsEqual(before, cur) {
		return reasonChanged
	}
	if err := keychainStore(f.ConfigDir, applyRefresh(cur, resp, nowMs)); err != nil {
		return "keychain write failed service=" + strconv.Quote(KeychainServiceName(f.ConfigDir))
	}
	return ""
}

func credsDirWritable(path string) bool {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".credentials-*.tmp")
	if err != nil {
		return false
	}
	name := tmp.Name()
	_ = tmp.Close()
	return os.Remove(name) == nil
}

func writeCredsAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".credentials-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

var psEnvRun = runPSEnv

type procRef struct {
	pid  int
	name string
}

const maxProcNameLen = 32

func configDirInUse(dir string) bool {
	_, busy := configDirUser(dir)
	return busy
}

func configDirUser(dir string) (procRef, bool) {
	switch runtime.GOOS {
	case "linux":
		return procFindConfigDir(procCommRoot, dir)
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), psTimeout)
		defer cancel()
		out, err := psEnvRun(ctx)
		if err != nil {
			return procRef{}, true
		}
		return psFindConfigDir(out, dir)
	}
	return procRef{}, true
}

func psListsConfigDir(out []byte, dir string) bool {
	_, busy := psFindConfigDir(out, dir)
	return busy
}

func psFindConfigDir(out []byte, dir string) (procRef, bool) {
	const key = "CLAUDE_CONFIG_DIR="
	want := filepath.Clean(dir)
	seen := false
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		seen = true
		if lineSetsConfigDir(line, key, want) {
			return psLineProc(line), true
		}
	}
	return procRef{}, !seen
}

func lineSetsConfigDir(line []byte, key, want string) bool {
	for pos := 0; ; {
		i := bytes.Index(line[pos:], []byte(key))
		if i < 0 {
			return false
		}
		start := pos + i
		pos = start + len(key)
		if start > 0 && line[start-1] != ' ' && line[start-1] != '\t' {
			continue
		}
		v := line[pos:]
		if j := bytes.IndexAny(v, " \t\r"); j >= 0 {
			v = v[:j]
		}
		if len(v) > 0 && filepath.Clean(string(v)) == want {
			return true
		}
	}
}

func psLineProc(line []byte) procRef {
	fields := bytes.Fields(line)
	if len(fields) == 0 {
		return procRef{}
	}
	pid, err := strconv.Atoi(string(fields[0]))
	if err != nil || pid <= 0 {
		return procRef{}
	}
	return procRef{pid: pid}
}

func validProcName(name string) bool {
	if name == "" || len(name) > maxProcNameLen {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '.', c == '_', c == '+', c == '-':
		default:
			return false
		}
	}
	return true
}

var resolveProcName = osProcName

var procCommRoot = "/proc"

var psUcommRun = runPSUcomm

func runPSUcomm(ctx context.Context, pid int) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("ucomm lookup is for macOS only")
	}
	cmd := exec.CommandContext(ctx, "/bin/ps", "-o", "ucomm=", "-p", strconv.Itoa(pid))
	winhide.Hide(cmd)
	return cmd.Output()
}

func osProcName(pid int) string {
	switch runtime.GOOS {
	case "linux":
		return procName(procCommRoot, strconv.Itoa(pid))
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), ucommTimeout)
		defer cancel()
		out, err := psUcommRun(ctx, pid)
		if err != nil {
			return ""
		}
		if n := strings.TrimSpace(string(out)); validProcName(n) {
			return n
		}
	}
	return ""
}

func procUsesConfigDir(procRoot, dir string) bool {
	_, busy := procFindConfigDir(procRoot, dir)
	return busy
}

func procFindConfigDir(procRoot, dir string) (procRef, bool) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return procRef{}, true
	}
	want := filepath.Clean(dir)
	seen := false
	for _, e := range entries {
		if !e.IsDir() || !allDigits(e.Name()) {
			continue
		}
		seen = true
		env, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "environ"))
		if err != nil {
			continue
		}
		for _, kv := range bytes.Split(env, []byte{0}) {
			if v, ok := bytes.CutPrefix(kv, []byte("CLAUDE_CONFIG_DIR=")); ok &&
				len(v) > 0 && filepath.Clean(string(v)) == want {
				pid, _ := strconv.Atoi(e.Name())
				return procRef{pid: pid}, true
			}
		}
	}
	return procRef{}, !seen
}

func procName(procRoot, pid string) string {
	b, err := os.ReadFile(filepath.Join(procRoot, pid, "comm"))
	if err != nil {
		return ""
	}
	if n := strings.TrimSpace(string(b)); validProcName(n) {
		return n
	}
	return ""
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
