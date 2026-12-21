package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/spf13/cobra"
)

const (
	authAPIKeyEnv = "SSG_API_KEY"
	authDashPort  = 5599
)

func authFleetAPIURL() string { return config.FleetAPIURL() }

func authHostsPath() string { return config.Path("hosts.toml") }

type authHostEntry struct {
	OAuthToken      string
	APIKey          string
	User            string
	SSOToken        string
	SSORefreshToken string
	SSOProtocol     string
	SSOProvider     string
	SSOEmail        string
	SSOExpiresAt    string
	SSOIssuerURL    string
	SSOClientID     string
}

var authQuotedValRe = lazyRe(`^(["'])(.*)["']\s*(?:#.*)?$`)

func authReadHostsFile() authHostEntry {
	var entry authHostEntry
	data, err := os.ReadFile(authHostsPath())
	if err != nil {
		return entry
	}
	fields := authHostFields(&entry)
	inSection := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inSection = authReadHostsSectionLine(line, inSection)
			continue
		}
		if !inSection {
			continue
		}
		key, val, ok := authReadHostsKeyValue(line)
		if !ok {
			continue
		}
		if field, known := fields[key]; known {
			*field = val
		}
	}
	return entry
}

func authReadHostsSectionLine(line string, inSection bool) bool {
	end := strings.Index(line, "]")
	if end == -1 {
		return inSection
	}
	section := strings.TrimSpace(line[1:end])
	return section == hubHostsSection
}

func authReadHostsKeyValue(line string) (key, val string, ok bool) {
	eq := strings.Index(line, "=")
	if eq == -1 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:eq])
	rawVal := strings.TrimSpace(line[eq+1:])
	if m := authQuotedValRe().FindStringSubmatch(rawVal); m != nil {
		return key, m[2], true
	}
	if h := strings.Index(rawVal, "#"); h != -1 {
		rawVal = rawVal[:h]
	}
	return key, strings.TrimSpace(rawVal), true
}

func authHostFields(e *authHostEntry) map[string]*string {
	return map[string]*string{
		"oauth_token":       &e.OAuthToken,
		"api_key":           &e.APIKey,
		"user":              &e.User,
		"sso_token":         &e.SSOToken,
		"sso_refresh_token": &e.SSORefreshToken,
		"sso_protocol":      &e.SSOProtocol,
		"sso_provider":      &e.SSOProvider,
		"sso_email":         &e.SSOEmail,
		"sso_expires_at":    &e.SSOExpiresAt,
		"sso_issuer_url":    &e.SSOIssuerURL,
		"sso_client_id":     &e.SSOClientID,
	}
}

func authWriteHostsFileDirect(entry authHostEntry) error {
	if err := os.MkdirAll(filepath.Dir(authHostsPath()), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("[" + hubHostsSection + "]\n")
	add := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%s = %q\n", k, v)
		}
	}
	add("oauth_token", entry.OAuthToken)
	add("api_key", entry.APIKey)
	add("user", entry.User)
	add("sso_token", entry.SSOToken)
	add("sso_refresh_token", entry.SSORefreshToken)
	add("sso_protocol", entry.SSOProtocol)
	add("sso_provider", entry.SSOProvider)
	add("sso_email", entry.SSOEmail)
	add("sso_expires_at", entry.SSOExpiresAt)
	add("sso_issuer_url", entry.SSOIssuerURL)
	add("sso_client_id", entry.SSOClientID)
	b.WriteString("\n")
	return authWriteFile0600(authHostsPath(), b.String())
}

func authMergeFields(dst, src authHostEntry) authHostEntry {
	dstFields := authHostFields(&dst)
	for key, field := range authHostFields(&src) {
		if *field != "" {
			*dstFields[key] = *field
		}
	}
	return dst
}

func authWriteHostsFile(entry authHostEntry) error {
	merged := authMergeFields(authReadHostsFile(), entry)
	return authWriteHostsFileDirect(merged)
}

var authTomlInjectionRe = lazyRe(`[\n\r\[\]"']`)

func authValidateTomlValue(v, kind string) error {
	if authTomlInjectionRe().MatchString(v) {
		return fmt.Errorf("invalid %s format: value must not contain newlines, brackets, or quotes", kind)
	}
	return nil
}

func authSaveAPIKey(key string) error {
	if err := authValidateTomlValue(key, "API key"); err != nil {
		return err
	}
	return authWriteHostsFile(authHostEntry{APIKey: key})
}

