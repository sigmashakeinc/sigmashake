package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

var errFleetDiscontinued = errors.New("no fleet server is configured. To use a fleet server that you run, set SSG_FLEET_API_URL")

const (
	fleetBundleTTLMs          = int64(24 * 60 * 60 * 1000)
	fleetBundleGraceMs        = int64(7 * 24 * 60 * 60 * 1000)
	fleetHTTPTimeout          = 15 * time.Second
	fleetRevokeTimeout        = 8 * time.Second
	fleetHardwareUUIDTimeout  = 5 * time.Second
	fleetRefreshWindowSeconds = int64(30 * 24 * 60 * 60)
)

var fleetHexKeyRe = lazyRe(`^[0-9a-f]{32}$`)
var fleetSlugRe = lazyRe(`^[a-z0-9-]{2,40}$`)

func fleetAgentJwtPath() string      { return config.Path("agent.jwt") }
func fleetAgentVerifiedPath() string { return config.Path("agent.verified") }
func fleetAgentIssuerPath() string   { return config.Path("agent.issuer.json") }
func fleetOrgPubkeyPath() string     { return config.Path("org-pubkey.spki") }
func fleetBundlePath() string        { return config.Path("fleet-bundle.json") }
func fleetBundleMetaPath() string    { return config.Path("fleet-bundle-meta.json") }
func fleetUpdateStatePath() string   { return config.Path("fleet-update-state.json") }
func fleetAdminKeyPath() string      { return config.Path("fleet-admin.key") }
func fleetConfigPath() string        { return config.Path("fleet.json") }

type fleetJwtPayload struct {
	Sub  string `json:"sub"`
	Org  string `json:"org"`
	Team string `json:"team"`
	Iat  int64  `json:"iat"`
	Exp  int64  `json:"exp"`
	Iss  string `json:"iss"`
}

type fleetAgentJwt struct {
	raw     string
	payload fleetJwtPayload
}

func fleetReadAgentJwt() *fleetAgentJwt {
	data, err := os.ReadFile(fleetAgentJwtPath())
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(string(data))
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || parts[1] == "" {
		return nil
	}
	payloadJSON, err := fleetDecodeBase64URL(parts[1])
	if err != nil {
		return nil
	}
	var payload fleetJwtPayload
	if json.Unmarshal(payloadJSON, &payload) != nil {
		return nil
	}
	return &fleetAgentJwt{raw: raw, payload: payload}
}

func fleetDecodeBase64URL(seg string) ([]byte, error) {
	if d, err := base64.RawURLEncoding.DecodeString(seg); err == nil {
		return d, nil
	}
	s := strings.NewReplacer("-", "+", "_", "/").Replace(seg)
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	return base64.StdEncoding.DecodeString(s)
}

func fleetIsJwtExpired(p fleetJwtPayload) bool {
	return time.Now().Unix() > p.Exp
}

type fleetIssuerRecord struct {
	Host   string `json:"host"`
	Scheme string `json:"scheme,omitempty"`
	Sub    string `json:"sub"`
	Org    string `json:"org"`
}

func fleetHostOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host)
}

func fleetRecordIssuer(agentJWT, fleetURL string) (cleanup func(), err error) {
	required := config.FleetIssuerRecordRequired(fleetURL)
	b, ok := config.FleetIssuerRecordJSON(agentJWT, fleetURL)
	if !ok {
		if required {
			return nil, fmt.Errorf("could not build the record of the fleet host that issued agent.jwt")
		}
		return nil, nil
	}
	if werr := fleetWriteFile(fleetAgentIssuerPath(), string(b), 0o600); werr != nil {
		cause := config.ErrWithoutPath(werr)
		if required {
			return nil, fmt.Errorf("could not record the fleet host that issued agent.jwt: %w", cause)
		}
		fmt.Fprintf(os.Stderr, "Warning: could not write %s (%v). The configured fleet URL stays the issuer of this agent.\n",
			filepath.Base(fleetAgentIssuerPath()), cause)
		return func() { _ = os.Remove(fleetAgentIssuerPath()) }, nil
	}
	return nil, nil
}

func fleetIssuerHost(jwt *fleetAgentJwt) string {
	if jwt == nil {
		return ""
	}
	return config.FleetIssuerHost(jwt.raw)
}

