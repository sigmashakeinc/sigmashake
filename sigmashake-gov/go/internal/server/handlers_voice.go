package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/secrets"
	"github.com/sigmashakeinc/ssg-go/internal/voicesettings"
)

var voiceStore = voicesettings.New()

var voiceBridgeWG sync.WaitGroup

func WaitForVoiceBridges() { voiceBridgeWG.Wait() }

var (
	voiceResolveSecret    = secrets.Resolve
	voiceRuntimeSupported = true
	voiceProbeUpstream    = probeHostedVoiceUpstream
	voiceBeforeReady      = func() {}
	voiceNow              = time.Now
	voiceSettingsTicker   = func() (<-chan time.Time, func()) {
		t := time.NewTicker(30 * time.Second)
		return t.C, t.Stop
	}
)

var errVoiceStale = errors.New("voice bridge snapshot is stale")

var voiceFloor = &s2sFloor{}

type s2sFloor struct {
	mu      sync.Mutex
	gen     uint64
	active  bool
	closeFn func()
}

func (f *s2sFloor) acquire(closeFn func()) (uint64, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prev := f.closeFn
	f.gen++
	f.active = true
	f.closeFn = closeFn
	return f.gen, prev
}

func (f *s2sFloor) release(gen uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gen == gen {
		f.active = false
		f.closeFn = nil
	}
}

func (r *Router) registerVoice() {
	r.mux.HandleFunc("GET /api/voice/s2s", r.handleVoiceS2SBridge)
	r.mux.HandleFunc("GET /api/voice/s2s/status", r.handleVoiceS2SStatus)
	r.mux.HandleFunc("GET /api/voice/s2s/settings", r.handleVoiceS2SGetSettings)
	r.mux.HandleFunc("POST /api/voice/s2s/settings", r.handleVoiceS2SSetSettings)
}

type voiceStatusEval struct {
	mode     s2sMode
	eligible bool
	reason   string
}

type voiceProbeResult struct {
	ok     bool
	reason string
}

func (r *Router) handleVoiceS2SStatus(w http.ResponseWriter, req *http.Request) {
	body, status := voiceStatusPolled(req.Context())
	if status != http.StatusOK {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, status, body)
}

func voiceStatusWithRetry(ctx context.Context) (map[string]any, int) {
	return voiceStatusWithProbe(ctx, voiceProbeUpstream)
}

func (r *Router) startVoiceWarmOutsideTests() {
	if testing.Testing() {
		return
	}
	r.tokenomicsGo(func(ctx context.Context) {
		wctx, cancel := context.WithTimeout(ctx, statsVoiceRelaySetupTimeout)
		defer cancel()
		_, _ = voiceStatusPolled(wctx)
	})
}

func voiceStatusPolled(ctx context.Context) (map[string]any, int) {
	return voiceStatusWithProbe(ctx, voiceProbeCached)
}

var voiceProbeFresh = 10 * time.Second

var voiceProbeStaleMax = time.Minute

var voiceProbeNow = time.Now

const voiceProbeCacheMaxKeys = 16

type voiceProbeEntry struct {
	res        voiceProbeResult
	at         time.Time
	refreshing bool
}

var voiceProbeCache = struct {
	mu sync.Mutex
	m  map[string]*voiceProbeEntry
}{m: map[string]*voiceProbeEntry{}}

func voiceProbeCached(ctx context.Context, st voicesettings.State) voiceProbeResult {
	if voiceProbeFresh <= 0 {
		return voiceProbeUpstream(ctx, st)
	}
	key := st.Endpoint
	now := voiceProbeNow()
	voiceProbeCache.mu.Lock()
	if e := voiceProbeCache.m[key]; e != nil {
		age := now.Sub(e.at)
		if age < voiceProbeFresh {
			res := e.res
			voiceProbeCache.mu.Unlock()
			return res
		}
		if age < voiceProbeStaleMax {
			res := e.res
			if !e.refreshing {
				e.refreshing = true
				go voiceProbeRefresh(key, st)
			}
			voiceProbeCache.mu.Unlock()
			return res
		}
	}
	voiceProbeCache.mu.Unlock()
	res := voiceProbeUpstream(ctx, st)
	if ctx.Err() == nil {
		voiceProbeStore(key, res)
	}
	return res
}

