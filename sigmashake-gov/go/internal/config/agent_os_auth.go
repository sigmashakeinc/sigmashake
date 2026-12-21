package config

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	agentOSAuthVersion       = 1
	agentOSAudience          = "agent-os"
	agentOSIssuer            = "ssg"
	agentOSTokenTTL          = 5 * time.Minute
	agentOSPreviousKeyTTL    = 5 * time.Minute
	agentOSMaxCredentialSize = 64 << 10
)

var agentOSKeyMu sync.Mutex

type AgentOSToken struct {
	Token        string
	ExpiresAt    int64
	VerifierPath string
}

type agentOSKey struct {
	KID        string `json:"kid"`
	PrivateKey string `json:"private_key"`
	PublicKey  string `json:"public_key"`
	CreatedAt  int64  `json:"created_at"`
}

type agentOSPreviousKey struct {
	KID        string `json:"kid"`
	PublicKey  string `json:"public_key"`
	ValidUntil int64  `json:"valid_until"`
}

type agentOSKeyFile struct {
	Version  int                 `json:"version"`
	Current  agentOSKey          `json:"current"`
	Previous *agentOSPreviousKey `json:"previous,omitempty"`
}

type agentOSVerifierKey struct {
	KID       string `json:"kid"`
	Alg       string `json:"alg"`
	PublicKey string `json:"public_key"`
	NotAfter  *int64 `json:"not_after,omitempty"`
}

type agentOSVerifierFile struct {
	Version  int                  `json:"version"`
	Audience string               `json:"audience"`
	Keys     []agentOSVerifierKey `json:"keys"`
}

type agentOSJWTHeader struct {
	Alg string `json:"alg"`
	KID string `json:"kid"`
	Typ string `json:"typ"`
	V   int    `json:"v"`
}

type agentOSJWTClaims struct {
	Audience  string `json:"aud"`
	ExpiresAt int64  `json:"exp"`
	IssuedAt  int64  `json:"iat"`
	Issuer    string `json:"iss"`
	JWTID     string `json:"jti"`
	V         int    `json:"v"`
}

func AgentOSVerifierPath() string { return Path("agent-os-verifier.json") }

func agentOSSigningKeyPath() string { return Path("agent-os-signing-key.json") }

func MintAgentOSToken(now time.Time) (*AgentOSToken, error) {
	agentOSKeyMu.Lock()
	defer agentOSKeyMu.Unlock()
	keyFile, err := loadOrCreateAgentOSKey(now)
	if err != nil {
		return nil, fmt.Errorf("agent-os signing key unavailable: %w", err)
	}
	if err := writeAgentOSVerifier(keyFile, now); err != nil {
		return nil, fmt.Errorf("agent-os verifier unavailable: %w", err)
	}

	return signAgentOSTokenForMint(keyFile, now)
}

func signAgentOSTokenForMint(keyFile *agentOSKeyFile, now time.Time) (*AgentOSToken, error) {
	privateBytes, err := base64.RawURLEncoding.DecodeString(keyFile.Current.PrivateKey)
	if err != nil || len(privateBytes) != ed25519.PrivateKeySize {
		return nil, errors.New("agent-os signing key corrupt")
	}
	nowSec := now.Unix()
	expires := now.Add(agentOSTokenTTL).Unix()
	jtiBytes := make([]byte, 16)
	if _, err := rand.Read(jtiBytes); err != nil {
		return nil, errors.New("agent-os jti generation failed")
	}
	header := agentOSJWTHeader{Alg: "EdDSA", KID: keyFile.Current.KID, Typ: "JWT", V: agentOSAuthVersion}
	claims := agentOSJWTClaims{
		Audience:  agentOSAudience,
		ExpiresAt: expires,
		IssuedAt:  nowSec,
		Issuer:    agentOSIssuer,
		JWTID:     hex.EncodeToString(jtiBytes),
		V:         agentOSAuthVersion,
	}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		return nil, errors.New("agent-os header encoding failed")
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return nil, errors.New("agent-os claims encoding failed")
	}
	unsigned := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	signature := ed25519.Sign(ed25519.PrivateKey(privateBytes), []byte(unsigned))
	return &AgentOSToken{
		Token:        unsigned + "." + base64.RawURLEncoding.EncodeToString(signature),
		ExpiresAt:    expires,
		VerifierPath: AgentOSVerifierPath(),
	}, nil
}

