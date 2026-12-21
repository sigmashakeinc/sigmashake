package goengine

import "strings"

const swEvalBodyLimit = 4

const swEvalBodyMax = 16

type evalBodies struct {
	n      int
	given  int
	lastAt int
	over   bool
	heldTo int
	scans  int
}

func plainEvalWord(w shWord) bool {
	return w.text == "eval" && w.rop == "" && !w.fd && !w.brk && !w.dollar && !w.subst && !w.glob && !w.split && !w.bslash
}

func (s *evalBodies) heldByLast(words []shWord, i int) bool {
	for j := max(s.lastAt, s.heldTo) + 1; j <= i; j++ {
		s.scans++
		if w := words[j]; w.rop == "" && !w.fd && !plainEvalWord(w) {
			return false
		}
	}
	s.heldTo = i
	return true
}

func lastOfRun(words []shWord, i int) bool {
	for j := i + 1; j < len(words); j++ {
		if w := words[j]; w.rop != "" || w.fd {
			continue
		}
		return !plainEvalWord(words[j])
	}
	return true
}

func (s *evalBodies) add(out []shellBody, words []shWord, i int) []shellBody {
	s.n++
	if s.n > swEvalBodyLimit {
		if s.over || (s.heldByLast(words, i) && !lastOfRun(words, i)) {
			return out
		}
		if s.given >= swEvalBodyMax {
			s.over = true
			return append(out, shellBody{opaque: true, over: true})
		}
	}
	s.given++
	s.lastAt = i
	return append(out, shellBodiesOfStepEval(words, i)...)
}

const swMakeEvalLimit = 16

type makeEvalMemo struct {
	ok       bool
	from, at int
	texts    int
}

func isMakeEvalWord(args []swWord, j int) bool {
	t := args[j].text
	return (t == "--eval" && j+1 < len(args)) || strings.HasPrefix(t, "--eval=")
}

func (m *makeEvalMemo) next(args []swWord, from int) int {
	if m.ok && from >= m.from && (m.at < 0 || from <= m.at) {
		return m.at
	}
	m.ok, m.from, m.at = true, from, -1
	for j := from; j < len(args); j++ {
		if isMakeEvalWord(args, j) {
			m.at = j
			break
		}
	}
	return m.at
}
