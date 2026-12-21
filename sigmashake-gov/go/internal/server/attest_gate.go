package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type attestState struct {
	auth             attestAuthority
	peerOf           func(net.Conn) (config.PeerProcess, error)
	startOf          func(pid uint32) (uint64, error)
	sockMu           sync.Mutex
	sock             *attestListener
	preMAC           attestDenyBucket
	postMAC          attestDenyBucket
	mintDeny         attestDenyBucket
	evidenceMintDeny attestDenyBucket
	statusMintDeny   attestDenyBucket
}

const (
	attestPreMACBurst  = 10
	attestPreMACRefill = 10 * time.Second
)

type attestDenyBucket struct {
	mu         sync.Mutex
	tokens     float64
	last       time.Time
	started    bool
	suppressed int
}

func (b *attestDenyBucket) allow(now time.Time) (ok bool, dropped int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.started {
		b.started, b.tokens, b.last = true, attestPreMACBurst, now
	}
	if el := now.Sub(b.last); el > 0 {
		b.tokens += float64(el) / float64(attestPreMACRefill)
		if b.tokens > attestPreMACBurst {
			b.tokens = attestPreMACBurst
		}
		b.last = now
	}
	if b.tokens >= 1 {
		b.tokens--
		dropped, b.suppressed = b.suppressed, 0
		return true, dropped
	}
	b.suppressed++
	return false, 0
}

func (s *attestState) peerFn() func(net.Conn) (config.PeerProcess, error) {
	if s.peerOf != nil {
		return s.peerOf
	}
	return config.PeerProcessOf
}

func (s *attestState) startFn() func(uint32) (uint64, error) {
	if s.startOf != nil {
		return s.startOf
	}
	return config.ProcessStart
}

type attestPeerInfo struct {
	p   config.PeerProcess
	err error
}

type (
	attestPeerCtxKey    struct{}
	attestClaimsCtxKey  struct{}
	attestOutcomeCtxKey struct{}
)

func withAttestPeer(ctx context.Context, info attestPeerInfo) context.Context {
	return context.WithValue(ctx, attestPeerCtxKey{}, info)
}

func attestPeerFrom(ctx context.Context) (attestPeerInfo, bool) {
	info, ok := ctx.Value(attestPeerCtxKey{}).(attestPeerInfo)
	return info, ok
}

func attestClaimsFrom(ctx context.Context) (attestClaims, bool) {
	c, ok := ctx.Value(attestClaimsCtxKey{}).(attestClaims)
	return c, ok
}

type attestOutcome struct {
	feature string
	jti     string
	code    string
	auditID string
}

func attestOutcomeFrom(ctx context.Context) *attestOutcome {
	if o, ok := ctx.Value(attestOutcomeCtxKey{}).(*attestOutcome); ok {
		return o
	}
	return &attestOutcome{}
}

func attestRefuse(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]any{"ok": false, "code": code, "error": code})
}

func (r *Router) attestAuditRow(pattern string, pid uint32, feature, jti, decision, code, auditID string) {
	r.attestAuditRowN(pattern, pid, feature, jti, decision, code, auditID, 0)
}

func (r *Router) attestAuditRowN(pattern string, pid uint32, feature, jti, decision, code, auditID string, dropped int) {
	if r.rbacAudit == nil {
		return
	}
	if !validAttestFeature(feature) {
		feature = "-"
	}
	if !validAttestJTI(jti) {
		jti = "-"
	}
	if auditID == "" {
		auditID = "-"
	}
	remote := fmt.Sprintf("unix feature=%s jti=%s code=%s audit=%s", feature, jti, code, auditID)
	if dropped > 0 {
		remote += fmt.Sprintf(" suppressed=%d", dropped)
	}
	method, class := attestAuditShape(pattern)
	r.rbacAudit(rbacDecision{
		TS:          r.now().UnixMilli(),
		PrincipalID: fmt.Sprintf("attest:pid=%d", pid),
		Role:        roleAttest,
		Method:      method,
		Pattern:     pattern,
		Class:       class,
		Decision:    decision,
		Remote:      remote,
	})
}

func attestAuditShape(pattern string) (string, routeClass) {
	if pattern == statusUsePattern {
		return http.MethodGet, classRead
	}
	return http.MethodPost, classExec
}

type attestStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *attestStatusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *attestStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (r *Router) attestAudited(pattern string, inner http.HandlerFunc) http.HandlerFunc {
	return r.attestAuditedLimited(pattern, inner, nil)
}