func RotateAgentOSSigningKey(now time.Time) error {
	agentOSKeyMu.Lock()
	defer agentOSKeyMu.Unlock()
	old, err := loadOrCreateAgentOSKey(now)
	if err != nil {
		return err
	}
	current, err := newAgentOSKey(now)
	if err != nil {
		return err
	}
	validUntil := now.Add(agentOSPreviousKeyTTL).Unix()
	next := &agentOSKeyFile{
		Version: agentOSAuthVersion,
		Current: current,
		Previous: &agentOSPreviousKey{
			KID: old.Current.KID, PublicKey: old.Current.PublicKey, ValidUntil: validUntil,
		},
	}
	if err := writeAgentOSKeyFile(next); err != nil {
		return err
	}
	return writeAgentOSVerifier(next, now)
}

func loadOrCreateAgentOSKey(now time.Time) (*agentOSKeyFile, error) {
	path := agentOSSigningKeyPath()
	if raw, err := agentOSSafeRead(path, agentOSMaxCredentialSize); err == nil {
		var keyFile agentOSKeyFile
		if json.Unmarshal(raw, &keyFile) != nil || !validAgentOSKeyFile(&keyFile) {
			return nil, errors.New("key file corrupt")
		}
		return &keyFile, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	current, err := newAgentOSKey(now)
	if err != nil {
		return nil, err
	}
	keyFile := &agentOSKeyFile{Version: agentOSAuthVersion, Current: current}
	if err := writeAgentOSKeyFile(keyFile); err != nil {
		return nil, err
	}
	return keyFile, nil
}

func newAgentOSKey(now time.Time) (agentOSKey, error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return agentOSKey{}, errors.New("key generation failed")
	}
	digest := sha256.Sum256(publicKey)
	return agentOSKey{
		KID:        hex.EncodeToString(digest[:16]),
		PrivateKey: base64.RawURLEncoding.EncodeToString(privateKey),
		PublicKey:  base64.RawURLEncoding.EncodeToString(publicKey),
		CreatedAt:  now.Unix(),
	}, nil
}

func validAgentOSKeyFile(keyFile *agentOSKeyFile) bool {
	if !validAgentOSKeyFileHeader(keyFile) {
		return false
	}
	privateKey, publicKey, ok := decodeAgentOSKeyFilePair(keyFile)
	if !ok {
		return false
	}
	derived := ed25519.PrivateKey(privateKey).Public().(ed25519.PublicKey)
	if !hmac.Equal(derived, publicKey) {
		return false
	}
	digest := sha256.Sum256(publicKey)
	return hmac.Equal([]byte(keyFile.Current.KID), []byte(hex.EncodeToString(digest[:16])))
}

func validAgentOSKeyFileHeader(keyFile *agentOSKeyFile) bool {
	if keyFile == nil || keyFile.Version != agentOSAuthVersion || len(keyFile.Current.KID) != 32 || keyFile.Current.CreatedAt <= 0 {
		return false
	}
	if _, err := hex.DecodeString(keyFile.Current.KID); err != nil {
		return false
	}
	return true
}

func decodeAgentOSKeyFilePair(keyFile *agentOSKeyFile) (privateKey, publicKey []byte, ok bool) {
	privateKey, privateErr := base64.RawURLEncoding.DecodeString(keyFile.Current.PrivateKey)
	publicKey, publicErr := base64.RawURLEncoding.DecodeString(keyFile.Current.PublicKey)
	if privateErr != nil || publicErr != nil || len(privateKey) != ed25519.PrivateKeySize || len(publicKey) != ed25519.PublicKeySize {
		return nil, nil, false
	}
	return privateKey, publicKey, true
}

func writeAgentOSKeyFile(keyFile *agentOSKeyFile) error {
	payload, err := json.Marshal(keyFile)
	if err != nil {
		return err
	}
	return agentOSAtomicWrite(agentOSSigningKeyPath(), payload)
}

func writeAgentOSVerifier(keyFile *agentOSKeyFile, now time.Time) error {
	keys := []agentOSVerifierKey{{KID: keyFile.Current.KID, Alg: "EdDSA", PublicKey: keyFile.Current.PublicKey}}
	if previous := keyFile.Previous; previous != nil && previous.ValidUntil > now.Unix() {
		notAfter := previous.ValidUntil
		keys = append(keys, agentOSVerifierKey{KID: previous.KID, Alg: "EdDSA", PublicKey: previous.PublicKey, NotAfter: &notAfter})
	}
	payload, err := json.Marshal(agentOSVerifierFile{Version: agentOSAuthVersion, Audience: agentOSAudience, Keys: keys})
	if err != nil {
		return err
	}
	if existing, err := agentOSSafeRead(AgentOSVerifierPath(), agentOSMaxCredentialSize); err == nil && bytes.Equal(existing, payload) {
		return nil
	}
	return agentOSAtomicWrite(AgentOSVerifierPath(), payload)
}

