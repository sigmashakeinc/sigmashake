package allowrule

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	PriorityStandard = 70
	PriorityOverride = 110
	PriorityMax      = 255
)

func BlockPriority(override bool, minPriority int) (int, error) {
	priority := PriorityStandard
	if override {
		priority = PriorityOverride
	}
	if minPriority > priority {
		priority = minPriority
	}
	if priority > PriorityMax {
		return 0, fmt.Errorf("priority %d is above the maximum %d", priority, PriorityMax)
	}
	return priority, nil
}

const ShellChainGuardRegex = "[;&|\\n`]|\\$\\("

func commandChainGuardCondition() (string, error) {
	if IsUnsafe(ShellChainGuardRegex) {
		return "", fmt.Errorf("shell-chain guard regex is NFA-unsafe: %s", ShellChainGuardRegex)
	}
	return fmt.Sprintf(`command NOT REGEX "%s"`, escapeRulesValue(ShellChainGuardRegex)), nil
}

const CommandAnchorRegex = `^curl `

const CommandMetaGuardRegex = "[<>{}()$'\"\\\\#`]|[^ -~]"

const CommandFlagGuardRegex = ` -(?![sSLfvInq]+(?: |$))(?!-(?:silent|show-error|fail|location|compressed|verbose|head|include|quiet|no-verbose|spider)(?: |$))`

func BuildDomainTokenRegex(p DomainPattern) string {
	sub := ""
	if p.Wildcard {
		sub = reWildcard
	}
	return ` (?!-)(?!https?://` + sub + escapeRegexLiteral(p.Base) + reCmdSuffix + `)[^ ]`
}

type DomainPattern struct {
	Wildcard bool
	Base     string
	Display  string
}