func (r *Router) attestAuditedLimited(pattern string, inner http.HandlerFunc, denyBucket *attestDenyBucket) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		out := &attestOutcome{}
		if c, ok := attestClaimsFrom(req.Context()); ok {
			out.feature, out.jti = c.Feature, c.JTI
		}
		req = req.WithContext(context.WithValue(req.Context(), attestOutcomeCtxKey{}, out))
		sw := &attestStatusWriter{ResponseWriter: w}
		inner(sw, req)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		decision, code := attestAuditVerdict(status, out.code)
		info, _ := attestPeerFrom(req.Context())
		dropped := 0
		if denyBucket != nil && decision == rbacDeny {
			ok, d := denyBucket.allow(r.now())
			if !ok {
				return
			}
			dropped = d
		}
		r.attestAuditRowN(pattern, info.p.PID, out.feature, out.jti, decision, code, out.auditID, dropped)
	}
}

func attestAuditVerdict(status int, code string) (string, string) {
	decision := rbacAllow
	if status < 200 || status > 299 {
		decision = rbacDeny
		if code == "" {
			code = fmt.Sprintf("http_%d", status)
		}
	}
	if code == "" {
		code = "ok"
	}
	return decision, code
}

func attestPeerRefusal(info attestPeerInfo, hasPeer bool) (status int, code string, refused bool) {
	if hasPeer && info.err == nil {
		return 0, "", false
	}
	if errors.Is(info.err, config.ErrPeerUnsupported) {
		return http.StatusNotImplemented, attestCodeBindUnsupport, true
	}
	return http.StatusForbidden, attestCodeBindUnproven, true
}

func attestVerifyStatus(code string) int {
	switch code {
	case attestCodeUnavailable:
		return http.StatusServiceUnavailable
	case attestCodeWrongScope:
		return http.StatusForbidden
	}
	return http.StatusUnauthorized
}

func (r *Router) attestDeny(w http.ResponseWriter, req *http.Request, pid uint32, status int, code string, c attestClaims) {
	pattern := r.routePattern(req)
	if pattern == "" {
		pattern = "unmatched"
	}
	bucket := &r.attest.postMAC
	if c.JTI == "" {
		bucket = &r.attest.preMAC
	}
	if ok, dropped := bucket.allow(r.now()); ok {
		r.attestAuditRowN(pattern, pid, c.Feature, c.JTI, rbacDeny, code, "", dropped)
	}
	attestRefuse(w, status, code)
}

func (r *Router) attestBoundTo(p attestPeerInfo, claims attestClaims) bool {
	if p.p.PID != claims.PID || p.p.Start != claims.Start || !p.p.IsSelf() {
		return false
	}
	start, err := r.attest.startFn()(claims.PID)
	return err == nil && start == claims.Start
}

func (r *Router) attestGate(w http.ResponseWriter, req *http.Request, path string) (res authResult, handled, ok bool) {
	token := req.Header.Get(attestHeader)
	if token == "" {
		return authResult{}, false, false
	}
	info, hasPeer := attestPeerFrom(req.Context())
	deny := func(status int, code string, c attestClaims) (authResult, bool, bool) {
		r.attestDeny(w, req, info.p.PID, status, code, c)
		return authResult{}, true, false
	}
	scope, onUseRoute := attestScopeForPath(path)
	if !onUseRoute || req.Method != attestScopeMethod(scope) {
		return deny(http.StatusForbidden, attestCodeWrongScope, attestClaims{})
	}
	if status, code, refused := attestPeerRefusal(info, hasPeer); refused {
		return deny(status, code, attestClaims{})
	}
	key := deriveScopedKey(scope, r.ownerToken())
	claims, err := verifyScopedCredential(scope, key, r.attest.auth.boot(), token, r.now())
	if err != nil {
		code := attestErrCode(err)
		return deny(attestVerifyStatus(code), code, attestClaims{})
	}
	if !r.attestBoundTo(info, claims) {
		return deny(http.StatusForbidden, attestCodeWrongProcess, claims)
	}
	if scope == attestScopeStatus && claims.Feature != attestStatusFeature {
		return deny(http.StatusForbidden, attestCodeWrongFeature, claims)
	}
	if !r.attest.auth.consume(claims.JTI, claims.Exp, r.now()) {
		return deny(http.StatusUnauthorized, attestCodeReplayed, claims)
	}
	c := claims
	return authResult{
		authed:   true,
		explicit: true,
		attest:   &c,
		principal: principal{
			ID:     "attest:" + claims.JTI,
			Name:   fmt.Sprintf("attest:pid=%d", claims.PID),
			Role:   roleAttest,
			Source: principalSourceAttest,
		},
	}, true, true
}

