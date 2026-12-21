package rulesyncdeny

import (
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/nfaregex"
)

const (
	rsBT        = "`"
	rsHighBytes = "\u2000-\u3000"
	rsSepCls    = `[ \t\\\\\n` + rsHighBytes + `]`
	rsSep       = rsSepCls + `+`
	rsFlags     = `([^\n]*` + rsSepCls + `)?`
	rsQw        = `['\"]?`
	rsProg      = `[Ss][Ss][Gg][A-Za-z0-9_.-]*[)` + rsBT + `]?` + rsQw
	rsFloor     = rsProg + rsSep + rsFlags + `(` + rsQw + `rule` + rsQw + rsSep + rsFlags + rsQw + `(sync|install|uninstall)|` +
		rsQw + `hub` + rsQw + rsSep + rsFlags + rsQw + `pull)`

	rsPlain  = `[A-Za-z0-9_./,:=%@+~*? \t-]`
	rsQ      = `('[^'&|<>]*'|\"[^\"$\\\\` + rsBT + `]*(\\\\n)?\")`
	rsSlot   = `(` + rsQ + rsPlain + `*)?`
	rsTxt    = rsPlain + `*` + rsSlot + rsSlot + rsSlot + rsSlot
	rsFile   = `[A-Za-z0-9_./~-]+`
	rsRedir  = `([ \t]*(>>?|2>)[ \t]*` + rsFile + `)?([ \t]*2>&1)?`
	rsEnd    = `[ \t\n]*$`
	rsTag    = `(EOF|EOT|END)`
	rsHdPre  = `(>>?[ \t]*` + rsFile + `[ \t]+)?`
	rsHdPost = `([ \t]+>>?[ \t]*` + rsFile + `)?`
	rsCd     = `(cd[ \t]+` + rsFile + `[ \t]*&&[ \t]*)?`

	ruleSyncOkEcho = `^[ \t]*` + rsCd + `(echo|printf)[ \t]+` + rsTxt + rsRedir + rsEnd
	rsFiltHT       = `(head|tail)([ \t]+-[A-Za-z0-9]+)?([ \t]+[0-9]+)?`
	rsFiltOther    = `(sort|uniq|wc|cut|nl|cat)([ \t]+-[A-Za-z0-9]+)?([ \t]+-[A-Za-z0-9]+)?`
	ruleSyncOkGrep = `^[ \t]*` + rsCd + `(rg|[ef]?grep)[ \t]+` + rsPlain + `*` + rsSlot + rsSlot + rsSlot + rsRedir +
		`([ \t]*[|][ \t]*(` + rsFiltHT + `|` + rsFiltOther + `))?` + rsEnd
	rsWord        = `[A-Za-z0-9_./~][A-Za-z0-9_./,:=%@+~*?-]*`
	ruleSyncOkSed = `^[ \t]*` + rsCd + `sed[ \t]+(-[A-Za-eg-z]+[ \t]+)?(-[A-Za-eg-z]+[ \t]+)?(-[A-Za-eg-z]+[ \t]+)?` +
		`('s/[^/'&|<>^]*/[^/'&|<>^]*/[gIip0-9]*'|\"s/[^/\"$\\\\` + rsBT + `]*/[^/\"$\\\\` + rsBT + `]*/[gIip0-9]*\")` +
		`([ \t]+` + rsWord + `)?([ \t]+` + rsWord + `)?([ \t]+` + rsWord + `)?` + rsEnd
	rsGitC             = `(-C[ \t]+` + rsFile + `[ \t]+)?`
	rsGitAdd           = `(git[ \t]+add[ \t]+[A-Za-z0-9_./~ \t-]+&&[ \t]*)?`
	ruleSyncOkCommit   = `^[ \t]*` + rsCd + rsGitAdd + `git[ \t]+` + rsGitC + `commit[ \t]+` + rsTxt + rsEnd
	ruleSyncOkCommitHd = `^[ \t]*` + rsCd + rsGitAdd + `git[ \t]+` + rsGitC + `commit[ \t]+(-[A-Za-z]+[ \t]+)?-m[ \t]*\"[$][(][ \t]*cat[ \t]*<<-?[ \t]*'EOF'[ \t]*\n` +
		`[^\r\\\\\"$` + rsBT + `]*\n[ \t]*EOF[ \t]*\n[)]\"` + rsEnd
	ruleSyncOkHeredoc = `^[ \t]*cat[ \t]+` + rsHdPre + `<<-?[ \t]*('` + rsTag + `'|\"` + rsTag + `\")` + rsHdPost + `[ \t]*\n` +
		`[^\r]*\n[ \t]*` + rsTag + rsEnd
	ruleSyncOkHeredocPlain = `^[ \t]*cat[ \t]+` + rsHdPre + `<<-?[ \t]*` + rsTag + rsHdPost + `[ \t]*\n` +
		`[^$\\\\` + rsBT + `]*\n[ \t]*` + rsTag + rsEnd

	rsSsgCmd         = `^[ \t]*([A-Za-z0-9_.~/-]*/)?[Ss][Ss][Gg](-go)?([.][Ee][Xx][Ee])?[ \t]+`
	ruleSyncOkRecall = rsSsgCmd + `recall[ \t]+` + rsTxt + rsRedir + rsEnd
	ruleSyncOkProbe  = rsSsgCmd + `probe[ \t]+hook[ \t]+` + rsTxt + rsRedir + rsEnd
	ruleSyncOkAudit  = excOkAudit

	ruleSyncGuardPre   = `--(pre|hostname-bin)([= \t\n\\\\'\"]|$)`
	ruleSyncGuardRg    = `^[ \t]*` + rsCd + `rg[ \t]`
	ruleSyncGuardRgOpt = `[ \t]-[^ \t'\"=]*['\"*?]|[ \t]['\"]-|[ \t][*?]`
	ruleSyncGuardSortO = `[|][ \t]*sort[ \t]+-[A-Za-z0-9]*o`
	ruleSyncGuardEnd   = `\n[ \t]*` + rsTag + `[ \t]*\n\n*([^\n)]|[)][^\"]|[)]\"[ \t]*[^ \t\n]|[)]\"[ \t]*\n+[^\n])`
	ruleSyncGuardHigh  = `[^\t\n\r -~]`
)

