package threatintel

import (
	"fmt"
)

type MatchResult struct {
	Confidence int
	ValueHash  string
	IocType    IocType
	Err        string
	Matched    bool
	FailOpen   bool
}

func Match(digest *BloomDigest, raw string, t IocType) MatchResult {
	if digest == nil {
		return MatchResult{
			Matched:  false,
			FailOpen: true,
			IocType:  t,
			Err:      "no bloom digest cached",
		}
	}

	_, valueHash, err := CanonicalizeAndHash(raw, t)
	if err != nil {
		return MatchResult{
			Matched:  false,
			FailOpen: true,
			IocType:  t,
			Err:      fmt.Sprintf("canonicalize error: %v", err),
		}
	}

	hit, err := bloomTest(digest, valueHash)
	if err != nil {
		return MatchResult{
			Matched:   false,
			FailOpen:  true,
			IocType:   t,
			ValueHash: valueHash,
			Err:       fmt.Sprintf("bloom test error: %v", err),
		}
	}

	return MatchResult{
		Matched:   hit,
		IocType:   t,
		ValueHash: valueHash,
	}
}