func (r *Router) attestAdmit(w http.ResponseWriter, req *http.Request, auth authResult) (*http.Request, bool) {
	usePattern := attestUsePattern
	if auth.attest != nil {
		usePattern = attestScopeUsePattern(auth.attest.scope())
	}
	if auth.attest == nil || usePattern == "" || r.routePattern(req) != usePattern {
		info, _ := attestPeerFrom(req.Context())
		var c attestClaims
		if auth.attest != nil {
			c = *auth.attest
		}
		r.attestAuditRow(r.routePattern(req), info.p.PID, c.Feature, c.JTI, rbacDeny, attestCodeWrongScope, "")
		attestRefuse(w, http.StatusForbidden, attestCodeWrongScope)
		return req, false
	}
	return req.WithContext(context.WithValue(req.Context(), attestClaimsCtxKey{}, *auth.attest)), true
}

type attestBody struct {
	FeatureID string `json:"featureId"`
}

func attestReadBody(w http.ResponseWriter, req *http.Request) (attestBody, string) {
	var b attestBody
	req.Body = http.MaxBytesReader(w, req.Body, 4096)
	defer func() { _ = req.Body.Close() }()
	dec := json.NewDecoder(req.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		if strings.Contains(err.Error(), "unknown field") {
			return b, attestCodeUnexpectedBody
		}
		return b, attestCodeBadBody
	}
	if _, err := dec.Token(); err != io.EOF {
		return b, attestCodeBadBody
	}
	return b, ""
}

func (r *Router) postAttestMint(w http.ResponseWriter, req *http.Request) {
	r.mintScoped(attestScopeVerify, w, req)
}

func (r *Router) postEvidenceMint(w http.ResponseWriter, req *http.Request) {
	r.mintScoped(attestScopeEvidence, w, req)
}

func (r *Router) postStatusMint(w http.ResponseWriter, req *http.Request) {
	r.mintScoped(attestScopeStatus, w, req)
}

func (r *Router) mintScoped(scope string, w http.ResponseWriter, req *http.Request) {
	out := attestOutcomeFrom(req.Context())
	refuse := func(status int, code string) {
		out.code = code
		attestRefuse(w, status, code)
	}
	body, bad := attestMintBody(scope, w, req)
	if bad != "" {
		refuse(http.StatusBadRequest, bad)
		return
	}
	out.feature = body.FeatureID
	info, hasPeer := attestPeerFrom(req.Context())
	if status, code, refused := attestPeerRefusal(info, hasPeer); refused {
		refuse(status, code)
		return
	}
	if !info.p.IsSelf() {
		refuse(http.StatusForbidden, attestCodePeerNotSelf)
		return
	}
	key := deriveScopedKey(scope, r.ownerToken())
	boot := r.attest.auth.boot()
	jti := newAttestJTI()
	if len(key) == 0 || boot == "" || jti == "" {
		refuse(http.StatusServiceUnavailable, attestCodeUnavailable)
		return
	}
	now := r.now()
	if !r.attest.auth.allowMintFor(scope, now) {
		w.Header().Set("Retry-After", "60")
		refuse(http.StatusTooManyRequests, attestCodeRateLimited)
		return
	}
	claims := attestClaims{
		Exp:     now.Add(attestCredTTL).Unix(),
		JTI:     jti,
		PID:     info.p.PID,
		Start:   info.p.Start,
		Feature: body.FeatureID,
		Scope:   scope,
	}
	cred := mintAttestCredential(key, boot, claims)
	if cred == "" {
		refuse(http.StatusServiceUnavailable, attestCodeUnavailable)
		return
	}
	out.jti = jti
	writeMintReply(w, cred, claims)
}

func attestMintBody(scope string, w http.ResponseWriter, req *http.Request) (attestBody, string) {
	body, bad := attestReadBody(w, req)
	if bad == "" && (!validAttestFeature(body.FeatureID) || (scope == attestScopeStatus && body.FeatureID != attestStatusFeature)) {
		bad = attestCodeBadBody
	}
	return body, bad
}

func writeMintReply(w http.ResponseWriter, cred string, claims attestClaims) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"credential": cred,
		"featureId":  claims.Feature,
		"expiresAt":  claims.Exp * 1000,
		"ttlSec":     int(attestCredTTL.Seconds()),
	})
}

func (r *Router) attestMintHandler() http.HandlerFunc {
	return r.attestAuditedLimited(attestMintPattern, r.postAttestMint, &r.attest.mintDeny)
}

func (r *Router) evidenceMintHandler() http.HandlerFunc {
	return r.attestAuditedLimited(evidenceMintPattern, r.postEvidenceMint, &r.attest.evidenceMintDeny)
}

func (r *Router) statusMintHandler() http.HandlerFunc {
	return r.attestAuditedLimited(statusMintPattern, r.postStatusMint, &r.attest.statusMintDeny)
}
