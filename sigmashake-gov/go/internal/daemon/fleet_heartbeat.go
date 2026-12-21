package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/fleetmanage"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	fleetHeartbeatInterval          = 5 * time.Minute
	fleetHeartbeatHTTPTimeout       = 10 * time.Second
	fleetHeartbeatBackoffBase       = 30 * time.Second
	fleetHeartbeatMaxBody           = 1 << 20
	fleetHeartbeatNotEnrolledWait   = 10 * time.Second
	fleetHeartbeatMaxAgentHosts     = 32
	fleetHeartbeatInventoryMaxBytes = 64 << 10
)

var fleetHBAgentHostIDRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

type fleetHBAgentHost struct {
	ID    string `json:"id"`
	Wired bool   `json:"wired"`
}

type fleetHBInventory struct {
	AgentHosts []fleetHBAgentHost `json:"agent_hosts"`
}

var fleetHeartbeatLog io.Writer = os.Stderr

func fleetHeartbeatJWTPath() string        { return config.Path("agent.jwt") }
func fleetHeartbeatAgentHostsPath() string { return config.Path("agent-hosts.json") }
func fleetHeartbeatBundleMetaPath() string { return config.Path("fleet-bundle-meta.json") }

func fleetHeartbeatBaseURL() string {
	if base := config.FleetIssuerBase(fleetHBReadJWT()); base != "" {
		return strings.TrimRight(base, "/")
	}
	return strings.TrimRight(config.FleetAPIURL(), "/")
}

type fleetHBOutcome int

const (
	fleetHBNotEnrolled fleetHBOutcome = iota
	fleetHBOK
	fleetHBFailed
	fleetHBUnauthorized
	fleetHBRevoked
)

type fleetHBState struct {
	ctx            context.Context
	failures       int
	unauthLogged   bool
	updateLogged   bool
	revokedJWT     string
	refreshLogAt   time.Time
	manage         json.RawMessage
	pollAfter      time.Duration
	fpRefusedAgent string
	fpRefusedFP    string
	fpRefusedJWT   string
}

func fleetHeartbeatEndpoint() (string, error) {
	return fleetHBURL("/api/v1/agents/heartbeat")
}

func fleetHBURL(path string) (string, error) {
	base := fleetHeartbeatBaseURL()
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("SSG_FLEET_API_URL is not a valid URL")
	}
	host := u.Hostname()
	switch {
	case host == "":
		return "", fmt.Errorf("SSG_FLEET_API_URL has no host")
	case u.Scheme == "https":
	case u.Scheme == "http" && (host == "127.0.0.1" || host == "::1" || host == "localhost"):
	default:
		return "", fmt.Errorf("SSG_FLEET_API_URL must use https (http is allowed only for 127.0.0.1, ::1 and localhost)")
	}
	return base + path, nil
}

func fleetHBLogf(format string, args ...any) {
	fmt.Fprintf(fleetHeartbeatLog, "daemon: fleet-heartbeat: "+format+"\n", args...)
}

func (d *Daemon) startFleetHeartbeat() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.fleetHBMu.Lock()
	d.fleetHBCancel, d.fleetHBDone = cancel, done
	d.fleetHBMu.Unlock()
	go func() {
		defer close(done)
		d.runFleetHeartbeatLoopCtx(ctx)
	}()
}

const fleetHBStopWaitDefault = time.Second

var fleetHBStopWaitNs atomic.Int64

func fleetHBStopWait() time.Duration {
	if ns := fleetHBStopWaitNs.Load(); ns > 0 {
		return time.Duration(ns)
	}
	return fleetHBStopWaitDefault
}

func (d *Daemon) cancelFleetHeartbeat() {
	d.fleetHBMu.Lock()
	cancel := d.fleetHBCancel
	d.fleetHBMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (d *Daemon) waitFleetHeartbeat() {
	d.fleetHBMu.Lock()
	cancel, done := d.fleetHBCancel, d.fleetHBDone
	d.fleetHBCancel, d.fleetHBDone = nil, nil
	d.fleetHBMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	wait := fleetHBStopWait()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		fleetHBLogf("warn: a heartbeat tick did not end within %v of the shutdown. The teardown goes on", wait)
	}
}

