package allowrule

import (
	"errors"
	"fmt"
	"strings"
)

//goperf:ignore GP001 wire key order
type EntryInput struct {
	Kind        string
	Value       string
	Manager     string
	Wildcard    bool
	Override    bool
	MinPriority int
	Owned       bool `json:"-"`
}

type EntryResult struct {
	Input   EntryInput
	RuleID  string
	Status  string
	Error   string
	Related []EntryResult
}

type DBSyncer func(ruleID, decision, target, message, sourceFile, block string, override bool)

func CommitEntry(entry EntryInput, filePath string, syncer DBSyncer) EntryResult {
	return CommitEntryWith(entry, filePath, syncer, nil)
}

func CommitEntryWith(entry EntryInput, filePath string, syncer DBSyncer, stored StoredDomainFunc) EntryResult {
	res := EntryResult{Input: entry}

	switch entry.Kind {
	case "domain":
		if entry.Owned {
			return commitOwnedDomain(entry, filePath, syncer, stored)
		}
		return commitDomain(entry, filePath, syncer, stored)
	case "package":
		if entry.Owned {
			res.Status = "error"
			res.Error = "an owned entry must be a domain: a package cannot be owned"
			return res
		}
		return commitPackage(entry, filePath, syncer)
	default:
		res.Status = "error"
		res.Error = fmt.Sprintf("unknown entry kind %q — must be 'domain' or 'package'", entry.Kind)
		return res
	}
}

func EntryRuleID(entry EntryInput) (string, error) {
	switch entry.Kind {
	case "domain":
		p, err := ParseDomainInput(domainInputOf(entry))
		if err != nil {
			return "", err
		}
		return RuleIDForDomain(p), nil
	case "package":
		p, err := ParsePackageInput(packageInputOf(entry))
		if err != nil {
			return "", err
		}
		return RuleIDForPackage(p), nil
	default:
		return "", fmt.Errorf("unknown entry kind %q", entry.Kind)
	}
}

func domainInputOf(entry EntryInput) string {
	if entry.Wildcard && !strings.HasPrefix(strings.TrimSpace(entry.Value), "*") {
		return "*." + strings.TrimSpace(entry.Value)
	}
	return entry.Value
}

func packageInputOf(entry EntryInput) string {
	if entry.Manager != "" && !strings.Contains(strings.ToLower(entry.Value), entry.Manager) {
		return entry.Manager + " install " + entry.Value
	}
	return entry.Value
}

func commitDomain(entry EntryInput, filePath string, syncer DBSyncer, stored StoredDomainFunc) EntryResult {
	res := EntryResult{Input: entry}

	p, err := ParseDomainInput(domainInputOf(entry))
	if err != nil {
		res.Status = "error"
		res.Error = "invalid domain: " + err.Error()
		return res
	}

	ruleID := RuleIDForDomain(p)
	block, err := RulesBlockForDomain(p, DomainRuleOptions{
		Override: entry.Override, MinPriority: entry.MinPriority,
		Widened: storedBlockWidened(filePath, ruleID),
	})
	if err != nil {
		res.Status = "error"
		res.Error = "rule synthesis failed: " + err.Error()
		return res
	}

	res.RuleID = ruleID

	status, err := upsertBlockChecked(filePath, ruleID, block, domainGuard(ruleID, p.Display, false, stored))
	if err != nil {
		res.Status = "error"
		res.Error = writeFailedText(err)
		return res
	}
	res.Status = status

	if syncer != nil {
		syncer(ruleID, "allow", "any",
			"Allowed "+p.Display+" - added from the dashboard.", filePath, block, entry.Override)
	}
	return res
}

type RuleIDConflictError struct {
	RuleID   string
	Existing string
}

func (e *RuleIDConflictError) Error() string {
	if e.Existing == "" {
		return fmt.Sprintf("the existing rule %s has a domain that cannot be read (same rule id); remove the existing rule first", e.RuleID)
	}
	return fmt.Sprintf("conflicts with the existing rule for %s (same rule id); remove it first", e.Existing)
}

func writeFailedText(err error) string {
	var conflict *RuleIDConflictError
	if errors.As(err, &conflict) {
		return conflict.Error()
	}
	var owned *OwnedRuleError
	if errors.As(err, &owned) {
		return owned.Error()
	}
	return "write failed: " + err.Error()
}

type OwnedRuleError struct {
	RuleID string
	Domain string
}

func (e *OwnedRuleError) Error() string {
	return fmt.Sprintf("%s has an owned rule (%s). A plain allow would replace it with the narrower form. Use the Owned domain box of the dashboard Network tab (domain %s) to change it, or remove the rule first",
		e.Domain, e.RuleID, strings.TrimPrefix(e.Domain, "*."))
}

const ownedDisplaySuffix = " (owned)"

