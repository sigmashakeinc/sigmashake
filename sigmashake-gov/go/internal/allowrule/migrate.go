package allowrule

import (
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const (
	idPrefixDomain = "allow-domain-"
	idPrefixIP     = "allow-ip-"
)

func IsManagedAllowID(id string) bool {
	return strings.HasPrefix(id, idPrefixDomain) || strings.HasPrefix(id, idPrefixIP)
}

func unescapeRulesValue(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '"') {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func BuildIPURLRegex(address string) string {
	if strings.Contains(address, ":") {
		return rePrefix + `\[` + escapeRegexLiteral(address) + `\]` + reSuffix
	}
	return rePrefix + escapeRegexLiteral(address) + reSuffix
}

func RuleIDForIP(address string) string {
	var b strings.Builder
	dash := false
	for _, c := range address {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return idPrefixIP + strings.Trim(b.String(), "-")
}

func ipBlock(address string, priority int, enabled bool, legacy bool) string {
	re := BuildIPURLRegex(address)
	if legacy {
		re = strings.TrimSuffix(re, reSuffix) + reSuffixLegacy
	}
	lines := []string{
		"rule " + RuleIDForIP(address) + " {",
		"  enabled " + strconv.FormatBool(enabled),
		fmt.Sprintf("  priority %d", priority),
		"  severity info",
		"  ALLOW network",
		fmt.Sprintf(`  IF input.url REGEX "%s"`, escapeRulesValue(re)),
		fmt.Sprintf(`  MESSAGE "Allowed IP %s - added from the dashboard."`, address),
		"}",
		"",
	}
	return strings.Join(lines, "\n")
}

func RulesBlockForIP(address string) (string, error) {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return "", fmt.Errorf("invalid IP address %q: %w", address, err)
	}
	if a.Zone() != "" {
		return "", fmt.Errorf("invalid IP address %q: a zone is not allowed", address)
	}
	if re := BuildIPURLRegex(address); IsUnsafe(re) {
		return "", fmt.Errorf("generated IP regex is NFA-unsafe: %s", re)
	}
	return ipBlock(address, PriorityStandard, true, false), nil
}

func withHeader(block string, priority int, enabled bool) string {
	lines := strings.Split(block, "\n")
	lines[1] = "  enabled " + strconv.FormatBool(enabled)
	lines[2] = fmt.Sprintf("  priority %d", priority)
	return strings.Join(lines, "\n")
}

func legacyDomainBlock(p DomainPattern, override bool, priority int, enabled bool, withChainGuard bool) (string, error) {
	guard, err := commandChainGuardCondition()
	if err != nil {
		return "", err
	}
	ifTail := " AND " + guard
	if !withChainGuard {
		ifTail = ""
	}
	sub := ""
	if p.Wildcard {
		sub = reWildcard
	}
	host := escapeRegexLiteral(p.Base)
	urlRe := rePrefix + sub + host + reSuffixLegacy
	cmdRe := `https?://` + sub + host + reSuffixLegacy
	scope := p.Display
	if p.Wildcard {
		scope = p.Base + " and its subdomains"
	}
	tier := ""
	if override {
		tier = " (override)"
	}
	lines := []string{
		"rule " + RuleIDForDomain(p) + " {",
		"  enabled " + strconv.FormatBool(enabled),
		fmt.Sprintf("  priority %d", priority),
		"  severity info",
		"  ALLOW any",
		fmt.Sprintf(`  IF input.url REGEX "%s" OR command REGEX "%s"%s`, escapeRulesValue(urlRe), escapeRulesValue(cmdRe), ifTail),
		fmt.Sprintf(`  MESSAGE "Allowed %s%s - added from the dashboard."`, scope, tier),
		"}",
		"",
	}
	return strings.Join(lines, "\n"), nil
}

func RewriteLegacyAllowRule(id, urlRegex string, priority int, enabled bool, message string, same func(legacy string) bool) (legacy, current string, ok bool) {
	if same == nil {
		same = func(string) bool { return true }
	}
	if !strings.HasSuffix(urlRegex, reSuffixLegacy) {
		return "", "", false
	}
	switch {
	case strings.HasPrefix(id, idPrefixDomain):
		return rewriteLegacyDomain(id, urlRegex, priority, enabled, message, same)
	case strings.HasPrefix(id, idPrefixIP):
		return rewriteLegacyIP(id, urlRegex, priority, enabled, message, same)
	}
	return "", "", false
}

func legacyDomainCandidate(p DomainPattern, override bool, priority int, enabled, guarded bool, message string, same func(string) bool) (text string, ok bool) {
	text, err := legacyDomainBlock(p, override, priority, enabled, guarded)
	if err != nil || !strings.Contains(text, "  MESSAGE \""+message+"\"\n") || !same(text) {
		return "", false
	}
	return text, true
}

func rewriteLegacyDomain(id, urlRegex string, priority int, enabled bool, message string, same func(string) bool) (legacy, current string, ok bool) {
	display, found := DomainDisplayFromRegex(urlRegex)
	if !found {
		return "", "", false
	}
	p, err := ParseStoredDomain(display)
	if err != nil || RuleIDForDomain(p) != id {
		return "", "", false
	}
	for _, override := range []bool{false, true} {
		for _, guarded := range []bool{true, false} {
			legacyText, match := legacyDomainCandidate(p, override, priority, enabled, guarded, message, same)
			if !match {
				continue
			}
			cur, err := RulesBlockForDomain(p, DomainRuleOptions{Override: override})
			if err != nil {
				return "", "", false
			}
			return legacyText, withHeader(cur, priority, enabled), true
		}
	}
	return "", "", false
}

func legacyIPAddress(id, urlRegex string) (string, bool) {
	body, hasPre := strings.CutPrefix(urlRegex, rePrefix)
	body, hasSuf := strings.CutSuffix(body, reSuffixLegacy)
	if !hasPre || !hasSuf {
		return "", false
	}
	body = strings.TrimSuffix(strings.TrimPrefix(body, `\[`), `\]`)
	addr := strings.ReplaceAll(body, `\`, "")
	if a, err := netip.ParseAddr(addr); err != nil || a.Zone() != "" || RuleIDForIP(addr) != id {
		return "", false
	}
	if urlRegex != strings.TrimSuffix(BuildIPURLRegex(addr), reSuffix)+reSuffixLegacy || IsUnsafe(BuildIPURLRegex(addr)) {
		return "", false
	}
	return addr, true
}

func rewriteLegacyIP(id, urlRegex string, priority int, enabled bool, message string, same func(string) bool) (legacy, current string, ok bool) {
	addr, found := legacyIPAddress(id, urlRegex)
	if !found {
		return "", "", false
	}
	legacyText := ipBlock(addr, priority, enabled, true)
	if !strings.Contains(legacyText, "  MESSAGE \""+message+"\"\n") || !same(legacyText) {
		return "", "", false
	}
	return legacyText, ipBlock(addr, priority, enabled, false), true
}

var (
	enabledLineRe  = lazyRe(`^  enabled (true|false)$`)
	priorityLineRe = lazyRe(`^  priority ([0-9]{1,3})$`)
	managedBlockRe = lazyRe(`(?m)^rule[ \t]+(allow-(?:domain|ip)-[A-Za-z0-9_-]+)[ \t]*\{[\s\S]*?\n\}[ \t]*(\r?\n)?`)
)

func migrateBlockText(id, block string) (string, bool) {
	norm := strings.ReplaceAll(block, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(norm, "\n"), "\n")
	f, ok := parseManagedBlock(lines)
	if !ok {
		return "", false
	}
	have := strings.Join(lines, "\n") + "\n"
	_, current, ok := RewriteLegacyAllowRule(id, f.urlRegex, f.priority, f.enabled, f.message,
		func(legacy string) bool { return legacy == have })
	if !ok {
		return "", false
	}
	if strings.Contains(block, "\r\n") {
		current = strings.ReplaceAll(current, "\n", "\r\n")
	}
	return current, true
}

type managedBlockFields struct {
	enabled  bool
	priority int
	urlRegex string
	message  string
}

func quotedValueEnd(rest string) int {
	for i := 0; i < len(rest); i++ {
		if rest[i] == '\\' {
			i++
			continue
		}
		if rest[i] == '"' {
			return i
		}
	}
	return -1
}

func parseManagedBlock(lines []string) (f managedBlockFields, ok bool) {
	if len(lines) != 8 {
		return f, false
	}
	em := enabledLineRe().FindStringSubmatch(lines[1])
	pm := priorityLineRe().FindStringSubmatch(lines[2])
	if em == nil || pm == nil {
		return f, false
	}
	priority, err := strconv.Atoi(pm[1])
	if err != nil {
		return f, false
	}
	const ifPrefix = `  IF input.url REGEX "`
	if !strings.HasPrefix(lines[5], ifPrefix) {
		return f, false
	}
	rest := lines[5][len(ifPrefix):]
	end := quotedValueEnd(rest)
	const msgPrefix = `  MESSAGE "`
	if end < 0 || !strings.HasPrefix(lines[6], msgPrefix) || !strings.HasSuffix(lines[6], `"`) {
		return f, false
	}
	return managedBlockFields{
		enabled:  em[1] == "true",
		priority: priority,
		urlRegex: unescapeRulesValue(rest[:end]),
		message:  lines[6][len(msgPrefix) : len(lines[6])-1],
	}, true
}

func MigrateAllowRulesFile(path string) ([]string, error) {
	return migrateBlocksFile(path, managedBlockRe(), migrateBlockText)
}

func migrateBlocksFile(path string, re *regexp.Regexp, rewrite func(id, block string) (string, bool)) ([]string, error) {
	unlock, err := LockFiles()
	if err != nil {
		return nil, err
	}
	defer unlock()

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	out := re.ReplaceAllStringFunc(string(raw), func(match string) string {
		id := re.FindStringSubmatch(match)[1]
		repl, ok := rewrite(id, match)
		if !ok {
			return match
		}
		if !strings.HasSuffix(match, "\n") {
			repl = strings.TrimRight(repl, "\r\n")
		}
		ids = append(ids, id)
		return repl
	})
	if len(ids) == 0 {
		return nil, nil
	}
	if err := WriteFileAtomic(path, []byte(out), 0o644); err != nil {
		return nil, err
	}
	return ids, nil
}
