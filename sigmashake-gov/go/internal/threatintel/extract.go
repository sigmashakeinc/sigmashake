package threatintel

import "strings"

func ExtractCandidates(haystack string, t IocType) []string {
	if haystack == "" {
		return nil
	}
	switch t {
	case IocTypeURL:
		return dedupStrings(extractURLs(haystack))
	case IocTypeDomain:
		return dedupStrings(extractDomains(haystack))
	case IocTypeIP:
		return dedupStrings(extractIPs(haystack))
	case IocTypeHash:
		return dedupStrings(extractHashes(haystack))
	case IocTypePackage:
		return dedupStrings(extractPackages(haystack))
	default:
		return nil
	}
}

func dedupStrings(in []string) []string {
	if len(in) <= 1 {
		return in
	}
	seen := make(map[string]struct{}, len(in))
	out := in[:0]
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func isURLByte(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\v', '\f',
		'"', '\'', '`', '<', '>', '(', ')', '[', ']', '{', '}', '|', '\\':
		return false
	}
	return c >= 0x21 && c < 0x7f
}

func trimURLTrailing(s string) string {
	return strings.TrimRight(s, ".,;:!?")
}

func extractURLs(haystack string) []string {
	var out []string
	low := strings.ToLower(haystack)
	for i := 0; i < len(haystack); {
		var schemeLen int
		if strings.HasPrefix(low[i:], "https://") {
			schemeLen = len("https://")
		} else if strings.HasPrefix(low[i:], "http://") {
			schemeLen = len("http://")
		} else {
			i++
			continue
		}
		j := i + schemeLen
		for j < len(haystack) && isURLByte(haystack[j]) {
			j++
		}
		tok := trimURLTrailing(haystack[i:j])
		if len(tok) > schemeLen {
			out = append(out, tok)
		}
		i = j
	}
	return out
}

func extractDomains(haystack string) []string {
	var out []string
	for _, u := range extractURLs(haystack) {
		if host := hostFromURL(u); host != "" {
			out = append(out, host)
		}
	}
	for _, tok := range splitDomainTokens(haystack) {
		if looksLikeDomain(tok) {
			out = append(out, strings.ToLower(strings.TrimSuffix(tok, ".")))
		}
	}
	return out
}

func hostFromURL(u string) string {
	s := u
	if idx := strings.Index(strings.ToLower(s), "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if at := strings.IndexByte(s, '@'); at >= 0 {
		s = s[at+1:]
	}
	if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}
	if c := strings.IndexByte(s, ':'); c >= 0 {
		s = s[:c]
	}
	return strings.ToLower(strings.TrimSuffix(s, "."))
}

func splitDomainTokens(haystack string) []string {
	return strings.FieldsFunc(haystack, func(r rune) bool {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return false
		}
		if r == '.' || r == '-' {
			return false
		}
		return true
	})
}

func looksLikeDomain(tok string) bool {
	tok = strings.TrimSuffix(tok, ".")
	if len(tok) < 4 || !strings.Contains(tok, ".") {
		return false
	}
	if isIPv4(tok) {
		return false
	}
	labels := strings.Split(tok, ".")
	return validTLD(labels[len(labels)-1]) && noEmptyLabel(labels)
}

func validTLD(tld string) bool {
	if len(tld) < 2 {
		return false
	}
	for i := 0; i < len(tld); i++ {
		c := tld[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func noEmptyLabel(labels []string) bool {
	for _, l := range labels {
		if l == "" {
			return false
		}
	}
	return true
}

func extractIPs(haystack string) []string {
	var out []string
	for _, tok := range strings.FieldsFunc(haystack, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r == '.')
	}) {
		if isIPv4(tok) {
			out = append(out, tok)
		}
	}
	for i := 0; i < len(haystack); i++ {
		if haystack[i] != '[' {
			continue
		}
		j := strings.IndexByte(haystack[i:], ']')
		if j < 0 {
			break
		}
		inner := haystack[i+1 : i+j]
		if strings.Contains(inner, ":") && isHexColonToken(inner) {
			out = append(out, strings.ToLower(inner))
		}
		i += j
	}
	return out
}

func isIPv4(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if !ipv4Octet(p) {
			return false
		}
	}
	return true
}

func ipv4Octet(p string) bool {
	if len(p) == 0 || len(p) > 3 {
		return false
	}
	n := 0
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	if n > 255 {
		return false
	}
	if len(p) > 1 && p[0] == '0' {
		return false
	}
	return true
}

func isHexColonToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ':' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

func extractHashes(haystack string) []string {
	var out []string
	for _, tok := range strings.FieldsFunc(haystack, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F')
	}) {
		switch len(tok) {
		case 32, 40, 64:
			out = append(out, strings.ToLower(tok))
		}
	}
	return out
}

var installVerbs = map[string]struct{}{
	"install": {}, "add": {}, "i": {}, "require": {},
}

var pkgManagers = map[string]struct{}{
	"npm": {}, "npx": {}, "pnpm": {}, "yarn": {}, "bun": {}, "bunx": {},
	"pip": {}, "pip3": {}, "pipx": {}, "poetry": {}, "uv": {},
	"gem": {}, "cargo": {}, "go": {},
}

func extractPackages(haystack string) []string {
	var out []string
	for _, line := range strings.Split(haystack, "\n") {
		for _, seg := range splitShellSegments(line) {
			out = append(out, packagesFromSegment(seg)...)
		}
	}
	return out
}

func splitShellSegments(line string) []string {
	repl := strings.NewReplacer("&&", "\x00", "||", "\x00", ";", "\x00", "|", "\x00", "&", "\x00")
	return strings.Split(repl.Replace(line), "\x00")
}

func packagesFromSegment(seg string) []string {
	fields := strings.Fields(seg)
	if len(fields) < 2 {
		return nil
	}
	mgr := strings.ToLower(fields[0])
	if _, ok := pkgManagers[mgr]; !ok {
		return nil
	}
	verbIdx := -1
	for i := 1; i < len(fields); i++ {
		if _, ok := installVerbs[strings.ToLower(fields[i])]; ok {
			verbIdx = i
			break
		}
	}
	if verbIdx < 0 {
		return nil
	}
	var out []string
	for i := verbIdx + 1; i < len(fields); i++ {
		operand := fields[i]
		if strings.HasPrefix(operand, "-") {
			continue
		}
		name := stripVersionSpec(operand)
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

func stripVersionSpec(operand string) string {
	s := operand
	for _, sep := range []string{"==", ">=", "<=", "~=", "!=", ">", "<"} {
		if idx := strings.Index(s, sep); idx > 0 {
			s = s[:idx]
		}
	}
	if strings.HasPrefix(s, "@") {
		if at := strings.LastIndexByte(s, '@'); at > 0 {
			s = s[:at]
		}
	} else if at := strings.IndexByte(s, '@'); at > 0 {
		s = s[:at]
	}
	return strings.TrimSpace(s)
}
