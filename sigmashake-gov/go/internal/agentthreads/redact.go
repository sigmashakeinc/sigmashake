package agentthreads

import (
	"os"
	"strings"
)

type redactRule struct {
	expr string
	repl string
}

func rule(pattern, repl string) redactRule {
	return redactRule{pattern, repl}
}

const secretFlags = `--(?:token|api[-_]?key|apikey|api[-_]?token|secret[-_]access[-_]key|secret[-_]key|secret|client[-_]secret|access[-_]token|auth[-_]token|access[-_]key|private[-_]key|cookie)`

const pwFlags = `--(?:password|passwd|passphrase|pass)`

var redactRules = []redactRule{
	rule(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----[\s\S]+?-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----`, "[redacted]"),
	rule(`-----BEGIN [A-Z ]*PRIVATE KEY[\s\S]*`, "[redacted]"),
	rule(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`, "[redacted]"),
	rule(`\bgh[pousr]_[A-Za-z0-9]{20,}`, "[redacted]"),
	rule(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`, "[redacted]"),
	rule(`\bglpat-[A-Za-z0-9_-]{8,}`, "[redacted]"),
	rule(`\bsk-ant-[A-Za-z0-9_-]{20,}`, "[redacted]"),
	rule(`\bsk-[A-Za-z0-9_-]{32,}`, "[redacted]"),
	rule(`\b(?:sk|pk|rk)_(?:live|test)_[A-Za-z0-9]{16,}`, "[redacted]"),
	rule(`\bwhsec_[A-Za-z0-9]{20,}\b`, "[redacted]"),
	rule(`\bxox[abprs]-[A-Za-z0-9-]{10,}`, "[redacted]"),
	rule(`\bxapp-[A-Za-z0-9-]{8,}`, "[redacted]"),
	rule(`\bnpm_[A-Za-z0-9]{30,}`, "[redacted]"),
	rule(`\bAIza[0-9A-Za-z_-]{35}`, "[redacted]"),
	rule(`\bhf_[A-Za-z0-9]{30,}`, "[redacted]"),
	rule(`\bcf(?:ut|at|k)_[A-Za-z0-9]{36,}`, "[redacted]"),
	rule(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`, "[redacted]"),
	rule(`[A-Za-z0-9_-]{23,28}\.[A-Za-z0-9_-]{6,7}\.[A-Za-z0-9_-]{27,}`, "[redacted]"),
	rule(`\b(?:ssg|ssk)_[A-Za-z0-9_]{8,}`, "[redacted]"),
	rule(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s:@]+:(?:[^/\s]+|[^/\s]*[^/\s0-9][^/\s]*/\S*)@`, "${1}[redacted]@"),
	rule(`(?i)(\bauthorization(?:\\*["'])?\s*[:=]\s*(?:\\*["'])?digest\s+)[^\r\n']+`, "${1}[redacted]"),
	rule(`(?i)(\bauthorization(?:\\*["'])?\s*[:=]\s*(?:\\*["'])?)(?:[A-Za-z][A-Za-z0-9_-]{0,31}\s+)?[^\s"',;]+`, "${1}[redacted]"),
	rule(`(?i)(\b(?:set-)?cookie(?:\\*["'])?\s*[:=]\s*(?:\\*["'])?)[^\r\n"']+`, "${1}[redacted]"),
	rule(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`, "Bearer [redacted]"),
	rule(`(?i)((?:`+secretFlags+`|`+pwFlags+`)=)("[^"]*"|'[^']*'|\S+)`, "${1}[redacted]"),
	rule(`(?i)(`+secretFlags+`\s+)("[^"]*"|'[^']*'|[^\s-]\S*)`, "${1}[redacted]"),
	rule(`(?i)(`+pwFlags+`\s+)("[^"]*"|'[^']*'|\S+)`, "${1}[redacted]"),
	rule(`((?i:\bredis-cli\b)[^\n|;&]*?\s-a\s+)("[^"]*"|'[^']*'|\S+)`, "${1}[redacted]"),
	rule(`(\s-pass(?:in|out)?(?:=|\s+))(?:"pass:[^"]*"|'pass:[^']*'|pass:\S*)`, "${1}[redacted]"),
	rule(`((?i:\bmysql(?:dump|admin|import|check|pump|show|slap)?\b)[^\n|;&]*?\s-p)("[^"]*"|'[^']*'|\S+)`, "${1}[redacted]"),
	rule(`((?i:\b(?:sshpass|docker\s+login)\b)[^\n|;&]*?\s-p\s*)("[^"]*"|'[^']*'|[^\s-]\S*)`, "${1}[redacted]"),
	rule(`((?i:\bcurl\b)[^\n|;&]*?\s(?:-[A-Za-z]*[uU]\s*|--(?:proxy-)?user(?:=|\s+)))(?:"[^"]*:[^"]*"|'[^']*:[^']*'|[^\s:"']+:\S+)`, "${1}[redacted]"),
	rule(`(?i)((?:\\*")?[A-Za-z0-9_.-]*(?:api[_-]?key|auth[_-]?key|private[_-]?key|token|secret|passw(?:or)?d|passwd|passphrase|authorization|credential)[A-Za-z0-9_.-]*(?:\\*")?\s*[:=]\s*)(\\*"[^"]*"|'[^']*'|[^\s,;]+)`, "${1}[redacted]"),
	rule(`\b[a-f0-9]{64,}\b`, "[redacted]"),
}

var keyBlockRules = redactRules[:2]

var redactExprs, redactReplace = splitRedactRules(redactRules)

var redactPatterns = lazyRes(redactExprs)

func splitRedactRules(rules []redactRule) (exprs, repls []string) {
	exprs = make([]string, len(rules))
	repls = make([]string, len(rules))
	for i, r := range rules {
		exprs[i], repls[i] = r.expr, r.repl
	}
	return exprs, repls
}

var (
	envAssign = lazyRe(`\b([A-Z][A-Z0-9_]{2,})=("[^"]*"|'[^']*'|\S+)`)
	emailRe   = lazyRe(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}\b`)
)

func RedactSecrets(s string) string {
	s = stripControl(s)
	if s == "" {
		return s
	}
	for i, re := range redactPatterns() {
		s = re.ReplaceAllString(s, redactReplace[i])
	}
	return s
}

func Redact(s string) string {
	s = RedactSecrets(s)
	if s == "" {
		return s
	}
	s = envAssign().ReplaceAllString(s, "${1}=[env]")
	s = emailRe().ReplaceAllString(s, "[email]")
	if home, err := os.UserHomeDir(); err == nil && len(home) > 2 && home != "/root" {
		s = strings.ReplaceAll(s, home, "~")
	}
	return s
}

func RedactKeyBlocks(s string) string {
	for i, re := range redactPatterns()[:len(keyBlockRules)] {
		s = re.ReplaceAllString(s, redactReplace[i])
	}
	return s
}

func RedactExact(s string, secrets ...string) string {
	return Redact(replaceExact(stripControl(s), secrets))
}

func replaceExact(s string, secrets []string) string {
	for _, sec := range secrets {
		if len(sec) >= 4 {
			s = strings.ReplaceAll(s, sec, "[redacted]")
		}
	}
	return s
}

func StripControl(s string) string { return stripControl(s) }

func stripControl(s string) string {
	i := 0
	for ; i < len(s); i++ {
		if isControl(s[i]) {
			break
		}
	}
	if i == len(s) {
		return s
	}
	b := make([]byte, 0, len(s))
	b = append(b, s[:i]...)
	for ; i < len(s); i++ {
		if !isControl(s[i]) {
			b = append(b, s[i])
		}
	}
	return string(b)
}

func isControl(c byte) bool {
	return (c < 0x20 && c != '\n' && c != '\r' && c != '\t') || c == 0x7f
}