func domainGuard(ruleID, display string, owned bool, stored StoredDomainFunc) upsertGuard {
	return upsertGuard{
		before: func() error { return storedDomainConflict(ruleID, display, owned, stored) },
		existing: func(existing string) error {
			return domainBlockConflict(ruleID, display, owned, existing)
		},
	}
}

func domainConflict(ruleID, display, storedDisplay string, owned bool) error {
	base, storedOwned := strings.CutSuffix(storedDisplay, ownedDisplaySuffix)
	if base == "" || base != display {
		return &RuleIDConflictError{RuleID: ruleID, Existing: base}
	}
	if storedOwned && !owned {
		return &OwnedRuleError{RuleID: ruleID, Domain: base}
	}
	return nil
}

func domainBlockConflict(ruleID, display string, owned bool, existing string) error {
	return domainConflict(ruleID, display, blockStoredDomain(existing), owned)
}

func storedDomainConflict(ruleID, display string, owned bool, stored StoredDomainFunc) error {
	if stored == nil {
		return nil
	}
	storedDisplay, found, err := stored(ruleID)
	if err != nil {
		return fmt.Errorf("the stored rule %s cannot be read: %w", ruleID, err)
	}
	if !found {
		return nil
	}
	return domainConflict(ruleID, display, storedDisplay, owned)
}

func UpsertDomainBlock(filePath, ruleID, newBlock string, stored StoredDomainFunc) (string, error) {
	return upsertDomainVia(pathAccess(filePath), ruleID, newBlock, stored, nil)
}

func UpsertDomainBlockUnder(root, rel, ruleID, newBlock string, stored StoredDomainFunc) (string, error) {
	return upsertDomainVia(rootAccess(root, rel), ruleID, newBlock, stored, nil)
}

func UpsertDomainBlockUnderChecked(root, rel, ruleID, newBlock string, stored StoredDomainFunc, final func(old, updated string) error) (string, error) {
	return upsertDomainVia(rootAccess(root, rel), ruleID, newBlock, stored, final)
}

func upsertDomainVia(acc fileAccess, ruleID, newBlock string, stored StoredDomainFunc, final func(old, updated string) error) (string, error) {
	guard := upsertGuard{}
	if display, ok := storedBlockDomain(newBlock); ok && strings.HasPrefix(ruleID, idPrefixDomain) {
		guard = domainGuard(ruleID, display, blockIsOwned(newBlock), stored)
	}
	guard.final = final
	return upsertBlockVia(acc, ruleID, newBlock, guard)
}

func storedBlockDomain(block string) (display string, ok bool) {
	const ifPrefix = `IF input.url REGEX "`
	_, rest, found := strings.Cut(block, ifPrefix)
	if !found {
		return "", false
	}
	end := quotedValueEnd(rest)
	if end < 0 {
		return "", false
	}
	return DomainDisplayFromRegex(unescapeRulesValue(rest[:end]))
}

var ownedOpMarkers = []string{`command OWNED_EGRESS "`, `command OWNED_EGRESS_PIPE_SHELL "`}

func blockIsOwned(block string) bool {
	for _, marker := range ownedOpMarkers {
		if strings.Contains(block, marker) {
			return true
		}
	}
	return false
}

func pipeShellBlockDomain(block string) (domain string, ok bool) {
	_, rest, found := strings.Cut(block, ownedOpMarkers[1])
	if !found {
		return "", false
	}
	end := quotedValueEnd(rest)
	if end < 0 {
		return "", false
	}
	return unescapeRulesValue(rest[:end]), true
}

func blockStoredDomain(block string) string {
	display, ok := storedBlockDomain(block)
	if !ok {
		display, ok = pipeShellBlockDomain(block)
	}
	if !ok || display == "" {
		return ""
	}
	if blockIsOwned(block) {
		display += ownedDisplaySuffix
	}
	return display
}

func commitPackage(entry EntryInput, filePath string, syncer DBSyncer) EntryResult {
	res := EntryResult{Input: entry}

	p, err := ParsePackageInput(packageInputOf(entry))
	if err != nil {
		res.Status = "error"
		res.Error = "invalid package: " + err.Error()
		return res
	}

	block, err := RulesBlockForPackage(p, PackageRuleOptions{Override: entry.Override, MinPriority: entry.MinPriority})
	if err != nil {
		res.Status = "error"
		res.Error = "rule synthesis failed: " + err.Error()
		return res
	}

	ruleID := RuleIDForPackage(p)
	res.RuleID = ruleID

	status, err := AllowlistUpsertBlock(filePath, ruleID, block)
	if err != nil {
		res.Status = "error"
		res.Error = "write failed: " + err.Error()
		return res
	}
	res.Status = status

	if syncer != nil {
		syncer(ruleID, "allow", "execution",
			"Allowed package "+p.Display+" - added from the dashboard.", filePath, block, entry.Override)
	}
	return res
}

func AllowlistUpsertBlock(filePath, ruleID, newBlock string) (string, error) {
	return allowlistUpsertBlockImpl(filePath, ruleID, newBlock)
}
