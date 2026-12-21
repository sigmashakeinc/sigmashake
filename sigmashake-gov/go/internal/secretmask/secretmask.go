package secretmask

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

const Redacted = "[REDACTED_SECRET]"

const bearerPrefix = "Bearer "

func lazyRe(expr string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
}

var (
	reAnthropic = lazyRe(`sk-ant-api03-[A-Za-z0-9\-_]{20,}`)
	reGitHubPAT = lazyRe(`ghp_[A-Za-z0-9]{36}\b`)
	reGitHubFG  = lazyRe(`github_pat_[A-Za-z0-9_]{82,}\b`)
	reAWSKey    = lazyRe(`AKIA[0-9A-Z]{16}\b`)
	reBearer    = lazyRe(`Bearer[ \t\r\n\f\v\x{00A0}]+([A-Za-z0-9\-._~+/]{16,}={0,2})`)
)

const (
	KindAnthropicKey      = "anthropic-key"
	KindSKKey             = "sk-key"
	KindGitHubToken       = "github-token"
	KindGitHubFineGrained = "github-fine-grained-token"
	KindAWSAccessKey      = "aws-access-key"
	KindBearerToken       = "bearer-token"
	KindURLPassword       = "url-password"
)

var Kinds = [...]string{
	KindAnthropicKey, KindSKKey, KindGitHubToken, KindGitHubFineGrained,
	KindAWSAccessKey, KindBearerToken, KindURLPassword,
}

type Span struct {
	Start, End int
	Kind       string
}

type rule struct {
	lit  string
	kind string
	run  func(string) string
	find func(string) []Span
}

var rules = [...]rule{
	{"sk-ant-api03-", KindAnthropicKey, replaceRe(reAnthropic), reSpans(reAnthropic, KindAnthropicKey, 0)},
	{"sk-", KindSKKey, maskSK, skSpans},
	{"ghp_", KindGitHubToken, replaceRe(reGitHubPAT), reSpans(reGitHubPAT, KindGitHubToken, 0)},
	{"github_pat_", KindGitHubFineGrained, replaceRe(reGitHubFG), reSpans(reGitHubFG, KindGitHubFineGrained, 0)},
	{"AKIA", KindAWSAccessKey, replaceRe(reAWSKey), reSpans(reAWSKey, KindAWSAccessKey, 0)},
	{"Bearer", KindBearerToken, replaceBearer, reSpans(reBearer, KindBearerToken, 1)},
	{"://", KindURLPassword, maskURLUserinfo, urlSpans},
}

func replaceRe(re func() *regexp.Regexp) func(string) string {
	return func(s string) string {
		return re().ReplaceAllString(s, Redacted)
	}
}

func reSpans(re func() *regexp.Regexp, kind string, group int) func(string) []Span {
	return func(s string) []Span {
		var out []Span
		for _, m := range re().FindAllStringSubmatchIndex(s, -1) {
			out = append(out, Span{Start: m[2*group], End: m[2*group+1], Kind: kind})
		}
		return out
	}
}

func replaceSpans(s string, spans []Span) string {
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, sp := range spans {
		b.WriteString(s[last:sp.Start])
		b.WriteString(Redacted)
		last = sp.End
	}
	b.WriteString(s[last:])
	return b.String()
}

func FindAll(s string) []Span {
	var out []Span
	for _, r := range rules {
		if !strings.Contains(s, r.lit) {
			continue
		}
		for _, sp := range r.find(s) {
			if !overlaps(out, sp) {
				out = append(out, sp)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

func overlaps(spans []Span, sp Span) bool {
	for _, o := range spans {
		if sp.Start < o.End && o.Start < sp.End {
			return true
		}
	}
	return false
}

func replaceBearer(s string) string {
	return reBearer().ReplaceAllString(s, bearerPrefix+Redacted)
}

const maxPasses = 8

func Mask(s string) string {
	for i := 0; i < maxPasses; i++ {
		next := maskPass(s)
		if next == s {
			return s
		}
		s = next
	}
	return s
}

func maskPass(s string) string {
	for _, r := range rules {
		if strings.Contains(s, r.lit) {
			s = r.run(s)
		}
	}
	return s
}

func isWord(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isKeyByte(c byte) bool {
	return c == '-' || isWord(c)
}

const skMinRun = 20

func maskSK(s string) string { return replaceSpans(s, skSpans(s)) }

func skSpans(s string) []Span {
	var out []Span
	from := 0
	for {
		i := strings.Index(s[from:], "sk-")
		if i < 0 {
			break
		}
		a := from + i
		from = a + 1
		if !skBoundaryBefore(s, a) {
			continue
		}
		end := a + 3
		for end < len(s) && isKeyByte(s[end]) {
			end++
		}
		if end-(a+3) < skMinRun {
			continue
		}
		out = append(out, Span{Start: a, End: end, Kind: KindSKKey})
		from = end
	}
	return out
}

func skBoundaryBefore(s string, a int) bool {
	return a == 0 || !isWord(s[a-1]) || simpleEscapeBefore(s, a) || unicodeEscapeBefore(s, a)
}

func simpleEscapeBefore(s string, a int) bool {
	return a >= 2 && s[a-2] == '\\' && strings.IndexByte("nrtbf", s[a-1]) >= 0
}

func unicodeEscapeBefore(s string, a int) bool {
	if a < 6 || s[a-6] != '\\' || s[a-5] != 'u' {
		return false
	}
	for _, c := range []byte(s[a-4 : a]) {
		if !isHex(c) {
			return false
		}
	}
	return true
}

func isSchemeByte(c byte) bool {
	return isWord(c) && c != '_' || c == '+' || c == '.' || c == '-'
}

func isAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v'
}

func isUserinfoStop(c byte) bool {
	return isSpaceByte(c) || c == '/' || c == '@' || c == '"' || c == '\'' || c == '\\'
}

func maskURLUserinfo(s string) string { return replaceSpans(s, urlSpans(s)) }

func urlSpans(s string) []Span {
	var out []Span
	last, from := 0, 0
	for {
		i := strings.Index(s[from:], "://")
		if i < 0 {
			break
		}
		i += from
		from = i + 3
		if !urlSchemeBefore(s, i, last) {
			continue
		}
		colon, at, ok := urlUserinfoEnds(s, from)
		if !ok {
			continue
		}
		out = append(out, Span{Start: colon + 1, End: at, Kind: KindURLPassword})
		last, from = at, at+1
	}
	return out
}

func urlUserinfoEnds(s string, from int) (colon, at int, ok bool) {
	colon = userinfoRun(s, from, false)
	if colon == from || !byteIs(s, colon, ':') {
		return 0, 0, false
	}
	at = userinfoRun(s, colon+1, true)
	if at == colon+1 || !byteIs(s, at, '@') {
		return 0, 0, false
	}
	return colon, at, true
}

func userinfoRun(s string, from int, allowColon bool) int {
	i := from
	for i < len(s) && !isUserinfoStop(s[i]) && (allowColon || s[i] != ':') {
		i++
	}
	return i
}

func byteIs(s string, i int, c byte) bool {
	return i < len(s) && s[i] == c
}

func urlSchemeBefore(s string, i, floor int) bool {
	j := i
	for j > floor && isSchemeByte(s[j-1]) {
		j--
	}
	for k := j; k < i; k++ {
		if isAlpha(s[k]) && (k == 0 || !isWord(s[k-1])) {
			return true
		}
	}
	return false
}
