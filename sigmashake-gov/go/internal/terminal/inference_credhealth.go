package terminal

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

const (
	CredRefusalAuth            = "auth"
	CredRefusalGoogleAuth      = "google_auth"
	CredRefusalCreditLow       = APILimitCreditLow
	CredRefusalBillingDisabled = "billing_disabled"
	CredRefusalSpendLimit      = APILimitSpendLimit
	CredRefusalBudget          = "budget"
	CredRefusalRateLimited     = "rate_limited"
	CredRefusalQuota           = "quota"
)

const (
	credCooldownLongBase  = 30 * time.Minute
	credCooldownLongMax   = 6 * time.Hour
	credCooldownShortBase = 5 * time.Minute
	credCooldownShortMax  = 30 * time.Minute
	credCalmWindow        = 2 * time.Minute
)

type credHealthRec struct {
	until         time.Time
	kind          string
	streak        int
	lastRefusalAt time.Time
	okSince       time.Time
	stamp         string
	budget        int64
	seenDisabled  bool
}

var (
	credHealthMu   sync.Mutex
	credHealthRecs = map[string]*credHealthRec{}
)

func credRefusalMonthly(kind string) bool {
	return kind == CredRefusalSpendLimit || kind == CredRefusalBudget
}

func credRefusalShort(kind string) bool {
	return kind == CredRefusalRateLimited || kind == CredRefusalQuota
}

func credCooldownFor(kind string, streak int, now time.Time) time.Time {
	if credRefusalMonthly(kind) {
		return utcMonthStart(now).AddDate(0, 1, 0)
	}
	base, limit := credCooldownLongBase, credCooldownLongMax
	if credRefusalShort(kind) {
		base, limit = credCooldownShortBase, credCooldownShortMax
	}
	d := base
	for i := 1; i < streak && d < limit; i++ {
		d *= 2
	}
	return now.Add(min(d, limit))
}

func credStamp(c Credential) string {
	h := sha256.New()
	for _, part := range []string{c.Kind, c.APIKey, c.AdminKey, c.VertexProjectID, c.VertexRegion, c.VertexAuth, c.VertexCredentialsPath, c.VertexModel, c.VertexAPIKey} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func markCredRefused(c Credential, kind string, now time.Time) {
	credHealthMu.Lock()
	defer credHealthMu.Unlock()
	rec := credHealthRecs[c.ID]
	if rec == nil {
		rec = &credHealthRec{}
		credHealthRecs[c.ID] = rec
	}
	if !rec.okSince.IsZero() && now.Sub(rec.okSince) >= credCalmWindow {
		rec.streak = 0
	}
	rec.streak++
	rec.kind, rec.lastRefusalAt, rec.okSince = kind, now, time.Time{}
	rec.until = credCooldownFor(kind, rec.streak, now)
	rec.stamp, rec.budget, rec.seenDisabled = credStamp(c), c.BudgetMonthlyMicros, false
}

func noteCredSuccess(id string, now time.Time) {
	credHealthMu.Lock()
	defer credHealthMu.Unlock()
	if rec := credHealthRecs[id]; rec != nil && rec.okSince.IsZero() {
		rec.okSince = now
	}
}

func currentCredHealth(id string) credHealth {
	credHealthMu.Lock()
	defer credHealthMu.Unlock()
	if rec := credHealthRecs[id]; rec != nil {
		return credHealth{CooldownUntil: rec.until, LastKind: rec.kind}
	}
	return credHealth{}
}

func healthLookupFn() func(string) credHealth {
	if credHealthLookup != nil {
		return credHealthLookup
	}
	return currentCredHealth
}

func resetCredHealthForTest() {
	credHealthMu.Lock()
	credHealthRecs = map[string]*credHealthRec{}
	credHealthMu.Unlock()
}

func ResetCredentialHealth(id string) {
	credHealthMu.Lock()
	delete(credHealthRecs, id)
	credHealthMu.Unlock()
}

func reconcileCredHealth(list []Credential) {
	byID := make(map[string]Credential, len(list))
	for _, c := range list {
		byID[c.ID] = c
	}
	credHealthMu.Lock()
	defer credHealthMu.Unlock()
	for id, rec := range credHealthRecs {
		c, ok := byID[id]
		switch {
		case !ok, credStamp(c) != rec.stamp:
			delete(credHealthRecs, id)
		case credRefusalMonthly(rec.kind) && c.BudgetMonthlyMicros != rec.budget:
			delete(credHealthRecs, id)
		case !c.Enabled:
			rec.seenDisabled = true
		case rec.seenDisabled:
			delete(credHealthRecs, id)
		}
	}
}

type CredHealthView struct {
	State         string
	Kind          string
	Until         time.Time
	LastRefusalAt time.Time
}

func CredentialHealthView(c Credential, now time.Time) CredHealthView {
	credHealthMu.Lock()
	rec := credHealthRecs[c.ID]
	var v CredHealthView
	if rec != nil {
		v = CredHealthView{Kind: rec.kind, Until: rec.until, LastRefusalAt: rec.lastRefusalAt}
	}
	credHealthMu.Unlock()
	switch {
	case !c.Enabled:
		v.State = "disabled"
	case !c.Ready():
		v.State = "not_ready"
	case now.Before(v.Until):
		v.State = "cooling"
	default:
		v.State = "ok"
	}
	return v
}
