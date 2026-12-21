package rulechain

func truncatePattern(p string) string {
	if len(p) <= 120 {
		return p
	}
	return p[:120] + "..."
}

func ValidateRulesText(text string) []string {
	errs, warns, parsed := Diagnose(text, "<rulechain>")
	var out []string
	for _, e := range append(errs, warns...) {
		if isParseCode(e.Code) {
			out = append(out, "parse error: "+ErrorText(e))
		} else {
			out = append(out, e.Message)
		}
	}
	if len(out) == 0 && len(parsed) == 0 {
		return []string{"no rules were produced"}
	}
	return out
}

func isParseCode(code string) bool {
	switch code {
	case CodeDuplicateID, CodeReservedID, CodeRegexQuantifiedAlt, CodeRegexRejected, CodeRegexDoubledQuantifier:
		return false
	}
	return true
}