var labelRE = lazyRe(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func ParseDomainInput(raw string) (DomainPattern, error) {
	if looksLikeIPv6(domainHostText(raw)) {
		return DomainPattern{}, errors.New(errDomainIsIP)
	}
	p, err := ParseStoredDomain(raw)
	if err != nil {
		return DomainPattern{}, err
	}
	if isIPLikeHost(p.Base) {
		return DomainPattern{}, errors.New(errDomainIsIP)
	}
	if p.Wildcard && isSuffixWildcard(p.Base) {
		return DomainPattern{}, errors.New(errWildcardSuffix)
	}
	if isLocalHost(p.Base) {
		return DomainPattern{}, errors.New(errDomainLocal)
	}
	return p, nil
}

func isLocalHost(base string) bool {
	return base == "localhost" || strings.HasSuffix(base, ".localhost") ||
		strings.HasSuffix(base, ".local") || strings.HasSuffix(base, ".internal")
}

func ParseStoredDomain(raw string) (DomainPattern, error) {
	v := cleanDomainInput(raw)
	if v == "" {
		return DomainPattern{}, errors.New("empty domain")
	}
	if strings.HasPrefix(v, "*") && !strings.HasPrefix(v, "*.") {
		v = "*." + v[1:]
	}
	wildcard := strings.HasPrefix(v, "*.")
	base := v
	if wildcard {
		base = v[2:]
	}
	labels := strings.Split(base, ".")
	if len(labels) < 2 {
		return DomainPattern{}, fmt.Errorf("domain %q has fewer than 2 labels", v)
	}
	for _, l := range labels {
		if !labelRE().MatchString(l) {
			return DomainPattern{}, fmt.Errorf("invalid label %q in domain", l)
		}
	}
	display := base
	if wildcard {
		display = "*." + base
	}
	return DomainPattern{Wildcard: wildcard, Base: base, Display: display}, nil
}

const errDomainIsIP = "IP addresses are not domains. Enter a domain name, such as example.com."

const errDomainLocal = "Local hosts do not need an allow rule."

const errWildcardSuffix = "That wildcard covers a public suffix. Use a narrower domain."

var WildcardSuffixBlocklist = []string{
	"co.uk", "org.uk", "ac.uk", "gov.uk", "com.au", "net.au", "org.au", "co.jp", "co.nz",
	"co.za", "com.br", "com.cn", "com.mx", "co.in", "co.kr", "com.tr", "com.sg", "com.hk",
	"github.io", "githubusercontent.com", "herokuapp.com", "vercel.app", "pages.dev",
	"workers.dev", "r2.dev", "trycloudflare.com", "cloudfront.net", "amazonaws.com",
	"s3.amazonaws.com", "elasticbeanstalk.com", "ngrok.io", "ngrok-free.app", "ngrok.app",
	"web.app", "firebaseapp.com", "appspot.com", "netlify.app", "azurewebsites.net",
	"azureedge.net", "blob.core.windows.net", "blogspot.com", "glitch.me", "repl.co",
	"replit.dev", "fly.dev", "onrender.com", "railway.app", "deno.dev", "surge.sh",
	"vercel.sh", "netlify.com", "gitlab.io", "bitbucket.io",
}

var secondLevelLabels = []string{"co", "com", "net", "org", "gov", "edu", "ac", "ne", "or"}

func isSuffixWildcard(base string) bool {
	return slices.Contains(WildcardSuffixBlocklist, base) || isCountrySecondLevel(base)
}

func isCountrySecondLevel(base string) bool {
	labels := strings.Split(base, ".")
	if len(labels) != 2 || !slices.Contains(secondLevelLabels, labels[0]) || len(labels[1]) != 2 {
		return false
	}
	for _, c := range labels[1] {
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

func isIPLikeHost(base string) bool {
	labels := strings.Split(base, ".")
	allNumeric := true
	for _, l := range labels {
		if !isAllDigits(l) {
			allNumeric = false
		}
		if strings.HasPrefix(l, "0x") {
			return true
		}
	}
	return allNumeric || isAllDigits(labels[len(labels)-1])
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func looksLikeIPv6(host string) bool {
	host = strings.TrimPrefix(host, "*.")
	if strings.HasPrefix(host, "[") {
		return true
	}
	if strings.Count(host, ":") < 2 {
		return false
	}
	for _, c := range host {
		if !(c == ':' || c == '.' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func domainHostText(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if i := strings.IndexAny(s, "/\\ \t?#"); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(s)
}

func cleanDomainInput(raw string) string {
	s := domainHostText(raw)
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		if isAllDigits(s[idx+1:]) {
			s = s[:idx]
		}
	}
	return s
}

const (
	rePrefix       = `^https?://`
	reWildcard     = `(?:[a-z0-9.-]+\.)?`
	reSuffix       = `(?::[0-9]+)?(?:[/?#]|$)`
	reCmdSuffix    = `(?::[0-9]+)?(?:/| |$)`
	reSuffixLegacy = `(?:[:/?#]|$)`
)

func BuildDomainURLRegex(p DomainPattern) string {
	sub := ""
	if p.Wildcard {
		sub = reWildcard
	}
	return rePrefix + sub + escapeRegexLiteral(p.Base) + reSuffix
}

func domainRegexSuffix(value string) (string, bool) {
	for _, s := range []string{reSuffix, reSuffixLegacy} {
		if strings.HasSuffix(value, s) {
			return s, len(value) >= len(rePrefix)+len(s)
		}
	}
	return "", false
}

func unescapeRegexLiteral(body string) string {
	var host strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' && i+1 < len(body) {
			i++
		}
		host.WriteByte(body[i])
	}
	return host.String()
}

func DomainDisplayFromRegex(value string) (string, bool) {
	suffix, ok := domainRegexSuffix(value)
	if !ok || !strings.HasPrefix(value, rePrefix) {
		return "", false
	}
	body := value[len(rePrefix) : len(value)-len(suffix)]
	body, wildcard := strings.CutPrefix(body, reWildcard)
	display := unescapeRegexLiteral(body)
	if wildcard {
		display = "*." + display
	}
	p, err := ParseStoredDomain(display)
	if err != nil {
		return "", false
	}
	current := BuildDomainURLRegex(p)
	legacy := strings.TrimSuffix(current, reSuffix) + reSuffixLegacy
	if value != current && value != legacy {
		return "", false
	}
	return p.Display, true
}

func BuildDomainCommandRegex(p DomainPattern) string {
	sub := ""
	if p.Wildcard {
		sub = reWildcard
	}
	return `https?://` + sub + escapeRegexLiteral(p.Base) + reCmdSuffix
}

func BuildDomainOtherHostRegex(p DomainPattern) string {
	sub := ""
	if p.Wildcard {
		sub = reWildcard
	}
	return `://(?!` + sub + escapeRegexLiteral(p.Base) + reCmdSuffix + `)`
}

func RuleIDForDomain(p DomainPattern) string {
	slug := slugify(p.Base)
	if p.Wildcard {
		return idPrefixDomainWild + slug
	}
	return idPrefixDomain + slug
}

type DomainRuleOptions struct {
	MinPriority int
	Override    bool
	Owned       bool
	Widened     bool
}

func RulesBlockForDomain(p DomainPattern, opts DomainRuleOptions) (string, error) {
	if opts.Owned {
		return rulesBlockForOwnedDomain(p, opts)
	}
	return rulesBlockForF7Domain(p, opts)
}

func rulesBlockForF7Domain(p DomainPattern, opts DomainRuleOptions) (string, error) {
	urlRegex := BuildDomainURLRegex(p)
	cmdRegex := BuildDomainCommandRegex(p)
	otherHostRegex := BuildDomainOtherHostRegex(p)
	arm := f7ArmFor(p, opts.Widened)
	tokenRegex := arm.token

	for name, re := range map[string]string{
		"anchor": arm.anchor, "meta guard": arm.meta,
		"flag guard": arm.flag, "token guard": tokenRegex, "extra guard": arm.extra,
	} {
		if IsUnsafe(re) {
			return "", fmt.Errorf("generated %s regex is NFA-unsafe: %s", name, re)
		}
	}
	if IsUnsafe(urlRegex) {
		return "", fmt.Errorf("generated URL regex is NFA-unsafe: %s", urlRegex)
	}
	if IsUnsafe(cmdRegex) {
		return "", fmt.Errorf("generated command regex is NFA-unsafe: %s", cmdRegex)
	}
	if IsUnsafe(otherHostRegex) {
		return "", fmt.Errorf("generated other-host regex is NFA-unsafe: %s", otherHostRegex)
	}

	guard, err := commandChainGuardCondition()
	if err != nil {
		return "", err
	}

	id := RuleIDForDomain(p)
	urlEsc := escapeRulesValue(urlRegex)
	cmdEsc := escapeRulesValue(cmdRegex)
	otherHostEsc := escapeRulesValue(otherHostRegex)
	anchorEsc := escapeRulesValue(arm.anchor)
	metaEsc := escapeRulesValue(arm.meta)
	flagEsc := escapeRulesValue(arm.flag)
	tokenEsc := escapeRulesValue(tokenRegex)
	priority, err := BlockPriority(opts.Override, opts.MinPriority)
	if err != nil {
		return "", err
	}
	scope := p.Display
	if p.Wildcard {
		scope = p.Base + " and its subdomains"
	}
	tier := ""
	if opts.Override {
		tier = " (override)"
	}
	lines := []string{
		"rule " + id + " {",
		"  enabled true",
		fmt.Sprintf("  priority %d", priority),
		"  severity info",
		"  ALLOW any",
		fmt.Sprintf(`  IF input.url REGEX "%s" OR command REGEX "%s" AND command REGEX "%s" AND %s AND command NOT REGEX "%s" AND command NOT REGEX "%s" AND command NOT REGEX "%s" AND command NOT REGEX "%s"%s`,
			urlEsc, cmdEsc, anchorEsc, guard, metaEsc, flagEsc, otherHostEsc, tokenEsc, arm.extraClause()),
		fmt.Sprintf(`  MESSAGE "Allowed %s%s - added from the dashboard."`, scope, tier),
		"}",
		"",
	}
	return strings.Join(lines, "\n"), nil
}

type KnownManager string

const (
	ManagerNPM   KnownManager = "npm"
	ManagerPNPM  KnownManager = "pnpm"
	ManagerYarn  KnownManager = "yarn"
	ManagerPip   KnownManager = "pip"
	ManagerCargo KnownManager = "cargo"
	ManagerBrew  KnownManager = "brew"
	ManagerApt   KnownManager = "apt"
	ManagerAny   KnownManager = "any"
)

type PackagePattern struct {
	Manager KnownManager
	Name    string
	Display string
}

var packageNameRE = lazyRe(`^[@a-zA-Z0-9][-a-zA-Z0-9._/@]{0,127}$`)

func ParsePackageInput(raw string) (PackagePattern, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return PackagePattern{}, errors.New("empty package name")
	}

	manager, name := detectManagerAndName(s)

	name = stripVersionSuffix(name)
	name = strings.TrimSpace(name)

	if name == "" {
		return PackagePattern{}, errors.New("could not extract package name")
	}
	if !packageNameRE().MatchString(name) {
		return PackagePattern{}, fmt.Errorf("invalid package name %q", name)
	}

	display := string(manager) + ":" + name
	return PackagePattern{Manager: manager, Name: name, Display: display}, nil
}

func detectManagerAndName(s string) (KnownManager, string) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ManagerAny, s
	}

	verb := strings.ToLower(fields[0])

	if manager, ok := managerForVerb(verb); ok {
		return manager, installPackageToken(fields)
	}

	name := firstNonFlagToken(fields)
	return ManagerAny, name
}

const installSkipTokens = 2

func managerForVerb(verb string) (KnownManager, bool) {
	switch verb {
	case "npm":
		return ManagerNPM, true
	case "pnpm":
		return ManagerPNPM, true
	case "yarn":
		return ManagerYarn, true
	case "pip", "pip3":
		return ManagerPip, true
	case "cargo":
		return ManagerCargo, true
	case "brew":
		return ManagerBrew, true
	case "apt", "apt-get":
		return ManagerApt, true
	}
	return "", false
}

func installPackageToken(fields []string) string {
	name := firstNonFlagToken(fields[1:])
	if isInstallSubcommand(name) {
		name = firstNonFlagToken(fields[installSkipTokens:])
	}
	return name
}

func isInstallSubcommand(name string) bool {
	if name == "" {
		return false
	}
	switch strings.ToLower(name) {
	case "install", "add", "i", "remove", "uninstall":
		return true
	}
	return false
}

func firstNonFlagToken(tokens []string) string {
	for _, t := range tokens {
		if !strings.HasPrefix(t, "-") && t != "" {
			return t
		}
	}
	return ""
}

func stripVersionSuffix(name string) string {
	if name == "" {
		return ""
	}
	if idx := strings.Index(name, "=="); idx > 0 {
		return name[:idx]
	}
	if idx := strings.Index(name, ":"); idx > 0 {
		return name[:idx]
	}
	if len(name) > 1 {
		if idx := strings.Index(name[1:], "@"); idx >= 0 {
			return name[:idx+1]
		}
	}
	return name
}

func RuleIDForPackage(p PackagePattern) string {
	slug := slugify(p.Name)
	return fmt.Sprintf("allow-pkg-%s-%s", p.Manager, slug)
}

func BuildPackageCommandRegex(p PackagePattern) (string, error) {
	pkgEsc := escapeRegexLiteral(p.Name)
	var pat string
	switch p.Manager {
	case ManagerNPM:
		pat = `npm [a-zA-Z _\-@./0-9]*` + pkgEsc
	case ManagerPNPM:
		pat = `pnpm [a-zA-Z _\-@./0-9]*` + pkgEsc
	case ManagerYarn:
		pat = `yarn [a-zA-Z _\-@./0-9]*` + pkgEsc
	case ManagerPip:
		pat = `pip[0-9]? [a-zA-Z _\-./0-9]*` + pkgEsc
	case ManagerCargo:
		pat = `cargo [a-zA-Z _\-./0-9]*` + pkgEsc
	case ManagerBrew:
		pat = `brew [a-zA-Z _\-./0-9]*` + pkgEsc
	case ManagerApt:
		pat = `apt(?:-get)? [a-zA-Z _\-./0-9]*` + pkgEsc
	default:
		pat = pkgEsc
	}

	if IsUnsafe(pat) {
		return "", fmt.Errorf("generated package regex is NFA-unsafe: %s", pat)
	}
	return pat, nil
}

type PackageRuleOptions struct {
	Override    bool
	MinPriority int
}

func RulesBlockForPackage(p PackagePattern, opts PackageRuleOptions) (string, error) {
	cmdRegex, err := BuildPackageCommandRegex(p)
	if err != nil {
		return "", err
	}

	guard, err := commandChainGuardCondition()
	if err != nil {
		return "", err
	}

	id := RuleIDForPackage(p)
	cmdEsc := escapeRulesValue(cmdRegex)
	priority, err := BlockPriority(opts.Override, opts.MinPriority)
	if err != nil {
		return "", err
	}
	tier := ""
	if opts.Override {
		tier = " (override)"
	}
	lines := []string{
		"rule " + id + " {",
		"  enabled true",
		fmt.Sprintf("  priority %d", priority),
		"  severity info",
		"  ALLOW execution",
		fmt.Sprintf(`  IF command REGEX "%s" AND %s`, cmdEsc, guard),
		fmt.Sprintf(`  MESSAGE "Allowed package %s%s - added from the dashboard."`, p.Display, tier),
		"}",
		"",
	}
	return strings.Join(lines, "\n"), nil
}

func IsUnsafe(pattern string) bool {
	const maxPatternLen = 500
	if len(pattern) > maxPatternLen {
		return true
	}
	i := 0
	for i < len(pattern) {
		if pattern[i] == '\\' {
			i += 2
			continue
		}
		if pattern[i] == '(' && isUnsafeGroupAt(pattern, i) {
			return true
		}
		i++
	}
	return false
}

func isUnsafeGroupAt(pattern string, i int) bool {
	g := unsafeGroupScan{depth: 1}
	j := skipGroupModifier(pattern, i+1)
	for j < len(pattern) && g.depth > 0 {
		if pattern[j] == '\\' {
			j += 2
			continue
		}
		if g.step(pattern[j]) {
			break
		}
		j++
	}
	if !g.closedWithHazard() || j+1 >= len(pattern) {
		return false
	}
	return isGroupRepeater(pattern[j+1])
}

func skipGroupModifier(pattern string, j int) int {
	if j < len(pattern) && pattern[j] == '?' {
		j++
		if j < len(pattern) && (pattern[j] == ':' || pattern[j] == '=' || pattern[j] == '!') {
			j++
		}
	}
	return j
}

type unsafeGroupScan struct {
	depth          int
	hasQuantifier  bool
	hasAlternation bool
}

func (g *unsafeGroupScan) step(c byte) bool {
	if c == '(' {
		g.depth++
	}
	if c == ')' {
		g.depth--
		if g.depth == 0 {
			return true
		}
	}
	if c == '|' && g.depth == 1 {
		g.hasAlternation = true
	}
	if isQuantifierByte(c) {
		g.hasQuantifier = true
	}
	return false
}

func (g *unsafeGroupScan) closedWithHazard() bool {
	return g.depth == 0 && (g.hasQuantifier || g.hasAlternation)
}

func isQuantifierByte(c byte) bool {
	return c == '+' || c == '*' || c == '?' || c == '{'
}

func isGroupRepeater(c byte) bool {
	return c == '+' || c == '*' || c == '{'
}

func escapeRegexLiteral(s string) string {
	const meta = `.*+?^${}()|[\]`
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune(meta, c) || c == '\\' {
			b.WriteRune('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func escapeRulesValue(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func slugify(s string) string {
	var b strings.Builder
	prev := '-'
	for _, c := range strings.ToLower(s) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteRune(c)
			prev = c
		} else if prev != '-' {
			b.WriteRune('-')
			prev = '-'
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "pkg"
	}
	return out
}