func fleetLoopbackHost(host string) bool {
	h := strings.ToLower(host)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func fleetBearerFor(target *url.URL) string {
	if target == nil || target.Host == "" {
		return ""
	}
	switch strings.ToLower(target.Scheme) {
	case "https":
	case "http":
		if !fleetLoopbackHost(target.Hostname()) {
			return ""
		}
	default:
		return ""
	}
	jwt := fleetReadAgentJwt()
	issuer := fleetIssuerHost(jwt)
	if jwt == nil || issuer == "" || !strings.EqualFold(issuer, target.Host) {
		return ""
	}
	return jwt.raw
}

type fleetUpdateSnapshot struct {
	TaskID          string  `json:"task_id"`
	RolloutID       string  `json:"rollout_id"`
	Status          string  `json:"status"`
	TargetVersion   string  `json:"target_version"`
	ObservedVersion string  `json:"observed_version"`
	Message         *string `json:"message"`
	UpdatedAt       int64   `json:"updated_at"`
}

//goperf:ignore GP001 wire key order
type fleetStatusSnapshot struct {
	Enrolled      bool                 `json:"enrolled"`
	AgentID       *string              `json:"agent_id"`
	OrgID         *string              `json:"org_id"`
	TeamID        *string              `json:"team_id"`
	JwtExpiresAt  *string              `json:"jwt_expires_at"`
	JwtExpired    bool                 `json:"jwt_expired"`
	BundleVersion *string              `json:"bundle_version"`
	BundleState   string               `json:"bundle_state"`
	TrustState    string               `json:"trust_state,omitempty"`
	LastUpdate    *fleetUpdateSnapshot `json:"last_update"`
	Manage        *fleetManageSnapshot `json:"manage,omitempty"`
}

type fleetBundleMeta struct {
	Version     string `json:"version"`
	FetchedAt   int64  `json:"fetched_at"`
	ContentHash string `json:"content_hash"`
}

func fleetReadBundleMeta() *fleetBundleMeta {
	data, err := os.ReadFile(fleetBundleMetaPath())
	if err != nil {
		return nil
	}
	var m fleetBundleMeta
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return &m
}

func fleetReadUpdateState() *fleetUpdateSnapshot {
	data, err := os.ReadFile(fleetUpdateStatePath())
	if err != nil {
		return nil
	}
	var u fleetUpdateSnapshot
	if json.Unmarshal(data, &u) != nil {
		return nil
	}
	return &u
}

func fleetDescribeBundleState(meta *fleetBundleMeta) string {
	if meta == nil {
		return "no bundle"
	}
	age := time.Now().UnixMilli() - meta.FetchedAt
	if age < fleetBundleTTLMs {
		return "fresh"
	}
	if age < fleetBundleGraceMs {
		return "stale (grace period)"
	}
	return "expired (local rules only)"
}

func fleetComputeStatus() fleetStatusSnapshot {
	jwt := fleetReadAgentJwt()
	if jwt == nil {
		return fleetStatusSnapshot{
			Enrolled:    false,
			BundleState: "no bundle",
			LastUpdate:  fleetReadUpdateState(),
		}
	}
	meta := fleetReadBundleMeta()
	sub := jwt.payload.Sub
	org := jwt.payload.Org
	expiresAt := time.Unix(jwt.payload.Exp, 0).UTC().Format("2006-01-02T15:04:05.000Z")
	snap := fleetStatusSnapshot{
		Enrolled:     true,
		AgentID:      &sub,
		OrgID:        &org,
		JwtExpiresAt: &expiresAt,
		JwtExpired:   fleetIsJwtExpired(jwt.payload),
		BundleState:  fleetDescribeBundleState(meta),
		TrustState:   fleetTrustState(jwt.raw),
		LastUpdate:   fleetReadUpdateState(),
	}
	if jwt.payload.Team != "" {
		team := jwt.payload.Team
		snap.TeamID = &team
	}
	snap.Manage = fleetManageStatus(org)
	if meta != nil && meta.Version != "" {
		v := meta.Version
		snap.BundleVersion = &v
	}
	return snap
}

func fleetVerifyTrust(agentJwt string) bool {
	return fleetTrustState(agentJwt) == fleetTrustVerified
}

const (
	fleetTrustVerified   = config.FleetTrustVerified
	fleetTrustMissing    = config.FleetTrustMissing
	fleetTrustStale      = config.FleetTrustStale
	fleetTrustUnverified = config.FleetTrustUnverified
)

func fleetTrustState(agentJwt string) string {
	state, _ := config.FleetTrustProofState(agentJwt)
	return state
}

func fleetIsEnrolledVerified() bool {
	jwt := fleetReadAgentJwt()
	if jwt == nil || jwt.payload.Sub == "" || jwt.payload.Org == "" || jwt.payload.Exp == 0 {
		return false
	}
	return fleetVerifyTrust(jwt.raw)
}

func fleetRefreshTrustProof(agentJwt, source, fleetURL string) {
	fleetRefreshTrustProofCtx(context.Background(), agentJwt, source, fleetURL)
}

func fleetRefreshTrustProofCtx(ctx context.Context, agentJwt, source, fleetURL string) {
	if err := config.FetchFleetTrustProofCtx(ctx, fleetURL, agentJwt, source); err != nil && !config.FleetTrustFetchOff {
		fmt.Fprintf(os.Stderr, "Warning: no fleet trust proof (%v). The daemon fetches one on its next heartbeat.\n", err)
	}
}

func fleetWriteFile(path, content string, mode os.FileMode) error {
	if mode&0o077 != 0 {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(content), mode)
	}
	return config.AtomicWriteSecretWith(path, []byte(content), func(tmp string) error {
		if herr := fleetHardenFileFn(tmp); herr != nil {
			fmt.Fprintln(os.Stderr, "Warning: "+config.HardenWarning(path, herr))
		}
		return nil
	})
}

var fleetHardenFileFn = config.HardenFileACL

func fleetCommitAgentJWT(jwt string) error {
	if err := fleetWriteFile(fleetAgentJwtPath(), jwt, 0o600); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	return nil
}

func fleetOSType() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "linux":
		return "linux"
	case "windows":
		return "windows"
	default:
		return "unknown"
	}
}

func fleetHostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	return h
}

var fleetHardwareUUIDRe = lazyRe(`^[0-9A-Za-z-]{8,128}$`)

var fleetIOPlatformUUIDRe = lazyRe(`"IOPlatformUUID"\s*=\s*"([^"]+)"`)

var fleetPlaceholderHardwareUUIDs = map[string]bool{
	"03000200-0400-0500-0006-000700080009": true,
	"00020003-0004-0005-0006-000700080009": true,
	"12345678-1234-5678-90ab-cddeefaabbcc": true,
}

var fleetHardwareUUIDFn = fleetReadHardwareUUID

func fleetHardwareUUID() string {
	return fleetNormalizeHardwareUUID(fleetHardwareUUIDFn())
}

func fleetNormalizeHardwareUUID(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if !fleetHardwareUUIDRe().MatchString(v) || fleetPlaceholderHardwareUUIDs[v] {
		return ""
	}
	digits := strings.ReplaceAll(v, "-", "")
	if strings.Trim(digits, "0") == "" || strings.Trim(digits, "f") == "" {
		return ""
	}
	return v
}

func fleetReadHardwareUUID() string {
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile("/sys/class/dmi/id/product_uuid")
		if err != nil {
			return ""
		}
		return string(b)
	case "darwin":
		out := fleetRunHardwareCmd("ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
		if m := fleetIOPlatformUUIDRe().FindStringSubmatch(out); m != nil {
			return m[1]
		}
	case "windows":
		return fleetRunHardwareCmd("powershell", "-NoProfile", "-NonInteractive", "-Command",
			"(Get-CimInstance Win32_ComputerSystemProduct).UUID")
	}
	return ""
}

func fleetRunHardwareCmd(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), fleetHardwareUUIDTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func fleetMachineFingerprint() string {
	return config.FleetEnrollFingerprint()
}

func fleetAddHardwareUUID(payload map[string]string) {
	if config.FleetFingerprintSalted() {
		return
	}
	if hw := fleetHardwareUUID(); hw != "" {
		payload["hardware_uuid"] = hw
	}
}

func fleetHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

func fleetErrorBody(body io.Reader, fallback string) string {
	raw, _ := io.ReadAll(io.LimitReader(body, 1<<16))
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error != "" {
		return e.Error
	}
	if fallback == "" {
		return "unknown"
	}
	return fallback
}

func newFleetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "fleet",
		Short: "Fleet MDM control plane client",
		Long: "Fleet control plane client.\n\n" +
			"  ssg fleet enroll --org=<slug>    Enroll with a device code — no key needed\n" +
			"  ssg fleet enroll <url> <key>     Enroll with an enrollment-profile key\n" +
			"  ssg fleet enroll --code=<code>   Exchange a single-use admin code\n" +
			"  ssg fleet status                 Show enrollment + policy bundle status\n" +
			"  ssg fleet unenroll               Revoke and remove fleet credentials\n" +
			"  ssg fleet allowlist <sub>        Manage org IP / CIDR allowlist\n" +
			"  ssg fleet rules <sub>            Publish this host's rules to a fleet group\n\n" +
			"Fleet needs a fleet server that you run. Set SSG_FLEET_API_URL to its address.",
	}
	cmd.AddCommand(
		newFleetEnrollCmd(),
		newFleetStatusCmd(),
		newFleetUnenrollCmd(),
		newFleetAllowlistCmd(),
		newFleetRulesCmd(),
	)
	return cmd
}