const (
	inboxRoute  = `[/\\\\](api|[A-Za-z]*%[4-7])[^ \t\n'\"?#]*(rules|%[4-7]|%2[Dd])[^ \t\n'\"?#]*(inbox[/\\\\]|sync-to|%[4-7]|%2[Dd])`
	inboxVerb   = `([/\\\\](install|undo)|sync-to|%[4-7][0-9A-Fa-f]|%2[Dd]|inbox[/\\\\][^ \t\n'\"?#]*[/\\\\][^d \t\n'\"?#])`
	inboxDevNet = `/[Dd][Ee][Vv]/[TtUu][CcDd][Pp]/`
)

func hasInboxLead(cmd string) bool {
	return strings.Contains(cmd, "rules") || strings.IndexByte(cmd, '%') >= 0
}

const DenyMessage = "BLOCKED: rule sync/install/uninstall, hub pull and the rule-inbox install, undo and sync-to-db API are operator only. " +
	"Stage the rule as a *.rules.staged file in .sigmashake/staged-rules/ (or shared/agent-config/staged-rules/); " +
	"the user installs it with 'Install & sync' in the SS Terminal rule inbox. " +
	"A text mention (commit message, notes) is allowed as one echo, rg, sed or git commit command, or a cat <<'EOF' heredoc; " +
	"if the text has a backtick or a double quote, write it to a file and run git commit -F <file>, or use two Bash calls. " +
	"If a regex has a pipe, put the pattern in double quotes."

const ExceptionsAskMessage = "APPROVAL NEEDED: this command names ssg exceptions. " +
	"Agents cannot waive governance rules for themselves. " +
	"To change or read a file that only mentions it, use the Edit or Write tool, or one rg, echo, sed or git commit command. " +
	"Otherwise ask the operator to approve, or to run ssg exceptions in a terminal."

var routeExempts = [...]string{
	ruleSyncOkEcho, ruleSyncOkGrep, ruleSyncOkSed, ruleSyncOkCommit, ruleSyncOkCommitHd,
	ruleSyncOkHeredoc, ruleSyncOkHeredocPlain, ruleSyncOkProbe, ruleSyncOkRecall, ruleSyncOkAudit,
}

const inboxNot = ` AND command NOT REGEX "` + ruleSyncOkEcho + `"` +
	` AND command NOT REGEX "` + ruleSyncOkGrep + `"` +
	` AND command NOT REGEX "` + ruleSyncOkSed + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommit + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkProbe + `"` +
	` AND command NOT REGEX "` + ruleSyncOkRecall + `"` +
	` AND command NOT REGEX "` + ruleSyncOkAudit + `"`

