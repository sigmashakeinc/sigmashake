package rules

import (
	"strconv"
	"strings"
)

func matchVersion(line string) (int, bool) {
	if !strings.HasPrefix(line, "#") {
		return 0, false
	}
	rest := strings.TrimSpace(line[1:])
	if !strings.HasPrefix(rest, "version") {
		return 0, false
	}
	rest = rest[len("version"):]
	if rest == "" || !isSpace(rest[0]) {
		return 0, false
	}
	digits := strings.TrimSpace(rest)
	if digits == "" || !allDigits(digits) {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return n, true
}

func matchRuleOpen(line string) (string, bool) {
	if !strings.HasPrefix(line, "rule") {
		return "", false
	}
	rest := line[len("rule"):]
	if rest == "" || !isSpace(rest[0]) {
		return "", false
	}
	rest = strings.TrimLeft(rest, " \t")
	if !strings.HasSuffix(rest, "{") {
		return "", false
	}
	id := strings.TrimRight(rest[:len(rest)-1], " \t")
	if id == "" || !isRuleIDChars(id) {
		return "", false
	}
	return id, true
}

func matchExceptionOpen(line string) (string, bool) {
	if !strings.HasPrefix(line, "EXCEPTION") {
		return "", false
	}
	rest := line[len("EXCEPTION"):]
	if rest == "" || !isSpace(rest[0]) {
		return "", false
	}
	rest = strings.TrimLeft(rest, " \t")
	if !strings.HasSuffix(rest, "{") {
		return "", false
	}
	id := strings.TrimRight(rest[:len(rest)-1], " \t")
	if id == "" || !isRuleIDChars(id) {
		return "", false
	}
	return id, true
}

func matchConditionKeyword(line string) (kw, expr string, ok bool) {
	for _, k := range []string{"IF", "OR", "AND"} {
		if strings.HasPrefix(line, k) {
			rest := line[len(k):]
			if rest != "" && isSpace(rest[0]) {
				e := strings.TrimLeft(rest, " \t")
				if e != "" {
					return k, e, true
				}
			}
		}
	}
	return "", "", false
}

func matchEnabled(line string) (bool, bool) {
	if line == "enabled true" {
		return true, true
	}
	if line == "enabled false" {
		return false, true
	}
	return false, false
}

func matchPriority(line string) (int, bool) {
	if !strings.HasPrefix(line, "priority") {
		return 0, false
	}
	rest := line[len("priority"):]
	if rest == "" || !isSpace(rest[0]) {
		return 0, false
	}
	digits := strings.TrimSpace(rest)
	if digits == "" || !allDigits(digits) {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return n, true
}

func matchKeyValueLower(line, key string) (string, bool) {
	if !strings.HasPrefix(line, key) {
		return "", false
	}
	rest := line[len(key):]
	if rest == "" || !isSpace(rest[0]) {
		return "", false
	}
	val := strings.TrimSpace(rest)
	if val == "" || strings.ContainsAny(val, " \t") {
		return "", false
	}
	return strings.ToLower(val), true
}

func matchDecision(line string) (decision, target string, ok bool) {
	fields := strings.Fields(line)
	if len(fields) != 2 {
		return "", "", false
	}
	if _, isDec := decisionName(fields[0]); !isDec {
		return "", "", false
	}
	switch fields[1] {
	case "execution", "read", "write", "edit", "search", "agent", "network", "any":
		return fields[0], fields[1], true
	}
	return "", "", false
}

func matchQuotedDirective(line, key string) (string, bool) {
	if !strings.HasPrefix(line, key) {
		return "", false
	}
	rest := line[len(key):]
	if rest == "" || !isSpace(rest[0]) {
		return "", false
	}
	rest = strings.TrimLeft(rest, " \t")
	return matchAnchoredQuoted(rest)
}

func matchAnchoredQuoted(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' {
		return "", false
	}
	i := 1
	for i < len(s) {
		c := s[i]
		if c == '\\' {
			if i+1 >= len(s) {
				return "", false
			}
			i += 2
			continue
		}
		if c == '"' {
			if i == len(s)-1 {
				return s[1:i], true
			}
			return "", false
		}
		i++
	}
	return "", false
}

func matchCategory(line string) (string, bool) {
	if !strings.HasPrefix(line, "CATEGORY") {
		return "", false
	}
	rest := line[len("CATEGORY"):]
	if rest == "" || !isSpace(rest[0]) {
		return "", false
	}
	id := strings.TrimSpace(rest)
	if id == "" || strings.ContainsAny(id, " \t") {
		return "", false
	}
	if !isCategoryID(id) {
		return "", false
	}
	return id, true
}

func isCategoryID(id string) bool {
	if !(id[0] >= 'a' && id[0] <= 'z') {
		return false
	}
	for j := 1; j < len(id); j++ {
		c := id[j]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func matchTags(line string) ([]string, bool) {
	if !strings.HasPrefix(line, "TAGS") {
		return nil, false
	}
	rest := line[len("TAGS"):]
	if rest == "" || !isSpace(rest[0]) {
		return nil, false
	}
	rest = strings.TrimLeft(rest, " \t")
	if rest == "" {
		return nil, false
	}
	var tags []string
	for _, t := range strings.Split(rest, ",") {
		t = strings.TrimSpace(t)
		if t != "" {
			tags = append(tags, t)
		}
	}
	return tags, true
}

func tagValid(tag string) bool {
	if tag == "" {
		return false
	}
	if !isTagAlnum(tag[0]) {
		return false
	}
	for j := 1; j < len(tag); j++ {
		if !isTagRestByte(tag[j]) {
			return false
		}
	}
	return true
}

func isTagAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isTagRestByte(c byte) bool {
	return isTagAlnum(c) || c == '.' || c == '_' || c == ':' || c == '-'
}

func skipExceptionBlock(lines []string, startIdx int, sourceFile string) (int, error) {
	i := startIdx
	for i < len(lines) {
		bodyLine := strings.TrimSpace(lines[i])
		i++
		if bodyLine == "}" {
			return i, nil
		}
	}
	return i, newParseError(sourceFile, i, "Unterminated EXCEPTION block (missing closing })")
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

func isRuleIDChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '-' {
			continue
		}
		return false
	}
	return len(s) > 0
}