type AgentOSWriteError struct {
	Dir string
	Err error
}

func (e *AgentOSWriteError) Error() string {
	return "agent-os credential directory not writable: " + e.Dir + ": " + e.Err.Error()
}

func (e *AgentOSWriteError) Unwrap() error { return e.Err }

func (e *AgentOSWriteError) ErrnoName() string {
	var errno syscall.Errno
	if errors.As(e.Err, &errno) {
		switch errno {
		case syscall.EROFS:
			return "EROFS"
		case syscall.EACCES:
			return "EACCES"
		case syscall.EPERM:
			return "EPERM"
		}
	}
	return e.Err.Error()
}

func wrapAgentOSWriteError(dir string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
		return &AgentOSWriteError{Dir: dir, Err: err}
	}
	return err
}

func agentOSAtomicWrite(path string, payload []byte) error {
	return atomicWriteOwnerOnly(path, payload, true, nil)
}

func agentOSAtomicWriteWith(path string, payload []byte, beforeRename func(tmp string) error) error {
	return atomicWriteOwnerOnly(path, payload, true, beforeRename)
}

func AtomicWriteSecret(path string, payload []byte) error {
	return atomicWriteOwnerOnly(path, payload, false, nil)
}

func AtomicWriteSecretWith(path string, payload []byte, beforeRename func(tmp string) error) error {
	return atomicWriteOwnerOnly(path, payload, false, beforeRename)
}

