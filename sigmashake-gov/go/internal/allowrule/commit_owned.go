package allowrule

import (
	"fmt"
	"strings"
)

type ownedRuleSpec struct {
	id    string
	block string
	guard upsertGuard
}

func ownedRuleSpecs(p DomainPattern, entry EntryInput, stored StoredDomainFunc) ([]ownedRuleSpec, error) {
	wild, err := ParseDomainInput("*." + p.Base)
	if err != nil {
		return nil, fmt.Errorf("%s has no wildcard form (%s)", p.Base, err.Error())
	}
	opts := DomainRuleOptions{Owned: true}
	plain, err := RulesBlockForDomain(p, opts)
	if err != nil {
		return nil, err
	}
	wildBlock, err := RulesBlockForDomain(wild, opts)
	if err != nil {
		return nil, err
	}
	shell, err := RulesBlockForOwnedPipeShell(p, opts)
	if err != nil {
		return nil, err
	}
	return []ownedRuleSpec{
		{RuleIDForDomain(p), plain, domainGuard(RuleIDForDomain(p), p.Display, true, stored)},
		{RuleIDForDomain(wild), wildBlock, domainGuard(RuleIDForDomain(wild), wild.Display, true, stored)},
		{RuleIDForOwnedPipeShell(p), shell, domainGuard(RuleIDForOwnedPipeShell(p), p.Base, true, stored)},
	}, nil
}

func commitOwnedDomain(entry EntryInput, filePath string, syncer DBSyncer, stored StoredDomainFunc) EntryResult {
	specs, refusal := ownedEntrySpecs(entry, stored)
	if refusal != "" {
		return EntryResult{Input: entry, Status: "error", Error: refusal}
	}
	res := EntryResult{Input: entry, RuleID: specs[0].id}
	for i, spec := range specs {
		part := writeOwnedRule(spec, entry, filePath, syncer)
		res = foldOwnedResult(res, i, part)
		if part.Status == "error" {
			break
		}
	}
	return res
}

func ownedEntrySpecs(entry EntryInput, stored StoredDomainFunc) ([]ownedRuleSpec, string) {
	if entry.Override || entry.MinPriority > 0 {
		return nil, "an owned entry uses the standard tier only: the override tier and a raised priority outrank the deny rules for secrets"
	}
	p, err := ParseDomainInput(domainInputOf(entry))
	if err != nil {
		return nil, "invalid domain: " + err.Error()
	}
	if p.Wildcard {
		return nil, "an owned domain must be a bare domain: the owned rules cover every subdomain already, so remove the wildcard"
	}
	specs, err := ownedRuleSpecs(p, entry, stored)
	if err != nil {
		return nil, "rule synthesis failed: " + err.Error()
	}
	return specs, ""
}

func writeOwnedRule(spec ownedRuleSpec, entry EntryInput, filePath string, syncer DBSyncer) EntryResult {
	part := EntryResult{Input: entry, RuleID: spec.id}
	status, err := upsertBlockChecked(filePath, spec.id, spec.block, spec.guard)
	if err != nil {
		part.Status = "error"
		part.Error = writeFailedText(err)
		return part
	}
	part.Status = status
	if syncer != nil {
		syncer(spec.id, "allow", "any", blockMessage(spec.block), filePath, spec.block, entry.Override)
	}
	return part
}

func foldOwnedResult(res EntryResult, i int, part EntryResult) EntryResult {
	if i == 0 {
		res.Status, res.Error = part.Status, part.Error
		return res
	}
	res.Related = append(res.Related, part)
	if part.Status == "error" {
		res.Status = "error"
		res.Error = fmt.Sprintf("rule %s: %s (the earlier rules of this entry are written; run the command again after you fix the cause)", part.RuleID, part.Error)
	}
	return res
}

func blockMessage(block string) string {
	const prefix = `  MESSAGE "`
	_, rest, found := strings.Cut(block, prefix)
	if !found {
		return ""
	}
	end := quotedValueEnd(rest)
	if end < 0 {
		return ""
	}
	return unescapeRulesValue(rest[:end])
}