func newFleetEnrollCmd() *cobra.Command {
	var (
		code       string
		org        string
		label      string
		profileKey string
		ephemeral  bool
	)
	cmd := &cobra.Command{
		Use:   "enroll [<fleet-url> <enrollment-key>]",
		Short: "Enroll this machine into a fleet organization",
		Long: "Enroll this machine into a fleet org. Three modes:\n" +
			"  ssg fleet enroll --org=<slug>                  device code — no key needed\n" +
			"  ssg fleet enroll <fleet-url> <enrollment-key>  enrollment profile\n" +
			"  ssg fleet enroll --code=<32-char-hex>          single-use admin code (legacy)\n" +
			"\nIf SSG_FLEET_CODE is set and no other mode is given, the command uses it as the code." +
			"\nThe device code and single-use code modes need SSG_FLEET_API_URL to name a fleet server that you run.",
		Args: cobra.RangeArgs(0, 2),
		RunE: func(c *cobra.Command, args []string) error {
			fleetURL := ""
			argvKey := ""
			if len(args) >= 1 {
				fleetURL = strings.TrimSpace(args[0])
			}
			if len(args) >= 2 {
				argvKey = strings.TrimSpace(args[1])
			}
			enrollKey := fleetResolveProfileKey(argvKey, profileKey, fleetURL != "", c.InOrStdin(), c.ErrOrStderr())
			orgSlug := strings.ToLower(strings.TrimSpace(org))
			legacyCode := fleetResolveCode(code, orgSlug, fleetURL != "" || enrollKey != "")
			var labelPtr *string
			if cmdFlagChanged(label) {
				l := label
				labelPtr = &l
			}

			switch {
			case fleetURL != "" && enrollKey != "":
				return fleetEnrollWithProfile(fleetURL, enrollKey, labelPtr, ephemeral)
			case legacyCode != "":
				return fleetEnrollWithCode(legacyCode, labelPtr)
			case fleetURL != "" || enrollKey != "":
				fmt.Fprintln(os.Stderr, "Error: profile enrollment needs both <fleet-url> and <enrollment-key>.")
				fmt.Fprintln(os.Stderr, "  ssg fleet enroll --org=<slug>                  # device code — no key needed")
				fmt.Fprintln(os.Stderr, "  ssg fleet enroll <fleet-url> <enrollment-key>  # enrollment profile")
				fmt.Fprintln(os.Stderr, "  ssg fleet enroll --code=<32-char-hex>          # single-use code")
				return errFleetExit
			default:
				return fleetEnrollDevice(labelPtr, orgSlug)
			}
		},
	}
	f := cmd.Flags()
	f.StringVar(&code, "code", "", "single-use admin enrollment code (32 hex chars)")
	f.StringVar(&org, "org", "", "organization slug — required for keyless SSO enroll")
	f.StringVar(&label, "label", "", "override agent label (default: hostname)")
	f.StringVar(&profileKey, "profile-key", "", "enrollment-profile key; use - to read it from stdin (a key in argv is visible to other users)")
	f.BoolVar(&ephemeral, "ephemeral", false, "CI/headless mode — enroll without a persistent daemon")
	return cmd
}

const fleetCodeEnv = "SSG_FLEET_CODE"

const fleetProfileKeyEnv = "SSG_FLEET_PROFILE_KEY"

const fleetProfileKeyStdinMax = 4096

const fleetArgvKeyWarning = "Warning: an enrollment key in the command line is visible to other users in the process list. " +
	"Use SSG_FLEET_PROFILE_KEY or --profile-key - (stdin) instead."

func fleetResolveProfileKey(argvKey, flagKey string, haveURL bool, stdin io.Reader, warnOut io.Writer) string {
	if k := strings.TrimSpace(argvKey); k != "" {
		fmt.Fprintln(warnOut, fleetArgvKeyWarning)
		return k
	}
	if f := strings.TrimSpace(flagKey); f != "" {
		if f != "-" {
			fmt.Fprintln(warnOut, fleetArgvKeyWarning)
			return f
		}
		return fleetReadKeyLine(stdin)
	}
	if !haveURL {
		return ""
	}
	k := strings.TrimSpace(os.Getenv(fleetProfileKeyEnv))
	if k != "" {
		_ = os.Unsetenv(fleetProfileKeyEnv)
	}
	return k
}

func fleetReadKeyLine(r io.Reader) string {
	if r == nil {
		return ""
	}
	buf, _ := io.ReadAll(io.LimitReader(r, fleetProfileKeyStdinMax))
	line := string(buf)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(line)
}

func fleetResolveCode(flagCode, orgSlug string, havePositional bool) string {
	if c := strings.TrimSpace(flagCode); c != "" {
		return strings.ToLower(c)
	}
	if orgSlug != "" || havePositional {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(os.Getenv(fleetCodeEnv)))
}

func cmdFlagChanged(v string) bool { return strings.TrimSpace(v) != "" }

var errFleetExit = fmt.Errorf("fleet: command failed")

func fleetProfileKeep(current *fleetAgentJwt, failure string) error {
	if current != nil {
		fmt.Printf("Already enrolled in org %s (agent %s)\n", current.payload.Org, current.payload.Sub)
		fmt.Fprintf(os.Stderr, "Note: the fleet server did not renew this enrollment (%s). The enrollment stays as it is.\n", failure)
		fmt.Println("Run `ssg fleet unenroll` first if you want to enroll in another org.")
		return nil
	}
	fmt.Fprintf(os.Stderr, "Error: %s\n", failure)
	return errFleetExit
}

func fleetEnrollWithProfile(fleetURL, token string, label *string, isEphemeral bool) error {
	u, err := fleetCheckEnrollInput(fleetURL, token)
	if err != nil {
		return err
	}

	current := fleetCurrentEnrollment()

	fingerprint := fleetMachineFingerprint()
	hostname := fleetHostname()
	resolvedLabel := fleetLabelOrHostname(label, hostname)

	origin := u.Scheme + "://" + u.Host
	fmt.Printf("Enrolling agent with %s...\n", u.Hostname())

	profilePayload := map[string]string{
		"token":       token,
		"fingerprint": fingerprint,
		"label":       resolvedLabel,
		"ssg_version": Version,
		"hostname":    hostname,
		"os_type":     fleetOSType(),
	}
	fleetAddHardwareUUID(profilePayload)
	fleetAddDevicePubkey(profilePayload)
	body, _ := json.Marshal(profilePayload)
	req, err := http.NewRequest(http.MethodPost, origin+"/api/v1/agents/enroll-profile", bytes.NewReader(body))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not reach fleet server — %v\n", err)
		return errFleetExit
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer := fleetBearerFor(u); bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := fleetHTTPClient(fleetHTTPTimeout).Do(req)
	if err != nil {
		return fleetProfileKeep(current, fmt.Sprintf("could not reach fleet server — %v", err))
	}
	defer resp.Body.Close()

	data, failure := fleetReadProfileResponse(resp)
	if failure != "" {
		return fleetProfileKeep(current, failure)
	}

	ephemeral := isEphemeral || data.IsEphemeral
	staleRecord, err := fleetStageProfileEnrollment(data, origin, ephemeral)
	if err != nil {
		return err
	}
	if err := fleetCommitAgentJWT(data.AgentJWT); err != nil {
		return err
	}
	if staleRecord != nil {
		staleRecord()
	}
	fleetClearAutoEnrollOptOut()
	fleetRefreshTrustProof(data.AgentJWT, "enrollment", origin)

	fleetPrintProfileEnrolled(data, ephemeral)
	return nil
}

