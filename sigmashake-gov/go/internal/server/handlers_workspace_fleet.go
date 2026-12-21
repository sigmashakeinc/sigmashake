package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/fleetpublish"
)

func (r *Router) registerWorkspaceFleet() {
	r.mux.HandleFunc("GET /api/json/workspace/fleet/status", r.handleJSONWorkspaceFleetStatus)
	r.mux.HandleFunc("POST /api/json/workspace/fleet/auto-enroll", r.handleJSONWorkspaceFleetAutoEnroll)
}

const (
	wsfleetBundleTTLMs   = int64(24 * 60 * 60 * 1000)
	wsfleetBundleGraceMs = int64(7 * 24 * 60 * 60 * 1000)
	wsfleetHTTPTimeout   = 15 * time.Second
)

var wsfleetEnrollBearerRe = lazyRe(`(?i)^[0-9a-f]{48}$`)

func wsfleetAgentJwtPath() string    { return config.Path("agent.jwt") }
func wsfleetOrgPubkeyPath() string   { return config.Path("org-pubkey.spki") }
func wsfleetBundleMetaPath() string  { return config.Path("fleet-bundle-meta.json") }
func wsfleetUpdateStatePath() string { return config.Path("fleet-update-state.json") }

func wsfleetGetMachineFingerprint() string {
	return config.FleetEnrollFingerprint()
}

func wsfleetReadMachineID() string {
	return config.ReadMachineID()
}

func wsfleetShellOut(cmd string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var buf bytes.Buffer
	// #nosec G204 — fixed command string, no user input.
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Stdout = &buf
	if err := c.Run(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func wsfleetNodePlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	default:
		return runtime.GOOS
	}
}

func wsfleetNodeArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	default:
		return runtime.GOARCH
	}
}

type wsfleetJwtPayload struct {
	Sub  string `json:"sub"`
	Org  string `json:"org"`
	Team string `json:"team"`
	Iat  int64  `json:"iat"`
	Exp  int64  `json:"exp"`
}

type wsfleetAgentJwt struct {
	raw     string
	payload wsfleetJwtPayload
}

type wsfleetUpdateSnapshot struct {
	TaskID          string  `json:"task_id"`
	RolloutID       string  `json:"rollout_id"`
	Status          string  `json:"status"`
	TargetVersion   string  `json:"target_version"`
	ObservedVersion string  `json:"observed_version"`
	Message         *string `json:"message"`
	UpdatedAt       int64   `json:"updated_at"`
}

type wsfleetStatusSnapshot struct { //goperf:ignore GP001 wire key order
	Enrolled      bool                   `json:"enrolled"`
	AgentID       *string                `json:"agent_id"`
	OrgID         *string                `json:"org_id"`
	TeamID        *string                `json:"team_id"`
	JwtExpiresAt  *string                `json:"jwt_expires_at"`
	JwtExpired    bool                   `json:"jwt_expired"`
	BundleVersion *string                `json:"bundle_version"`
	BundleState   string                 `json:"bundle_state"`
	LastUpdate    *wsfleetUpdateSnapshot `json:"last_update"`
}

type wsfleetBundleMeta struct {
	Version     string `json:"version"`
	FetchedAt   int64  `json:"fetched_at"`
	ContentHash string `json:"content_hash"`
}

func wsfleetReadAgentJwt() *wsfleetAgentJwt {
	data, err := os.ReadFile(wsfleetAgentJwtPath())
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(string(data))
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || parts[1] == "" {
		return nil
	}
	payloadJSON, err := wsfleetDecodeBase64URL(parts[1])
	if err != nil {
		return nil
	}
	var payload wsfleetJwtPayload
	if json.Unmarshal(payloadJSON, &payload) != nil {
		return nil
	}
	return &wsfleetAgentJwt{raw: raw, payload: payload}
}

func wsfleetDecodeBase64URL(seg string) ([]byte, error) {
	if d, err := base64.RawURLEncoding.DecodeString(seg); err == nil {
		return d, nil
	}
	s := strings.NewReplacer("-", "+", "_", "/").Replace(seg)
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	return base64.StdEncoding.DecodeString(s)
}