func authSaveSSOToken(token, refreshToken, protocol, provider, email string, expiresAt int64, issuerURL, clientID string) error {
	for _, v := range []string{token, refreshToken, provider, email, issuerURL, clientID} {
		if v == "" {
			continue
		}
		if err := authValidateTomlValue(v, "SSO credential"); err != nil {
			return err
		}
	}
	entry := authHostEntry{
		SSOToken:    token,
		SSOProtocol: protocol,
		SSOProvider: provider,
		SSOEmail:    email,
	}
	if refreshToken != "" {
		entry.SSORefreshToken = refreshToken
	}
	if expiresAt != 0 {
		entry.SSOExpiresAt = strconv.FormatInt(expiresAt, 10)
	}
	if issuerURL != "" {
		entry.SSOIssuerURL = issuerURL
	}
	if clientID != "" {
		entry.SSOClientID = clientID
	}
	return authWriteHostsFile(entry)
}

func authClearAuth() error { return authWriteHostsFileDirect(authHostEntry{}) }

type authState struct {
	Authenticated bool
	Method        string
	Token         string
	Login         string
	SSOProvider   string
	SSOProtocol   string
	SSOExpiresAt  int64
}

func authResolve() authState {
	if st, ok := authResolveEnvKey(); ok {
		return st
	}

	hosts := authReadHostsFile()

	if hosts.SSOToken != "" {
		if st, ok := authResolveSSOLeg(hosts); ok {
			return st
		}
	}

	if hosts.OAuthToken != "" {
		return authState{Authenticated: true, Method: "github", Token: hosts.OAuthToken, Login: hosts.User}
	}

	if hosts.APIKey != "" {
		return authState{Authenticated: true, Method: "api-key", Token: hosts.APIKey}
	}

	return authState{Authenticated: false}
}

func authResolveEnvKey() (st authState, ok bool) {
	envKey, set := os.LookupEnv(authAPIKeyEnv)
	if !set {
		return authState{}, false
	}
	if envKey != "" {
		return authState{Authenticated: true, Method: "api-key", Token: envKey}, true
	}
	fmt.Fprint(os.Stderr, "[ssg] Warning: SSG_API_KEY is set but empty — ignoring.\n")
	return authState{}, false
}

func authResolveSSOLeg(hosts authHostEntry) (st authState, ok bool) {
	var expiresAt int64
	if hosts.SSOExpiresAt != "" {
		if v, err := strconv.ParseInt(hosts.SSOExpiresAt, 10, 64); err == nil {
			expiresAt = v
			if time.Now().UnixMilli() > v {
				return authState{}, false
			}
		}
	}
	st = authState{Authenticated: true, Method: "sso", Token: hosts.SSOToken, Login: hosts.SSOEmail, SSOProvider: hosts.SSOProvider, SSOExpiresAt: expiresAt}
	if hosts.SSOProtocol == "oidc" || hosts.SSOProtocol == "saml" {
		st.SSOProtocol = hosts.SSOProtocol
	}
	return st, true
}

