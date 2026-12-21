package goengine

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func runsLaterName(part string) bool {
	switch part {
	case "zshenv", "zprofile", "zshrc", "zlogin", "zlogout",
		"bashrc", "bash_profile", "bash_login", "bash_logout", "bash_aliases", "profile",
		"xprofile", "xsessionrc", "xinitrc", "envrc",
		"fish", "config.fish",
		"etc",
		"hooks", "githooks", "husky",
		"settings.json", "settings.local.json", "managed-settings.json", "hooks.json",
		"gitconfig",
		"sitecustomize.py", "usercustomize.py", "conftest.py", "makefile", "gnumakefile",
		"justfile", "pre-commit-config.yaml", "gitattributes", "gitmodules", "vimrc", "exrc",
		"init.vim", "init.lua",
		"mcp.json", "claude.json", "config.toml",
		"tasks.json", "bunfig.toml", "package.json",
		"autostart", "systemd", "lessfilter",
		"tmux.conf", "direnvrc", "bash_completion", "inputrc", "launchagents", "launchdaemons":
		return true
	}
	if stem, ok := strings.CutSuffix(part, ".local"); ok {
		return runsLaterName(stem)
	}
	if stem, ok := strings.CutSuffix(part, ".d"); ok {
		return runsLaterName(stem)
	}
	return false
}

const runsLaterSeparators = `/\=:`

func runsLaterPath(text string) bool {
	var seen runsLaterSeen
	return seen.path(text)
}

type runsLaterSeen struct {
	config    bool
	claude    bool
	git       bool
	binParent bool
	noBin     bool
}

func (s *runsLaterSeen) path(text string) bool {
	s.git, s.binParent = false, false
	for text != "" {
		part := text
		if i := strings.IndexAny(text, runsLaterSeparators); i >= 0 {
			part, text = text[:i], text[i+1:]
		} else {
			text = ""
		}
		if runsLaterPart(part) || s.dir(part) {
			return true
		}
	}
	return false
}

func (s *runsLaterSeen) dir(part string) bool {
	switch {
	case strings.EqualFold(part, "git"):
		if s.config {
			return true
		}
		s.git = true
	case s.contextName(part):
		return true
	}
	s.binParent = binParentPart(part)
	s.config = s.config || containsFoldNoKS(part, "config")
	s.claude = s.claude || containsFoldNoKS(part, "claude")
	return false
}

func (s *runsLaterSeen) contextName(part string) bool {
	switch {
	case s.git && strings.EqualFold(part, "config"):
		return true
	case s.claude && inFoldSet(part, "commands", "agents", "skills"):
		return true
	case s.binParent && !s.noBin && inFoldSet(part, "bin", "sbin"):
		return true
	}
	return false
}

func inFoldSet(part string, names ...string) bool {
	for _, n := range names {
		if strings.EqualFold(part, n) {
			return true
		}
	}
	return false
}

func binParentPart(part string) bool {
	part = strings.Trim(part, "\"'")
	for _, n := range [...]string{"~", "$home", "${home}", "local", ".local", ".cargo", ".bun"} {
		if strings.EqualFold(part, n) {
			return true
		}
	}
	return false
}

func containsFoldNoKS(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		j := 0
		for j < len(sub) && s[i+j]|0x20 == sub[j] {
			j++
		}
		if j == len(sub) {
			return true
		}
	}
	return false
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

const runsLaterNameMax = 22

func runsLaterPart(part string) bool {
	if hasSuffixFold(part, ".pth") || hasSuffixFold(part, ".git") || hasSuffixFold(part, ".desktop") ||
		strings.EqualFold(part, ".ssh") {
		return true
	}
	for {
		if hasSuffixFold(part, ".local") {
			part = part[:len(part)-len(".local")]
		} else if hasSuffixFold(part, ".d") {
			part = part[:len(part)-len(".d")]
		} else {
			break
		}
	}
	part = strings.TrimPrefix(part, ".")
	var buf [runsLaterNameMax]byte
	n := 0
	for _, r := range part {
		l := unicode.ToLower(r)
		if l >= utf8.RuneSelf {
			l = unicode.ToLower(unicode.SimpleFold(l))
		}
		if l >= utf8.RuneSelf || n == len(buf) {
			return false
		}
		buf[n] = byte(l)
		n++
	}
	return runsLaterName(string(buf[:n]))
}