const inboxRV = "\n  OR command REGEX \"" + inboxRoute + `" AND command REGEX "` + inboxVerb + `"`

const inboxHeredocNot = ` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"`

const ruleSyncIF = `command REGEX "` + rsFloor + `"` +
	` AND command NOT REGEX "` + ruleSyncOkEcho + `"` +
	` AND command NOT REGEX "` + ruleSyncOkGrep + `"` +
	` AND command NOT REGEX "` + ruleSyncOkSed + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommit + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkRecall + `"` +
	` AND command NOT REGEX "` + ruleSyncOkProbe + `"` +
	` AND command NOT REGEX "` + ruleSyncOkAudit + `"` +
	"\n  OR command REGEX \"" + rsFloor + `" AND command REGEX "` + ruleSyncGuardPre + `"` +
	"\n  OR command REGEX \"" + rsFloor + `" AND command REGEX "` + ruleSyncGuardEnd + `"` +
	"\n  OR command REGEX \"" + rsFloor + `" AND command REGEX "` + ruleSyncGuardRg + `" AND command REGEX "` + ruleSyncGuardRgOpt + `"` +
	"\n  OR command REGEX \"" + rsFloor + `" AND command REGEX "` + ruleSyncGuardSortO + `"` +
	"\n  OR command REGEX \"" + rsFloor + `" AND command REGEX "` + ruleSyncGuardHigh + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"` +
	inboxRV + inboxNot +
	inboxRV + ` AND command REGEX "` + ruleSyncGuardPre + `"` +
	inboxRV + ` AND command REGEX "` + ruleSyncGuardEnd + `"` +
	inboxRV + ` AND command REGEX "` + ruleSyncGuardRg + `" AND command REGEX "` + ruleSyncGuardRgOpt + `"` +
	inboxRV + ` AND command REGEX "` + ruleSyncGuardSortO + `"` +
	inboxRV + ` AND command REGEX "` + inboxDevNet + `"` +
	inboxRV + ` AND command REGEX "` + ruleSyncGuardHigh + `"` + inboxHeredocNot

const DSLCondition = ruleSyncIF

const (
	excWord       = `exceptions?` + rsQw + `([^A-Za-z0-9_-]|$)`
	excFloor      = rsProg + rsSep + rsFlags + rsQw + excWord
	excExemptProg = `^[ \t]*([A-Za-z0-9_.~/-]*/)?ssg(-go)?([.]exe)?[ \t]+`
	excPlain      = `[A-Za-z0-9_./,:=+~ \t-]`
	excOkRead     = excExemptProg + `exceptions?([ \t]+(list|show|reasons|audit|expire-check|expired|sources[ \t]+list)([ \t]` +
		excPlain + `*)?)?([ \t]*[|][ \t]*(` + rsFiltHT + `|` + rsFiltOther + `))?` + rsEnd
	excAudSlot    = `(` + rsQ + excPlain + `*)?`
	excOkAudit    = excExemptProg + `audit([ \t]+search)?([ \t]` + excPlain + `*` + excAudSlot + excAudSlot + excAudSlot + excAudSlot + `)?` + rsEnd
	excOkHelpFlag = excExemptProg + `exceptions?([ \t]+[a-z][a-z-]*)?([ \t]+[a-z][a-z-]*)?[ \t]+--help` + rsEnd
	excOkHelpCmd  = excExemptProg + `help[ \t]+exceptions?([ \t]+[a-z][a-z-]*)?([ \t]+[a-z][a-z-]*)?` + rsEnd
)

const excIF = `command REGEX "` + excFloor + `"` +
	` AND command NOT REGEX "` + excOkRead + `"` +
	` AND command NOT REGEX "` + excOkAudit + `"` +
	` AND command NOT REGEX "` + excOkHelpFlag + `"` +
	` AND command NOT REGEX "` + excOkHelpCmd + `"` +
	` AND command NOT REGEX "` + ruleSyncOkEcho + `"` +
	` AND command NOT REGEX "` + ruleSyncOkGrep + `"` +
	` AND command NOT REGEX "` + ruleSyncOkSed + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommit + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkRecall + `"` +
	` AND command NOT REGEX "` + ruleSyncOkProbe + `"` +
	"\n  OR command REGEX \"" + excFloor + `" AND command REGEX "` + ruleSyncGuardPre + `"` +
	"\n  OR command REGEX \"" + excFloor + `" AND command REGEX "` + ruleSyncGuardEnd + `"` +
	"\n  OR command REGEX \"" + excFloor + `" AND command REGEX "` + ruleSyncGuardRg + `" AND command REGEX "` + ruleSyncGuardRgOpt + `"` +
	"\n  OR command REGEX \"" + excFloor + `" AND command REGEX "` + ruleSyncGuardSortO + `"` +
	"\n  OR command REGEX \"" + excFloor + `" AND command REGEX "` + ruleSyncGuardHigh + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"`