func wsfleetIsJwtExpired(p wsfleetJwtPayload) bool {
	return time.Now().Unix() > p.Exp
}

func wsfleetReadBundleMeta() *wsfleetBundleMeta {
	data, err := os.ReadFile(wsfleetBundleMetaPath())
	if err != nil {
		return nil
	}
	var m wsfleetBundleMeta
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return &m
}

func wsfleetReadUpdateState() *wsfleetUpdateSnapshot {
	data, err := os.ReadFile(wsfleetUpdateStatePath())
	if err != nil {
		return nil
	}
	var u wsfleetUpdateSnapshot
	if json.Unmarshal(data, &u) != nil {
		return nil
	}
	return &u
}

func wsfleetDescribeBundleState(meta *wsfleetBundleMeta) string {
	if meta == nil {
		return "no bundle"
	}
	age := time.Now().UnixMilli() - meta.FetchedAt
	if age < wsfleetBundleTTLMs {
		return "fresh"
	}
	if age < wsfleetBundleGraceMs {
		return "stale (grace period)"
	}
	return "expired (local rules only)"
}

func wsfleetComputeStatus() wsfleetStatusSnapshot {
	jwt := wsfleetReadAgentJwt()
	if jwt == nil {
		return wsfleetStatusSnapshot{
			Enrolled:    false,
			BundleState: "no bundle",
			LastUpdate:  wsfleetReadUpdateState(),
		}
	}
	meta := wsfleetReadBundleMeta()
	sub := jwt.payload.Sub
	org := jwt.payload.Org
	expiresAt := time.Unix(jwt.payload.Exp, 0).UTC().Format("2006-01-02T15:04:05.000Z")
	snap := wsfleetStatusSnapshot{
		Enrolled:     true,
		AgentID:      &sub,
		OrgID:        &org,
		JwtExpiresAt: &expiresAt,
		JwtExpired:   wsfleetIsJwtExpired(jwt.payload),
		BundleState:  wsfleetDescribeBundleState(meta),
		LastUpdate:   wsfleetReadUpdateState(),
	}
	if jwt.payload.Team != "" {
		team := jwt.payload.Team
		snap.TeamID = &team
	}
	if meta != nil && meta.Version != "" {
		v := meta.Version
		snap.BundleVersion = &v
	}
	return snap
}

var wsfleetHardenFileFn = config.HardenFileACL

func wsfleetWriteSecretFile(path, content string) error {
	return config.AtomicWriteSecretWith(path, []byte(content), func(tmp string) error {
		if herr := wsfleetHardenFileFn(tmp); herr != nil {
			wsfleetWarnf("[workspace/fleet] WARNING: %s", config.HardenWarning(path, herr))
		}
		return nil
	})
}

var wsfleetWarnf = log.Printf

func wsfleetStoreEnrollment(ctx context.Context, origin string, data wsfleetSelfEnrollResponse) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := config.RecordFleetFingerprintSalt(); err != nil {
		return err
	}
	if err := wsfleetStoreOrgPubkey(data.OrgPublicKey); err != nil {
		return err
	}
	staleRecord, err := wsfleetStoreIssuerRecord(origin, data.AgentJWT)
	if err != nil {
		return err
	}
	if err := wsfleetWriteSecretFile(wsfleetAgentJwtPath(), data.AgentJWT); err != nil {
		return err
	}
	if staleRecord {
		_ = os.Remove(config.FleetIssuerRecordPath())
	}
	_ = os.Remove(config.FleetAutoEnrollOptOutPath())
	if p := data.Publisher; p != nil {
		fleetpublish.StoreAutoPublisher(config.Path("fleet.json"), config.Path("rules"), p.RulesetID, p.GroupID, p.Source)
	}
	_ = config.FetchFleetTrustProofCtx(ctx, origin, data.AgentJWT, "enrollment")
	return nil
}

