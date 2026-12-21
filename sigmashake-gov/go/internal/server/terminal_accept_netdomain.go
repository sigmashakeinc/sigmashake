package server

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
)

var acceptEgressTrusted = []string{
	"ask-external-curl",
	"ask-external-webfetch",
	"baseline-lockdown-ask-external-egress",
}

var acceptEgressRuleIDs = acceptEgressIDsFrom(acceptEgressTrusted, netallow.IsEgressAskRuleID)

func acceptEgressIDsFrom(trusted []string, isEgress func(string) bool) map[string]bool {
	out := make(map[string]bool, len(trusted))
	for _, id := range trusted {
		if isEgress(id) {
			out[id] = true
		}
	}
	return out
}

const acceptRuleLookupTimeout = 2 * time.Second

const acceptMinPrefixPct = 50

func acceptEgressRuleMatches(ru db.Rule, squeezed string, prefix bool) bool {
	if ru.Enabled == 0 || !acceptEgressRuleIDs[ru.ID] || !strings.EqualFold(strings.TrimSpace(ru.Decision), "ask") {
		return false
	}
	msg := accept.SqueezeSpace(ru.Message)
	if squeezed == "" {
		return false
	}
	if msg == squeezed {
		return true
	}
	return prefix && strings.HasPrefix(msg, squeezed) &&
		utf8.RuneCountInString(squeezed)*100 >= utf8.RuneCountInString(msg)*acceptMinPrefixPct
}

func (r *Router) acceptKnownHookMessage(squeezed string, prefix bool) bool {
	if r.db == nil || squeezed == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), acceptRuleLookupTimeout)
	defer cancel()
	rows, err := r.db.ListRules(ctx)
	if err != nil {
		return false
	}
	for _, ru := range rows {
		if acceptEgressRuleMatches(ru, squeezed, prefix) {
			return true
		}
	}
	return false
}