func authRemoveIfExistsNoLock(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func authWriteFile0600(path, content string) error {
	tmp := path + ".auth.tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func authHTTPClient(timeout time.Duration) *http.Client {
	return config.HTTPClient(timeout)
}

func authMachineFingerprint() string {
	return config.MachineFingerprint()
}

type authFleetDeviceCode struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

func authFleetBase(fleetURL string) string {
	base := fleetURL
	if base == "" {
		base = authFleetAPIURL()
	}
	return strings.TrimRight(base, "/")
}

func authRequestFleetDeviceCode(fleetURL, orgSlug string) (*authFleetDeviceCode, error) {
	if authFleetBase(fleetURL) == "" {
		return nil, errFleetDiscontinued
	}
	payload := map[string]string{}
	if orgSlug != "" {
		payload["org_slug"] = orgSlug
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, authFleetBase(fleetURL)+"/api/v1/auth/device/code", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := authHTTPClient(10 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = strconv.Itoa(resp.StatusCode)
		}
		return nil, fmt.Errorf("Fleet device-code request failed: %s", e.Error)
	}
	var dc authFleetDeviceCode
	if json.NewDecoder(resp.Body).Decode(&dc) != nil {
		return nil, fmt.Errorf("Fleet device-code request: invalid response")
	}
	return &dc, nil
}

type authFleetPoll struct {
	done    bool
	success bool
	token   string
	userID  string
	orgID   string
	role    string
	reason  string
}

func authFleetPollContinue(code string) (keepPolling bool, slowDown bool) {
	switch code {
	case "authorization_pending":
		return true, false
	case "slow_down":
		return true, true
	default:
		return false, false
	}
}

func authPollFleetToken(deviceCode, fleetURL string) authFleetPoll {
	if authFleetBase(fleetURL) == "" {
		return authFleetPoll{done: true, reason: errFleetDiscontinued.Error()}
	}
	b, _ := json.Marshal(map[string]string{"device_code": deviceCode})
	req, err := http.NewRequest(http.MethodPost, authFleetBase(fleetURL)+"/api/v1/auth/device/token", bytes.NewReader(b))
	if err != nil {
		return authFleetPoll{done: true, reason: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := authHTTPClient(10 * time.Second).Do(req)
	if err != nil {
		return authFleetPoll{done: true, reason: err.Error()}
	}
	defer resp.Body.Close()
	var data authFleetTokenBody
	raw, _ := io.ReadAll(resp.Body)
	decodeErr := json.Unmarshal(raw, &data)
	return authFleetPollClassify(resp.StatusCode, data, decodeErr)
}

type authFleetTokenBody struct {
	AccessToken      string `json:"access_token"`
	OrgID            string `json:"org_id"`
	UserID           string `json:"user_id"`
	Role             string `json:"role"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func authFleetPollClassify(status int, data authFleetTokenBody, decodeErr error) authFleetPoll {
	if decodeErr == nil && data.Error != "" {
		return authFleetPollOnError(data)
	}

	if status/100 != 2 {
		reason := data.ErrorDescription
		if reason == "" {
			reason = fmt.Sprintf("HTTP %d", status)
		}
		return authFleetPoll{done: true, reason: reason}
	}

	if decodeErr != nil {
		return authFleetPoll{done: true, reason: fmt.Sprintf("malformed device-token response (HTTP %d)", status)}
	}

	if strings.TrimSpace(data.AccessToken) == "" {
		return authFleetPoll{done: true, reason: "device-token response contained no access token"}
	}

	return authFleetPoll{done: true, success: true, token: data.AccessToken, userID: data.UserID, orgID: data.OrgID, role: data.Role}
}

func authFleetPollOnError(data authFleetTokenBody) authFleetPoll {
	keepPolling, slowDown := authFleetPollContinue(data.Error)
	if keepPolling {
		if slowDown {
			return authFleetPoll{reason: "slow_down"}
		}
		return authFleetPoll{reason: "pending"}
	}
	reason := data.ErrorDescription
	if reason == "" {
		reason = data.Error
	}
	return authFleetPoll{done: true, reason: reason}
}

var authPollSleep = time.Sleep

const (
	authLoopbackProbeTimeout = 1500 * time.Millisecond
	authVerifyRequestTimeout = 3 * time.Second
	authVerifyPath           = "/api/state/counters"
)

func authLoopbackHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: nil}}
}

func authFetchHealthInstance(port int) string {
	resp, err := authLoopbackHTTPClient(authLoopbackProbeTimeout).Get(
		fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	var body struct {
		Instance string `json:"instance"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body) != nil {
		return ""
	}
	return body.Instance
}

func authVerifyDashToken(port int, token string) bool {
	if token == "" {
		return false
	}
	attempt := func(setHeader func(*http.Request)) bool {
		req, err := http.NewRequest(http.MethodGet,
			fmt.Sprintf("http://127.0.0.1:%d%s", port, authVerifyPath), nil)
		if err != nil {
			return false
		}
		setHeader(req)
		resp, err := authLoopbackHTTPClient(authVerifyRequestTimeout).Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}
	if attempt(func(r *http.Request) { r.Header.Set("X-SigmaShake-Token", token) }) {
		return true
	}
	return attempt(func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) })
}

func authPersistFleetToken(token, userID string) error {
	return authPersistFleetTokenFor(token, userID, authFleetBase(""))
}

func authPersistFleetTokenFor(token, userID, base string) error {
	user := userID
	if user == "" {
		user = "fleet-agent"
	}
	expiresAt := time.Now().UnixMilli() + 8*60*60*1000
	if err := authSaveSSOToken(token, "", "oidc", "fleet-device", user, expiresAt, "", ""); err != nil {
		return err
	}
	if err := fleetWriteSessionOrigin(base); err != nil {
		authDropFleetSession()
		return fmt.Errorf("%w: %v", errFleetOriginNotRecorded, err)
	}
	return nil
}

func authNilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

var authStatusPort = authDashPort

const authStatusTimeout = 2 * time.Second

const (
	authStatusExitNeedsAuth  = 1
	authStatusExitUnverified = 2
)

const (
	authStatusVerified   = "verified"
	authStatusNeedsLogin = "needs_login"
	authStatusUnverified = "unverified"
)

type authStatusExitError struct{ code int }

