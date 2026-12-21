package allowrule

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const PriorityOwnedPipeShell = 101

func RuleIDForOwnedPipeShell(p DomainPattern) string {
	return idPrefixOwnedPipeShell + slugify(p.Base)
}

const (
	idPrefixOwnedPipeShell = "allow-owned-pipe-shell-"
	idPrefixDomainWild     = idPrefixDomain + "wild-"
)

const OwnedChangeRefusal = "An owned domain is three rules and is changed only on the dashboard Network tab (Delete there removes all 3): not here."

func OwnedIDShaped(id string) bool {
	for _, prefix := range []string{idPrefixOwnedPipeShell, idPrefixDomainWild, idPrefixDomain} {
		if slug, ok := strings.CutPrefix(id, prefix); ok {
			return slug != ""
		}
	}
	return false
}

func OwnedBaseFromGroups(groupsJSON string) (base string, ok bool) {
	var groups []rules.ConditionGroup
	if json.Unmarshal([]byte(groupsJSON), &groups) != nil {
		return "", false
	}
	for _, g := range groups {
		for _, c := range g.Conditions {
			if !isOwnedOperator(c.Operator) {
				continue
			}
			if !ownedValueAgrees(base, c) {
				return "", false
			}
			base = c.Value
		}
	}
	if base == "" || strings.HasPrefix(base, "*") {
		return "", false
	}
	return base, true
}

func isOwnedOperator(op string) bool {
	op = strings.ToUpper(strings.TrimSpace(op))
	return op == "OWNED_EGRESS" || op == "OWNED_EGRESS_PIPE_SHELL"
}

func ownedValueAgrees(base string, c rules.Condition) bool {
	return !c.Negate && (base == "" || base == c.Value)
}

func OwnedSetForBase(base string) ([]string, error) {
	p, err := ParseStoredDomain(base)
	if err != nil {
		return nil, err
	}
	if p.Wildcard || p.Base != base {
		return nil, fmt.Errorf("owned base %q is not a plain domain", base)
	}
	w, err := ParseStoredDomain("*." + base)
	if err != nil {
		return nil, err
	}
	return []string{RuleIDForDomain(p), RuleIDForDomain(w), RuleIDForOwnedPipeShell(p)}, nil
}

func OwnedSetOfRule(id, groupsJSON string) (ids []string, ok bool) {
	base, found := OwnedBaseFromGroups(groupsJSON)
	if !found {
		return nil, false
	}
	set, err := OwnedSetForBase(base)
	if err != nil || !slices.Contains(set, id) {
		return nil, false
	}
	return set, true
}

func ownedCommandValue(p DomainPattern) (string, error) {
	if p.Base == "" || strings.ContainsAny(p.Base, "\"\\ ") || strings.HasPrefix(p.Base, "*") {
		return "", fmt.Errorf("owned domain %q is not a plain domain", p.Base)
	}
	if ownedOnSharedSuffix(p.Base) {
		return "", fmt.Errorf("owned domain %q is a public or shared-hosting suffix, or a host under one: an owned rule covers every subdomain, so it would allow every tenant", p.Base)
	}
	return p.Base, nil
}

func ownedOnSharedSuffix(base string) bool {
	if isSuffixWildcard(base) {
		return true
	}
	for _, suffix := range WildcardSuffixBlocklist {
		if isCountrySecondLevel(suffix) {
			continue
		}
		if strings.HasSuffix(base, "."+suffix) {
			return true
		}
	}
	return false
}

func rulesBlockForOwnedDomain(p DomainPattern, opts DomainRuleOptions) (string, error) {
	value, err := ownedCommandValue(p)
	if err != nil {
		return "", err
	}
	urlRegex := BuildDomainURLRegex(p)
	if IsUnsafe(urlRegex) {
		return "", fmt.Errorf("generated URL regex is NFA-unsafe: %s", urlRegex)
	}
	priority, err := BlockPriority(opts.Override, opts.MinPriority)
	if err != nil {
		return "", err
	}
	lines := []string{
		"rule " + RuleIDForDomain(p) + " {",
		"  enabled true",
		fmt.Sprintf("  priority %d", priority),
		"  severity info",
		"  ALLOW any",
		fmt.Sprintf(`  IF input.url REGEX "%s" OR command OWNED_EGRESS "%s"`, escapeRulesValue(urlRegex), value),
		fmt.Sprintf(`  MESSAGE "%s"`, ownedPlainMessage(p)),
		"}",
		"",
	}
	return strings.Join(lines, "\n"), nil
}

func RulesBlockForOwnedPipeShell(p DomainPattern, opts DomainRuleOptions) (string, error) {
	value, err := ownedCommandValue(p)
	if err != nil {
		return "", err
	}
	priority, err := BlockPriority(opts.Override, opts.MinPriority)
	if err != nil {
		return "", err
	}
	priority = max(priority, PriorityOwnedPipeShell)
	lines := []string{
		"rule " + RuleIDForOwnedPipeShell(p) + " {",
		"  enabled true",
		fmt.Sprintf("  priority %d", priority),
		"  severity info",
		"  ALLOW any",
		fmt.Sprintf(`  IF command OWNED_EGRESS_PIPE_SHELL "%s"`, value),
		fmt.Sprintf(`  MESSAGE "Allowed a fetch from %s and its subdomains piped into a shell or an interpreter (owned domain) - added from the dashboard."`, p.Base),
		"}",
		"",
	}
	return strings.Join(lines, "\n"), nil
}

func ownedPlainMessage(p DomainPattern) string {
	if p.Wildcard {
		return "Allowed " + p.Base + " and its subdomains (owned domain) - added from the dashboard."
	}
	return "Allowed " + p.Base + " (owned domain): a command can use any subdomain, a WebFetch URL must use this host only - added from the dashboard."
}
