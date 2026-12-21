package threatintel

import "strings"

type ThreatVerdict int

const (
	VerdictAllow ThreatVerdict = iota
	VerdictAsk
	VerdictDeny
)

func (v ThreatVerdict) String() string {
	switch v {
	case VerdictDeny:
		return "deny"
	case VerdictAsk:
		return "ask"
	default:
		return "allow"
	}
}

type LowConfidenceAction int

const (
	LowConfAsk LowConfidenceAction = iota
	LowConfLogOnly
)

type ConfidencePolicy struct {
	LowConfidence LowConfidenceAction

	DenyWithoutHiConfLayer bool
}

type confidenceBand int

const (
	bandLow confidenceBand = iota
	bandHigh
)

type EvalCandidate struct {
	Canonical string
	ValueHash string
}

func EnforceVerdict(digest *BloomDigest, haystack string, t IocType, policy ConfidencePolicy) ThreatVerdict {
	if !ValidIocType(t) {
		return VerdictAllow
	}
	if digest == nil {
		return VerdictAllow
	}
	if strings.TrimSpace(haystack) == "" {
		return VerdictAllow
	}

	best := VerdictAllow
	for _, cand := range extractEnforceCandidates(haystack, t) {
		v := verdictForCandidate(digest, cand, t, policy)
		if v > best {
			best = v
		}
		if best == VerdictDeny {
			break
		}
	}
	return best
}

func verdictForCandidate(digest *BloomDigest, cand EvalCandidate, t IocType, policy ConfidencePolicy) ThreatVerdict {
	hit, err := bloomTest(digest, cand.ValueHash)
	if err != nil || !hit {
		return VerdictAllow
	}

	if IsTier0(cand.Canonical, t) {
		return VerdictAllow
	}

	switch confidenceFor(digest, cand.ValueHash, policy) {
	case bandHigh:
		return VerdictDeny
	default:
		if policy.LowConfidence == LowConfLogOnly {
			return VerdictAllow
		}
		return VerdictAsk
	}
}

func confidenceFor(digest *BloomDigest, valueHash string, policy ConfidencePolicy) confidenceBand {
	hiHit, hasLayer, err := bloomTestBits(digest, digest.HiConfBits, valueHash)
	if err != nil {
		return bandLow
	}
	if !hasLayer {
		if policy.DenyWithoutHiConfLayer {
			return bandHigh
		}
		return bandLow
	}
	if hiHit {
		return bandHigh
	}
	return bandLow
}

func extractEnforceCandidates(haystack string, t IocType) []EvalCandidate {
	raws := ExtractCandidates(haystack, t)
	out := make([]EvalCandidate, 0, len(raws))
	for _, raw := range raws {
		canon, vh, err := CanonicalizeAndHash(raw, t)
		if err != nil {
			continue
		}
		out = append(out, EvalCandidate{Canonical: canon, ValueHash: vh})
	}
	return out
}
