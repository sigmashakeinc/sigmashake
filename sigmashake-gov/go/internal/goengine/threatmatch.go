package goengine

import (
	"strings"
	"sync/atomic"

	"github.com/sigmashakeinc/ssg-go/internal/threatintel"
)

type ThreatDigestProvider interface {
	Digest() *threatintel.BloomDigest
}

var threatDigestProvider atomic.Pointer[providerHolder]

type providerHolder struct{ p ThreatDigestProvider }

func SetThreatDigestProvider(p ThreatDigestProvider) {
	if p == nil {
		threatDigestProvider.Store(nil)
		return
	}
	threatDigestProvider.Store(&providerHolder{p: p})
}

func currentThreatDigest() *threatintel.BloomDigest {
	h := threatDigestProvider.Load()
	if h == nil || h.p == nil {
		return nil
	}
	return h.p.Digest()
}

var threatConfidencePolicy atomic.Pointer[threatintel.ConfidencePolicy]

func SetThreatConfidencePolicy(p *threatintel.ConfidencePolicy) {
	threatConfidencePolicy.Store(p)
}

func currentConfidencePolicy() threatintel.ConfidencePolicy {
	if p := threatConfidencePolicy.Load(); p != nil {
		return *p
	}
	return threatintel.ConfidencePolicy{}
}

func threatMatch(haystack, targetType string) bool {
	return threatVerdict(haystack, targetType) == threatintel.VerdictDeny
}

func threatMatchAsk(haystack, targetType string) bool {
	return threatVerdict(haystack, targetType) == threatintel.VerdictAsk
}

func threatVerdict(haystack, targetType string) threatintel.ThreatVerdict {
	t := threatintel.IocType(strings.ToLower(strings.TrimSpace(targetType)))
	if !threatintel.ValidIocType(t) {
		return threatintel.VerdictAllow
	}
	digest := currentThreatDigest()
	if digest == nil {
		return threatintel.VerdictAllow
	}
	return threatintel.EnforceVerdict(digest, haystack, t, currentConfidencePolicy())
}

func extractCandidates(haystack string, t threatintel.IocType) []string {
	return threatintel.ExtractCandidates(haystack, t)
}
