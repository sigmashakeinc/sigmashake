package daemon

import (
	"encoding/json"
	"regexp"
)

const secEventMaxValueRunes = 300

var (
	secEventNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	secJWTRe       = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{2,}\.[A-Za-z0-9_-]*`)
	secBearerRe    = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]+`)
	secKeyValueRe  = regexp.MustCompile(`(?i)(token|secret|password|passwd|api[_-]?key)(["']?\s*[:=]\s*["']?)[^\s&"',;]+`)
)

func ScrubSecrets(s string) string {
	s = secJWTRe.ReplaceAllString(s, "[REDACTED]")
	s = secBearerRe.ReplaceAllString(s, "Bearer [REDACTED]")
	s = secKeyValueRe.ReplaceAllString(s, "${1}${2}[REDACTED]")
	if r := []rune(s); len(r) > secEventMaxValueRunes {
		s = string(r[:secEventMaxValueRunes])
	}
	return s
}

func LogSecurityEvent(event, severity string, fields map[string]string) {
	logLineLimit(formatSecurityEvent(event, severity, fields), logMaxFileBytes+logSecReserveBytes)
	raiseSecurityAlert(event)
}

func formatSecurityEvent(event, severity string, fields map[string]string) string {
	if !secEventNameRe.MatchString(event) {
		event = "invalid_event_name"
	}
	switch severity {
	case "info", "warn", "high":
	default:
		severity = "warn"
	}
	clean := make(map[string]string, len(fields))
	for k, v := range fields {
		clean[ScrubSecrets(k)] = ScrubSecrets(v)
	}
	payload := struct {
		Event    string            `json:"event"`
		Severity string            `json:"severity"`
		Fields   map[string]string `json:"fields"`
	}{event, severity, clean}
	raw, err := json.Marshal(payload)
	if err != nil {
		return `SECEVENT {"event":"secevent_encode_failed","severity":"warn","fields":{}}`
	}
	return "SECEVENT " + string(raw)
}
