package rules

import (
	"fmt"
	"strings"
)

const MaxLenientSkips = 64

func HeaderVersion(content string) int { return headerVersion(content) }

func ParseLenient(text, file string, strict bool) (parsed []ParsedRule, skipped []*RuleError, whole bool) {
	parse := ParseRulesText
	if strict {
		parse = ParseRulesTextStrict
	}
	for {
		p, err := parse(text, file)
		if err == nil {
			return p, skipped, false
		}
		re := AsRuleError(err)
		if re.File == "" {
			re.File = file
		}
		next, blamed, ok := blankBadBlock(text, re, len(skipped), file)
		if !ok {
			return nil, append(skipped, re), true
		}
		skipped = append(skipped, blamed)
		text = next
	}
}

func blankBadBlock(text string, re *RuleError, nSkipped int, file string) (next string, blamed *RuleError, ok bool) {
	lines := strings.Split(text, "\n")
	v2 := HeaderVersion(text) == 2
	blocks := topBlocks(lines, v2)
	idx, found := blockIndexAt(blocks, re.Line)
	if !found || nSkipped >= MaxLenientSkips {
		return "", nil, false
	}
	idx, blamed = blameBlock(blocks, idx, re, file, v2)
	for k := blocks[idx].start; k <= blocks[idx].end; k++ {
		lines[k] = ""
	}
	return strings.Join(lines, "\n"), blamed, true
}

func blameBlock(blocks []topBlock, idx int, re *RuleError, file string, v2 bool) (int, *RuleError) {
	if re.Line-1 == blocks[idx].start && idx > 0 && !blocks[idx-1].closed {
		return idx - 1, unclosedError(blocks[idx-1], file, v2)
	}
	if re.RuleID == "" && blocks[idx].isRule {
		re.RuleID = blocks[idx].id
	}
	return idx, re
}

func unclosedError(b topBlock, file string, v2 bool) *RuleError {
	if !b.isRule {
		return ruleErr(file, b.start+1, 0, "", CodeDataSyntax,
			fmt.Sprintf("data block %q is not closed", b.id), "add } after the last entry")
	}
	code := CodeSyntax
	if v2 {
		code = CodeUnterminatedRule
	}
	return ruleErr(file, b.start+1, 0, b.id, code,
		fmt.Sprintf("Unterminated rule %q (missing closing })", b.id), "add } after the last line of the rule")
}

type topBlock struct {
	start, end int
	id         string
	isRule     bool
	closed     bool
}

func topBlocks(lines []string, v2 bool) []topBlock {
	var out []topBlock
	for i := 0; i < len(lines); {
		t := strings.TrimSpace(lines[i])
		if id, ok := matchRuleOpen(t); ok {
			end, closed := ruleBlockEnd(lines, i, v2)
			b := topBlock{start: i, end: end, id: id, isRule: true, closed: closed}
			out = append(out, b)
			i = b.end + 1
			continue
		}
		if _, rest, ok := dataKeyword(t); ok && v2 {
			end, closed := dataBlockEnd(lines, i, v2)
			name, _, _ := strings.Cut(rest, "{")
			b := topBlock{start: i, end: end, id: strings.TrimSpace(name), closed: closed}
			out = append(out, b)
			i = b.end + 1
			continue
		}
		i++
	}
	return out
}

func isBlockOpen(trimmed string, v2 bool) bool {
	if _, ok := matchRuleOpen(trimmed); ok {
		return true
	}
	if !v2 {
		return false
	}
	_, _, ok := dataKeyword(trimmed)
	return ok
}

func ruleBlockEnd(lines []string, start int, v2 bool) (end int, closed bool) {
	depth := 1
	for j := start + 1; j < len(lines); j++ {
		u := strings.TrimSpace(lines[j])
		if isBlockOpen(u, v2) {
			return j - 1, false
		}
		if u == "}" {
			depth--
		} else if strings.HasPrefix(u, "EXCEPTION") && strings.HasSuffix(u, "{") {
			depth++
		}
		if depth == 0 {
			return j, true
		}
	}
	return len(lines) - 1, false
}

func dataBlockEnd(lines []string, start int, v2 bool) (end int, closed bool) {
	for j := start; j < len(lines); j++ {
		if j > start && isBlockOpen(strings.TrimSpace(lines[j]), v2) {
			return j - 1, false
		}
		if hasCloseBrace(lines[j], j == start) {
			return j, true
		}
	}
	return len(lines) - 1, false
}

func hasCloseBrace(line string, first bool) bool {
	inStr, opened := false, !first
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case inStr && c == '\\':
			i++
		case c == '"':
			inStr = !inStr
		case inStr:
		case c == '#':
			return false
		case c == '{':
			opened = true
		case c == '}' && opened:
			return true
		}
	}
	return false
}

func blockIndexAt(blocks []topBlock, line int) (int, bool) {
	for i, b := range blocks {
		if line-1 >= b.start && line-1 <= b.end {
			return i, true
		}
	}
	return 0, false
}