func voiceProbeRefresh(key string, st voicesettings.State) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var res voiceProbeResult
	finished := false
	defer func() {
		_ = recover()
		if finished {
			voiceProbeStore(key, res)
			return
		}
		voiceProbeCache.mu.Lock()
		if e := voiceProbeCache.m[key]; e != nil {
			e.refreshing = false
		}
		voiceProbeCache.mu.Unlock()
	}()
	res = voiceProbeUpstream(ctx, st)
	finished = true
}

func voiceProbeStore(key string, res voiceProbeResult) {
	voiceProbeCache.mu.Lock()
	defer voiceProbeCache.mu.Unlock()
	if voiceProbeCache.m[key] == nil && len(voiceProbeCache.m) >= voiceProbeCacheMaxKeys {
		voiceProbeCache.m = map[string]*voiceProbeEntry{}
	}
	voiceProbeCache.m[key] = &voiceProbeEntry{res: res, at: voiceProbeNow()}
}

func voiceProbeCacheReset() {
	voiceProbeCache.mu.Lock()
	voiceProbeCache.m = map[string]*voiceProbeEntry{}
	voiceProbeCache.mu.Unlock()
}

func voiceStatusWithProbe(ctx context.Context, probeFn func(context.Context, voicesettings.State) voiceProbeResult) (map[string]any, int) {
	for attempt := 0; attempt < 2; attempt++ {
		var snap0 voicesettings.State
		var epoch0 uint64
		_ = voiceStore.RLockedSnapshot(func(st voicesettings.State, epoch uint64) error {
			snap0, epoch0 = st, epoch
			return nil
		})
		eval0 := evaluateVoiceStatus(snap0)
		probe := voiceProbeResult{ok: true}
		if eval0.eligible && eval0.mode == s2sModeHosted {
			probe = probeFn(ctx, snap0)
		}

		var snap1 voicesettings.State
		var epoch1 uint64
		_ = voiceStore.RLockedSnapshot(func(st voicesettings.State, epoch uint64) error {
			snap1, epoch1 = st, epoch
			return nil
		})
		if epoch1 != epoch0 {
			continue
		}
		eval1 := evaluateVoiceStatus(snap1)
		return voiceStatusJSON(snap1, eval1, probe), http.StatusOK
	}
	return nil, http.StatusServiceUnavailable
}

func evaluateVoiceStatus(st voicesettings.State) voiceStatusEval {
	if strings.TrimSpace(st.Endpoint) == "" {
		return voiceStatusEval{reason: string(voiceUpstreamUnconfigured)}
	}
	mode, _, valid := classifyS2SEndpoint(st)
	e := voiceStatusEval{mode: mode}
	if !valid {
		e.reason = string(voiceInvalidConfiguration)
		return e
	}
	if !st.Enabled {
		e.reason = string(voiceDisabled)
		return e
	}
	if mode == s2sModeDirect {
		cred, err := voiceResolveSecret(st.SecretName)
		if err != nil || strings.TrimSpace(cred) == "" {
			e.reason = string(voiceDirectCredentialsMissing)
			return e
		}
	}
	e.eligible = true
	return e
}

func voiceStatusJSON(st voicesettings.State, eval voiceStatusEval, probe voiceProbeResult) map[string]any {
	available := eval.eligible && probe.ok && voiceRuntimeSupported
	reason := eval.reason
	if reason == "" && !probe.ok {
		reason = probe.reason
	}
	if reason == "" && !voiceRuntimeSupported {
		reason = "runtime_unsupported"
	}
	m := map[string]any{
		"configured":  eval.mode != s2sModeInvalid,
		"enabled":     st.Enabled,
		"eligible":    eval.eligible,
		"available":   available,
		"talkback":    st.Talkback,
		"model":       st.Model,
		"endpointSet": strings.TrimSpace(st.Endpoint) != "",
	}
	if !available && reason != "" {
		m["unavailableReason"] = reason
	}
	return m
}

const voiceProbeTimeout = 5 * time.Second

func voiceProbeHTTPClient() *http.Client {
	return outboundGuardedClient(voiceProbeTimeout)
}

