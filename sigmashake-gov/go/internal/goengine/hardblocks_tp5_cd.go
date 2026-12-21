package goengine

import "strings"

type cdKind int

const (
	cdKindCd cdKind = iota
	cdKindBack
	cdKindPush
	cdKindPop
	cdKindSwap
	cdKindUnknown
	cdKindOldSet
)

type cdTarget struct {
	op   string
	kind cdKind
	more bool
}

type cdReader func(words []string) (cdTarget, bool)

func cdReadFirstWord(words []string) (cdTarget, bool) {
	op, more, ok := cdOperandMore(words)
	return cdTarget{op: op, more: more}, ok
}

func cdReadWide(words []string) (cdTarget, bool) { return cdReadWideOpt(words, false) }

func cdReadWideRedir(words []string) (cdTarget, bool) { return cdReadWideOpt(words, true) }

func cdReadWideOpt(words []string, redir bool) (cdTarget, bool) {
	i := cdProgramIndexOpt(words, redir)
	if i >= len(words) {
		return cdOldPwdPiece(words, i)
	}
	rest := words[i+1:]
	switch progBase(strings.TrimLeft(words[i], "(")) {
	case "cd":
		return cdReadCd(words[:i], rest), true
	case "pushd":
		return cdReadPushd(rest), true
	case "popd":
		return cdTarget{kind: cdKindPop}, true
	}
	return cdOldPwdPiece(words, i)
}

func cdReadWidePs(words []string) (cdTarget, bool) { return cdReadWidePsOpt(words, false) }

func cdReadWidePsRedir(words []string) (cdTarget, bool) { return cdReadWidePsOpt(words, true) }

func cdReadWidePsOpt(words []string, redir bool) (cdTarget, bool) {
	i := cdProgramIndexOpt(words, redir)
	if i >= len(words) {
		return cdOldPwdPiece(words, i)
	}
	rest := words[i+1:]
	switch progBase(strings.TrimLeft(words[i], "(")) {
	case "cd", "set-location", "sl", "chdir":
		return cdReadCdOpt(words[:i], rest, true), true
	case "pushd", "push-location":
		return cdReadPushd(rest), true
	case "popd", "pop-location":
		return cdTarget{kind: cdKindPop}, true
	}
	return cdOldPwdPiece(words, i)
}

func psCdNameInLine(f string) bool {
	return strings.Contains(f, "location") || strings.Contains(f, "chdir") || strings.Contains(f, "sl")
}

func cdReadCd(before, rest []string) cdTarget {
	return cdReadCdOpt(before, rest, false)
}

func cdReadCdOpt(before, rest []string, ps bool) cdTarget {
	for k, w := range rest {
		switch {
		case w == "-":
			if v, ok := oldpwdAssigned(before); ok {
				return cdTarget{op: v}
			}
			return cdTarget{kind: cdKindBack}
		case !strings.HasPrefix(w, "-"):
			return cdWordTarget(rest[k:])
		case ps:
			if v, ok := psPathColonValue(w); ok {
				return cdTarget{op: strings.TrimRight(v, ")"), more: cdMoreAfter(rest, k+1)}
			}
		}
	}
	return cdTarget{op: "~"}
}

func psPathColonValue(w string) (string, bool) {
	name, val, has, ok := psParamName(w)
	if !ok || !has || val == "" || name == "" {
		return "", false
	}
	if strings.HasPrefix("path", name) || strings.HasPrefix("literalpath", name) {
		return val, true
	}
	return "", false
}

func cdReadPushd(rest []string) cdTarget {
	for k, w := range rest {
		switch {
		case pushdStackWord(w):
			return cdTarget{kind: cdKindUnknown}
		case !strings.HasPrefix(w, "-"):
			return pushdWordTarget(rest[k:])
		}
	}
	return cdTarget{kind: cdKindSwap}
}

func oldpwdAssigned(before []string) (string, bool) {
	for _, w := range before {
		if len(w) > 7 && strings.EqualFold(w[:7], "oldpwd=") {
			return w[7:], true
		}
	}
	return "", false
}

func cdProgramIndex(words []string) int { return cdProgramIndexOpt(words, false) }

func cdProgramIndexRedir(words []string) int { return cdProgramIndexOpt(words, true) }

