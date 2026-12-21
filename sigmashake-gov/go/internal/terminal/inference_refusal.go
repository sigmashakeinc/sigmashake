package terminal

const refusalLookbehind = 300

const refusalAPIErrorPhrase = "api error"

type refusalRule struct {
	provider     string
	kind         string
	phrase       string
	needAPIError bool
}

var refusalRules = []refusalRule{
	{CredKindAnthropic, CredRefusalCreditLow, apiLimitCreditPhrase, false},
	{CredKindAnthropic, CredRefusalSpendLimit, apiLimitSpendPhrase, false},
	{CredKindAnthropic, CredRefusalSpendLimit, apiLimitWorkspacePhrase, false},
	{CredKindAnthropic, CredRefusalAuth, "api error: 401", false},
	{CredKindAnthropic, CredRefusalAuth, "api error: 403", false},
	{CredKindAnthropic, CredRefusalAuth, "authentication_error", true},
	{CredKindAnthropic, CredRefusalAuth, "permission_error", true},
	{CredKindAnthropic, CredRefusalAuth, "invalid x-api-key", true},
	{CredKindAnthropic, CredRefusalAuth, "invalid api key", true},
}

var (
	refusalByFirst [256][]int
	refusalMaxLen  int
)

func init() {
	for i, r := range refusalRules {
		refusalByFirst[r.phrase[0]] = append(refusalByFirst[r.phrase[0]], i)
		refusalMaxLen = max(refusalMaxLen, len(r.phrase))
	}
}

func asciiLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func refusalPhraseAt[T ~string | ~[]byte](text T, i int, w string) bool {
	if i+len(w) > len(text) {
		return false
	}
	for k := 0; k < len(w); k++ {
		if asciiLower(text[i+k]) != w[k] {
			return false
		}
	}
	return true
}

func hasAPIErrorBefore(tail, chunk []byte, i int) bool {
	var buf []byte
	if i >= refusalLookbehind {
		buf = chunk[i-refusalLookbehind : i]
	} else {
		n := min(len(tail), refusalLookbehind-i)
		buf = make([]byte, 0, n+i)
		buf = append(append(buf, tail[len(tail)-n:]...), chunk[:i]...)
	}
	for j := 0; j+len(refusalAPIErrorPhrase) <= len(buf); j++ {
		if refusalPhraseAt(buf, j, refusalAPIErrorPhrase) {
			return true
		}
	}
	return false
}

func refusalRuleAt(provider string, tail, chunk []byte, i int) (idx, n int) {
	for _, ri := range refusalByFirst[asciiLower(chunk[i])] {
		r := refusalRules[ri]
		if provider != "" && r.provider != provider {
			continue
		}
		if !refusalPhraseAt(chunk, i, r.phrase) {
			continue
		}
		if r.needAPIError && !hasAPIErrorBefore(tail, chunk, i) {
			continue
		}
		return ri, len(r.phrase)
	}
	return -1, 0
}

func scanRefusal(provider string, tail, chunk []byte) (refusalRule, bool) {
	for i := 0; i < len(chunk); i++ {
		if ri, _ := refusalRuleAt(provider, tail, chunk, i); ri >= 0 {
			return refusalRules[ri], true
		}
	}
	if len(tail) == 0 {
		return refusalRule{}, false
	}
	head := chunk[:min(len(chunk), refusalMaxLen)]
	var buf [quotaTailMax + 64]byte
	joined := append(append(buf[:0], tail[max(0, len(tail)-quotaTailMax):]...), head...)
	tail = tail[max(0, len(tail)-quotaTailMax):]
	for i := 0; i < len(tail); i++ {
		if ri, n := refusalRuleAt(provider, nil, joined, i); ri >= 0 && i+n > len(tail) {
			return refusalRules[ri], true
		}
	}
	return refusalRule{}, false
}

func detectRefusal(provider string, tail, chunk []byte) string {
	if provider == "" {
		return ""
	}
	r, _ := scanRefusal(provider, tail, chunk)
	return r.kind
}

func detectRefusalAny(tail, chunk []byte) (provider, kind string) {
	r, _ := scanRefusal("", tail, chunk)
	return r.provider, r.kind
}