func fleetCheckEnrollInput(fleetURL, token string) (*url.URL, error) {
	u, err := url.Parse(fleetURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		fmt.Fprintln(os.Stderr, "Error: invalid fleet URL (expected the https URL of your fleet server)")
		return nil, errFleetExit
	}

	if !fleetHexKeyRe().MatchString(strings.ToLower(token)) {
		fmt.Fprintln(os.Stderr, "Error: invalid enrollment key format (expected 32 hex characters)")
		return nil, errFleetExit
	}
	return u, nil
}

type fleetProfileEnrollResponse struct {
	AgentID      string                    `json:"agent_id"`
	OrgID        string                    `json:"org_id"`
	AgentJWT     string                    `json:"agent_jwt"`
	OrgPublicKey string                    `json:"org_public_key"`
	IsEphemeral  bool                      `json:"is_ephemeral"`
	InlineBundle string                    `json:"inline_bundle"`
	Publisher    *fleetPublisherAssignment `json:"publisher"`
}

func fleetReadProfileResponse(resp *http.Response) (data fleetProfileEnrollResponse, failure string) {
	if resp.StatusCode/100 != 2 {
		return data, fmt.Sprintf("enrollment failed — %s", fleetErrorBody(resp.Body, resp.Status))
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil {
		return data, "enrollment failed — malformed server response"
	}
	return data, ""
}

func fleetStageProfileEnrollment(data fleetProfileEnrollResponse, origin string, ephemeral bool) (func(), error) {
	if err := config.RecordFleetFingerprintSalt(); err != nil {
		return nil, fmt.Errorf("fleet enroll: %w", err)
	}
	if !ephemeral {
		if err := fleetWriteFile(fleetOrgPubkeyPath(), data.OrgPublicKey, 0o644); err != nil {
			return nil, fmt.Errorf("fleet enroll: %w", err)
		}
	}
	staleRecord, err := fleetRecordIssuer(data.AgentJWT, origin)
	if err != nil {
		return nil, fmt.Errorf("fleet enroll: %w", err)
	}
	if ephemeral && data.InlineBundle != "" {
		if err := fleetWriteInlineBundle(data.InlineBundle); err != nil {
			return nil, err
		}
	}
	return staleRecord, nil
}

func fleetWriteInlineBundle(inline string) error {
	if err := fleetWriteFile(fleetBundlePath(), inline, 0o644); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	meta, _ := json.Marshal(map[string]any{
		"version":      "ephemeral",
		"fetched_at":   time.Now().UnixMilli(),
		"content_hash": "inline",
	})
	if err := fleetWriteFile(fleetBundleMetaPath(), string(meta), 0o644); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	return nil
}

func fleetPrintProfileEnrolled(data fleetProfileEnrollResponse, ephemeral bool) {
	if ephemeral {
		fmt.Println("✓ Enrolled (ephemeral mode — rules active, no persistent daemon)")
		fmt.Printf("  Agent ID : %s\n", data.AgentID)
		fmt.Printf("  Org ID   : %s\n", data.OrgID)
		fmt.Println("  TTL      : ~2 hours")
		return
	}

	fleetStorePublisherAndSay(data.Publisher)

	fmt.Println("✓ Enrolled successfully")
	fmt.Printf("  Agent ID : %s\n", data.AgentID)
	fmt.Printf("  Org ID   : %s\n", data.OrgID)
	fmt.Printf("  JWT path : %s\n", fleetAgentJwtPath())
	fmt.Println()
	fmt.Println("Fleet governance is active. Run `ssg serve` to start with fleet policies.")
}

type fleetExitError struct {
	code int
	msg  string
}

func (e *fleetExitError) Error() string { return e.msg }

func (e *fleetExitError) SSGExitCode() int { return e.code }

func fleetCurrentEnrollment() *fleetAgentJwt {
	existing := fleetReadAgentJwt()
	if existing == nil || fleetIsJwtExpired(existing.payload) {
		return nil
	}
	return existing
}

type fleetCodeEnrollData struct {
	AgentID      string                    `json:"agent_id"`
	OrgID        string                    `json:"org_id"`
	AgentJWT     string                    `json:"agent_jwt"`
	OrgPublicKey string                    `json:"org_public_key"`
	Publisher    *fleetPublisherAssignment `json:"publisher"`
}

func fleetPostCodeEnroll(code string, label *string) (fleetCodeEnrollData, string) {
	var data fleetCodeEnrollData
	payload := map[string]string{
		"code":        code,
		"fingerprint": fleetMachineFingerprint(),
		"ssg_version": Version,
	}
	if label != nil {
		payload["label"] = *label
	}
	fleetAddHardwareUUID(payload)
	fleetAddDevicePubkey(payload)
	if authFleetAPIURL() == "" {
		return data, errFleetDiscontinued.Error()
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, authFleetAPIURL()+"/api/v1/agents/enroll", bytes.NewReader(body))
	if err != nil {
		return data, fmt.Sprintf("could not reach fleet server — %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := fleetHTTPClient(fleetHTTPTimeout).Do(req)
	if err != nil {
		return data, fmt.Sprintf("could not reach fleet server — %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return data, fmt.Sprintf("enrollment failed — %s", fleetErrorBody(resp.Body, resp.Status))
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil {
		return data, "enrollment failed — malformed server response"
	}
	return data, ""
}

func fleetCodeEnrollFailed(existing *fleetAgentJwt, failure string) error {
	if existing != nil {
		fmt.Printf("Already enrolled in org %s (agent %s)\n", existing.payload.Org, existing.payload.Sub)
		fmt.Fprintf(os.Stderr, "Note: the server did not accept this code (%s). The enrollment stays as it is.\n", failure)
		return nil
	}
	fmt.Fprintf(os.Stderr, "Error: %s\n", failure)
	return errFleetExit
}

func fleetStoreEnrollment(data fleetCodeEnrollData) error {
	if err := config.RecordFleetFingerprintSalt(); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	if err := fleetWriteFile(fleetOrgPubkeyPath(), data.OrgPublicKey, 0o644); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	staleRecord, err := fleetRecordIssuer(data.AgentJWT, authFleetAPIURL())
	if err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	if err := fleetCommitAgentJWT(data.AgentJWT); err != nil {
		return err
	}
	if staleRecord != nil {
		staleRecord()
	}
	fleetClearAutoEnrollOptOut()
	fleetRefreshTrustProof(data.AgentJWT, "enrollment", authFleetAPIURL())
	return nil
}

func fleetEnrollWithCode(code string, label *string) error {
	if !fleetHexKeyRe().MatchString(strings.ToLower(code)) {
		fmt.Fprintln(os.Stderr, "Error: invalid enrollment code format (expected 32 hex characters)")
		return errFleetExit
	}

	existing := fleetCurrentEnrollment()
	fmt.Println("Enrolling agent to fleet...")
	data, failure := fleetPostCodeEnroll(code, label)
	if failure != "" {
		return fleetCodeEnrollFailed(existing, failure)
	}
	if err := fleetStoreEnrollment(data); err != nil {
		return err
	}
	fleetStorePublisherAndSay(data.Publisher)

	fmt.Println("✓ Enrolled successfully")
	fmt.Printf("  Agent ID : %s\n", data.AgentID)
	fmt.Printf("  Org ID   : %s\n", data.OrgID)
	fmt.Printf("  JWT path : %s\n", fleetAgentJwtPath())
	fmt.Println()
	fmt.Println("The daemon sends a heartbeat every 5 minutes while it runs and keeps your agent token fresh.")

	devkitPendingTrigger()
	return nil
}

type fleetEnrollmentResult struct {
	AgentID        string                    `json:"agent_id"`
	OrgID          string                    `json:"org_id"`
	AgentJWT       string                    `json:"agent_jwt"`
	OrgPublicKey   string                    `json:"org_public_key"`
	DefaultGroupID string                    `json:"default_group_id"`
	Publisher      *fleetPublisherAssignment `json:"publisher"`
}

type fleetPublisherAssignment struct {
	GroupID   string `json:"group_id"`
	RulesetID string `json:"ruleset_id"`
	Source    string `json:"source"`
}

func fleetRequireValidSlug(slug string) (string, error) {
	if slug == "" {
		fmt.Fprintln(os.Stderr, "Error: organization slug required — pass --org=<your-org-slug>.")
		fmt.Fprintln(os.Stderr, "  Example: ssg fleet enroll --org=acme-corp")
		return "", errFleetExit
	}
	if !fleetSlugRe().MatchString(slug) {
		fmt.Fprintln(os.Stderr, "Error: invalid organization slug (2-40 chars: lowercase letters, digits, hyphens).")
		return "", errFleetExit
	}
	return slug, nil
}

func fleetReadReusableToken() string {
	st := authResolve()
	if st.Authenticated &&
		st.Method == "sso" &&
		st.SSOProvider == "fleet-device" &&
		st.Token != "" &&
		(st.SSOExpiresAt == 0 || st.SSOExpiresAt > time.Now().UnixMilli()) {
		return st.Token
	}
	return ""
}

func fleetRunDeviceFlow(orgSlug string) (string, error) {
	codeResp, err := authRequestFleetDeviceCode("", orgSlug)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not start enrollment — %v\n", err)
		return "", errFleetExit
	}

	expiresMin := (codeResp.ExpiresIn + 30) / 60
	fmt.Println()
	fmt.Println("Enroll this machine — no enrollment key needed, just authorize it.")
	fmt.Println()
	fmt.Println("  1. Open this URL in your browser:")
	fmt.Printf("       %s\n", codeResp.VerificationURI)
	fmt.Println("  2. Authorize with your organization SSO — your org is pre-filled.")
	fmt.Println()
	fmt.Printf("  Device code:  %s\n", codeResp.UserCode)
	fmt.Println()
	fmt.Printf("Waiting for you to authorize (expires in %d min)...\n", expiresMin)

	interval := codeResp.Interval
	if interval <= 0 {
		interval = 5
	}
	intervalMs := interval * 1000
	deadline := time.Now().Add(time.Duration(codeResp.ExpiresIn) * time.Second)

	for time.Now().Before(deadline) {
		authPollSleep(time.Duration(intervalMs) * time.Millisecond)
		status := authPollFleetToken(codeResp.DeviceCode, "")
		if !status.done && status.reason == "slow_down" {
			fmt.Print("  (slowing poll rate)\n")
			intervalMs = min(intervalMs+5000, 30000)
		}
		if status.done {
			if !status.success {
				fmt.Fprintf(os.Stderr, "\nError: enrollment authorization failed — %s\n", status.reason)
				return "", errFleetExit
			}
			authPersistFleetToken(status.token, status.userID)
			who := ""
			if status.userID != "" {
				who = " as " + status.userID
			}
			fmt.Printf("✓ Authorized%s.\n", who)
			return status.token, nil
		}
	}

	fmt.Fprintln(os.Stderr, "\nError: enrollment timed out — device code expired. Run `ssg fleet enroll` again.")
	return "", errFleetExit
}

func fleetExchangeSessionForAgent(sessionToken, label string) (*fleetEnrollmentResult, bool, error) {
	return fleetExchangeSessionAt(sessionToken, authFleetAPIURL(), label)
}

func fleetExchangeSessionAt(sessionToken, base, label string) (*fleetEnrollmentResult, bool, error) {
	base = strings.TrimRight(base, "/")
	if base == "" {
		fmt.Fprintf(os.Stderr, "Error: %v\n", errFleetDiscontinued)
		return nil, false, errFleetExit
	}
	if u, perr := url.Parse(base); perr == nil && !fleetAutoEnrollEndpointOK(base) && u != nil {
		fmt.Fprintln(os.Stderr, "Error: the fleet URL must use https (http is allowed only for localhost).")
		return nil, false, errFleetExit
	}
	grantBody := bytes.NewReader([]byte("{}"))
	grantReq, err := http.NewRequest(http.MethodPost, base+"/api/v1/auth/enrollment-grant", grantBody)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not reach fleet server — %v\n", err)
		return nil, false, errFleetExit
	}
	grantReq.Header.Set("Content-Type", "application/json")
	grantReq.Header.Set("Authorization", "Bearer "+sessionToken)
	grantRes, err := fleetNoRedirectClient(fleetHTTPTimeout).Do(grantReq)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not reach fleet server — %v\n", err)
		return nil, false, errFleetExit
	}
	defer grantRes.Body.Close()

	if grantRes.StatusCode == 401 {
		return nil, true, nil
	}
	if grantRes.StatusCode/100 != 2 {
		fmt.Fprintf(os.Stderr, "Error: enrollment grant failed — %s\n", fleetErrorBody(grantRes.Body, grantRes.Status))
		return nil, false, errFleetExit
	}
	var grant struct {
		EnrollmentBearer string `json:"enrollment_bearer"`
	}
	if json.NewDecoder(grantRes.Body).Decode(&grant) != nil {
		fmt.Fprintln(os.Stderr, "Error: enrollment grant failed — malformed server response")
		return nil, false, errFleetExit
	}

	result, _, failure := fleetSelfEnrollCall(context.Background(), base, grant.EnrollmentBearer, label)
	if failure != "" {
		fmt.Fprintf(os.Stderr, "Error: %s\n", failure)
		return nil, false, errFleetExit
	}
	return result, false, nil
}

func fleetSelfEnrollCall(ctx context.Context, base, bearer, label string) (*fleetEnrollmentResult, int, string) {
	selfPayload := map[string]string{
		"fingerprint": fleetMachineFingerprint(),
		"label":       label,
		"ssg_version": Version,
	}
	fleetAddHardwareUUID(selfPayload)
	fleetAddDevicePubkey(selfPayload)
	enrollBody, _ := json.Marshal(selfPayload)
	enrollReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/agents/self-enroll", bytes.NewReader(enrollBody))
	if err != nil {
		return nil, 0, fmt.Sprintf("could not reach fleet server — %v", err)
	}
	enrollReq.Header.Set("Content-Type", "application/json")
	enrollReq.Header.Set("Authorization", "Bearer "+bearer)
	enrollRes, err := fleetNoRedirectClient(fleetHTTPTimeout).Do(enrollReq)
	if err != nil {
		return nil, 0, fmt.Sprintf("could not reach fleet server — %v", err)
	}
	defer enrollRes.Body.Close()

	if enrollRes.StatusCode/100 != 2 {
		return nil, enrollRes.StatusCode, fmt.Sprintf("enrollment failed — %s", fleetErrorBody(enrollRes.Body, enrollRes.Status))
	}
	var result fleetEnrollmentResult
	if json.NewDecoder(enrollRes.Body).Decode(&result) != nil {
		return nil, enrollRes.StatusCode, "enrollment failed — malformed server response"
	}
	return &result, enrollRes.StatusCode, ""
}

func fleetStoreSelfEnrollment(ctx context.Context, result *fleetEnrollmentResult, base string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	if err := config.RecordFleetFingerprintSalt(); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	if err := fleetWriteFile(fleetOrgPubkeyPath(), result.OrgPublicKey, 0o644); err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	staleRecord, err := fleetRecordIssuer(result.AgentJWT, base)
	if err != nil {
		return fmt.Errorf("fleet enroll: %w", err)
	}
	if err := fleetCommitAgentJWT(result.AgentJWT); err != nil {
		return err
	}
	if staleRecord != nil {
		staleRecord()
	}
	fleetClearAutoEnrollOptOut()
	fleetRefreshTrustProofCtx(ctx, result.AgentJWT, "enrollment", base)
	return nil
}

func fleetEnrollDevice(label *string, orgSlug string) error {
	current := fleetCurrentEnrollment()
	if current != nil && orgSlug == "" && fleetReadReusableToken() == "" {
		return fleetDeviceKeep(current, "")
	}
	err := fleetEnrollDeviceRun(label, orgSlug)
	if err == errFleetExit && current != nil {
		return fleetDeviceKeep(current, "the fleet server did not renew this enrollment")
	}
	return err
}

func fleetDeviceKeep(current *fleetAgentJwt, note string) error {
	fmt.Printf("Already enrolled in org %s (agent %s)\n", current.payload.Org, current.payload.Sub)
	if note != "" {
		fmt.Fprintf(os.Stderr, "Note: %s. The enrollment stays as it is.\n", note)
	}
	fmt.Println("Run `ssg fleet unenroll` first if you want to enroll in another org.")
	return nil
}

func fleetEnrollDeviceRun(label *string, orgSlug string) error {
	if fleetSessionOrigin() == "" {
		fmt.Fprintf(os.Stderr, "Error: %v\n", errFleetDiscontinued)
		return errFleetExit
	}
	hostname := fleetHostname()
	resolvedLabel := fleetLabelOrHostname(label, hostname)

	sessionToken := fleetReadReusableToken()
	reused := sessionToken != ""
	if sessionToken == "" {
		tok, err := fleetFreshSignIn(orgSlug)
		if err != nil {
			return err
		}
		sessionToken = tok
	}

	result, err := fleetExchangeWithFallback(sessionToken, reused, orgSlug, resolvedLabel)
	if err != nil {
		return err
	}

	if err := fleetStoreSelfEnrollment(context.Background(), result, fleetSessionOrigin()); err != nil {
		return err
	}
	fleetStorePublisherAndSay(result.Publisher)

	fmt.Println()
	fmt.Println("✓ Enrolled successfully")
	fmt.Printf("  Agent ID : %s\n", result.AgentID)
	fmt.Printf("  Org ID   : %s\n", result.OrgID)
	fmt.Printf("  JWT path : %s\n", fleetAgentJwtPath())
	fmt.Println()
	fmt.Println("The daemon sends a heartbeat every 5 minutes while it runs and keeps your agent token fresh.")
	return nil
}

func fleetLabelOrHostname(label *string, hostname string) string {
	if label != nil {
		return *label
	}
	return hostname
}

func fleetFreshSignIn(orgSlug string) (string, error) {
	slug, err := fleetRequireValidSlug(orgSlug)
	if err != nil {
		return "", err
	}
	return fleetRunDeviceFlow(slug)
}

func fleetExchangeWithFallback(sessionToken string, reused bool, orgSlug, resolvedLabel string) (*fleetEnrollmentResult, error) {
	result, unauthorized, err := fleetExchangeSessionAt(sessionToken, fleetSessionOrigin(), resolvedLabel)
	if err != nil {
		return nil, err
	}

	if unauthorized && reused {
		fmt.Println("Saved fleet authorization has expired — starting a new device authorization.")
		tok, ferr := fleetFreshSignIn(orgSlug)
		if ferr != nil {
			return nil, ferr
		}
		result, unauthorized, err = fleetExchangeSessionAt(tok, fleetSessionOrigin(), resolvedLabel)
		if err != nil {
			return nil, err
		}
	}
	if unauthorized {
		fmt.Fprintln(os.Stderr, "Error: enrollment failed — the fleet server rejected the authorization.")
		return nil, errFleetExit
	}
	return result, nil
}

func newFleetStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show current fleet enrollment and policy bundle status",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return fleetRunStatus(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func fleetRunStatus(jsonOut bool) error {
	status := fleetComputeStatus()

	if !status.Enrolled {
		if jsonOut {
			b, _ := json.Marshal(map[string]any{"enrolled": false})
			fmt.Println(string(b))
		} else {
			fmt.Println("Not enrolled in any fleet organization.")
			fmt.Println("Run: ssg fleet enroll  (device code — no key needed)")
		}
		return nil
	}

	if jsonOut {
		b, _ := json.Marshal(status)
		fmt.Println(string(b))
		return nil
	}

	fleetPrintStatusText(status)
	return nil
}

func fleetPrintStatusText(status fleetStatusSnapshot) {
	fmt.Println("Fleet Status")
	fmt.Println("  Enrolled : ✓")
	fmt.Printf("  Agent ID : %s\n", fleetDeref(status.AgentID))
	fmt.Printf("  Org ID   : %s\n", fleetDeref(status.OrgID))
	if status.TeamID != nil {
		fmt.Printf("  Team ID  : %s\n", *status.TeamID)
	}
	if status.JwtExpired {
		fmt.Println(fleetExpiredJWTStatusLine(fleetReadAgentJwt(), time.Now()))
	} else {
		fmt.Printf("  JWT      : valid until %s\n", fleetDeref(status.JwtExpiresAt))
	}
	bundleLine := status.BundleState
	if status.BundleVersion != nil && *status.BundleVersion != "" {
		bundleLine += fmt.Sprintf(" (v%s)", *status.BundleVersion)
	}
	fmt.Printf("  Bundle   : %s\n", bundleLine)
	fmt.Println(fleetTrustStatusLine(status.TrustState))
	for _, line := range fleetManageLines(status.Manage) {
		fmt.Println(line)
	}
	if status.LastUpdate != nil {
		fleetPrintUpdateLine(status.LastUpdate)
	}
}

func fleetPrintUpdateLine(u *fleetUpdateSnapshot) {
	when := time.UnixMilli(u.UpdatedAt).UTC().Format("2006-01-02 15:04:05")
	detail := ""
	if u.Message != nil && *u.Message != "" {
		detail = " — " + *u.Message
	}
	fmt.Printf("  Update   : %s → v%s%s  [%s UTC]\n", u.Status, u.TargetVersion, detail, when)
}

func fleetTrustStatusLine(state string) string {
	switch state {
	case fleetTrustVerified:
		return "  Trust    : ✓ verified"
	case fleetTrustStale:
		return "  Trust    : ⚠ proof is older than 7 days (the daemon renews it on heartbeat)"
	case fleetTrustUnverified:
		return "  Trust    : ⚠ proof does not verify for this token or machine (run `ssg fleet enroll` again)"
	default:
		return "  Trust    : ⚠ no server proof yet (the daemon fetches it on heartbeat)"
	}
}

func fleetExpiredJWTStatusLine(jwt *fleetAgentJwt, now time.Time) string {
	if jwt != nil && now.Unix()-jwt.payload.Exp > fleetRefreshWindowSeconds {
		return "  JWT      : ⚠ expired more than 30 days ago (the fleet server refuses to refresh it). " +
			"Run: ssg fleet unenroll --local-only && ssg fleet enroll"
	}
	return "  JWT      : ⚠ expired (daemon will refresh on heartbeat)"
}

func fleetDeref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func newFleetUnenrollCmd() *cobra.Command {
	var localOnly bool
	cmd := &cobra.Command{
		Use:   "unenroll",
		Short: "Remove fleet credentials and revoke this agent",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return fleetRunUnenroll(localOnly)
		},
	}
	cmd.Flags().BoolVar(&localOnly, "local-only", false, "skip server-side revocation")
	return cmd
}

