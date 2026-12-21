package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	attestCredPrefix      = "ssg-attest-v1."
	attestCredKeyLabel    = "ssg-attest-auth-v1/hmac-key"
	attestCredTTL         = 15 * time.Minute
	attestHeader          = "X-SSG-Attest-Credential"
	roleAttest            = "attest"
	principalSourceAttest = "attest"
	attestFeatureMaxLen   = 80
	attestMintPerMinute   = 120
)

const (
	attestMintPath    = "/api/json/workspace/platform-parity/agent-attest/credential"
	attestUsePath     = "/api/json/workspace/platform-parity/agent-attest"
	attestMintPattern = "POST " + attestMintPath
	attestUsePattern  = "POST " + attestUsePath
)

const (
	evidenceMintPath    = "/api/json/workspace/platform-parity/agent-evidence/credential"
	evidenceUsePath     = "/api/json/workspace/platform-parity/agent-evidence"
	evidenceMintPattern = "POST " + evidenceMintPath
	evidenceUsePattern  = "POST " + evidenceUsePath
)

const (
	statusMintPath    = "/api/json/workspace/platform-parity/agent-status/credential"
	statusUsePath     = "/api/json/workspace/platform-parity/agent-status"
	statusMintPattern = "POST " + statusMintPath
	statusUsePattern  = "GET " + statusUsePath
)

const (
	attestScopeVerify   = "attest"
	attestScopeEvidence = "evidence"
	attestScopeStatus   = "status"

	evidenceCredPrefix   = "ssg-evidence-v1."
	evidenceCredKeyLabel = "ssg-evidence-auth-v1/hmac-key"

	statusCredPrefix   = "ssg-status-v1."
	statusCredKeyLabel = "ssg-status-auth-v1/hmac-key"

	attestStatusFeature = "status"
)

type attestScopeSpec struct {
	name      string
	prefix    string
	keyLabel  string
	macTag    string
	usePath   string
	useMethod string
}

var attestScopeTable = []attestScopeSpec{
	{attestScopeVerify, attestCredPrefix, attestCredKeyLabel, "ssg-attest-v1", attestUsePath, http.MethodPost},
	{attestScopeEvidence, evidenceCredPrefix, evidenceCredKeyLabel, "ssg-evidence-v1", evidenceUsePath, http.MethodPost},
	{attestScopeStatus, statusCredPrefix, statusCredKeyLabel, "ssg-status-v1", statusUsePath, http.MethodGet},
}

func attestScopeSpecOf(scope string) (attestScopeSpec, bool) {
	for _, sp := range attestScopeTable {
		if sp.name == scope {
			return sp, true
		}
	}
	return attestScopeSpec{}, false
}

func attestScopeUsePattern(scope string) string {
	sp, ok := attestScopeSpecOf(scope)
	if !ok {
		return ""
	}
	return sp.useMethod + " " + sp.usePath
}

func attestScopeMethod(scope string) string {
	sp, _ := attestScopeSpecOf(scope)
	return sp.useMethod
}

func attestScopeForPath(path string) (string, bool) {
	for _, sp := range attestScopeTable {
		if sp.usePath == path {
			return sp.name, true
		}
	}
	return "", false
}

func attestScopePrefix(scope string) string {
	sp, _ := attestScopeSpecOf(scope)
	return sp.prefix
}

const (
	attestCodeMalformed      = "attest_credential_malformed"
	attestCodeBadMAC         = "attest_credential_invalid"
	attestCodeExpired        = "attest_credential_expired"
	attestCodeReplayed       = "attest_credential_replayed"
	attestCodeWrongProcess   = "attest_wrong_process"
	attestCodeWrongScope     = "attest_wrong_scope"
	attestCodeWrongFeature   = "attest_wrong_feature"
	attestCodeBindUnproven   = "attest_bind_unproven"
	attestCodeBindUnsupport  = "attest_bind_unsupported"
	attestCodePeerNotSelf    = "attest_peer_not_self"
	attestCodeUnavailable    = "attest_unavailable"
	attestCodeRateLimited    = "attest_rate_limited"
	attestCodeBadBody        = "attest_bad_body"
	attestCodeUnexpectedBody = "attest_unexpected_field"
)

type attestClaims struct {
	Exp     int64
	JTI     string
	PID     uint32
	Start   uint64
	Feature string
	Scope   string
}

func (c attestClaims) scope() string {
	if c.Scope == "" {
		return attestScopeVerify
	}
	return c.Scope
}

func validAttestFeature(id string) bool {
	if id == "" || len(id) > attestFeatureMaxLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !attestFeatureByteOK(i, id[i]) {
			return false
		}
	}
	return true
}

func attestFeatureByteOK(i int, c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	case i > 0 && (c == '.' || c == '_' || c == '-'):
		return true
	}
	return false
}

func validAttestJTI(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

type attestKey []byte

func deriveAttestKey(dashboardToken string) attestKey {
	return deriveScopedKey(attestScopeVerify, dashboardToken)
}

func deriveScopedKey(scope, dashboardToken string) attestKey {
	sp, ok := attestScopeSpecOf(scope)
	if dashboardToken == "" || !ok {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(dashboardToken))
	_, _ = mac.Write([]byte(sp.keyLabel))
	return mac.Sum(nil)
}

func attestMAC(key attestKey, bootID string, c attestClaims) []byte {
	sp, _ := attestScopeSpecOf(c.scope())
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(sp.macTag + "\x00" + bootID + "\x00" +
		strconv.FormatInt(c.Exp, 10) + "\x00" + c.JTI + "\x00" +
		strconv.FormatUint(uint64(c.PID), 10) + "\x00" +
		strconv.FormatUint(c.Start, 10) + "\x00" + c.Feature))
	return mac.Sum(nil)
}