func stripDataHeredocsCwd(cmd, payloadCwd string) (out, kept string) {
	rest, ok := heredocCutRest(cmd)
	if !ok {
		return cmd, heredocLooseRest(cmd)
	}
	parsed, readOnly := heredocRestReadOnly(rest)
	var seen runsLaterSeen
	if !readOnly || seen.path(payloadCwd) || runsLaterBelowCwd(parsed, seen) {
		return cmd, rest
	}
	return rest, ""
}

func runsLaterBelowCwd(parsed []shWord, seen runsLaterSeen) bool {
	if !seen.config && !seen.claude {
		return false
	}
	return runsLaterWordsIn(seen, parsed)
}

func heredocLooseRest(cmd string) string {
	cut := heredocLooseCuts(cmd)
	if len(cut) == 0 {
		return ""
	}
	return heredocCutText(cmd, cut)
}

func heredocAltBlocks(cmd, kept, payloadCwd string, strip bool, b *scanBudget) bool {
	scan := func(text string) bool {
		return shellSearchesDataHomeScan(text, true, payloadCwd, strip, false, b)
	}
	unjoined := heredocLooseRestUnjoined(cmd)
	if unjoined != "" && unjoined != kept && scan(unjoined) {
		return true
	}
	if pairEnd := heredocLooseRestPairEnd(cmd); pairEnd != "" && pairEnd != kept && pairEnd != unjoined && scan(pairEnd) {
		return true
	}
	return heredocBodyLinesBlock(cmd, scan)
}

func heredocBodyLinesBlock(cmd string, scan func(string) bool) bool {
	cuts := heredocLooseScan(cmd, false, false)
	if strings.Contains(cmd, "\\\n") {
		if more := heredocLooseScan(cmd, false, true); !slices.Equal(more, cuts) {
			cuts = append(cuts[:len(cuts):len(cuts)], more...)
		}
	}
	for _, r := range cuts {
		var closed strings.Builder
		left := false
		if logicalLinesBlock(cmd[r[0]:r[1]], func(line string) bool {
			if lineIsClosed(line) {
				closed.WriteString(line)
				closed.WriteByte('\n')
			} else {
				left = true
			}
			return scan(line)
		}) || (left && scan(closed.String())) {
			return true
		}
	}
	return false
}

func lineIsClosed(line string) bool {
	var q byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case q == '\'':
			if c == '\'' {
				q = 0
			}
		case q == '$':
			if c == '\\' {
				i++
			} else if c == '\'' {
				q = 0
			}
		case c == '\\':
			i++
		case c == '`':
			return false
		case q == '"':
			if c == '"' {
				q = 0
			} else if c == '$' && i+1 < len(line) && strings.IndexByte("({[", line[i+1]) >= 0 {
				return false
			}
		case c == '"':
			q = '"'
		case c == '\'':
			q = '\''
			if i > 0 && line[i-1] == '$' {
				q = '$'
			}
		case c == '#' && (i == 0 || strings.IndexByte(" \t;&|()<>", line[i-1]) >= 0):
			return true
		}
	}
	return q == 0
}

func logicalLinesBlock(text string, scan func(string) bool) bool {
	for text != "" {
		end := strings.IndexByte(text, '\n')
		for end > 0 && text[end-1] == '\\' {
			next := strings.IndexByte(text[end+1:], '\n')
			if next < 0 {
				end = -1
				break
			}
			end += 1 + next
		}
		line := text
		if end >= 0 {
			line, text = text[:end], text[end+1:]
		} else {
			text = ""
		}
		if scan(line) {
			return true
		}
	}
	return false
}

func runsLaterWords(parsed []shWord) bool {
	return runsLaterWordsIn(runsLaterSeen{}, parsed)
}

func runsLaterWordsIn(seen runsLaterSeen, parsed []shWord) bool {
	head, keep := false, false
	for _, w := range parsed {
		if w.brk {
			head, keep = false, false
			continue
		}
		text := dequoteShellWord(w.text)
		word := seen
		if word.path(text) {
			return true
		}
		assign := plainAssignment(w)
		if !head && !assign && !w.fd {
			switch {
			case w.rop != "":
				if w.text == "-" || w.text == "!" {
					head, keep = true, true
				}
			case !shellKeyword(text):
				head, keep = true, runsLaterProgramKeeps(w, text)
			}
		}
		if assign || keep {
			seen = word
		}
	}
	return false
}

func runsLaterProgramKeeps(w shWord, name string) bool {
	return w.dollar || name == "cd" || !readOnlyHead(name)
}