func atomicWriteOwnerOnly(path string, payload []byte, strict bool, beforeRename func(tmp string) error) error {
	dir := filepath.Dir(path)
	wrap := atomicWriteOwnerOnlyWrap(strict, dir)
	if err := os.MkdirAll(dir, atomicWriteOwnerOnlyDirMode(strict)); err != nil {
		return wrap(err)
	}
	initial, existed, err := atomicWriteOwnerOnlyInitial(path, strict)
	if err != nil {
		return err
	}
	agentOSSweepStaleTemps(dir, strict)
	tmp, err := os.CreateTemp(dir, atomicWriteOwnerOnlyPattern(path, strict))
	if err != nil {
		return wrap(err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := atomicWriteOwnerOnlyFill(tmp, payload); err != nil {
		return err
	}
	if beforeRename != nil {
		if err := beforeRename(tmpPath); err != nil {
			return err
		}
	}
	if strict {
		if err := atomicWriteOwnerOnlyRecheck(path, initial, existed); err != nil {
			return err
		}
	}
	if err := atomicRenameFn(tmpPath, path); err != nil {
		return wrap(err)
	}
	return atomicWriteOwnerOnlyVerify(path, strict)
}

func atomicWriteOwnerOnlyDirMode(strict bool) os.FileMode {
	if strict {
		return 0o700
	}
	return 0o755
}

func atomicWriteOwnerOnlyInitial(path string, strict bool) (os.FileInfo, bool, error) {
	if !strict {
		return nil, false, nil
	}
	return agentOSExistingTarget(path)
}

const agentOSStaleTempAge = 5 * time.Minute

func agentOSSweepStaleTemps(dir string, strict bool) {
	if !strict {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-agentOSStaleTempAge)
	for _, entry := range entries {
		if match, _ := filepath.Match(".agent-os-auth-*.tmp", entry.Name()); !match {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}

func atomicWriteOwnerOnlyPattern(path string, strict bool) string {
	if strict {
		return ".agent-os-auth-*.tmp"
	}
	return "." + filepath.Base(path) + "-*.tmp"
}

func atomicWriteOwnerOnlyWrap(strict bool, dir string) func(error) error {
	if strict {
		return func(err error) error { return wrapAgentOSWriteError(dir, err) }
	}
	return func(err error) error { return err }
}

func atomicWriteOwnerOnlyFill(tmp *os.File, payload []byte) error {
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	return tmp.Close()
}

func atomicWriteOwnerOnlyRecheck(path string, initial os.FileInfo, existed bool) error {
	latest, stillExists, err := agentOSExistingTarget(path)
	if err != nil {
		return err
	}
	if existed != stillExists || (existed && !os.SameFile(initial, latest)) {
		return errors.New("agent-os credential target changed during write")
	}
	return nil
}

func atomicWriteOwnerOnlyVerify(path string, strict bool) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !agentOSModeOK(info) {
		if !strict {
			return errors.New("credential write did not produce an owner-only regular file")
		}
		return errors.New("agent-os credential write did not produce an owner-only regular file")
	}
	return nil
}

func agentOSModeOK(info os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm() == 0o600
}

func agentOSSafeRead(path string, maxBytes int64) ([]byte, error) {
	before, exists, err := agentOSExistingTarget(path)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, os.ErrNotExist
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !agentOSModeOK(after) || !os.SameFile(before, after) {
		return nil, errors.New("agent-os credential changed during read")
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, errors.New("agent-os credential oversized")
	}
	return raw, nil
}

func agentOSExistingTarget(path string) (os.FileInfo, bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || !agentOSModeOK(info) {
		return nil, true, errors.New("agent-os credential must be an owner-only regular file")
	}
	return info, true, nil
}

const FleetVerifiedMaxAgeMs = int64(7 * 24 * 60 * 60 * 1000)

var FleetTrustPublicKeyHex = "302a300506032b65700321007f6a617da0a0fccd915f734178262e06dcac5577f714c30996585bc7ba80eeb0"

const (
	FleetTrustVerified   = "verified"
	FleetTrustMissing    = "missing"
	FleetTrustStale      = "stale"
	FleetTrustUnverified = "unverified"
)

func FleetTrustProofState(agentJWT string) (state string, issuedAt int64) {
	data, err := os.ReadFile(Path("agent.verified"))
	if err != nil {
		return FleetTrustMissing, 0
	}
	var sc fleetTrustStored
	if json.Unmarshal(data, &sc) != nil {
		return FleetTrustMissing, 0
	}
	return fleetTrustClassify(sc, agentJWT)
}

func fleetTrustClassify(sc fleetTrustStored, agentJWT string) (state string, issuedAt int64) {
	if fleetTrustClassifyIncomplete(sc) {
		return FleetTrustMissing, 0
	}
	if !fleetTrustClassifyBound(sc, agentJWT) {
		return FleetTrustUnverified, sc.IssuedAt
	}
	now := time.Now().UnixMilli()
	if now-sc.IssuedAt > FleetVerifiedMaxAgeMs {
		return FleetTrustStale, sc.IssuedAt
	}
	if sc.IssuedAt > now+60_000 {
		return FleetTrustUnverified, sc.IssuedAt
	}
	if !fleetTrustClassifySigOK(sc) {
		return FleetTrustUnverified, sc.IssuedAt
	}
	return FleetTrustVerified, sc.IssuedAt
}

func fleetTrustClassifyIncomplete(sc fleetTrustStored) bool {
	return sc.V != 1 || sc.IssuedAt == 0 || sc.Sig == "" || sc.JWTSHA256 == "" || sc.Fingerprint == ""
}

func fleetTrustClassifyBound(sc fleetTrustStored, agentJWT string) bool {
	want := sha256.Sum256([]byte(agentJWT))
	got, err := hex.DecodeString(sc.JWTSHA256)
	if err != nil || subtle.ConstantTimeCompare(want[:], got) != 1 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(FleetFingerprint()), []byte(sc.Fingerprint)) == 1
}

func fleetTrustClassifySigOK(sc fleetTrustStored) bool {
	keyDER, err := hex.DecodeString(FleetTrustPublicKeyHex)
	if err != nil {
		return false
	}
	parsed, err := x509.ParsePKIXPublicKey(keyDER)
	if err != nil {
		return false
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return false
	}
	sig, err := fleetDecodeBase64URL(strings.TrimRight(sc.Sig, "="))
	if err != nil {
		return false
	}
	msg := fmt.Sprintf("sft-v1|%s|%s|%d", sc.JWTSHA256, sc.Fingerprint, sc.IssuedAt)
	return ed25519.Verify(pub, []byte(msg), sig)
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

var FleetTrustFetchOff bool

const fleetTrustFetchTimeout = 8 * time.Second

type fleetTrustStored struct {
	V           int    `json:"v"`
	IssuedAt    int64  `json:"issued_at"`
	Sig         string `json:"sig"`
	JWTSHA256   string `json:"jwt_sha256"`
	Fingerprint string `json:"fingerprint"`
	Source      string `json:"source"`
}

func fleetTrustEndpoint(base string) (string, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Hostname() == "" {
		return "", errors.New("the fleet URL is not valid")
	}
	host := strings.ToLower(u.Hostname())
	loopback := host == "localhost" || strings.HasSuffix(host, ".localhost")
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		loopback = true
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New("the fleet URL must use https")
	}
	return u.String() + "/api/v1/agents/trust-proof", nil
}

func StoreFleetTrustProof(agentJWT string, v int, issuedAt int64, sig, source string) error {
	if source != "enrollment" && source != "heartbeat" {
		return errors.New("invalid fleet trust source")
	}
	agentJWT = strings.TrimSpace(agentJWT)
	if agentJWT == "" || len(agentJWT) > agentOSMaxCredentialSize {
		return errors.New("invalid fleet credential")
	}
	sum := sha256.Sum256([]byte(agentJWT))
	sc := fleetTrustStored{
		V: v, IssuedAt: issuedAt, Sig: sig,
		JWTSHA256: hex.EncodeToString(sum[:]), Fingerprint: FleetFingerprint(), Source: source,
	}
	if state, _ := fleetTrustClassify(sc, agentJWT); state != FleetTrustVerified {
		return errors.New("the inline trust proof does not verify")
	}
	payload, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	return agentOSAtomicWrite(Path("agent.verified"), payload)
}

func FetchFleetTrustProof(baseURL, agentJWT, source string) error {
	return FetchFleetTrustProofCtx(context.Background(), baseURL, agentJWT, source)
}

func FetchFleetTrustProofCtx(ctx context.Context, baseURL, agentJWT, source string) error {
	agentJWT, err := fleetTrustFetchPrecheck(ctx, agentJWT, source)
	if err != nil {
		return err
	}
	endpoint, err := fleetTrustEndpoint(baseURL)
	if err != nil {
		return err
	}
	fingerprint := FleetFingerprint()
	body, err := json.Marshal(map[string]string{"fingerprint": fingerprint})
	if err != nil {
		return err
	}
	p, err := fleetTrustFetchProof(ctx, endpoint, agentJWT, body)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(agentJWT))
	payload, err := json.Marshal(fleetTrustStored{
		V: 1, IssuedAt: p.IssuedAt, Sig: p.Sig,
		JWTSHA256: hex.EncodeToString(sum[:]), Fingerprint: fingerprint, Source: source,
	})
	if err != nil {
		return err
	}
	return agentOSAtomicWrite(Path("agent.verified"), payload)
}

func fleetTrustFetchPrecheck(ctx context.Context, agentJWT, source string) (string, error) {
	if FleetTrustFetchOff {
		return "", errors.New("the trust proof fetch is off")
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("the trust proof request ended: %w", err)
	}
	if source != "enrollment" && source != "heartbeat" {
		return "", errors.New("invalid fleet trust source")
	}
	agentJWT = strings.TrimSpace(agentJWT)
	if agentJWT == "" || len(agentJWT) > agentOSMaxCredentialSize {
		return "", errors.New("invalid fleet credential")
	}
	return agentJWT, nil
}

type fleetTrustReplyProof struct {
	V        int    `json:"v"`
	IssuedAt int64  `json:"issued_at"`
	Sig      string `json:"sig"`
}

func fleetTrustBuildRequest(ctx context.Context, endpoint, agentJWT string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("could not build the trust proof request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+agentJWT)
	return req, nil
}

func fleetTrustValidReplyProof(p *fleetTrustReplyProof) bool {
	return p != nil && p.V == 1 && p.IssuedAt > 0 && p.Sig != ""
}

func fleetTrustFetchProof(ctx context.Context, endpoint, agentJWT string, body []byte) (*fleetTrustReplyProof, error) {
	req, err := fleetTrustBuildRequest(ctx, endpoint, agentJWT, body)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout:       fleetTrustFetchTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("the trust proof request ended: %w", cerr)
		}
		return nil, errors.New("the fleet server is not reachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("the fleet server answered HTTP %d", resp.StatusCode)
	}
	var reply struct {
		TrustProof *fleetTrustReplyProof `json:"trust_proof"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&reply) != nil {
		return nil, errors.New("the trust proof reply is not valid JSON")
	}
	if !fleetTrustValidReplyProof(reply.TrustProof) {
		return nil, errors.New("the fleet server sent no usable trust proof")
	}
	return reply.TrustProof, nil
}