func wsfleetStoreOrgPubkey(orgPublicKey string) error {
	if orgPublicKey == "" {
		return nil
	}
	pubkeyPath := wsfleetOrgPubkeyPath()
	if err := os.MkdirAll(filepath.Dir(pubkeyPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(pubkeyPath, []byte(orgPublicKey), 0o644)
}

func wsfleetStoreIssuerRecord(origin, agentJWT string) (bool, error) {
	staleRecord := false
	required := config.FleetIssuerRecordRequired(origin)
	rec, recOK := config.FleetIssuerRecordJSON(agentJWT, origin)
	if !recOK {
		if required {
			return false, fmt.Errorf("could not build the record of the fleet host that issued agent.jwt")
		}
	} else if err := wsfleetWriteSecretFile(config.FleetIssuerRecordPath(), string(rec)); err != nil {
		if required {
			return false, fmt.Errorf("could not record the fleet host that issued agent.jwt: %w", config.ErrWithoutPath(err))
		}
		staleRecord = true
		wsfleetWarnf("[workspace/fleet] WARNING: could not write %s (%v). The configured fleet URL stays the issuer of this agent.",
			filepath.Base(config.FleetIssuerRecordPath()), config.ErrWithoutPath(err))
	}
	return staleRecord, nil
}

type wsfleetEnrollmentWire struct { //goperf:ignore GP001 wire key order
	Enrolled      bool    `json:"enrolled"`
	AgentID       *string `json:"agentId"`
	OrgID         *string `json:"orgId"`
	JwtExpired    bool    `json:"jwtExpired"`
	BundleVersion *string `json:"bundleVersion"`
	BundleState   string  `json:"bundleState"`
}

func wsfleetSnapshotToWire(snap wsfleetStatusSnapshot) wsfleetEnrollmentWire {
	return wsfleetEnrollmentWire{
		Enrolled:      snap.Enrolled,
		AgentID:       snap.AgentID,
		OrgID:         snap.OrgID,
		JwtExpired:    snap.JwtExpired,
		BundleVersion: snap.BundleVersion,
		BundleState:   snap.BundleState,
	}
}

type wsfleetSelfEnrollResponse struct {
	AgentID      string `json:"agent_id"`
	OrgID        string `json:"org_id"`
	AgentJWT     string `json:"agent_jwt"`
	OrgPublicKey string `json:"org_public_key"`
	IsEphemeral  bool   `json:"is_ephemeral"`
	Publisher    *struct {
		GroupID   string `json:"group_id"`
		RulesetID string `json:"ruleset_id"`
		Source    string `json:"source"`
	} `json:"publisher"`
}

func (r *Router) handleJSONWorkspaceFleetStatus(w http.ResponseWriter, _ *http.Request) {
	snap := wsfleetComputeStatus()
	enrollment := wsfleetSnapshotToWire(snap)
	writeJSON(w, http.StatusOK, map[string]any{"enrollment": enrollment})
}

type wsfleetAutoEnrollRequest struct {
	FleetURL         string
	EnrollmentBearer string
	Label            string
}

func wsfleetParseAutoEnrollBody(raw map[string]json.RawMessage) *wsfleetAutoEnrollRequest {
	var fleetURL, bearer, label string
	if v, ok := raw["fleetUrl"]; ok {
		if json.Unmarshal(v, &fleetURL) != nil {
			fleetURL = ""
		}
	}
	if v, ok := raw["enrollmentBearer"]; ok {
		if json.Unmarshal(v, &bearer) != nil {
			bearer = ""
		}
	}
	if v, ok := raw["label"]; ok {
		_ = json.Unmarshal(v, &label)
	}
	fleetURL = strings.TrimSpace(fleetURL)
	bearer = strings.TrimSpace(bearer)
	label = strings.TrimSpace(label)
	if fleetURL == "" || bearer == "" {
		return nil
	}
	return &wsfleetAutoEnrollRequest{
		FleetURL:         fleetURL,
		EnrollmentBearer: bearer,
		Label:            label,
	}
}

func wsfleetValidateFleetURL(value string) string {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	origin := u.Scheme + "://" + u.Host
	if !config.FleetEndpointOK(origin) {
		return ""
	}
	return origin
}

func wsfleetOSType() string {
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

func (r *Router) handleJSONWorkspaceFleetAutoEnroll(w http.ResponseWriter, req *http.Request) {
	var rawBody map[string]json.RawMessage
	if err := readJSONBody(req, &rawBody); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	parsed, origin, status, msg := wsfleetCheckAutoEnrollBody(rawBody)
	if status != 0 {
		writeError(w, status, msg)
		return
	}

	data, status, msg := r.wsfleetPostSelfEnroll(req, origin, parsed)
	if status != 0 {
		writeError(w, status, msg)
		return
	}

	if err := wsfleetStoreEnrollment(req.Context(), origin, data); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not store the enrollment on this machine")
		return
	}

	snap := wsfleetComputeStatus()
	enrollment := wsfleetSnapshotToWire(snap)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"agentId":    data.AgentID,
		"orgId":      data.OrgID,
		"enrollment": enrollment,
	})
}