func (e *authStatusExitError) Error() string { return "" }

func (e *authStatusExitError) SSGExitCode() int { return e.code }

type authVerdict struct {
	Status string
	Source string
	Detail string
}

func (v authVerdict) verified() bool { return v.Status == authStatusVerified }

func (v authVerdict) fixCommand() string {
	if v.Status == authStatusNeedsLogin {
		return authReauthCommand
	}
	return ""
}

func (v authVerdict) exitError() error {
	switch {
	case v.verified():
		return nil
	case v.Status == authStatusNeedsLogin:
		return &authStatusExitError{code: authStatusExitNeedsAuth}
	case v.Source == "offline":
		return &authStatusExitError{code: authStatusExitUnverified}
	default:
		return &authStatusExitError{code: authStatusExitNeedsAuth}
	}
}

const authReauthCommand = "ssg fleet enroll"

func authStatusTokens(port int) ([]string, string) {
	tf := dashReadTokenFile()
	if tf == nil || tf.Token == "" {
		return nil, "no dashboard token found (is `ssg serve` running?)"
	}
	instance := authFetchHealthInstance(port)
	if instance == "" {
		return nil, "server unreachable"
	}
	if tf.Instance == "" || tf.Instance != instance {
		return nil, "server unreachable (instance mismatch, token not sent)"
	}
	var tokens []string
	if env := os.Getenv("SSG_DASHBOARD_TOKEN"); env != "" && env != "disable" {
		tokens = append(tokens, env)
	}
	return append(tokens, tf.Token), ""
}

func authUnverified(why string) authVerdict {
	return authVerdict{Status: authStatusUnverified, Source: "offline", Detail: why}
}

func authVerdictFromStatus(status string) authVerdict {
	switch status {
	case "healthy", "healthy_free":
		return authVerdict{Status: authStatusVerified, Source: "server", Detail: "server confirmed the credential"}
	case authStatusNeedsLogin:
		return authVerdict{Status: authStatusNeedsLogin, Source: "server", Detail: "the server sees no credential"}
	default:
		return authUnverified(fmt.Sprintf("server sent an unknown status %q", status))
	}
}