const ExceptionsDSLCondition = excIF

func ExceptionsPatterns() []string {
	out := make([]string, 0, 5)
	for _, p := range []string{excFloor, excOkRead, excOkAudit, excOkHelpFlag, excOkHelpCmd} {
		out = append(out, decode(p))
	}
	return out
}

const floorLead = "ssg"

func hasLead(cmd string) bool {
	for i := 0; i+len(floorLead) <= len(cmd); i++ {
		if cmd[i]|0x20 == floorLead[0] && cmd[i+1]|0x20 == floorLead[1] && cmd[i+2]|0x20 == floorLead[2] {
			return true
		}
	}
	return false
}

type clause struct {
	group   int
	not     bool
	pattern string
}

var clauses = buildClauses()

func buildClauses() []clause {
	cs := []clause{
		{0, false, rsFloor},
		{0, true, ruleSyncOkEcho},
		{0, true, ruleSyncOkGrep},
		{0, true, ruleSyncOkSed},
		{0, true, ruleSyncOkCommit},
		{0, true, ruleSyncOkCommitHd},
		{0, true, ruleSyncOkHeredoc},
		{0, true, ruleSyncOkHeredocPlain},
		{0, true, ruleSyncOkRecall},
		{0, true, ruleSyncOkProbe},
		{0, true, ruleSyncOkAudit},
		{1, false, rsFloor},
		{1, false, ruleSyncGuardPre},
		{2, false, rsFloor},
		{2, false, ruleSyncGuardEnd},
		{3, false, rsFloor},
		{3, false, ruleSyncGuardRg},
		{3, false, ruleSyncGuardRgOpt},
		{4, false, rsFloor},
		{4, false, ruleSyncGuardSortO},
		{5, false, rsFloor},
		{5, false, ruleSyncGuardHigh},
		{5, true, ruleSyncOkHeredoc},
		{5, true, ruleSyncOkHeredocPlain},
		{5, true, ruleSyncOkCommitHd},
	}
	g := 6
	add := func(tail ...clause) {
		cs = append(cs, clause{g, false, inboxRoute}, clause{g, false, inboxVerb})
		for _, c := range tail {
			c.group = g
			cs = append(cs, c)
		}
		g++
	}
	tail := make([]clause, 0, len(routeExempts))
	for _, ex := range routeExempts {
		tail = append(tail, clause{0, true, ex})
	}
	add(tail...)
	add(clause{0, false, ruleSyncGuardPre})
	add(clause{0, false, ruleSyncGuardEnd})
	add(clause{0, false, ruleSyncGuardRg}, clause{0, false, ruleSyncGuardRgOpt})
	add(clause{0, false, ruleSyncGuardSortO})
	add(clause{0, false, inboxDevNet})
	add(clause{0, false, ruleSyncGuardHigh},
		clause{0, true, ruleSyncOkHeredoc}, clause{0, true, ruleSyncOkHeredocPlain}, clause{0, true, ruleSyncOkCommitHd})
	return cs
}

type Condition struct {
	Group   int
	Not     bool
	Pattern string
}

func Conditions() []Condition {
	out := make([]Condition, 0, len(clauses))
	for _, c := range clauses {
		out = append(out, Condition{Group: c.group, Not: c.not, Pattern: decode(c.pattern)})
	}
	return out
}

