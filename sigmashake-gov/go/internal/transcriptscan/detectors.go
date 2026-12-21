package transcriptscan

import (
	"bytes"
	"math"
	"regexp"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

type Detector struct {
	Type       string
	kind       string
	kws        []string
	kwb        [][]byte
	re         func() *regexp.Regexp
	gateRe     func() *regexp.Regexp
	group      int
	keep       int
	minEntropy float64
	minLen     int
	also       byte
	needDigit  bool
	lineMarks  bool
	keyBody    bool
}

func lazyRe(expr string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
}

const gateAuto = "auto"

func det(d Detector, expr, gate string) Detector {
	if expr != "" {
		d.re = lazyRe(expr)
	}
	switch gate {
	case "":
	case gateAuto:
		d.gateRe = lazyRe(strings.ReplaceAll(expr, `\b`, ""))
	default:
		d.gateRe = lazyRe(gate)
	}
	for _, k := range d.kws {
		d.kwb = append(d.kwb, []byte(k))
	}
	return d
}

var Detectors = []Detector{
	det(Detector{Type: "Anthropic API key", kind: secretmask.KindAnthropicKey, kws: []string{"sk-ant-"}, keep: 7},
		"", `sk-ant-[A-Za-z0-9_-]{20,}`),
	det(Detector{Type: "OpenAI-style API key", kind: secretmask.KindSKKey, kws: []string{"sk-"}, keep: 3, minEntropy: 3.3, needDigit: true},
		"", `sk-[A-Za-z0-9_-]{20,}`),
	det(Detector{Type: "GitHub token", kind: secretmask.KindGitHubToken, kws: []string{"ghp_"}, keep: 4},
		"", `ghp_[A-Za-z0-9]{36}`),
	det(Detector{Type: "GitHub token", kws: []string{"gho_", "ghu_", "ghs_", "ghr_"}, keep: 4},
		`\bgh[ousr]_[A-Za-z0-9]{36,255}\b`, gateAuto),
	det(Detector{Type: "GitHub fine-grained token", kind: secretmask.KindGitHubFineGrained, kws: []string{"github_pat_"}, keep: 11},
		"", `github_pat_[A-Za-z0-9_]{82,}`),
	det(Detector{Type: "GitLab token", kws: []string{"glpat-"}, keep: 6},
		`\bglpat-[A-Za-z0-9_-]{20,}`, gateAuto),
	det(Detector{Type: "AWS access key ID", kind: secretmask.KindAWSAccessKey, kws: []string{"AKIA"}, keep: 4},
		"", `AKIA[0-9A-Z]{16}`),
	det(Detector{Type: "AWS access key ID", kws: []string{"ASIA", "ABIA", "ACCA"}, keep: 4},
		`\b(?:ASIA|ABIA|ACCA)[A-Z2-7]{16}\b`, gateAuto),
	det(Detector{Type: "AWS secret access key", kws: []string{"ecret_access_key", "ECRET_ACCESS_KEY", "ecretAccessKey"}, group: 1, minEntropy: 3.5},
		`(?i)secret_?access_?key(?:["'\s:=\x{00A0}]|\\+["'nrt]){1,12}([A-Za-z0-9/+=]{40})(?:[^A-Za-z0-9/+=]|$)`, ""),
	det(Detector{Type: "Slack token", kws: []string{"xoxb-", "xoxa-", "xoxp-", "xoxr-", "xoxs-"}, keep: 5},
		`\bxox[abprs]-[0-9]{8,}-[0-9A-Za-z-]{10,}`, gateAuto),
	det(Detector{Type: "Stripe live key", kws: []string{"k_live_"}, keep: 8},
		`\b[sr]k_live_[A-Za-z0-9]{10,99}\b`, gateAuto),
	det(Detector{Type: "Google API key", kws: []string{"AIza"}, keep: 4},
		`\bAIza[A-Za-z0-9_-]{35}`, gateAuto),
	det(Detector{Type: "npm token", kws: []string{"npm_"}, keep: 4},
		`\bnpm_[A-Za-z0-9]{36}\b`, gateAuto),
	det(Detector{Type: "PyPI token", kws: []string{"pypi-"}, keep: 5},
		`\bpypi-AgEIcHlwaS5vcmc[A-Za-z0-9_-]{50,}`, gateAuto),
	det(Detector{Type: "SendGrid key", kws: []string{"SG."}, keep: 3},
		`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}`, gateAuto),
	det(Detector{Type: "Hugging Face token", kws: []string{"hf_"}, keep: 3},
		`\bhf_[A-Za-z]{34}\b`, gateAuto),
	det(Detector{Type: "private key", kws: []string{"PRIVATE KEY-----"}, lineMarks: true, keyBody: true},
		`-----BEGIN[ A-Z0-9_-]{0,100}PRIVATE KEY(?: BLOCK)?-----(?:[A-Za-z0-9+/=\s→│$<:.\-_~]|\\+(?:[nrt]|u[0-9a-fA-F]{4}))*?[A-Za-z0-9+/=]{40,}(?:[A-Za-z0-9+/=\s→│$<:.\-_~]|\\+(?:[nrt]|u[0-9a-fA-F]{4}))*`, gateAuto),
	det(Detector{Type: "bearer token", kind: secretmask.KindBearerToken, kws: []string{"Bearer"}, minEntropy: 3.0, needDigit: true},
		"", `Bearer.{1,24}[A-Za-z0-9\-._~+/]{16,}`),
	det(Detector{Type: "bearer token", kws: []string{"Bearer"}, group: 1, minEntropy: 3.0, needDigit: true},
		`\bBearer(?:[ \t\x{00A0}]|\\+[nrt])*\\+[nrt](?:[ \t\x{00A0}]|\\+[nrt])*([A-Za-z0-9\-._~+/]{20,}={0,2})`,
		`Bearer.{1,24}[A-Za-z0-9\-._~+/]{16,}`),
	det(Detector{Type: "password in URL", kind: secretmask.KindURLPassword, kws: []string{"://"}, also: '@', minLen: 6},
		"", `://[^\s/:@"'\\]+:[^\s/@"'\\]{6,}@`),
}

var byKind = sync.OnceValue(func() map[string]*Detector {
	m := map[string]*Detector{}
	for i := range Detectors {
		if k := Detectors[i].kind; k != "" {
			m[k] = &Detectors[i]
		}
	}
	return m
})

type Match struct {
	Type      string
	Masked    string
	Hash      uint64
	WriteRule string
}

type kwEntry struct {
	lit []byte
	det int
}

type kwIndex struct {
	bits  [1024]uint64
	byKey [65536][]kwEntry
}

var lineIndex = sync.OnceValue(func() *kwIndex {
	idx := &kwIndex{}
	for i := range Detectors {
		for _, k := range Detectors[i].kwb {
			key := int(k[0])<<8 | int(k[1])
			idx.bits[key>>6] |= 1 << (uint(key) & 63)
			idx.byKey[key] = append(idx.byKey[key], kwEntry{lit: k, det: i})
		}
	}
	return idx
})

func lineMayMatch(line []byte) bool {
	idx := lineIndex()
	var failed uint64
	for i := 0; i+1 < len(line); i++ {
		key := int(line[i])<<8 | int(line[i+1])
		if idx.bits[key>>6]&(1<<(uint(key)&63)) == 0 {
			continue
		}
		for _, e := range idx.byKey[key] {
			if failed&(1<<uint(e.det)) != 0 || !bytes.HasPrefix(line[i:], e.lit) {
				continue
			}
			if Detectors[e.det].lineOK(line) {
				return true
			}
			failed |= 1 << uint(e.det)
		}
	}
	return false
}

func (d *Detector) lineOK(line []byte) bool {
	if d.also != 0 && bytes.IndexByte(line, d.also) < 0 {
		return false
	}
	return d.gateRe == nil || d.gateRe().Match(line)
}

func (d *Detector) maskValue(v string) string {
	if d.keep > 0 && d.keep < len(v) {
		return v[:d.keep] + secretmask.Redacted
	}
	return secretmask.Redacted
}

type valueSpan struct {
	start, end int
	det        *Detector
}

func FindSecrets(text string) []Match {
	spans := findSecretValues(text)
	out := make([]Match, 0, len(spans))
	for _, sp := range spans {
		out = append(out, sp.det.match(text[sp.start:sp.end]))
	}
	return out
}

func findSecretValues(text string) []valueSpan {
	var out []valueSpan
	for _, sp := range secretmask.FindAll(text) {
		v := text[sp.Start:sp.End]
		kind := sp.Kind
		if kind == secretmask.KindSKKey && strings.HasPrefix(v, "sk-ant-") {
			kind = secretmask.KindAnthropicKey
		}
		if d := byKind()[kind]; d != nil && d.accept(v) {
			out = append(out, valueSpan{start: sp.Start, end: sp.End, det: d})
		}
	}
	for i := range Detectors {
		if Detectors[i].re != nil {
			out = Detectors[i].appendSpans(out, text)
		}
	}
	return out
}

func (d *Detector) match(v string) Match {
	return Match{Type: d.Type, Masked: secretmask.Mask(d.maskValue(v)), Hash: hash64(v), WriteRule: writeRuleFor(d.Type, v)}
}

func Guard(s string) string {
	if len(FindSecrets(s)) > 0 || secretmask.Mask(s) != s {
		return secretmask.Redacted
	}
	return s
}

func (d *Detector) appendSpans(out []valueSpan, text string) []valueSpan {
	if !hasAny(text, d.kws) || (d.also != 0 && strings.IndexByte(text, d.also) < 0) {
		return out
	}
	for _, loc := range d.re().FindAllStringSubmatchIndex(text, -1) {
		a, b := loc[0], loc[1]
		if d.group > 0 {
			a, b = loc[2*d.group], loc[2*d.group+1]
		}
		if !d.accept(text[a:b]) {
			continue
		}
		out = append(out, valueSpan{start: a, end: b, det: d})
	}
	return out
}

func (d *Detector) accept(v string) bool {
	if d.lineMarks {
		v = strings.Map(func(r rune) rune {
			if strings.ContainsRune("<$│→", r) {
				return -1
			}
			return r
		}, v)
	}
	if len(v) < d.minLen || isPlaceholder(v) {
		return false
	}
	if d.needDigit && !strings.ContainsAny(v, "0123456789") {
		return false
	}
	if d.keyBody && !hasKeyBody(v) {
		return false
	}
	return d.minEntropy == 0 || entropy(v) >= d.minEntropy
}

const keyRunLen = 40

const keyRunEntropy = 3.5

func hasKeyBody(v string) bool {
	start := -1
	for i := 0; i <= len(v); i++ {
		if i < len(v) && isBase64Byte(v[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && i-start >= keyRunLen && looksLikeKeyRun(v[start:i]) {
			return true
		}
		start = -1
	}
	return false
}

func isBase64Byte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '='
}

func looksLikeKeyRun(run string) bool {
	digit, upper, lower, slashes := keyRunClasses(run)
	return digit && upper && lower && slashes*10 <= len(run) && entropy(run) >= keyRunEntropy
}

func keyRunClasses(run string) (digit, upper, lower bool, slashes int) {
	for i := 0; i < len(run); i++ {
		switch c := run[i]; {
		case c >= '0' && c <= '9':
			digit = true
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= 'a' && c <= 'z':
			lower = true
		case c == '/':
			slashes++
		}
	}
	return digit, upper, lower, slashes
}

func hasAny(s string, kws []string) bool {
	for _, k := range kws {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

var placeholderWords = []string{"example", "xxxx", "placeholder", "redacted", "your_", "your-", "changeme", "dummy", "password", "passwd", "<", "${", "{{", "****"}

func isPlaceholder(v string) bool {
	lower := strings.ToLower(v)
	for _, w := range placeholderWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	var seen [256]bool
	n := 0
	for i := 0; i < len(v); i++ {
		if !seen[v[i]] {
			seen[v[i]] = true
			n++
		}
	}
	return n < 6
}

func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	var freq [256]int
	for i := 0; i < len(s); i++ {
		freq[s[i]]++
	}
	var h float64
	n := float64(len(s))
	for _, c := range freq {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

func hash64(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}