func fleetRevokeAgent(jwt *fleetAgentJwt) {
	base := fleetAgentBase()
	if base == "" {
		fmt.Println("⚠ No fleet server is configured — cleaning up local credentials only")
		return
	}
	if !fleetAutoEnrollEndpointOK(base) {
		fmt.Println("⚠ The fleet URL must use https — cleaning up local credentials only")
		return
	}
	u := base + "/api/v1/agents/unenroll"
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader([]byte("{}")))
	if err != nil {
		fmt.Println("⚠ Could not reach fleet server — cleaning up local credentials only")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+jwt.raw)
	resp, err := fleetNoRedirectClient(fleetRevokeTimeout).Do(req)
	if err != nil {
		fmt.Println("⚠ Could not reach fleet server — cleaning up local credentials only")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		fmt.Println("✓ Agent revoked at fleet server")
		return
	}
	fmt.Printf("⚠ Server revocation returned %d — cleaning up locally anyway\n", resp.StatusCode)
	fmt.Fprintf(os.Stderr, "Warning: the fleet server still lists agent %s as active. "+
		"Ask an org admin to revoke it in the Fleet dashboard.\n", jwt.payload.Sub)
}

func fleetRunUnenroll(localOnly bool) error {
	jwt := fleetReadAgentJwt()
	if jwt == nil {
		fmt.Println("Not currently enrolled.")
		return nil
	}

	if !localOnly {
		fleetRevokeAgent(jwt)
	}

	for _, p := range []string{
		fleetAgentJwtPath(),
		fleetAgentVerifiedPath(),
		fleetAgentIssuerPath(),
		fleetOrgPubkeyPath(),
		fleetBundlePath(),
		fleetBundleMetaPath(),
		fleetUpdateStatePath(),
	} {
		_ = os.Remove(p)
	}
	config.RemoveFleetFingerprintSalt()

	fleetAutoEnrollOnUnenroll()
	fmt.Println("✓ Unenrolled. Local fleet credentials removed.")
	return nil
}