func probeHostedVoiceUpstream(ctx context.Context, st voicesettings.State) voiceProbeResult {
	u, _, ok := secureEndpoint(st.Endpoint)
	if !ok {
		return voiceProbeResult{reason: "upstream_unreachable"}
	}
	scheme := "https"
	if strings.EqualFold(u.Scheme, "ws") {
		scheme = "http"
	}
	healthURL := (&url.URL{Scheme: scheme, Host: u.Host, Path: "/health"}).String()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return voiceProbeResult{reason: "upstream_unreachable"}
	}
	client := voiceProbeHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return voiceProbeResult{reason: "upstream_unreachable"}
	}
	defer resp.Body.Close()
	return voiceProbeReadHealth(resp)
}

func voiceProbeReadHealth(resp *http.Response) voiceProbeResult {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
		return voiceProbeResult{reason: "upstream_unreachable"}
	}
	var body struct {
		OK         *bool `json:"ok"`
		Configured *bool `json:"configured"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if dec.Decode(&body) != nil || body.OK == nil || body.Configured == nil {
		return voiceProbeResult{reason: "probe_failed"}
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return voiceProbeResult{reason: "probe_failed"}
	}
	if !*body.OK {
		return voiceProbeResult{reason: "upstream_unreachable"}
	}
	if !*body.Configured {
		return voiceProbeResult{reason: "upstream_unconfigured"}
	}
	return voiceProbeResult{ok: true}
}

func (r *Router) handleVoiceS2SGetSettings(w http.ResponseWriter, req *http.Request) {
	st := voiceStore.Get()
	writeJSON(w, http.StatusOK, voiceSettingsJSON(st))
}

type voiceSettingsRequest struct {
	Enabled           *bool   `json:"enabled"`
	Model             *string `json:"model"`
	Talkback          *string `json:"talkback"`
	TurnMode          *string `json:"turnMode"`
	InputSampleRate   *int    `json:"inputSampleRate"`
	OutputSampleRate  *int    `json:"outputSampleRate"`
	SessionMaxSeconds *int    `json:"sessionMaxSeconds"`
}

func (r *Router) handleVoiceS2SSetSettings(w http.ResponseWriter, req *http.Request) {
	raw, ok := voiceReadSettingsObject(req)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	if voiceHasProtectedKey(raw) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "protected voice settings are operator-managed and cannot be changed through this API",
		})
		return
	}
	body, ok := voiceParseSettingsRequest(raw)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}

	stored, err := voiceStore.Update(func(st voicesettings.State) (voicesettings.State, error) {
		return body.applyTo(st), nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to persist settings"})
		return
	}
	statusBody, statusCode := voiceStatusWithRetry(req.Context())
	if statusCode != http.StatusOK {
		w.WriteHeader(statusCode)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"settings": voiceSettingsJSON(stored),
		"status":   statusBody,
	})
}

func voiceReadSettingsObject(req *http.Request) (map[string]json.RawMessage, bool) {
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(io.LimitReader(req.Body, 1<<20))
	if err := dec.Decode(&raw); err != nil || raw == nil {
		return nil, false
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return raw, true
}

func voiceHasProtectedKey(raw map[string]json.RawMessage) bool {
	for key := range raw {
		for _, protected := range []string{"endpoint", "secretName", "nvcfFunctionId", "direct"} {
			if strings.EqualFold(key, protected) {
				return true
			}
		}
	}
	return false
}

func voiceParseSettingsRequest(raw map[string]json.RawMessage) (voiceSettingsRequest, bool) {
	var body voiceSettingsRequest
	encoded, err := json.Marshal(raw)
	if err != nil {
		return body, false
	}
	if err := json.Unmarshal(encoded, &body); err != nil {
		return body, false
	}
	return body, true
}

func (b voiceSettingsRequest) applyTo(st voicesettings.State) voicesettings.State {
	if b.Enabled != nil {
		st.Enabled = *b.Enabled
	}
	if b.Model != nil {
		st.Model = strings.TrimSpace(*b.Model)
	}
	if b.Talkback != nil {
		st.Talkback = strings.TrimSpace(*b.Talkback)
	}
	if b.TurnMode != nil {
		st.TurnMode = strings.TrimSpace(*b.TurnMode)
	}
	if b.InputSampleRate != nil {
		st.InputSampleRate = *b.InputSampleRate
	}
	if b.OutputSampleRate != nil {
		st.OutputSampleRate = *b.OutputSampleRate
	}
	if b.SessionMaxSeconds != nil {
		st.SessionMaxSeconds = *b.SessionMaxSeconds
	}
	return st
}

func voiceSettingsJSON(st voicesettings.State) map[string]any {
	return map[string]any{
		"enabled":           st.Enabled,
		"endpoint":          st.Endpoint,
		"secretName":        st.SecretName,
		"nvcfFunctionId":    st.NvcfFunctionId,
		"direct":            st.Direct,
		"model":             st.Model,
		"talkback":          st.Talkback,
		"turnMode":          st.TurnMode,
		"inputSampleRate":   st.InputSampleRate,
		"outputSampleRate":  st.OutputSampleRate,
		"sessionMaxSeconds": st.SessionMaxSeconds,
	}
}

const dashboardCopilotInstructions = "You are the voice copilot for the SigmaShake governance dashboard. " +
	"The user speaks commands to navigate and control the dashboard. Keep spoken replies to one short " +
	"confirmation sentence — the dashboard performs the action itself from the transcript. Never read " +
	"long lists aloud. This is one continuous session; never say goodbye or any sign-off."

type voiceBound struct {
	state            voicesettings.State
	epoch            uint64
	mode             s2sMode
	endpointOrigin   string
	credentialDigest [sha256.Size]byte
	directCredential string
}

func prepareVoiceBound() (voiceBound, voiceErrorCode) {
	var bound voiceBound
	_ = voiceStore.RLockedSnapshot(func(st voicesettings.State, epoch uint64) error {
		bound.state, bound.epoch = st, epoch
		return nil
	})
	if strings.TrimSpace(bound.state.Endpoint) == "" {
		return voiceBound{}, voiceUpstreamUnconfigured
	}
	mode, origin, valid := classifyS2SEndpoint(bound.state)
	bound.mode, bound.endpointOrigin = mode, origin
	if !valid {
		return voiceBound{}, voiceInvalidConfiguration
	}
	if !bound.state.Enabled {
		return voiceBound{}, voiceDisabled
	}
	credential := ""
	if mode == s2sModeDirect {
		resolved, err := voiceResolveSecret(bound.state.SecretName)
		if err != nil || strings.TrimSpace(resolved) == "" {
			return voiceBound{}, voiceDirectCredentialsMissing
		}
		bound.directCredential = resolved
		credential = resolved
	}
	bound.credentialDigest = sha256.Sum256([]byte(credential))
	return bound, ""
}

var openBoundVoiceUpstream = openBoundVoiceUpstreamDial

func openBoundVoiceUpstreamDial(ctx context.Context, bound voiceBound) (*upstreamConn, error) {
	pending, err := s2sConnectEndpoint(ctx, bound.state.Endpoint)
	if err != nil {
		return nil, err
	}
	err = voiceStore.RLockedSnapshot(func(st voicesettings.State, epoch uint64) error {
		mode, origin, valid := classifyS2SEndpoint(st)
		if !valid || epoch != bound.epoch || mode != bound.mode || origin != bound.endpointOrigin {
			return errVoiceStale
		}
		bearer := bound.directCredential
		if sha256.Sum256([]byte(bearer)) != bound.credentialDigest {
			return errVoiceStale
		}
		return pending.writeUpgradeRequestChecked2s(bearer, st, mode)
	})
	if err != nil {
		pending.close()
		return nil, err
	}
	return pending.finishUpgrade(bound.state, dashboardCopilotInstructions)
}

const voiceDialMaxAttempts = 3

var voiceDialRetryBackoff = []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second}

var voiceAfterDelay = time.After

func voiceRetryableDialCode(code voiceErrorCode) bool {
	switch code {
	case voiceUpstreamUnavailable, voiceUpstreamDialFailed:
		return true
	default:
		return false
	}
}

func openBoundVoiceUpstreamWithColdStartRetry(
	ctx context.Context, bound voiceBound, ws *wsServerConn,
) (*upstreamConn, error) {
	var lastErr error
	for attempt := 1; attempt <= voiceDialMaxAttempts; attempt++ {
		up, err := openBoundVoiceUpstream(ctx, bound)
		if err == nil {
			return up, nil
		}
		lastErr = err
		if errors.Is(err, errVoiceStale) {
			return nil, err
		}
		if !voiceRetryableDialCode(voiceCodeFromError(err)) || attempt == voiceDialMaxAttempts {
			return nil, err
		}
		_ = ws.writeText(controlJSON("phase", "phase", "warming"))
		backoff := voiceDialRetryBackoff[len(voiceDialRetryBackoff)-1]
		if idx := attempt - 1; idx < len(voiceDialRetryBackoff) {
			backoff = voiceDialRetryBackoff[idx]
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-voiceAfterDelay(backoff):
		}
	}
	return nil, lastErr
}

func currentVoiceBridgeFailure() voiceErrorCode {
	eval := evaluateVoiceStatus(voiceStore.Get())
	if eval.reason != "" {
		return voiceErrorCode(eval.reason)
	}
	return voiceUpstreamDialFailed
}

func fatalVoiceControl(code voiceErrorCode) []byte {
	b, _ := json.Marshal(map[string]any{
		"type":  "error",
		"code":  string(code),
		"fatal": true,
	})
	return b
}

func (r *Router) handleVoiceS2SBridge(w http.ResponseWriter, req *http.Request) {
	voiceBridgeWG.Add(1)
	defer voiceBridgeWG.Done()

	if !isLoopbackRemote(req.RemoteAddr) {
		http.Error(w, "loopback only", http.StatusForbidden)
		return
	}

	ws, err := acceptWebSocket(w, req)
	if err != nil {
		http.Error(w, "expected a WebSocket upgrade", http.StatusBadRequest)
		return
	}
	defer ws.close()
	defer watchLiveWSUntilReturn(ws, req)()

	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()

	bound, up, ok := openVoiceBridgeUpstream(ctx, ws)
	if !ok {
		return
	}
	bound.directCredential = ""
	defer up.close()

	voiceBeforeReady()
	if !voiceWriteReady(ws, bound) {
		return
	}

	r.runVoiceBridge(ctx, cancel, bound, ws, up)
}

func openVoiceBridgeUpstream(ctx context.Context, ws *wsServerConn) (bound voiceBound, up *upstreamConn, ok bool) {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		var code voiceErrorCode
		bound, code = prepareVoiceBound()
		if code != "" {
			_ = ws.writeText(fatalVoiceControl(code))
			return bound, nil, false
		}
		up, err = openBoundVoiceUpstreamWithColdStartRetry(ctx, bound, ws)
		if errors.Is(err, errVoiceStale) {
			if attempt == 0 {
				continue
			}
			_ = ws.writeText(fatalVoiceControl(voiceUpstreamDialFailed))
			return bound, nil, false
		}
		if err != nil {
			_ = ws.writeText(fatalVoiceControl(voiceCodeFromError(err)))
			return bound, nil, false
		}
		break
	}
	if up == nil {
		_ = ws.writeText(fatalVoiceControl(voiceUpstreamDialFailed))
		return bound, nil, false
	}
	return bound, up, true
}

func voiceWriteReady(ws *wsServerConn, bound voiceBound) bool {
	err := voiceStore.RLockedSnapshot(func(_ voicesettings.State, epoch uint64) error {
		if epoch != bound.epoch {
			return errVoiceStale
		}
		return ws.writeReadyChecked2s()
	})
	if err != nil {
		code := voiceCodeFromError(err)
		if errors.Is(err, errVoiceStale) {
			code = currentVoiceBridgeFailure()
		}
		_ = ws.writeText(fatalVoiceControl(code))
		return false
	}
	return true
}

func (r *Router) runVoiceBridge(ctx context.Context, cancel context.CancelFunc, bound voiceBound, ws *wsServerConn, up *upstreamConn) {
	gen, supersede := voiceFloor.acquire(func() { up.close(); ws.close(); cancel() })
	if supersede != nil {
		supersede()
	}
	defer voiceFloor.release(gen)

	maxSecs := bound.state.SessionMaxSeconds
	if maxSecs <= 0 {
		maxSecs = voicesettings.DefaultSessionMaxSeconds
	}
	rotation := time.NewTimer(time.Duration(maxSecs) * time.Second)
	defer rotation.Stop()
	go voiceRotationWatch(ctx, cancel, rotation, ws, up)

	var fatalOnce sync.Once
	fatal := func(code voiceErrorCode) {
		fatalOnce.Do(func() {
			_ = ws.writeText(fatalVoiceControl(code))
			up.close()
			ws.close()
			cancel()
		})
	}

	store := voiceStore
	newTicker := voiceSettingsTicker

	var wg sync.WaitGroup
	wg.Add(3)

	go func() {
		defer wg.Done()
		defer cancel()
		defer up.close()
		r.relayBrowserToUpstream(ctx, bound.state, ws, up)
	}()

	go func() {
		defer wg.Done()
		defer cancel()
		defer ws.close()
		r.relayUpstreamToBrowser(ctx, ws, up, fatal)
	}()

	go func() {
		defer wg.Done()
		voiceSettingsWatch(ctx, store, newTicker, bound, fatal)
	}()

	wg.Wait()
}

func voiceRotationWatch(ctx context.Context, cancel context.CancelFunc, rotation *time.Timer, ws *wsServerConn, up *upstreamConn) {
	select {
	case <-rotation.C:
		_ = ws.writeText(controlJSON("phase", "phase", "rotating"))
		cancel()
		up.close()
		ws.close()
	case <-ctx.Done():
	}
}

func voiceSettingsWatch(ctx context.Context, store *voicesettings.Store, newTicker func() (<-chan time.Time, func()), bound voiceBound, fatal func(voiceErrorCode)) {
	ch, stop := newTicker()
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			code, failed := voiceSettingsFailure(store, bound)
			if !failed {
				continue
			}
			fatal(code)
			return
		}
	}
}

func voiceSettingsFailure(store *voicesettings.Store, bound voiceBound) (voiceErrorCode, bool) {
	err := store.RLockedSnapshot(func(_ voicesettings.State, epoch uint64) error {
		if epoch != bound.epoch {
			return errVoiceStale
		}
		return nil
	})
	if err == nil {
		return "", false
	}
	if errors.Is(err, errVoiceStale) {
		return currentVoiceBridgeFailure(), true
	}
	return voiceCodeFromError(err), true
}

func (r *Router) relayBrowserToUpstream(ctx context.Context, st voicesettings.State, ws *wsServerConn, up *upstreamConn) {
	for {
		if ctx.Err() != nil {
			return
		}
		msg, err := ws.readMessage()
		if err != nil {
			return
		}
		switch msg.opcode {
		case wsOpBinary:
			if err := up.appendAudio(msg.data); err != nil {
				return
			}
		case wsOpText:
			if err := r.handleBrowserControl(st, ws, up, msg.data); err != nil {
				return
			}
		}
	}
}

type browserControl struct {
	Type  string `json:"type"`
	Audio string `json:"audio"`
}

func (r *Router) handleBrowserControl(st voicesettings.State, ws *wsServerConn, up *upstreamConn, data []byte) error {
	var c browserControl
	if err := json.Unmarshal(data, &c); err != nil {
		return nil
	}
	switch c.Type {
	case "commit":
		return up.commit(st.TurnMode)
	case "append":
		return up.appendPCM16Base64(c.Audio)
	case "response":
		return up.createResponse()
	case "ping":
		return ws.writeText(controlJSON("pong"))
	default:
		return nil
	}
}

func (r *Router) relayUpstreamToBrowser(ctx context.Context, ws *wsServerConn, up *upstreamConn, fatal func(voiceErrorCode)) {
	for {
		if ctx.Err() != nil {
			return
		}
		ev, err := up.readEvent()
		if err != nil {
			return
		}
		if !voiceForwardUpstreamControl(ws, classifyUpstreamEvent(ev), fatal) {
			return
		}
	}
}

func voiceForwardUpstreamControl(ws *wsServerConn, ctrl upstreamControl, fatal func(voiceErrorCode)) bool {
	if len(ctrl.audioF32) > 0 {
		if err := ws.writeBinary(ctrl.audioF32); err != nil {
			return false
		}
	}
	switch ctrl.kind {
	case "user_transcript", "agent_transcript":
		if ctrl.text != "" {
			if err := ws.writeText(controlJSON(ctrl.kind, "text", ctrl.text)); err != nil {
				return false
			}
		}
	case "phase":
		if err := ws.writeText(controlJSON("phase", "phase", ctrl.phase)); err != nil {
			return false
		}
	case "error":
		fatal(voiceUpstreamSessionError)
		return false
	}
	return true
}

func controlJSON(t string, kv ...string) []byte {
	m := map[string]any{"type": t}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return b
}

func isLoopbackRemote(remoteAddr string) bool {
	if remoteAddr == "" {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return true
	}
	return ip.IsLoopback()
}
