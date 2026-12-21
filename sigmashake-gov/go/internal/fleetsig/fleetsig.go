package fleetsig

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const EnvelopeTag = "ssg-fleet-signed-v1"

const (
	KindRulesetManifest = "ruleset_manifest"
	KindSSGConfig       = "ssg_config"
	KindPolicyBundle    = "policy_bundle"
	KindAgentCommand    = "agent_command"
	KindUpdateDirective = "update_directive"
)

const (
	CodeBadEnvelope   = "bad_envelope"
	CodeUnknownKid    = "unknown_kid"
	CodeBadSignature  = "bad_signature"
	CodeWrongOrg      = "wrong_org"
	CodeWrongKind     = "wrong_kind"
	CodeWrongAgent    = "wrong_agent"
	CodeExpired       = "expired"
	CodeWrongTarget   = "wrong_target"
	CodeNoTrustAnchor = "no_trust_anchor"
	CodeNoEnvelope    = "no_envelope"
)

const maxPayloadBytes = 16 << 20

type Envelope struct {
	Envelope  string `json:"envelope"`
	Kid       string `json:"kid"`
	Kind      string `json:"kind"`
	OrgID     string `json:"org_id"`
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

type Expect struct {
	Kind             string
	OrgID            string
	AgentID          string
	Now              time.Time
	RulesetID        string
	Version          int
	AllowSameVersion bool
}

type VerifyError struct {
	Code string
}

func (e *VerifyError) Error() string {
	if e == nil {
		return ""
	}
	return "fleetsig: " + e.Code
}

func verr(code string) error { return &VerifyError{Code: code} }

func CodeOf(err error) string {
	if ve, ok := err.(*VerifyError); ok && ve != nil {
		return ve.Code
	}
	return ""
}

var (
	kidRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	sigRe = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

type Key struct {
	Kid     string `json:"kid"`
	SPKIHex string `json:"spki_hex"`
}

type Source string

const (
	SourceBaked  Source = "baked"
	SourcePinned Source = "pinned_tofu"
	SourceNone   Source = "none"
)

const (
	StateOK              = "ok"
	StateKeyringMismatch = "keyring_mismatch"
	StateNoTrustAnchor   = "no_trust_anchor"
)

type TrustSet struct {
	source Source
	kids   []string
	keys   map[string]ed25519.PublicKey
	spki   map[string]string

	mu       sync.Mutex
	mismatch bool
}

func newTrustSet(src Source) *TrustSet {
	return &TrustSet{source: src, keys: map[string]ed25519.PublicKey{}, spki: map[string]string{}}
}

func parseKey(k Key) (ed25519.PublicKey, error) {
	if !kidRe.MatchString(k.Kid) {
		return nil, fmt.Errorf("fleetsig: invalid kid")
	}
	der, err := hex.DecodeString(k.SPKIHex)
	if err != nil {
		return nil, fmt.Errorf("fleetsig: spki_hex is not hex")
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("fleetsig: spki_hex is not an SPKI key")
	}
	ed, ok := pub.(ed25519.PublicKey)
	if !ok || len(ed) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("fleetsig: key is not Ed25519")
	}
	return ed, nil
}

func newSetFromKeys(src Source, keys []Key) (*TrustSet, error) {
	ts := newTrustSet(src)
	for _, k := range keys {
		pub, err := parseKey(k)
		if err != nil {
			return nil, err
		}
		spki := strings.ToLower(k.SPKIHex)
		if prev, dup := ts.spki[k.Kid]; dup {
			if prev != spki {
				return nil, fmt.Errorf("fleetsig: kid listed with two different keys")
			}
			continue
		}
		ts.keys[k.Kid] = pub
		ts.spki[k.Kid] = spki
		ts.kids = append(ts.kids, k.Kid)
	}
	if len(ts.kids) == 0 {
		return nil, fmt.Errorf("fleetsig: no trusted keys")
	}
	return ts, nil
}

func (t *TrustSet) Kids() []string {
	if t == nil {
		return []string{}
	}
	return append([]string{}, t.kids...)
}

func (t *TrustSet) Source() Source {
	if t == nil {
		return SourceNone
	}
	return t.source
}

func (t *TrustSet) State() string {
	if t == nil || len(t.kids) == 0 {
		return StateNoTrustAnchor
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.mismatch {
		return StateKeyringMismatch
	}
	return StateOK
}

func (t *TrustSet) ObserveServerKeys(active []Key) bool {
	if t == nil || len(t.kids) == 0 {
		return false
	}
	for _, k := range active {
		if _, err := parseKey(k); err != nil {
			continue
		}
		if t.spki[k.Kid] == strings.ToLower(k.SPKIHex) {
			continue
		}
		t.mu.Lock()
		first := !t.mismatch
		t.mismatch = true
		t.mu.Unlock()
		return first
	}
	return false
}

var intRe = regexp.MustCompile(`^-?[0-9]{1,18}$`)

func parseInt(raw json.RawMessage) (int64, error) {
	if !intRe.Match(raw) {
		return 0, fmt.Errorf("fleetsig: not an integer")
	}
	return strconv.ParseInt(string(raw), 10, 64)
}

func knownKind(kind string) bool {
	switch kind {
	case KindRulesetManifest, KindSSGConfig, KindPolicyBundle, KindAgentCommand, KindUpdateDirective:
		return true
	}
	return false
}

func SignedBytes(kind, orgID, kid, payload string) []byte {
	return []byte(EnvelopeTag + "\n" + kind + "\n" + orgID + "\n" + kid + "\n" + payload)
}

func (t *TrustSet) Verify(env Envelope, want Expect) ([]byte, error) {
	if !validEnvelopeShape(env) {
		return nil, verr(CodeBadEnvelope)
	}
	if t == nil || len(t.kids) == 0 {
		return nil, verr(CodeNoTrustAnchor)
	}
	pub, ok := t.keys[env.Kid]
	if !ok {
		return nil, verr(CodeUnknownKid)
	}
	if !signatureValid(pub, env) {
		return nil, verr(CodeBadSignature)
	}
	if err := verifyOrgAndKind(env, want); err != nil {
		return nil, err
	}
	payload := []byte(env.Payload)
	if err := verifyPayloadTarget(env.Kind, payload, want); err != nil {
		return nil, err
	}
	return payload, nil
}

func validEnvelopeShape(env Envelope) bool {
	if env.Envelope != EnvelopeTag || !kidRe.MatchString(env.Kid) ||
		!knownKind(env.Kind) || env.OrgID == "" ||
		strings.ContainsRune(env.OrgID, '\n') || env.Payload == "" ||
		len(env.Payload) > maxPayloadBytes {
		return false
	}
	return true
}

func signatureValid(pub ed25519.PublicKey, env Envelope) bool {
	if !sigRe.MatchString(env.Signature) {
		return false
	}
	sig, err := hex.DecodeString(env.Signature)
	if err != nil || !ed25519.Verify(pub, SignedBytes(env.Kind, env.OrgID, env.Kid, env.Payload), sig) {
		return false
	}
	return true
}

func verifyOrgAndKind(env Envelope, want Expect) error {
	if want.OrgID == "" || env.OrgID != want.OrgID {
		return verr(CodeWrongOrg)
	}
	if want.Kind == "" || env.Kind != want.Kind {
		return verr(CodeWrongKind)
	}
	return nil
}

func verifyPayloadTarget(kind string, payload []byte, want Expect) error {
	switch kind {
	case KindAgentCommand, KindUpdateDirective:
		return verifyCommandPayload(payload, want)
	case KindRulesetManifest:
		return verifyManifestPayload(payload, want)
	}
	return nil
}

func verifyCommandPayload(payload []byte, want Expect) error {
	var p struct {
		AgentID   string          `json:"agent_id"`
		ExpiresAt json.RawMessage `json:"expires_at"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return verr(CodeBadEnvelope)
	}
	if want.AgentID == "" || p.AgentID != want.AgentID {
		return verr(CodeWrongAgent)
	}
	exp, err := parseInt(p.ExpiresAt)
	if err != nil {
		return verr(CodeBadEnvelope)
	}
	now := want.Now
	if now.IsZero() {
		now = time.Now()
	}
	if exp <= now.UnixMilli() {
		return verr(CodeExpired)
	}
	return nil
}

func verifyManifestPayload(payload []byte, want Expect) error {
	var p struct {
		RulesetID string          `json:"ruleset_id"`
		Version   json.RawMessage `json:"version"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return verr(CodeBadEnvelope)
	}
	ver, err := parseInt(p.Version)
	if err != nil {
		return verr(CodeBadEnvelope)
	}
	if want.RulesetID == "" || p.RulesetID != want.RulesetID || ver != int64(want.Version) {
		return verr(CodeWrongTarget)
	}
	return nil
}