var (
	fleetHBTickFn  = (*Daemon).fleetHeartbeatTick
	fleetHBSleepFn = (*Daemon).pollSleep
)

func (d *Daemon) runFleetHeartbeatLoop() {
	d.runFleetHeartbeatLoopCtx(context.Background())
}

func (d *Daemon) runFleetHeartbeatLoopCtx(ctx context.Context) {
	st := &fleetHBState{ctx: ctx}
	for {
		if d.stopOnce.Load() {
			return
		}
		out := d.fleetHeartbeatSafeTick(st)
		if !fleetHBSleepFn(d, fleetHeartbeatWaitPoll(out, st.failures, st.pollAfter)) {
			return
		}
	}
}

func (d *Daemon) fleetHeartbeatSafeTick(st *fleetHBState) (out fleetHBOutcome) {
	defer func() {
		if r := recover(); r != nil {
			st.failures++
			fleetHBLogf("error: recovered panic in heartbeat tick: %v", r)
			out = fleetHBFailed
		}
	}()
	return fleetHBTickFn(d, st)
}

func fleetHeartbeatWait(out fleetHBOutcome, failures int) time.Duration {
	if out == fleetHBNotEnrolled {
		return fleetHeartbeatNotEnrolledWait
	}
	if out != fleetHBFailed || failures < 1 {
		return fleetHeartbeatInterval
	}
	wait := fleetHeartbeatBackoffBase
	for i := 1; i < failures && wait < fleetHeartbeatInterval; i++ {
		wait *= 2
	}
	if wait > fleetHeartbeatInterval {
		wait = fleetHeartbeatInterval
	}
	return wait
}

func fleetHeartbeatWaitPoll(out fleetHBOutcome, failures int, poll time.Duration) time.Duration {
	if out == fleetHBOK && poll > 0 {
		return poll
	}
	return fleetHeartbeatWait(out, failures)
}

func fleetHeartbeatClaims(jwt string) (sub, org string) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 || parts[1] == "" {
		return "", ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", ""
	}
	var claims struct {
		Sub string `json:"sub"`
		Org string `json:"org"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return "", ""
	}
	return claims.Sub, claims.Org
}

func fleetHeartbeatPolicyVersion() string {
	raw, err := os.ReadFile(fleetHeartbeatBundleMetaPath())
	if err != nil {
		return ""
	}
	var meta struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return meta.Version
}

func fleetHeartbeatReadAgentHosts() ([]json.RawMessage, bool) {
	f, err := os.Open(fleetHeartbeatAgentHostsPath())
	if err != nil {
		return nil, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, fleetHeartbeatInventoryMaxBytes+1))
	if err != nil || len(raw) > fleetHeartbeatInventoryMaxBytes {
		return nil, false
	}
	var doc struct {
		Version int               `json:"version"`
		Hosts   []json.RawMessage `json:"hosts"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Version != 1 || doc.Hosts == nil {
		return nil, false
	}
	return doc.Hosts, true
}

func fleetHeartbeatParseHost(rawHost json.RawMessage) (fleetHBAgentHost, bool) {
	var h struct {
		ID    string `json:"id"`
		Wired *bool  `json:"wired"`
	}
	if json.Unmarshal(rawHost, &h) != nil || h.Wired == nil || !fleetHBAgentHostIDRe.MatchString(h.ID) {
		return fleetHBAgentHost{}, false
	}
	return fleetHBAgentHost{ID: h.ID, Wired: *h.Wired}, true
}

func fleetHeartbeatInventory() *fleetHBInventory {
	hosts, ok := fleetHeartbeatReadAgentHosts()
	if !ok {
		return nil
	}
	inv := &fleetHBInventory{AgentHosts: []fleetHBAgentHost{}}
	for _, rawHost := range hosts {
		if len(inv.AgentHosts) >= fleetHeartbeatMaxAgentHosts {
			break
		}
		if h, ok := fleetHeartbeatParseHost(rawHost); ok {
			inv.AgentHosts = append(inv.AgentHosts, h)
		}
	}
	return inv
}

