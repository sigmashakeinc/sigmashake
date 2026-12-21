package db

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sync/atomic"
)

const (
	auditRowDomain   = "ssg-audit-row-v2"
	auditStateDomain = "ssg-audit-state-v1"

	chainTagNull = 0
	chainTagText = 1
	chainTagInt  = 2

	ChainZeroHash = "0000000000000000000000000000000000000000000000000000000000000000"
)

type ChainRow struct {
	ChainSeq        int64   `json:"chain_seq"`
	PrevHash        string  `json:"prev_hash"`
	ID              string  `json:"id"`
	Tool            string  `json:"tool"`
	Input           string  `json:"input"`
	RuleID          *string `json:"rule_id"`
	Decision        string  `json:"decision"`
	Timestamp       int64   `json:"timestamp"`
	DurationNS      *int64  `json:"duration_ns"`
	RulesEvaluated  *int64  `json:"rules_evaluated"`
	Client          *string `json:"client"`
	SessionID       *string `json:"session_id"`
	UserID          *string `json:"user_id"`
	RuleSource      *string `json:"rule_source"`
	RuleSourceFile  *string `json:"rule_source_file"`
	ShadowedRuleIDs *string `json:"shadowed_rule_ids"`
	AdapterVersion  *string `json:"adapter_version"`
	ClientIP        *string `json:"client_ip"`
	LinesAdded      *int64  `json:"lines_added"`
	LinesRemoved    *int64  `json:"lines_removed"`
	AdapterOrigin   *string `json:"adapter_origin"`
}

func ChainRowFromEntry(seq int64, prevHash string, e AuditEntry) ChainRow {
	return ChainRow{
		ChainSeq: seq, PrevHash: prevHash, ID: e.ID, Tool: e.Tool, Input: e.Input,
		RuleID: e.RuleID, Decision: e.Decision, Timestamp: e.Timestamp,
		DurationNS: e.DurationNS, RulesEvaluated: e.RulesEvaluated,
		Client: e.Client, SessionID: e.SessionID, UserID: e.UserID,
		RuleSource: e.RuleSource, RuleSourceFile: e.RuleSourceFile,
		ShadowedRuleIDs: e.ShadowedRuleIDs, AdapterVersion: e.AdapterVersion,
		ClientIP: e.ClientIP, LinesAdded: e.LinesAdded,
		LinesRemoved: e.LinesRemoved, AdapterOrigin: e.AdapterOrigin,
	}
}

func chainAppendNull(b []byte) []byte { return append(b, chainTagNull) }

func chainAppendText(b []byte, s string) []byte {
	b = append(b, chainTagText)
	b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

func chainAppendInt(b []byte, v int64) []byte {
	b = append(b, chainTagInt)
	return binary.BigEndian.AppendUint64(b, uint64(v))
}

func chainAppendOptText(b []byte, s *string) []byte {
	if s == nil {
		return chainAppendNull(b)
	}
	return chainAppendText(b, *s)
}

func chainAppendOptInt(b []byte, v *int64) []byte {
	if v == nil {
		return chainAppendNull(b)
	}
	return chainAppendInt(b, *v)
}

func (r ChainRow) CanonicalBytes() []byte {
	return r.appendCanonical(make([]byte, 0, 256+len(r.Input)))
}

func (r ChainRow) appendCanonical(b []byte) []byte {
	b = append(b, auditRowDomain...)
	b = append(b, 0)
	b = chainAppendInt(b, r.ChainSeq)
	b = chainAppendText(b, r.PrevHash)
	b = chainAppendText(b, r.ID)
	b = chainAppendText(b, r.Tool)
	b = chainAppendText(b, r.Input)
	b = chainAppendOptText(b, r.RuleID)
	b = chainAppendText(b, r.Decision)
	b = chainAppendInt(b, r.Timestamp)
	b = chainAppendOptInt(b, r.DurationNS)
	b = chainAppendOptInt(b, r.RulesEvaluated)
	b = chainAppendOptText(b, r.Client)
	b = chainAppendOptText(b, r.SessionID)
	b = chainAppendOptText(b, r.UserID)
	b = chainAppendOptText(b, r.RuleSource)
	b = chainAppendOptText(b, r.RuleSourceFile)
	b = chainAppendOptText(b, r.ShadowedRuleIDs)
	b = chainAppendOptText(b, r.AdapterVersion)
	b = chainAppendOptText(b, r.ClientIP)
	b = chainAppendOptInt(b, r.LinesAdded)
	b = chainAppendOptInt(b, r.LinesRemoved)
	b = chainAppendOptText(b, r.AdapterOrigin)
	return b
}

func (r ChainRow) Hash() string {
	scratch := make([]byte, 0, 256+len(r.Input))
	return r.hashReuse(&scratch)
}

func (r ChainRow) hashReuse(scratch *[]byte) string {
	b := r.appendCanonical((*scratch)[:0])
	*scratch = b
	sum := sha256.Sum256(b)
	var h [2 * sha256.Size]byte
	hex.Encode(h[:], sum[:])
	return string(h[:])
}

type ChainState struct {
	HeadSeq                int64  `json:"head_seq"`
	HeadPrevHash           string `json:"head_prev_hash"`
	TipSeq                 int64  `json:"tip_seq"`
	TipHash                string `json:"tip_hash"`
	HeadUnsignedRecorded   int64  `json:"head_unsigned_recorded"`
	HeadUnsignedUnrecorded int64  `json:"head_unsigned_unrecorded"`
	TipLost                int64  `json:"tip_lost"`
	UpdatedAt              int64  `json:"updated_at"`
	SealKID                string `json:"seal_kid"`
}

func GenesisChainState() ChainState {
	return ChainState{
		HeadSeq: 1, HeadPrevHash: ChainZeroHash,
		TipSeq: 0, TipHash: ChainZeroHash,
	}
}

func (s ChainState) StateBytes() []byte {
	b := make([]byte, 0, 256+len(s.SealKID))
	b = append(b, auditStateDomain...)
	b = append(b, 0)
	b = chainAppendInt(b, s.HeadSeq)
	b = chainAppendText(b, s.HeadPrevHash)
	b = chainAppendInt(b, s.TipSeq)
	b = chainAppendText(b, s.TipHash)
	b = chainAppendInt(b, s.HeadUnsignedRecorded)
	b = chainAppendInt(b, s.HeadUnsignedUnrecorded)
	b = chainAppendInt(b, s.TipLost)
	b = chainAppendInt(b, s.UpdatedAt)
	b = chainAppendText(b, s.SealKID)
	return b
}

type AuditSigner interface {
	Sign(msg []byte) []byte
	KeyID() string
}

type auditSignerBox struct{ s AuditSigner }

var auditSigner atomic.Pointer[auditSignerBox]

func SetAuditSigner(s AuditSigner) {
	if s == nil {
		auditSigner.Store(nil)
		return
	}
	auditSigner.Store(&auditSignerBox{s: s})
}

func CurrentAuditSigner() AuditSigner {
	if b := auditSigner.Load(); b != nil {
		return b.s
	}
	return nil
}

func VerifyStateSig(st ChainState, sig []byte, pubs map[string]ed25519.PublicKey) (valid, knownKey bool) {
	pub, ok := pubs[st.SealKID]
	if !ok {
		return false, false
	}
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false, true
	}
	return ed25519.Verify(pub, st.StateBytes(), sig), true
}