func decode(s string) string {
	s = strings.ReplaceAll(s, `\"`, `"`)
	return strings.ReplaceAll(s, `\\`, `\`)
}

type compiled struct {
	uniq        []*nfaregex.CompiledPattern
	slot        []int
	groups      [][]int
	unavailable bool
}

var load = sync.OnceValue(func() *compiled { return compileClauses(clauses) })

func compileClauses(cs []clause) *compiled {
	c := &compiled{}
	seen := map[string]int{}
	for i, cl := range cs {
		for len(c.groups) <= cl.group {
			c.groups = append(c.groups, nil)
		}
		c.groups[cl.group] = append(c.groups[cl.group], i)
		if u, ok := seen[cl.pattern]; ok {
			c.slot = append(c.slot, u)
			continue
		}
		p, err := nfaregex.Compile(decode(cl.pattern))
		if err != nil || p == nil || p.IsFailSecure() {
			c.unavailable = true
		}
		seen[cl.pattern] = len(c.uniq)
		c.slot = append(c.slot, len(c.uniq))
		c.uniq = append(c.uniq, p)
	}
	return c
}

func FloorMatches(cmd string) bool {
	if !hasLead(cmd) {
		return false
	}
	c := load()
	if c.unavailable {
		return false
	}
	return c.uniq[c.slot[0]].Matches(cmd)
}

func FloorMatchesAlone(cmd string) bool {
	if !FloorMatches(cmd) {
		return false
	}
	return phraseAlone(cmd)
}

func phraseAlone(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	cmd = strings.ReplaceAll(cmd, "\\\n", " ")
	cmd = strings.ReplaceAll(cmd, "\\\r\n", " ")
	return !hasCommandBreak(dropStreamRedirections(cmd))
}

func dropStreamRedirections(cmd string) string {
	for _, r := range []string{">&", "<&"} {
		for {
			i := strings.Index(cmd, r)
			if i < 0 {
				break
			}
			j := i + len(r)
			for j < len(cmd) && (cmd[j] == '-' || (cmd[j] >= '0' && cmd[j] <= '9')) {
				j++
			}
			cmd = cmd[:i] + " " + cmd[j:]
		}
	}
	return cmd
}

func hasCommandBreak(cmd string) bool {
	return strings.ContainsAny(cmd, ";&|\n\r`") ||
		strings.Contains(cmd, "$(") || strings.Contains(cmd, "<(") || strings.Contains(cmd, ">(")
}

func Blocks(cmd string) bool {
	if !hasLead(cmd) && !hasInboxLead(cmd) {
		return false
	}
	return blocksWith(load(), clauses, cmd)
}

func blocksWith(c *compiled, cs []clause, cmd string) bool {
	if c.unavailable {
		return true
	}
	return runClauses(c, cs, cmd)
}

func runClauses(c *compiled, cs []clause, cmd string) bool {
	memo := make([]uint8, len(c.uniq))
	matches := func(clauseIdx int) bool {
		u := c.slot[clauseIdx]
		if memo[u] == 0 {
			memo[u] = 2
			if c.uniq[u].Matches(cmd) {
				memo[u] = 1
			}
		}
		return memo[u] == 1
	}
	for _, g := range c.groups {
		all := true
		for _, i := range g {
			if matches(i) == cs[i].not {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

const (
	dashWord       = rsQw + `(dashboard|desktop|operator)` + rsQw + `([^A-Za-z0-9_./-]|$)`
	dashFloor      = rsProg + rsSep + rsFlags + dashWord
	dashOkHelpFlag = excExemptProg + `(dashboard|desktop|operator)([ \t]+[a-z][a-z-]*)?([ \t]+[a-z][a-z-]*)?[ \t]+(--help|-h)` + rsEnd
	dashOkHelpCmd  = excExemptProg + `help[ \t]+(dashboard|desktop|operator)([ \t]+[a-z][a-z-]*)?` + rsEnd
	dashOkMsg      = `^[ \t]*` + rsCd + `(scion[ \t]+change|gh[ \t]+pr|gh[ \t]+issue)[ \t]+create[ \t]+` +
		rsPlain + `*` + rsSlot + rsSlot + rsSlot + rsRedir + dashMsgPipe + rsEnd
	dashMsgPipe    = `([ \t]*[|][ \t]*(cat|head|tail|wc)([ \t]+-[0-9]+)?)?`
	dashOkRuleRead = rsSsgCmd + `rule[ \t]+(list|search)([ \t]+` + rsTxt + `)?` + rsRedir + rsEnd
	dashProbePipe  = `([ \t]*[|][ \t]*((cat|wc)([ \t]+-[a-z]+)?|(head|tail)([ \t]+-[nc]([ \t]*[0-9]+)?|[ \t]+-[0-9]+)?))?`
	dashOkProbe    = rsSsgCmd + `probe[ \t]+desktop([ \t]+--json)?` + rsRedir + dashProbePipe + rsEnd
)

func familyClauses(floor string, own ...string) []clause {
	return familyClausesSkipping(floor, "", own...)
}

func familyClausesSkipping(floor, skip string, own ...string) []clause {
	cs := []clause{{0, false, floor}}
	for _, p := range own {
		cs = append(cs, clause{0, true, p})
	}
	for _, p := range []string{ruleSyncOkEcho, ruleSyncOkGrep, ruleSyncOkSed, ruleSyncOkCommit, ruleSyncOkCommitHd,
		ruleSyncOkHeredoc, ruleSyncOkHeredocPlain, ruleSyncOkRecall, ruleSyncOkProbe, ruleSyncOkAudit} {
		if skip != "" && p == skip {
			continue
		}
		cs = append(cs, clause{0, true, p})
	}
	cs = append(cs,
		clause{1, false, floor}, clause{1, false, ruleSyncGuardPre},
		clause{2, false, floor}, clause{2, false, ruleSyncGuardEnd},
		clause{3, false, floor}, clause{3, false, ruleSyncGuardRg}, clause{3, false, ruleSyncGuardRgOpt},
		clause{4, false, floor}, clause{4, false, ruleSyncGuardSortO},
		clause{5, false, floor}, clause{5, false, ruleSyncGuardHigh},
		clause{5, true, ruleSyncOkHeredoc}, clause{5, true, ruleSyncOkHeredocPlain}, clause{5, true, ruleSyncOkCommitHd})
	return cs
}

const DashboardDenyMessage = "tamper protect: ssg dashboard, ssg desktop and ssg operator print the dashboard token or mint a dashboard credential and are operator only. " +
	"Open the dashboard from SigmaShake Desktop or a terminal that SSG does not govern. " +
	"If this line only mentions the word, split it into its own command."

const dashIF = `command REGEX "` + dashFloor + `"` +
	` AND command NOT REGEX "` + dashOkHelpFlag + `"` +
	` AND command NOT REGEX "` + dashOkHelpCmd + `"` +
	` AND command NOT REGEX "` + dashOkMsg + `"` +
	` AND command NOT REGEX "` + dashOkRuleRead + `"` +
	` AND command NOT REGEX "` + dashOkProbe + `"` +
	` AND command NOT REGEX "` + ruleSyncOkEcho + `"` +
	` AND command NOT REGEX "` + ruleSyncOkGrep + `"` +
	` AND command NOT REGEX "` + ruleSyncOkSed + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommit + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkRecall + `"` +
	` AND command NOT REGEX "` + ruleSyncOkProbe + `"` +
	` AND command NOT REGEX "` + ruleSyncOkAudit + `"` +
	"\n  OR command REGEX \"" + dashFloor + `" AND command REGEX "` + ruleSyncGuardPre + `"` +
	"\n  OR command REGEX \"" + dashFloor + `" AND command REGEX "` + ruleSyncGuardEnd + `"` +
	"\n  OR command REGEX \"" + dashFloor + `" AND command REGEX "` + ruleSyncGuardRg + `" AND command REGEX "` + ruleSyncGuardRgOpt + `"` +
	"\n  OR command REGEX \"" + dashFloor + `" AND command REGEX "` + ruleSyncGuardSortO + `"` +
	"\n  OR command REGEX \"" + dashFloor + `" AND command REGEX "` + ruleSyncGuardHigh + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredoc + `"` +
	` AND command NOT REGEX "` + ruleSyncOkHeredocPlain + `"` +
	` AND command NOT REGEX "` + ruleSyncOkCommitHd + `"`

const DashboardDSLCondition = dashIF

var dashClauses = familyClauses(dashFloor, dashOkHelpFlag, dashOkHelpCmd, dashOkMsg, dashOkRuleRead, dashOkProbe)

var dashLoad = sync.OnceValue(func() *compiled { return compileClauses(dashClauses) })

func DashboardTokenBlocks(cmd string) bool {
	if !hasLead(cmd) {
		return false
	}
	return blocksWith(dashLoad(), dashClauses, cmd)
}

func DashboardConditions() []Condition {
	out := make([]Condition, 0, len(dashClauses))
	for _, c := range dashClauses {
		out = append(out, Condition{Group: c.group, Not: c.not, Pattern: decode(c.pattern)})
	}
	return out
}