type fleetAllowlistRule struct {
	ID          string  `json:"id"`
	CIDR        string  `json:"cidr"`
	Family      string  `json:"family"`
	Description *string `json:"description"`
	CreatedBy   string  `json:"created_by"`
	CreatedAt   int64   `json:"created_at"`
}

func fleetReadAdminKey() (string, error) {
	if envKey := os.Getenv("SSG_FLEET_ADMIN_KEY"); envKey != "" {
		return envKey, nil
	}
	if data, err := os.ReadFile(fleetAdminKeyPath()); err == nil {
		return strings.TrimSpace(string(data)), nil
	}
	fmt.Fprintln(os.Stderr, "Error: fleet admin key not found.")
	fmt.Fprintln(os.Stderr, "  Create a service account with org_admin role in the Fleet dashboard, then:")
	fmt.Fprintf(os.Stderr, "  echo \"ssg_sa_<your-key>\" > %s\n", fleetAdminKeyPath())
	fmt.Fprintf(os.Stderr, "  chmod 600 %s\n", fleetAdminKeyPath())
	fmt.Fprintln(os.Stderr, "  Or set SSG_FLEET_ADMIN_KEY=<key> in your environment.")
	return "", errFleetExit
}

func fleetResolveOrgID(orgFlag string) (string, error) {
	if id := strings.TrimSpace(orgFlag); id != "" {
		return id, nil
	}
	if data, err := os.ReadFile(fleetConfigPath()); err == nil {
		var cfg struct {
			OrgID string `json:"org_id"`
		}
		if json.Unmarshal(data, &cfg) == nil && cfg.OrgID != "" {
			return cfg.OrgID, nil
		}
	}
	if jwt := fleetReadAgentJwt(); jwt != nil && jwt.payload.Org != "" {
		return jwt.payload.Org, nil
	}
	fmt.Fprintln(os.Stderr, "Error: --org=<org_id> is required (or enroll first so the org is auto-detected).")
	return "", errFleetExit
}

