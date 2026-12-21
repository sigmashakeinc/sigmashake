package rules

import "strings"

func HeaderLine(lines []string) int {
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if _, ok := matchVersion(t); ok {
			return i
		}
		return -1
	}
	return -1
}

func RuleBlockEnd(lines []string, start int) (end int, closed bool) {
	v2 := false
	if h := HeaderLine(lines); h >= 0 {
		v, _ := matchVersion(strings.TrimSpace(lines[h]))
		v2 = v == 2
	}
	return ruleBlockEnd(lines, start, v2)
}
