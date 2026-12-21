package goengine

import (
	"slices"
	"strings"
)

const reasonPartMark = " (part that fired: "

type keepKind int

const (
	keepNone keepKind = iota
	keepCommand
	keepAlias
	keepRunsLater
	keepSplitUnsure
	keepCwd
	keepShape
	keepPipe
)

const keepNameMax = 32

func heredocRestKeeper(rest string) (name string, kind keepKind) {
	if restSplitUnsure(rest) || arithContextUnsure(rest) || zshGlobExecText(rest) {
		return "", keepSplitUnsure
	}
	for f := range strings.FieldsSeq(rest) {
		switch f {
		case "alias", "unalias", "function", "eval", "source", ".", "hash", "enable", "builtin", "command":
			return f, keepAlias
		}
	}
	parsed := shellSplit(rest, true)
	if runsLaterWords(parsed) {
		return "", keepRunsLater
	}
	if h := firstNotReadOnly(parsed); h != "" {
		return h, keepCommand
	}
	return "", keepNone
}

func firstNotReadOnly(parsed []shWord) string {
	vars, _ := lineSafeVarsW(parsed)
	for i, c := range splitCommands(parsed) {
		var known map[string]safeVar
		if i < len(vars) {
			known = vars[i]
		}
		if readOnlyCommand(c, known) {
			continue
		}
		if h := commandHead(c.words); h != "" {
			return h
		}
		return c.words[0].text
	}
	return ""
}

func noteName(w string) string {
	w = progBase(dequoteShellWord(w))
	var b strings.Builder
	for i := 0; i < len(w) && b.Len() < keepNameMax; i++ {
		c := w[i]
		if isIdentChar(c) || c == '.' || c == '+' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func heredocConsumerName(cmd string) string {
	i := 0
	for {
		k := strings.Index(cmd[i:], "<<")
		if k < 0 {
			return ""
		}
		i += k
		if strings.HasPrefix(cmd[i:], "<<<") {
			i += 3
			continue
		}
		break
	}
	seg := cmd[:i]
	if j := strings.LastIndexAny(seg, ";|&\n(`"); j >= 0 {
		seg = seg[j+1:]
	}
	for f := range strings.FieldsSeq(seg) {
		if !isAssignment(f) {
			return noteName(f)
		}
	}
	return ""
}

func heredocLineBlocked(tool, text, cwd string, rw bool) bool {
	code, _ := checkHardBlocksDetailCwdBudget(tool, text, "", cwd, rw, &scanBudget{})
	return code == HardBlockTamperProtect
}

func heredocPipeTarget(cmd string) string {
	if !strings.Contains(cmd, "<<") || strings.Contains(cmd, "$'") {
		return ""
	}
	h := heredocScan{cmd: cmd}
	for i := 0; i < len(cmd); i++ {
		next, fail := h.step(i)
		if fail {
			break
		}
		i = next
	}
	if h.pipeFrom == 0 {
		return ""
	}
	line := cmd[h.pipeFrom:]
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	first := ""
	for k := 0; k < len(line); k++ {
		if line[k] != '|' {
			continue
		}
		if k+1 < len(line) && line[k+1] == '|' {
			k++
			continue
		}
		seg := strings.TrimPrefix(line[k+1:], "&")
		if j := strings.IndexAny(seg, ";|&"); j >= 0 {
			seg = seg[:j]
		}
		for f := range strings.FieldsSeq(seg) {
			if isAssignment(f) {
				continue
			}
			n := noteName(f)
			if slices.Contains(shellNames(), n) {
				return n
			}
			if first == "" {
				first = n
			}
			break
		}
	}
	return first
}

func heredocBodyWhy(tool, cmd, cwd string, rw bool) (string, bool) {
	rest, cutOK := heredocCutRest(cmd)
	var name string
	var kind keepKind
	if cutOK {
		name, kind = heredocRestKeeper(rest)
		if kind == keepNone {
			parsed, _ := heredocRestReadOnly(rest)
			var seen runsLaterSeen
			if !seen.path(cwd) && !runsLaterBelowCwd(parsed, seen) {
				return "", false
			}
			kind = keepCwd
		}
	} else {
		rest, kind = heredocLooseRest(cmd), keepShape
		name = heredocConsumerName(cmd)
		if p := heredocPipeTarget(cmd); p != "" {
			name, kind = p, keepPipe
		}
	}
	if rest == "" || heredocLineBlocked(tool, rest, cwd, rw) || !heredocLineBlocked(tool, cmd, cwd, rw) {
		return "", false
	}
	return keepClause(kind, name), true
}

func keepClause(kind keepKind, name string) string {
	switch kind {
	case keepCommand:
		return `the command "` + noteName(name) + `" on the line is not read-only`
	case keepAlias:
		return `the word "` + noteName(name) + `" on the line can give cat another meaning`
	case keepRunsLater:
		return "the line names a file that a shell, git or the client runs later"
	case keepSplitUnsure:
		return "the scan cannot split the text around the body with certainty"
	case keepCwd:
		return "the working directory is a start-up or hook directory"
	case keepPipe:
		return `the line pipes the heredoc to "` + noteName(name) + `", and a pipe can feed the body to a shell`
	}
	if name != "" && name != "cat" && name != "tee" {
		return `the command "` + name + `" reads the body, and the cut accepts only cat or tee`
	}
	return "the cut accepts only a quoted tag that cat or tee reads"
}

func tamperPartReason(tool, cmd, cwd, reason string, rw bool) string {
	if reason != TamperProtectReason || !posixShellTool(tool) || !strings.Contains(cmd, "<<") {
		return reason
	}
	why, ok := heredocBodyWhy(tool, cmd, cwd, rw)
	if !ok {
		return reason
	}
	return reason + reasonPartMark + "the body of a heredoc, which stays in the scan because " + why +
		". Use the Write tool for the file, or run the command alone.)"
}