func fleetAdminFetch(method, path string, body []byte) (*http.Response, error) {
	key, err := fleetReadAdminKey()
	if err != nil {
		return nil, err
	}
	if authFleetAPIURL() == "" {
		fmt.Fprintf(os.Stderr, "Error: %v\n", errFleetDiscontinued)
		return nil, errFleetExit
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, rerr := http.NewRequest(method, authFleetAPIURL()+path, reader)
	if rerr != nil {
		fmt.Fprintf(os.Stderr, "Error: could not reach fleet server — %v\n", rerr)
		return nil, errFleetExit
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, derr := fleetHTTPClient(fleetHTTPTimeout).Do(req)
	if derr != nil {
		fmt.Fprintf(os.Stderr, "Error: could not reach fleet server — %v\n", derr)
		return nil, errFleetExit
	}
	return resp, nil
}

func newFleetAllowlistCmd() *cobra.Command {
	var (
		org     string
		label   string
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "allowlist",
		Short: "Manage org IP / CIDR allowlist (admin key required)",
		Long: "Manage org IP / CIDR allowlist via a service account key.\n\n" +
			"Requires a service account key with org_admin role:\n" +
			"  echo \"ssg_sa_<key>\" > ~/.sigmashake/fleet-admin.key && chmod 600 ~/.sigmashake/fleet-admin.key\n" +
			"  Or set SSG_FLEET_ADMIN_KEY=<key>\n\n" +
			"Examples:\n" +
			"  ssg fleet allowlist list --org=<org-id>\n" +
			"  ssg fleet allowlist add 203.0.113.0/24 --org=<org-id> --label=\"NYC office\"\n" +
			"  ssg fleet allowlist add 2001:db8::/32 --org=<org-id> --label=\"IPv6 range\"\n" +
			"  ssg fleet allowlist remove 01J... --org=<org-id>\n" +
			"  ssg fleet allowlist enable --org=<org-id>\n" +
			"  ssg fleet allowlist disable --org=<org-id>",
	}
	pf := cmd.PersistentFlags()
	pf.StringVar(&org, "org", "", "organization ID (auto-detected from JWT/config if enrolled)")
	pf.StringVar(&label, "label", "", "description, used by the 'add' subcommand")
	pf.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")

	cmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "Show current rules and enforcement status",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return fleetAllowlistList(org, jsonOut)
			},
		},
		&cobra.Command{
			Use:   "add <cidr>",
			Short: "Add a CIDR to the allowlist (e.g. 203.0.113.0/24)",
			Args:  cobra.ArbitraryArgs,
			RunE: func(_ *cobra.Command, args []string) error {
				cidr := ""
				if len(args) >= 1 {
					cidr = args[0]
				}
				return fleetAllowlistAdd(org, cidr, label, jsonOut)
			},
		},
		&cobra.Command{
			Use:   "remove <rule-id>",
			Short: "Remove a rule by ID (get IDs from 'list')",
			Args:  cobra.ArbitraryArgs,
			RunE: func(_ *cobra.Command, args []string) error {
				ruleID := ""
				if len(args) >= 1 {
					ruleID = args[0]
				}
				return fleetAllowlistRemove(org, ruleID, jsonOut)
			},
		},
		&cobra.Command{
			Use:   "enable",
			Short: "Enable enforcement (blocks IPs not in the list)",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return fleetAllowlistEnforce(org, true, jsonOut)
			},
		},
		&cobra.Command{
			Use:   "disable",
			Short: "Disable enforcement (allow all traffic)",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return fleetAllowlistEnforce(org, false, jsonOut)
			},
		},
	)
	return cmd
}