func mintAttestCredential(key attestKey, bootID string, c attestClaims) string {
	if _, known := attestScopeSpecOf(c.scope()); !known || len(key) == 0 || bootID == "" || !validAttestFeature(c.Feature) || !validAttestJTI(c.JTI) || c.PID == 0 || c.Start == 0 {
		return ""
	}
	if c.scope() == attestScopeStatus && c.Feature != attestStatusFeature {
		return ""
	}
	enc := base64.RawURLEncoding
	return attestScopePrefix(c.scope()) +
		strconv.FormatInt(c.Exp, 10) + "." + c.JTI + "." +
		strconv.FormatUint(uint64(c.PID), 10) + "." +
		strconv.FormatUint(c.Start, 10) + "." +
		enc.EncodeToString([]byte(c.Feature)) + "." +
		enc.EncodeToString(attestMAC(key, bootID, c))
}

type errAttest struct{ code string }

func (e errAttest) Error() string { return e.code }

func attestErrCode(err error) string {
	var ea errAttest
	if errors.As(err, &ea) {
		return ea.code
	}
	return attestCodeMalformed
}

func parseAttestCredential(token string) (attestClaims, []byte, error) {
	return parseScopedCredential(attestScopeVerify, token)
}

func parseScopedCredential(scope, token string) (attestClaims, []byte, error) {
	if err := checkCredentialPrefix(scope, token); err != nil {
		return attestClaims{}, nil, err
	}
	parts := strings.Split(strings.TrimPrefix(token, attestScopePrefix(scope)), ".")
	if len(parts) != 6 {
		return attestClaims{}, nil, errAttest{attestCodeMalformed}
	}
	claims, mac, ok := parseCredentialParts(parts)
	if !ok {
		return attestClaims{}, nil, errAttest{attestCodeMalformed}
	}
	if scope != attestScopeVerify {
		claims.Scope = scope
	}
	return claims, mac, nil
}

func checkCredentialPrefix(scope, token string) error {
	want := attestScopePrefix(scope)
	if want == "" {
		return errAttest{attestCodeMalformed}
	}
	for _, sp := range attestScopeTable {
		if sp.name != scope && strings.HasPrefix(token, sp.prefix) {
			return errAttest{attestCodeWrongScope}
		}
	}
	if !strings.HasPrefix(token, want) {
		return errAttest{attestCodeMalformed}
	}
	return nil
}

func canonicalUint(s string, bits int) (uint64, bool) {
	v, err := strconv.ParseUint(s, 10, bits)
	return v, err == nil && v != 0 && strconv.FormatUint(v, 10) == s
}

func parseCredentialParts(parts []string) (attestClaims, []byte, bool) {
	exp, ok := canonicalUint(parts[0], 63)
	if !ok {
		return attestClaims{}, nil, false
	}
	pid, ok := canonicalUint(parts[2], 32)
	if !ok {
		return attestClaims{}, nil, false
	}
	start, ok := canonicalUint(parts[3], 64)
	if !ok {
		return attestClaims{}, nil, false
	}
	enc := base64.RawURLEncoding.Strict()
	feature, err := enc.DecodeString(parts[4])
	if err != nil || !validAttestFeature(string(feature)) {
		return attestClaims{}, nil, false
	}
	mac, err := enc.DecodeString(parts[5])
	if err != nil || len(mac) != sha256.Size {
		return attestClaims{}, nil, false
	}
	if !validAttestJTI(parts[1]) {
		return attestClaims{}, nil, false
	}
	return attestClaims{Exp: int64(exp), JTI: parts[1], PID: uint32(pid), Start: start, Feature: string(feature)}, mac, true
}

func verifyAttestCredential(key attestKey, bootID, token string, now time.Time) (attestClaims, error) {
	return verifyScopedCredential(attestScopeVerify, key, bootID, token, now)
}

func verifyScopedCredential(scope string, key attestKey, bootID, token string, now time.Time) (attestClaims, error) {
	if len(key) == 0 {
		return attestClaims{}, errAttest{attestCodeUnavailable}
	}
	c, mac, err := parseScopedCredential(scope, token)
	if err != nil {
		return attestClaims{}, err
	}
	if !hmac.Equal(mac, attestMAC(key, bootID, c)) {
		return attestClaims{}, errAttest{attestCodeBadMAC}
	}
	if now.Unix() >= c.Exp {
		return attestClaims{}, errAttest{attestCodeExpired}
	}
	return c, nil
}

type attestAuthority struct {
	mu          sync.Mutex
	bootID      string
	used        map[string]int64
	mints       []time.Time
	statusMints []time.Time
}

func (a *attestAuthority) boot() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bootID == "" {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return ""
		}
		a.bootID = hex.EncodeToString(b[:])
	}
	return a.bootID
}

func newAttestJTI() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

func (a *attestAuthority) consume(jti string, exp int64, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.used == nil {
		a.used = make(map[string]int64)
	}
	for k, e := range a.used {
		if e <= now.Unix() {
			delete(a.used, k)
		}
	}
	if _, seen := a.used[jti]; seen {
		return false
	}
	a.used[jti] = exp
	return true
}

func (a *attestAuthority) allowMint(now time.Time) bool {
	return a.allowMintFor(attestScopeVerify, now)
}

func (a *attestAuthority) allowMintFor(scope string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	list := &a.mints
	if scope == attestScopeStatus {
		list = &a.statusMints
	}
	cut := now.Add(-time.Minute)
	kept := (*list)[:0]
	for _, t := range *list {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	*list = kept
	if len(*list) >= attestMintPerMinute {
		return false
	}
	*list = append(*list, now)
	return true
}