func wsfleetCheckAutoEnrollBody(rawBody map[string]json.RawMessage) (*wsfleetAutoEnrollRequest, string, int, string) {
	parsed := wsfleetParseAutoEnrollBody(rawBody)
	if parsed == nil {
		return nil, "", http.StatusBadRequest, "fleetUrl and enrollmentBearer are required strings"
	}

	origin := wsfleetValidateFleetURL(parsed.FleetURL)
	if origin == "" {
		return nil, "", http.StatusBadRequest, "invalid fleetUrl (expected an https URL)"
	}

	if !wsfleetEnrollBearerRe().MatchString(parsed.EnrollmentBearer) {
		return nil, "", http.StatusBadRequest, "enrollmentBearer must be a 48-char hex token"
	}
	return parsed, origin, 0, ""
}

func (r *Router) wsfleetPostSelfEnroll(req *http.Request, origin string, parsed *wsfleetAutoEnrollRequest) (wsfleetSelfEnrollResponse, int, string) {
	var data wsfleetSelfEnrollResponse

	fingerprint := wsfleetGetMachineFingerprint()
	host := wsfleetHostname()
	resolvedLabel := parsed.Label
	if resolvedLabel == "" {
		resolvedLabel = host
	}

	enrollBody, _ := json.Marshal(map[string]any{
		"fingerprint": fingerprint,
		"label":       resolvedLabel,
		"ssg_version": r.version,
		"hostname":    host,
		"os_type":     wsfleetOSType(),
	})

	client := outboundGuardedClient(wsfleetHTTPTimeout)
	fleetReq, err := http.NewRequestWithContext(req.Context(),
		http.MethodPost,
		origin+"/api/v1/agents/self-enroll",
		bytes.NewReader(enrollBody),
	)
	if err != nil {
		return data, http.StatusBadGateway, fmt.Sprintf("Could not reach fleet server: %s", err.Error())
	}
	fleetReq.Header.Set("Content-Type", "application/json")
	fleetReq.Header.Set("Authorization", "Bearer "+parsed.EnrollmentBearer)

	resp, err := client.Do(fleetReq)
	if err != nil {
		return data, http.StatusBadGateway, fmt.Sprintf("Could not reach fleet server: %s", err.Error())
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return data, resp.StatusCode, fmt.Sprintf("Fleet self-enroll failed: %s", wsfleetErrorMessage(respBody, resp.Status))
	}

	if json.Unmarshal(respBody, &data) != nil {
		return data, http.StatusBadGateway, "Fleet returned a non-JSON response"
	}
	if data.AgentID == "" || data.OrgID == "" || data.AgentJWT == "" {
		return data, http.StatusBadGateway, "Fleet self-enroll response missing required fields"
	}
	return data, 0, ""
}

func wsfleetErrorMessage(respBody []byte, statusText string) string {
	var errObj struct {
		Error *string `json:"error"`
	}
	msg := statusText
	if json.Unmarshal(respBody, &errObj) == nil && errObj.Error != nil && *errObj.Error != "" {
		msg = *errObj.Error
	}
	return msg
}

func wsfleetHostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	return h
}