func fleetHBReadJWT() string {
	raw, err := os.ReadFile(fleetHeartbeatJWTPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func fleetHBPost(endpoint, jwt string, body []byte) (int, []byte, error) {
	return fleetHBPostCtx(context.Background(), endpoint, jwt, body)
}

func (st *fleetHBState) context() context.Context {
	if st == nil || st.ctx == nil {
		return context.Background()
	}
	return st.ctx
}

func (st *fleetHBState) stopped() bool {
	return st.context().Err() != nil
}

func fleetHBPostCtx(ctx context.Context, endpoint, jwt string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("User-Agent", "ssg-daemon")

	client := config.HTTPClient(fleetHeartbeatHTTPTimeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, fleetHeartbeatMaxBody))
	return resp.StatusCode, respBody, nil
}

type fleetHBReply struct {
	status int
	body   []byte
	ok     bool
}

func fleetHBBeatFingerprint(st *fleetHBState, agentID string) string {
	if fleetHBFPRefused(st, agentID) {
		return ""
	}
	return config.FleetFingerprint()
}

func fleetHBFPRefused(st *fleetHBState, agentID string) bool {
	return st.fpRefusedAgent != "" && st.fpRefusedAgent == agentID &&
		st.fpRefusedFP == config.FleetFingerprint()
}

func fleetHBEndRefusalOnReenroll(st *fleetHBState, jwt string) {
	if st.fpRefusedAgent == "" || st.fpRefusedJWT == jwt {
		return
	}
	st.fpRefusedAgent, st.fpRefusedFP, st.fpRefusedJWT = "", "", ""
	fleetHBLogf("info: agent.jwt was replaced by another process. The heartbeat sends the fingerprint again")
}

func fleetHBFingerprintRefused(reply fleetHBReply) bool {
	if !reply.ok || reply.status != http.StatusForbidden {
		return false
	}
	var refusal struct {
		Error string `json:"error"`
	}
	return json.Unmarshal(reply.body, &refusal) == nil && refusal.Error == "fingerprint_mismatch"
}

func (d *Daemon) fleetHBSend(st *fleetHBState, jwt, agentID string) fleetHBReply {
	_, orgID := fleetHeartbeatClaims(jwt)
	body, _ := json.Marshal(struct {
		AgentID             string            `json:"agent_id"`
		Fingerprint         string            `json:"fingerprint,omitempty"`
		PolicyVersion       string            `json:"policy_version"`
		SSGVersion          string            `json:"ssg_version"`
		EvalCountSinceLast  int               `json:"eval_count_since_last"`
		BlockCountSinceLast int               `json:"block_count_since_last"`
		Inventory           *fleetHBInventory `json:"inventory,omitempty"`
		Manage              json.RawMessage   `json:"manage,omitempty"`
	}{
		AgentID:       agentID,
		Fingerprint:   fleetHBBeatFingerprint(st, agentID),
		PolicyVersion: fleetHeartbeatPolicyVersion(),
		SSGVersion:    d.version,
		Inventory:     fleetHeartbeatInventory(),
		Manage:        d.fleetManageSnapshot(agentID, orgID),
	})
	endpoint, err := fleetHeartbeatEndpoint()
	if err != nil {
		st.failures++
		fleetHBLogf("warn: %v. No heartbeat sent", err)
		return fleetHBReply{}
	}
	status, respBody, err := fleetHBPostCtx(st.context(), endpoint, jwt, body)
	if err != nil {
		st.failures++
		fleetHBLogf("warn: transport error (next tick retries): %v", err)
		return fleetHBReply{}
	}
	return fleetHBReply{status: status, body: respBody, ok: true}
}

func (d *Daemon) fleetHeartbeatTick(st *fleetHBState) fleetHBOutcome {
	jwt, out, done := fleetHBTickJWT(st)
	if done {
		return out
	}
	agentID, orgID := fleetHeartbeatClaims(jwt)
	if agentID == "" {
		st.failures++
		fleetHBLogf("warn: agent.jwt is malformed, skipping tick")
		return fleetHBFailed
	}
	fleetHBEndRefusalOnReenroll(st, jwt)
	st.manage, st.pollAfter = nil, 0
	reply, jwt, ok := d.fleetHBSendRefreshing(st, jwt, agentID, orgID)
	if !ok {
		return fleetHBFailed
	}
	reply = d.fleetHBResendWithoutFingerprint(st, jwt, agentID, reply)
	if !reply.ok {
		return fleetHBFailed
	}
	out = fleetHBHandle(st, jwt, agentID, orgID, reply)
	d.fleetHBAfterBeat(st, out, agentID, orgID)
	return out
}

func fleetHBTickJWT(st *fleetHBState) (jwt string, out fleetHBOutcome, done bool) {
	jwt = fleetHBReadJWT()
	if jwt == "" || fleetHeartbeatBaseURL() == "" {
		return jwt, fleetHBNotEnrolled, true
	}
	if st.revokedJWT != "" {
		if st.revokedJWT == jwt {
			return jwt, fleetHBRevoked, true
		}
		st.revokedJWT = ""
	}
	return jwt, 0, false
}

func (d *Daemon) fleetHBSendRefreshing(st *fleetHBState, jwt, agentID, orgID string) (reply fleetHBReply, outJWT string, ok bool) {
	reply = d.fleetHBSend(st, jwt, agentID)
	if reply.ok && reply.status == http.StatusUnauthorized && fleetHBJWTExpired(jwt) {
		fresh, rok := fleetHBRefresh(st, jwt, agentID, orgID)
		if !rok {
			return reply, jwt, false
		}
		jwt = fresh
		reply = d.fleetHBSend(st, jwt, agentID)
	}
	return reply, jwt, true
}

func (d *Daemon) fleetHBResendWithoutFingerprint(st *fleetHBState, jwt, agentID string, reply fleetHBReply) fleetHBReply {
	if fleetHBFingerprintRefused(reply) && !fleetHBFPRefused(st, agentID) {
		st.fpRefusedAgent, st.fpRefusedFP, st.fpRefusedJWT = agentID, config.FleetFingerprint(), jwt
		fleetHBLogf("warn: the fleet server says this machine fingerprint is not the enrolled one. " +
			"The heartbeat no longer sends it and the daemon asks for no trust proof, so fleet management stays off. " +
			"Re-enroll: run `ssg fleet enroll`")
		reply = d.fleetHBSend(st, jwt, agentID)
	}
	return reply
}

func (d *Daemon) fleetHBAfterBeat(st *fleetHBState, out fleetHBOutcome, agentID, orgID string) {
	if out == fleetHBOK && len(st.manage) > 0 {
		st.pollAfter = d.fleetManageReconcile(st, agentID, orgID, st.manage)
	} else if out == fleetHBOK {
		d.fleetProbePublisher(st, agentID, orgID)
	}
}

func (d *Daemon) fleetProbePublisher(st *fleetHBState, agentID, orgID string) {
	defer func() {
		if p := recover(); p != nil {
			fleetHBLogf("warn: publisher signal failed: %v", p)
		}
	}()
	ctx, cancel := context.WithTimeout(st.context(), time.Minute)
	defer cancel()
	d.fleetManager().ProbePublisher(ctx, agentID, orgID)
}

func fleetHBStatusOutcome(st *fleetHBState, jwt string, status int) (out fleetHBOutcome, done bool) {
	switch {
	case status == http.StatusUnauthorized:
		if !st.unauthLogged {
			st.unauthLogged = true
			fleetHBLogf("warn: the fleet server rejected the agent JWT (HTTP 401). Re-enroll: " +
				"run `ssg fleet enroll` again. If it says already enrolled, run `ssg fleet unenroll --local-only` first")
		}
		return fleetHBUnauthorized, true
	case status == http.StatusForbidden:
		return fleetHBRevokedOnce(st, jwt, "the fleet server refused this agent (HTTP 403, revoked or unknown)"), true
	case status < 200 || status >= 300:
		st.failures++
		fleetHBLogf("warn: server responded HTTP %d (next tick retries)", status)
		return fleetHBFailed, true
	}
	return fleetHBOK, false
}

func fleetHBHandle(st *fleetHBState, jwt, agentID, orgID string, reply fleetHBReply) fleetHBOutcome {
	if out, done := fleetHBStatusOutcome(st, jwt, reply.status); done {
		return out
	}
	var hb fleetHBReplyBody
	if json.Unmarshal(reply.body, &hb) != nil {
		st.failures++
		fleetHBLogf("warn: malformed response body, ignoring")
		return fleetHBFailed
	}
	st.failures = 0
	st.unauthLogged = false
	fleetHBNoteReplyBody(st, hb)
	if hb.Status == "revoked" {
		return fleetHBRevokedOnce(st, jwt, "the org admin revoked this agent")
	}
	rotated := false
	if hb.AgentJWT != "" {
		stored, writeFailed := fleetHBStoreJWT(st, jwt, agentID, orgID, hb.AgentJWT, hb.TrustProof)
		if writeFailed {
			return fleetHBFailed
		}
		rotated = stored
	}
	if !rotated && !fleetHBProofFresh(jwt) {
		fleetHBRefreshProof(st, jwt, agentID)
	}
	return fleetHBOK
}

type fleetHBReplyBody struct {
	Status     string              `json:"status"`
	AgentJWT   string              `json:"agent_jwt"`
	TrustProof *fleetHBInlineProof `json:"trust_proof"`
	Update     json.RawMessage     `json:"update"`
	Manage     json.RawMessage     `json:"manage"`
}

func fleetHBNoteReplyBody(st *fleetHBState, hb fleetHBReplyBody) {
	if m := strings.TrimSpace(string(hb.Manage)); m != "" && m != "null" {
		st.manage = hb.Manage
	}

	if len(hb.Update) > 0 && string(hb.Update) != "null" && !st.updateLogged {
		st.updateLogged = true
		fleetHBLogf("info: the fleet sent an update directive. This daemon does not apply remote updates. Ignored")
	}
}

type fleetHBInlineProof struct {
	V        int    `json:"v"`
	IssuedAt int64  `json:"issued_at"`
	Sig      string `json:"sig"`
}

const fleetHBProofRenewAfter = 24 * time.Hour

func fleetHBProofFresh(jwt string) bool {
	state, issuedAt := config.FleetTrustProofState(jwt)
	if state != config.FleetTrustVerified {
		return false
	}
	age := time.Since(time.UnixMilli(issuedAt))
	return age >= 0 && age < fleetHBProofRenewAfter
}

const fleetHBProofLogEvery = time.Hour

var fleetHBProofLogAt atomic.Int64

func fleetHBRefreshProof(st *fleetHBState, jwt, agentID string) {
	if fleetHBFPRefused(st, agentID) {
		return
	}
	err := config.FetchFleetTrustProof(fleetHeartbeatBaseURL(), jwt, "heartbeat")
	if err == nil {
		fleetHBProofLogAt.Store(0)
		return
	}
	now := time.Now()
	last := fleetHBProofLogAt.Load()
	if last != 0 && now.Sub(time.Unix(last, 0)) < fleetHBProofLogEvery {
		return
	}
	fleetHBProofLogAt.Store(now.Unix())
	fleetHBLogf("warn: no fleet trust proof, so fleet management is off (next tick retries): %v", err)
}

func fleetHBStoreJWT(st *fleetHBState, oldJWT, agentID, orgID, newJWT string, inline *fleetHBInlineProof) (stored, writeFailed bool) {
	if !fleetHBRotatedJWTAcceptable(st, oldJWT, agentID, orgID, newJWT) {
		return false, false
	}
	if err := atomicWriteFile0600Daemon(fleetHeartbeatJWTPath(), []byte(newJWT)); err != nil {
		fleetHBLogf("warn: could not write the rotated JWT: %v", err)
		return false, true
	}
	if st.fpRefusedAgent == agentID {
		st.fpRefusedJWT = newJWT
	}
	if inline != nil &&
		config.StoreFleetTrustProof(newJWT, inline.V, inline.IssuedAt, inline.Sig, "heartbeat") == nil {
		fleetHBProofLogAt.Store(0)
		return true, false
	}
	fleetHBRefreshProof(st, newJWT, agentID)
	return true, false
}

func fleetHBRotatedJWTAcceptable(st *fleetHBState, oldJWT, agentID, orgID, newJWT string) bool {
	if st.stopped() {
		fleetHBLogf("info: the daemon is stopping, discarding the rotated JWT")
		return false
	}
	newSub, newOrg := fleetHeartbeatClaims(newJWT)
	if newSub == "" {
		fleetHBLogf("warn: rotated JWT in the response is malformed, keeping the old JWT")
		return false
	}
	if newSub != agentID || orgID == "" || newOrg != orgID {
		fleetHBLogf("warn: rotated JWT has a different agent or org claim, keeping the old JWT")
		return false
	}
	if fleetHBReadJWT() != oldJWT {
		fleetHBLogf("info: agent.jwt changed during the request, discarding the rotated JWT")
		return false
	}
	return true
}

func fleetHBRevokedOnce(st *fleetHBState, jwt, why string) fleetHBOutcome {
	st.failures = 0
	st.revokedJWT = jwt
	fleetHBLogf("warn: %s. This agent no longer receives fleet updates. Re-enroll: "+
		"run `ssg fleet unenroll --local-only`, then `ssg fleet enroll`", why)
	return fleetHBRevoked
}

const fleetManageProbeCommand = "ssg rule sync"

func (d *Daemon) fleetManageEnv() fleetmanage.Env {
	return fleetmanage.Env{
		HTTP:     fleetmanage.NewClient(fleetHeartbeatBaseURL, fleetHBReadJWT),
		DB:       d.database,
		ApplyMu:  &d.rulesApplyMu,
		Reload:   d.fleetManageReload,
		Logf:     fleetHBLogf,
		StateDir: fleetmanage.DefaultStateDir(),
		Probe:    d.fleetManageProbe,
	}
}

func (d *Daemon) fleetManager() *fleetmanage.Manager {
	d.fleetMgrMu.Lock()
	defer d.fleetMgrMu.Unlock()
	if d.fleetMgr == nil {
		d.fleetMgr = fleetmanage.NewManager(d.fleetManageEnv())
	}
	return d.fleetMgr
}

func (d *Daemon) startFleetManage() {
	d.fleetManager().Start(context.Background())
}

func (d *Daemon) stopFleetManage() {
	d.fleetMgrMu.Lock()
	m := d.fleetMgr
	d.fleetMgrMu.Unlock()
	m.Stop()
}

func (d *Daemon) fleetManageSnapshot(agentID, orgID string) (raw json.RawMessage) {
	defer func() {
		if p := recover(); p != nil {
			fleetHBLogf("warn: manage snapshot failed: %v", p)
			raw = nil
		}
	}()
	return d.fleetManager().Snapshot(agentID, orgID)
}

func (d *Daemon) fleetManageReconcile(st *fleetHBState, agentID, orgID string, manage json.RawMessage) (poll time.Duration) {
	defer func() {
		if p := recover(); p != nil {
			fleetHBLogf("warn: manage reconcile failed: %v", p)
			poll = 0
		}
	}()
	ctx, cancel := context.WithTimeout(st.context(), 5*time.Minute)
	defer cancel()
	m := d.fleetManager()
	poll = m.Reconcile(ctx, agentID, orgID, manage)
	m.ProbePublisher(ctx, agentID, orgID)
	return poll
}

func (d *Daemon) fleetManageReload() {
	d.forceReload()
}

func (d *Daemon) fleetManageProbe() error {
	if d.eval == nil {
		return errors.New("no evaluator")
	}
	if degraded, reason := d.isDegradedWithReason(""); degraded {
		return fmt.Errorf("engine is degraded (%s)", reason)
	}
	input, _ := json.Marshal(map[string]string{"command": fleetManageProbeCommand})
	res, matched, err := d.eval.Eval("Bash", input, 0, false)
	if err != nil {
		return fmt.Errorf("probe eval failed: %w", err)
	}
	if !matched || res == nil || res.Decision != wire.Block {
		return errors.New("the kernel probe was not denied")
	}
	return nil
}
