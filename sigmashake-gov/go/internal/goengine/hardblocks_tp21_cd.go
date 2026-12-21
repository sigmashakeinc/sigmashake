package goengine

import "strings"

func cdOpCanFail(op string) bool {
	if op == "" || op == "-" || strings.ContainsAny(op, "$`*?[{") || op[0] == '~' || op[0] == '/' || op[0] == '\\' {
		return false
	}
	op = strings.TrimRight(op, "/")
	seg := op[strings.LastIndexByte(op, '/')+1:]
	return seg != "" && seg != "." && seg != ".."
}

func cdHasUpSeg(op string) bool {
	for _, seg := range strings.FieldsFunc(op, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

func (s *cdSim) trackFail(t cdTarget) {
	relative := t.kind == cdKindCd && !t.more && cdOpCanFailOrUp(t.op)
	switch {
	case relative && !s.failOK && cdOpCanFail(t.op):
		s.fail, s.failOK, s.failUp = s.cwd.snap(), true, false
	case relative && s.failOK:
		s.fail.cdMore(t.op, t.more)
		s.failUp = s.failUp || cdHasUpSeg(t.op)
	case !relative:
		s.failOK, s.failUp = false, false
	}
}

func cdOpCanFailOrUp(op string) bool {
	if op == "" || op == "-" || strings.ContainsAny(op, "$`*?[{") {
		return false
	}
	return op[0] != '~' && op[0] != '/' && op[0] != '\\'
}

func (s *cdSim) failHit(f string, steps []cdStep, k int, bare bool) bool {
	if !s.failOK || !s.failUp {
		return false
	}
	if s.fail.inRulesDir() {
		s.failOK, s.failUp = false, false
		if s.failRestRead {
			return false
		}
		s.failRestRead = true
		return rulesDirRestWrites(f[steps[k].end:], bare)
	}
	return cdDataHomeHit(&s.fail, f, steps, k, bare)
}