func cdProgramIndexOpt(words []string, skipRedir bool) int {
	i := 0
	for i < len(words) {
		w := strings.TrimLeft(words[i], "(")
		switch {
		case w == "" || isAssignment(w) || isKeyword(w):
			i++
		case skipRedir && cdRedirectLen(w) > 0:
			i += cdRedirectLen(w)
		case w == "builtin" || w == "command":
			i++
			for i < len(words) && strings.HasPrefix(words[i], "-") && words[i] != "-" {
				i++
			}
		default:
			return i
		}
	}
	return len(words)
}

func cdRedirectLen(w string) int {
	pure, next := cdRedirectWord(w)
	switch {
	case !pure:
		return 0
	case next:
		return 2
	}
	return 1
}

type cdStep struct {
	t          cdTarget
	start, end int
}

func rulesCdChainScan(f string, read cdReader, bare bool) bool {
	var steps []cdStep
	snaps := false
	for _, p := range splitPipePieces(f) {
		t, ok := read(cdPieceWords(f[p.start:p.end]))
		if !ok {
			continue
		}
		steps = append(steps, cdStep{t, p.start, p.end})
		snaps = snaps || t.kind != cdKindCd
	}
	var s cdSim
	for k, st := range steps {
		s.apply(st.t, snaps)
		if s.cwd.inRulesDir() {
			rest := f[st.end:]
			return rulesDirRestWrites(rest, bare)
		}
		if cdDataHomeHit(&s.cwd, f, steps, k, bare) || s.failHit(f, steps, k, bare) {
			return true
		}
	}
	return false
}

const cdStackMax = 64

type cdSim struct {
	cwd, prev                    rulesCwd
	stack                        []rulesCwd
	fail                         rulesCwd
	backRisk                     bool
	failOK, failUp, failRestRead bool
}

func (s *cdSim) apply(t cdTarget, snaps bool) {
	s.trackFail(t)
	failed := s.backRisk
	if t.kind != cdKindCd && t.kind != cdKindPush {
		s.backRisk = false
	}
	switch t.kind {
	case cdKindCd:
		if snaps {
			s.backRisk = s.backRisk || s.prev.backUnsafe()
			s.prev = s.cwd.snap()
		}
		s.cwd.cdMore(t.op, t.more)
	case cdKindPush:
		s.applyPush(t)
	case cdKindBack:
		s.applyBack(failed)
	case cdKindOldSet:
		s.prev.setOpen()
	case cdKindPop:
		s.applyPop()
	case cdKindSwap:
		s.applySwap()
	default:
		s.cwd.setOpen()
	}
}

func (s *cdSim) applyPush(t cdTarget) {
	if len(s.stack) >= cdStackMax {
		s.cwd.setOpen()
		return
	}
	s.stack = append(s.stack, s.cwd.snap())
	s.backRisk = s.backRisk || s.prev.backUnsafe()
	s.prev = s.cwd.snap()
	s.cwd.cdMore(t.op, t.more)
}

func (s *cdSim) applyBack(failed bool) {
	cur := s.cwd.snap()
	target := s.prev.snap()
	if failed {
		target.setOpen()
	}
	s.cwd, s.prev = target, cur
	s.restored()
}

func (s *cdSim) applyPop() {
	n := len(s.stack)
	if n == 0 {
		s.cwd.setOpen()
		return
	}
	s.prev = s.cwd.snap()
	s.cwd, s.stack = s.stack[n-1], s.stack[:n-1]
	s.restored()
}

func (s *cdSim) applySwap() {
	n := len(s.stack)
	if n == 0 {
		s.cwd.setOpen()
		return
	}
	cur := s.cwd.snap()
	s.prev = s.cwd.snap()
	s.cwd, s.stack[n-1] = s.stack[n-1], cur
	s.restored()
}

func (s *cdSim) restored() {
	if s.cwd.isStart() {
		s.cwd.setOpen()
	}
}

func (c rulesCwd) snap() rulesCwd {
	c.segs = append([]string(nil), c.segs...)
	return c
}

func (c *rulesCwd) isStart() bool {
	return len(c.segs) == 0 && !c.rooted && !c.lost && !c.open
}

func (c *rulesCwd) setOpen() {
	c.set(false, "?")
	c.open = true
}
