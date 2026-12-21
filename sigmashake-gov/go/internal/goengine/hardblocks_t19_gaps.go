package goengine

import "strings"

type parenMarks struct {
	inSubst []bool
	opens   []bool
}

func lineParenMarks(parsed []shWord) (parenMarks, bool) {
	var m parenMarks
	var stack []byte
	subs := 0
	glued := false
	for i := 0; i <= len(parsed); {
		j, op := parenBreakAt(parsed, i)
		endsDollar := false
		if j > i {
			var ok bool
			if stack, ok = parenCommand(parsed[i:j], glued, stack); !ok {
				return m, false
			}
			endsDollar = strings.HasSuffix(parsed[j-1].text, "$")
			m.inSubst = append(m.inSubst, subs > 0)
			m.opens = append(m.opens, op == "(" && endsDollar)
		}
		var ok bool
		was := subs
		if stack, subs, ok = parenOp(op, endsDollar, stack, subs); !ok {
			return m, false
		}
		glued = parenGlued(op, subs < was)
		i = j + 1
	}
	return m, len(stack) == 0
}

func parenBreakAt(parsed []shWord, i int) (int, string) {
	j := i
	for j < len(parsed) && !parsed[j].brk {
		j++
	}
	if j < len(parsed) {
		return j, parsed[j].op
	}
	return j, ""
}

func parenCommand(words []shWord, glued bool, stack []byte) ([]byte, bool) {
	if parenReservedFirst(glued, words[0].text) {
		return stack, false
	}
	return parenCaseWords(words, stack)
}

func parenGlued(op string, closed bool) bool {
	return closed && op != "" && strings.Trim(op, ")") == ""
}

func parenReservedFirst(glued bool, t string) bool {
	if !glued {
		return false
	}
	switch dequoteShellWord(t) {
	case "fi", "done", "esac", "}", "{", "then", "do", "else", "elif", "if", "while", "until", "for",
		"case", "select", "function", "in", "!", "time":
		return true
	}
	return false
}

func parenOp(op string, endsDollar bool, stack []byte, subs int) ([]byte, int, bool) {
	if !strings.ContainsAny(op, "()") {
		return stack, subs, true
	}
	if op == "(" {
		return append(stack, 'S'), subs + 1, endsDollar
	}
	for k := 0; k < len(op); k++ {
		switch op[k] {
		case '(':
			return stack, subs, false
		case ')':
			if len(stack) == 0 {
				return stack, subs, false
			}
			if stack[len(stack)-1] == 'S' {
				stack, subs = stack[:len(stack)-1], subs-1
			}
		}
	}
	return stack, subs, true
}

func parenCaseWords(words []shWord, stack []byte) ([]byte, bool) {
	head := 0
	for head < len(words) && shellKeyword(words[head].text) {
		head++
	}
	if parenCaseElsewhere(words, head) {
		return stack, false
	}
	if head >= len(words) {
		return stack, true
	}
	switch words[head].text {
	case "case":
		return append(stack, 'C'), true
	case "esac":
		return parenCaseClose(stack)
	}
	return stack, true
}

func parenCaseElsewhere(words []shWord, head int) bool {
	for k, w := range words {
		if (w.text == "case" || w.text == "esac") && k != head {
			return true
		}
	}
	return false
}

func parenCaseClose(stack []byte) ([]byte, bool) {
	if len(stack) == 0 || stack[len(stack)-1] != 'C' {
		return stack, false
	}
	return stack[:len(stack)-1], true
}

func (sc *lineSafeVarsWScan) taintEmptyHead(words []shWord, hi int) {
	if hi <= 0 || !strings.ContainsAny(words[hi].text, "$`") {
		return
	}
	for _, w := range words[:hi] {
		if rawAssignment(w.text) {
			n, _ := lineSafeVarsWAssignName(w.text)
			sc.taint[n] = true
		}
	}
}

func lineParenGate(parsed []shWord, cmds []listCommand, parens bool) (parenMarks, bool) {
	if parens {
		m, ok := lineParenMarks(parsed)
		return m, ok && len(m.inSubst) == len(cmds)
	}
	for _, c := range cmds {
		if strings.ContainsAny(c.before+c.after, "()") {
			return parenMarks{}, false
		}
	}
	return parenMarks{}, true
}

func lineVarsParens(cmd string, parsed []shWord) ([]map[string]safeVar, map[string]bool, bool) {
	if strings.Contains(cmd, "<<") {
		return nil, nil, false
	}
	vars, written := lineSafeVarsWParens(parsed, nil, true)
	return vars, written, vars != nil
}
