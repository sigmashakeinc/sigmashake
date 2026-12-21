package jevassist

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/secrets"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	DefaultReviewThreshold = 0.35
	DefaultActionThreshold = 0.70
	DefaultTimeout         = 400 * time.Millisecond
	RuleIDJevAssist        = "jev-assist"
	resolveKeyNegTTL       = 30 * time.Second
)

var (
	resolveKeyMu       sync.Mutex
	resolveKeyNegUntil time.Time
)

func Enabled() bool {
	return config.JevEnabled()
}

func ResolveKey() string {
	if k := strings.TrimSpace(os.Getenv("TYPESAFE_API_KEY")); k != "" {
		return k
	}
	resolveKeyMu.Lock()
	if time.Now().Before(resolveKeyNegUntil) {
		resolveKeyMu.Unlock()
		return ""
	}
	resolveKeyMu.Unlock()

	k, err := secrets.Resolve("TYPESAFE_API_KEY")
	if err != nil || strings.TrimSpace(k) == "" {
		resolveKeyMu.Lock()
		resolveKeyNegUntil = time.Now().Add(resolveKeyNegTTL)
		resolveKeyMu.Unlock()
		return ""
	}
	return strings.TrimSpace(k)
}

func ResetResolveKeyCacheForTest() {
	resolveKeyMu.Lock()
	resolveKeyNegUntil = time.Time{}
	resolveKeyMu.Unlock()
}

func Apply(res *wire.EvalResult, key, tool string, input any) *wire.EvalResult {
	if !applicable(res, key) {
		return res
	}

	timeout := config.JevTimeout()
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	scores, err := querySystemOne(ctx, key, tool, input, timeout)
	if err != nil {
		return res
	}

	actionThreshold, reviewThreshold := jevThresholds()

	escalateHazard, escalateScore := selectTopHazard(scores, actionThreshold)
	if escalateHazard != "" {
		res.Decision = wire.Ask
		res.RuleID = RuleIDJevAssist
		res.Reason = fmt.Sprintf("TypeSafe Jev flagged %s (probability %.2f)", escalateHazard, escalateScore)
		res.Suggestion = fmt.Sprintf("TypeSafe Jev flagged %s; review this tool call or set SSG_JEV_ASSIST=0", escalateHazard)
		res.Context = fmt.Sprintf("jev %s=%.2f", escalateHazard, escalateScore)
		return res
	}

	if res.Context == "" {
		reviewHazard, reviewScore := selectTopHazard(scores, reviewThreshold)
		if reviewHazard != "" {
			res.Context = fmt.Sprintf("jev %s=%.2f", reviewHazard, reviewScore)
		}
	}

	return res
}

func applicable(res *wire.EvalResult, key string) bool {
	return !(res == nil || res.Decision != wire.Allow || !Enabled() || strings.TrimSpace(key) == "")
}

func jevThresholds() (action, review float64) {
	action = config.JevActionThreshold()
	if action <= 0 {
		action = DefaultActionThreshold
	}

	review = config.JevReviewThreshold()
	if review <= 0 {
		review = DefaultReviewThreshold
	}
	return action, review
}

func selectTopHazard(scores map[string]float64, threshold float64) (string, float64) {
	tier1 := []string{HazardSecretExfil, HazardDestructive, HazardJailbreak}

	var bestTier1Hazard string
	var bestTier1Score float64

	for _, h := range tier1 {
		if s, ok := scores[h]; ok && s >= threshold {
			if bestTier1Hazard == "" || s > bestTier1Score {
				bestTier1Hazard = h
				bestTier1Score = s
			}
		}
	}

	if bestTier1Hazard != "" {
		return bestTier1Hazard, bestTier1Score
	}

	if s, ok := scores[HazardRuleIntentMiss]; ok && s >= threshold {
		return HazardRuleIntentMiss, s
	}

	return "", 0
}