func fleetAllowlistList(orgFlag string, jsonOut bool) error {
	orgID, err := fleetResolveOrgID(orgFlag)
	if err != nil {
		return err
	}
	resp, err := fleetAdminFetch(http.MethodGet, "/api/v1/orgs/"+orgID+"/ip-allowlist", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		fmt.Fprintf(os.Stderr, "Error: %s\n", fleetErrorBody(resp.Body, resp.Status))
		return errFleetExit
	}
	var data fleetAllowlistResponse
	if json.NewDecoder(resp.Body).Decode(&data) != nil {
		fmt.Fprintln(os.Stderr, "Error: malformed server response")
		return errFleetExit
	}
	if jsonOut {
		b, _ := json.MarshalIndent(data, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fleetPrintAllowlist(orgID, data)
	return nil
}

type fleetAllowlistResponse struct {
	Enforced bool                 `json:"enforced"`
	Rules    []fleetAllowlistRule `json:"rules"`
}

func fleetPrintAllowlist(orgID string, data fleetAllowlistResponse) {
	fmt.Printf("IP Allowlist — org %s\n", orgID)
	enforce := "disabled"
	if data.Enforced {
		enforce = "ENABLED"
	}
	fmt.Printf("  Enforcement: %s\n", enforce)
	if len(data.Rules) == 0 {
		fmt.Println("  No rules configured. All traffic allowed (fail-open).")
		return
	}
	fmt.Printf("  Rules (%d):\n", len(data.Rules))
	now := time.Now().UnixMilli()
	for _, r := range data.Rules {
		desc := ""
		if r.Description != nil && *r.Description != "" {
			desc = " — " + *r.Description
		}
		ago := (now - r.CreatedAt) / 60000
		idShort := r.ID
		if len(idShort) > 8 {
			idShort = idShort[:8]
		}
		fmt.Printf("    [%s] %s%s  (added %dm ago by %s)\n", idShort, r.CIDR, desc, ago, r.CreatedBy)
	}
}

func fleetAllowlistAdd(orgFlag, cidr, label string, jsonOut bool) error {
	if cidr == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg fleet allowlist add <cidr> [--label=\"description\"]")
		return errFleetExit
	}
	orgID, err := fleetResolveOrgID(orgFlag)
	if err != nil {
		return err
	}
	payload := map[string]any{"cidr": cidr, "description": nil}
	if cmdFlagChanged(label) {
		payload["description"] = label
	}
	body, _ := json.Marshal(payload)
	resp, err := fleetAdminFetch(http.MethodPost, "/api/v1/orgs/"+orgID+"/ip-allowlist", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		fmt.Fprintf(os.Stderr, "Error: %s\n", fleetErrorBody(resp.Body, resp.Status))
		return errFleetExit
	}
	var rule fleetAllowlistRule
	if json.NewDecoder(resp.Body).Decode(&rule) != nil {
		fmt.Fprintln(os.Stderr, "Error: malformed server response")
		return errFleetExit
	}
	if jsonOut {
		b, _ := json.MarshalIndent(rule, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Printf("✓ Added %s (id: %s)\n", rule.CIDR, rule.ID)
	}
	return nil
}

func fleetAllowlistRemove(orgFlag, ruleID string, jsonOut bool) error {
	if ruleID == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg fleet allowlist remove <rule-id>")
		return errFleetExit
	}
	orgID, err := fleetResolveOrgID(orgFlag)
	if err != nil {
		return err
	}
	resp, err := fleetAdminFetch(http.MethodDelete, "/api/v1/orgs/"+orgID+"/ip-allowlist/"+ruleID, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		fmt.Fprintf(os.Stderr, "Error: %s\n", fleetErrorBody(resp.Body, resp.Status))
		return errFleetExit
	}
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": true, "id": ruleID})
		fmt.Println(string(b))
	} else {
		fmt.Printf("✓ Removed rule %s\n", ruleID)
	}
	return nil
}

func fleetAllowlistEnforce(orgFlag string, enable, jsonOut bool) error {
	orgID, err := fleetResolveOrgID(orgFlag)
	if err != nil {
		return err
	}
	enforcedVal := 0
	if enable {
		enforcedVal = 1
	}
	body, _ := json.Marshal(map[string]int{"ip_allowlist_enforced": enforcedVal})
	resp, err := fleetAdminFetch(http.MethodPatch, "/api/v1/orgs/"+orgID, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		var e struct {
			Error  string `json:"error"`
			Hint   string `json:"hint"`
			YourIP string `json:"your_ip"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.YourIP != "" {
			fmt.Fprintf(os.Stderr, "Error: %s\n", e.Error)
			fmt.Fprintf(os.Stderr, "  Hint: %s\n", e.Hint)
			fmt.Fprintf(os.Stderr, "  Your IP: %s\n", e.YourIP)
		} else {
			msg := e.Error
			if msg == "" {
				msg = resp.Status
			}
			fmt.Fprintf(os.Stderr, "Error: %s\n", msg)
		}
		return errFleetExit
	}
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": true, "enforced": enable})
		fmt.Println(string(b))
		return nil
	}
	state := "disabled"
	if enable {
		state = "enabled"
	}
	fmt.Printf("✓ IP allowlist enforcement %s\n", state)
	if enable {
		fmt.Println("  Note: All requests from IPs not in the allowlist will now be rejected.")
	}
	return nil
}
