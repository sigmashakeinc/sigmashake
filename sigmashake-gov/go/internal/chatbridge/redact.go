package chatbridge

import (
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const redactMark = "[redacted]"

func redactSecrets(s string) string {
	s = agentthreads.StripControl(s)
	if !mayHoldSecret(s, 23) {
		return s
	}
	return agentthreads.RedactSecrets(s)
}

func redactRelayed(bus *EventBus, s string) string {
	s = agentthreads.StripControl(s)
	if !mayHoldSecret(s, 16) {
		return s
	}
	rows := strings.Split(agentthreads.RedactSecrets(s), "\n")
	return strings.Join(maskSecrets(bus, rows), "\n")
}

func redactLabel(bus *EventBus, s string) string {
	return sanitizeTitle(agentthreads.Redact(redactRelayed(bus, s)))
}

func redactName(bus *EventBus, s string) string {
	s = agentthreads.NormalizeTitle(s)
	if !mayHoldSecret(s, 16) && !hasDigits(s, 13) && !mayHoldSeed(s) {
		return s
	}
	rows := strings.Split(agentthreads.RedactSecrets(maskCardSeed(s)), "\n")
	return strings.Join(maskName(bus, rows), "\n")
}

func maskCardSeed(s string) string {
	s = nameCardRe().ReplaceAllString(s, redactMark)
	return nameSeedRe().ReplaceAllStringFunc(s, func(m string) string {
		if holdsDigit(m) {
			return redactMark
		}
		return m
	})
}

func mayHoldSeed(s string) bool { return len(s) >= 19 && hasDigits(s, 1) }

func hasDigits(s string, n int) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			if n--; n == 0 {
				return true
			}
		}
	}
	return false
}

func redactNameLabel(bus *EventBus, s string) string {
	return sanitizeTitle(agentthreads.Redact(redactName(bus, s)))
}

func redactThreadName(bus *EventBus, title string) string {
	return agentthreads.Redact(redactName(bus, title))
}

func RedactThreadName(title string) string { return redactThreadName(NewEventBus(), title) }

func NewThreadNameRedactor(secrets ...string) func(title string) string {
	bus := NewEventBus(secrets...)
	return func(title string) string { return redactThreadName(bus, title) }
}

var secretHints = []string{
	"sk-", "sk_", "pk_", "rk_", "ghp_", "gho_", "ghs_", "ghu_", "ghr_", "github_pat", "glpat", "akia", "asia", "aida", "aroa", "whsec", "xox", "xapp",
	"npm_", "aiza", "hf_", "cfut_", "cfat_", "cfk_", "eyj", "ssg_", "ssk_", "://", "authorization", "cookie",
	"bearer", "basic", "--", "redis", "mysql", "mariadb", "mycli", "sshpass", "docker", "curl", "key", "secret",
	"token", "pass", "credential", "private", "otp", "code", "hooks.slack", "webhooks",
}

func mayHoldSecret(s string, runLen int) bool {
	if s == "" {
		return false
	}
	low := foldLower(s)
	if hasSecretHint(low) || hasDashU(low) {
		return true
	}
	return hasLongRun(low, runLen)
}

func hasSecretHint(low string) bool {
	for _, h := range secretHints {
		if strings.Contains(low, h) {
			return true
		}
	}
	return false
}

func hasLongRun(low string, runLen int) bool {
	run := 0
	for i := 0; i < len(low); i++ {
		c := low[i]
		if c == '\n' || c == '\r' {
			continue
		}
		if runByte(c) {
			if run++; run >= runLen {
				return true
			}
			continue
		}
		run = 0
	}
	return false
}

func runByte(c byte) bool {
	if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
		return true
	}
	return strings.IndexByte(`_-+/=.\`, c) >= 0
}

func foldLower(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == 'ſ':
			return 's'
		case r == 'K':
			return 'k'
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return r
	}, s)
}

func hasDashU(low string) bool {
	for i := 0; i+2 < len(low); i++ {
		if low[i] == '-' && low[i+1] == 'u' && isSpaceByte(low[i+2]) && (i == 0 || isSpaceByte(low[i-1])) {
			return true
		}
	}
	return false
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}
