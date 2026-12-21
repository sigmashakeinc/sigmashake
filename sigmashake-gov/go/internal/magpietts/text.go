package magpietts

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	RuleEmpty         = "empty"
	RuleTooLong       = "too_long"
	RuleNotPrintable  = "not_printable"
	RuleURL           = "url"
	RuleForbiddenChar = "forbidden_char"
	RuleTokenRun      = "token_run"
)

const (
	MaxTextRunes   = 200
	TokenRunMin    = 16
	ForbiddenChars = "/\\~=@{}<>`|$_"
)

func TextRule(text string) string {
	if text == "" {
		return RuleEmpty
	}
	if utf8.RuneCountInString(text) > MaxTextRunes {
		return RuleTooLong
	}
	if !utf8.ValidString(text) {
		return RuleNotPrintable
	}
	for _, c := range text {
		if !unicode.IsPrint(c) {
			return RuleNotPrintable
		}
	}
	if strings.Contains(text, "://") {
		return RuleURL
	}
	if strings.ContainsAny(text, ForbiddenChars) {
		return RuleForbiddenChar
	}
	if hasTokenRun(text) {
		return RuleTokenRun
	}
	return ""
}

func hasTokenRun(text string) bool {
	runLen, letters, digits := 0, 0, 0
	flush := func() bool {
		return runLen >= TokenRunMin && letters > 0 && digits > 0
	}
	for _, c := range text {
		switch {
		case unicode.IsLetter(c):
			runLen++
			letters++
		case unicode.IsDigit(c):
			runLen++
			digits++
		default:
			if flush() {
				return true
			}
			runLen, letters, digits = 0, 0, 0
		}
	}
	return flush()
}