func authQueryServerStatus(port int, token string) (authVerdict, bool) {
	req, err := http.NewRequest(http.MethodGet,
		fmt.Sprintf("http://127.0.0.1:%d/api/auth/status", port), nil)
	if err != nil {
		return authUnverified("server unreachable"), true
	}
	req.Header.Set("X-SigmaShake-Token", token)
	resp, err := authLoopbackHTTPClient(authStatusTimeout).Do(req)
	if err != nil {
		return authUnverified("server unreachable"), true
	}
	var body struct {
		Status string `json:"status"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body)
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return authVerdict{}, false
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return authUnverified(fmt.Sprintf("server returned HTTP %d", resp.StatusCode)), true
	case decodeErr != nil:
		return authUnverified("server sent an invalid reply"), true
	}
	return authVerdictFromStatus(body.Status), true
}

func authFetchServerStatus(port int) authVerdict {
	tokens, why := authStatusTokens(port)
	if len(tokens) == 0 {
		return authUnverified(why)
	}
	for _, token := range tokens {
		if v, final := authQueryServerStatus(port, token); final {
			return v
		}
	}
	return authUnverified("dashboard token rejected by the server (HTTP 401)")
}

func authStatusJSONObject(st authState, verdict authVerdict) map[string]any {
	out := map[string]any{
		"authenticated":     verdict.verified(),
		"method":            authNilIfEmpty(st.Method),
		"login":             authNilIfEmpty(st.Login),
		"token_preview":     authMaskToken(st.Token),
		"sso_protocol":      authNilIfEmpty(st.SSOProtocol),
		"sso_provider":      authNilIfEmpty(st.SSOProvider),
		"sso_expires_at_ms": st.SSOExpiresAt,
		"status":            verdict.Status,
		"verified":          verdict.verified(),
		"detail":            authNilIfEmpty(verdict.Detail),
		"fix_command":       authNilIfEmpty(verdict.fixCommand()),
		"source":            verdict.Source,
	}
	return out
}

func authPrintSignedOut() {
	fmt.Println("Not authenticated.")
	fmt.Println()
	fmt.Println("ssg is free and open source. Signing in is optional.")
	fmt.Println("  Join an org: ssg fleet enroll")
}

func authPrintSSOCredential(st authState) {
	fmt.Println("  Method: SSO")
	if st.SSOProtocol != "" {
		fmt.Printf("  Protocol: %s\n", strings.ToUpper(st.SSOProtocol))
	}
	if st.SSOProvider != "" {
		fmt.Printf("  Provider: %s\n", st.SSOProvider)
	}
	if st.Login != "" {
		fmt.Printf("  Identity: %s\n", st.Login)
	}
	if st.SSOExpiresAt != 0 {
		expiresIn := (st.SSOExpiresAt - time.Now().UnixMilli()) / 60000
		if expiresIn > 0 {
			fmt.Printf("  Expires: in %d minute(s)\n", expiresIn)
		} else {
			fmt.Printf("  Expires: expired (run `%s`)\n", authReauthCommand)
		}
	}
	fmt.Printf("  Token:  %s\n", authMaskToken(st.Token))
}

func authPrintCredential(st authState, verified bool) {
	if verified {
		fmt.Println("Authentication:")
	} else {
		fmt.Println("Credential on this machine (not confirmed by the server):")
	}
	switch st.Method {
	case "github":
		fmt.Println("  Method: GitHub")
		if st.Login != "" {
			fmt.Printf("  User:   @%s\n", st.Login)
		}
		fmt.Printf("  Token:  %s\n", authMaskToken(st.Token))
	case "api-key":
		fmt.Println("  Method: API key")
		if os.Getenv(authAPIKeyEnv) != "" {
			fmt.Println("  Source: SSG_API_KEY env var")
		} else {
			fmt.Printf("  Source: %s\n", authHostsPath())
		}
		fmt.Printf("  Key:    %s\n", authMaskToken(st.Token))
	case "sso":
		authPrintSSOCredential(st)
	}
}

func authRunStatus(jsonOut bool) error {
	st := authResolve()

	verdict := authVerdict{Status: authStatusNeedsLogin, Source: "offline", Detail: "no local credential"}
	if st.Authenticated {
		verdict = authFetchServerStatus(authStatusPort)
	}

	if jsonOut {
		b, _ := json.MarshalIndent(authStatusJSONObject(st, verdict), "", "  ")
		fmt.Println(string(b))
		return verdict.exitError()
	}

	if !st.Authenticated {
		authPrintSignedOut()
		return verdict.exitError()
	}

	authPrintVerdict(verdict)
	fmt.Println()
	authPrintCredential(st, verdict.verified())
	return verdict.exitError()
}

func authPrintVerdict(v authVerdict) {
	switch v.Status {
	case authStatusVerified:
		fmt.Println("Status: verified (the server confirmed this credential)")
	case authStatusNeedsLogin:
		fmt.Println("Status: needs_login (the server sees no credential)")
		fmt.Printf("Fix: run %s\n", v.fixCommand())
	default:
		fmt.Printf("Status: unverified (%s)\n", v.Detail)
	}
}

func authMaskToken(token string) string {
	if len(token) <= 8 {
		return "****"
	}
	return token[:4] + "…" + token[len(token)-4:]
}

func authClearLocalAuthState() error {
	return authClearAuth()
}

func authRunLogout() error {
	st := authResolve()
	hasEnvKey := os.Getenv(authAPIKeyEnv) != ""

	if hasEnvKey {
		fmt.Println("Note: SSG_API_KEY environment variable is set. Unset it to fully log out:")
		fmt.Println("  unset SSG_API_KEY")
		fmt.Println()
	}

	if err := authClearLocalAuthState(); err != nil {
		return fmt.Errorf("auth logout: %w", err)
	}

	if !st.Authenticated && !hasEnvKey {
		fmt.Println("Not authenticated — nothing to clear.")
		return nil
	}

	fmt.Printf("✓ Credentials removed from %s\n", authHostsPath())
	return nil
}

func newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Inspect and clear local credentials",
		Long: "Inspect and clear the credentials that the ssg CLI keeps under ~/.sigmashake.\n" +
			"Set SSG_API_KEY to give the CLI a key for a hub or an org service that you run.",
	}

	var statusJSON bool
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show current authentication state",
		RunE: func(_ *cobra.Command, _ []string) error {
			return authRunStatus(statusJSON)
		},
	}
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "machine-readable output")

	logoutCmd := &cobra.Command{
		Use:   "logout",
		Short: "Clear stored credentials",
		RunE: func(_ *cobra.Command, _ []string) error {
			return authRunLogout()
		},
	}

	cmd.AddCommand(statusCmd, logoutCmd)
	return cmd
}

func init() {
	server.SetAuthProvider(
		func() server.AuthStateView {
			st := authResolve()
			return server.AuthStateView{
				Authenticated: st.Authenticated,
				Login:         st.Login,
				Method:        st.Method,
			}
		},
		func() error { return authClearLocalAuthState() },
	)
}
