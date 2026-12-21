package allowrule

import (
	"strconv"
	"strings"
)

const (
	GateDomainID = "gate-unlisted-domains"
	GateIPID     = "gate-unlisted-ips"
	GateFileName = "network-gates.rules"
)

type gateOldText struct{ ask, ifText string }

type gateIfLines struct {
	current string
	legacy  []gateOldText
}

const gateSchemeBare = `[Hh][\\t\\n\\r]*[Tt][\\t\\n\\r]*[Tt][\\t\\n\\r]*[Pp][\\t\\n\\r]*[Ss]?[\\t\\n\\r]*:[\\t\\n\\r/\\\\]*`

const gateScheme = `^[^!-~]*` + gateSchemeBare

const gateIPHost = `(?:\\[[0-9a-fA-F:.]+\\]|[0-9][0-9.]*)`

const gateIPAuthority = gateIPHost + `(?:[:/?#]|$)`

const (
	gateCmdIPAuthority       = gateIPHost + `(?:[^0-9a-zA-Z.-]|$)`
	gateCmdDomainIPAuthority = gateIPHost + `(?:[:/?# ]|$)`
)

const (
	gateUserinfo       = gateScheme + `[^/?#]*@`
	gateW91CmdUserinfo = gateSchemeBare + `[^/?# ]*@`
)

const gateCmdSkip = `\\t\\n\\r'\"\\\\$`

const (
	gateCmdRun        = `[` + gateCmdSkip + `]*`
	gateCmdSchemeBare = `[Hh]` + gateCmdRun + `[Tt]` + gateCmdRun + `[Tt]` + gateCmdRun + `[Pp]` + gateCmdRun + `[Ss]?` + gateCmdRun + `:[` + gateCmdSkip + `/]*`
)

const gateCmdUserinfo = gateCmdSchemeBare + `[^/?# ]*@`

type gateCond struct{ field, value string }

func urlCond(v string) gateCond { return gateCond{"input.url", v} }
func cmdCond(v string) gateCond { return gateCond{"command", v} }

func ifLine(conds ...gateCond) string {
	parts := make([]string, len(conds))
	for i, c := range conds {
		parts[i] = c.field + ` REGEX "` + c.value + `"`
	}
	return "  IF " + strings.Join(parts, " OR ")
}

func urlLine(values ...string) string {
	conds := make([]gateCond, len(values))
	for i, v := range values {
		conds[i] = urlCond(v)
	}
	return ifLine(conds...)
}

const (
	gateLegacyAsk  = "network"
	gateCurrentAsk = "any"
)

func oldNetwork(ifText string) gateOldText { return gateOldText{gateLegacyAsk, ifText} }

func oldAny(ifText string) gateOldText { return gateOldText{gateCurrentAsk, ifText} }

var gateTable = map[string]gateIfLines{
	GateDomainID: {
		current: ifLine(
			urlCond(gateScheme+`[A-Za-z0-9.-]*[A-Za-z]`),
			urlCond(gateUserinfo),
			urlCond(gateScheme+`(?![\\t\\n\\r/\\\\]|`+gateIPAuthority+`)`),
			cmdCond(gateCmdSchemeBare+`[A-Za-z0-9.-]*[A-Za-z]`),
			cmdCond(gateCmdUserinfo),
			cmdCond(gateCmdSchemeBare+`(?![`+gateCmdSkip+`/]|`+gateCmdDomainIPAuthority+`)`)),
		legacy: []gateOldText{
			oldNetwork(urlLine(`^https?://[a-z0-9.-]*[a-z]`)),
			oldNetwork(urlLine(`^[Hh][Tt][Tt][Pp][Ss]?://[A-Za-z0-9.-]*[A-Za-z]`, `^[Hh][Tt][Tt][Pp][Ss]?://[^/?#]*@`)),
			oldNetwork(urlLine(`^[Hh][Tt][Tt][Pp][Ss]?://[A-Za-z0-9.-]*[A-Za-z]`, `^[Hh][Tt][Tt][Pp][Ss]?://[^/?#]*@`,
				`^[Hh][Tt][Tt][Pp][Ss]?://(?!(?:\\[[0-9a-fA-F:.]+\\]|[0-9][0-9.]*)(?:[:/?#]|$))`)),
			oldNetwork(urlLine(gateScheme+`[A-Za-z0-9.-]*[A-Za-z]`, gateUserinfo,
				gateScheme+`(?![\\t\\n\\r/\\\\]|`+gateIPAuthority+`)`)),
			oldAny(ifLine(
				urlCond(gateScheme+`[A-Za-z0-9.-]*[A-Za-z]`),
				urlCond(gateUserinfo),
				urlCond(gateScheme+`(?![\\t\\n\\r/\\\\]|`+gateIPAuthority+`)`),
				cmdCond(gateSchemeBare+`[A-Za-z0-9.-]*[A-Za-z]`),
				cmdCond(gateW91CmdUserinfo),
				cmdCond(gateSchemeBare+`(?![\\t\\n\\r/\\\\]|`+gateCmdDomainIPAuthority+`)`))),
		},
	},
	GateIPID: {
		current: ifLine(
			urlCond(gateScheme+gateIPAuthority),
			urlCond(gateUserinfo),
			cmdCond(gateCmdSchemeBare+gateCmdIPAuthority),
			cmdCond(gateCmdUserinfo)),
		legacy: []gateOldText{
			oldNetwork(urlLine(`^https?://(?:\\[[0-9a-fA-F:]+\\]|[0-9]+\\.[0-9]+\\.[0-9]+\\.[0-9]+)(?:[:/?#]|$)`)),
			oldNetwork(urlLine(`^[Hh][Tt][Tt][Pp][Ss]?://(?:\\[[0-9a-fA-F:]+\\]|[0-9]+\\.[0-9]+\\.[0-9]+\\.[0-9]+)(?:[:/?#]|$)`,
				`^[Hh][Tt][Tt][Pp][Ss]?://[^/?#]*@`)),
			oldNetwork(urlLine(`^[Hh][Tt][Tt][Pp][Ss]?://(?:\\[[0-9a-fA-F:.]+\\]|[0-9][0-9.]*)(?:[:/?#]|$)`,
				`^[Hh][Tt][Tt][Pp][Ss]?://[^/?#]*@`)),
			oldNetwork(urlLine(gateScheme+gateIPAuthority, gateUserinfo)),
			oldAny(ifLine(
				urlCond(gateScheme+gateIPAuthority),
				urlCond(gateUserinfo),
				cmdCond(gateSchemeBare+gateCmdIPAuthority),
				cmdCond(gateW91CmdUserinfo))),
		},
	},
}

func gateBlock(id, ask, ifText string) string {
	what := "un-listed domain"
	if id == GateIPID {
		what = "un-listed IP address"
	}
	return strings.Join([]string{
		"rule " + id + " {",
		"  enabled true",
		"  priority 20",
		"  severity warning",
		"  ASK " + ask,
		ifText,
		`  MESSAGE "Network request to an ` + what + ` — approve or add to allowlist."`,
		`  PROMPT "Allow this network request to an ` + what + `?"`,
		"}",
		"",
	}, "\n")
}

func CurrentGateBlock(id string) (block string, ok bool) {
	t, ok := gateTable[id]
	if !ok {
		return "", false
	}
	return gateBlock(id, gateCurrentAsk, t.current), true
}

func LegacyGateBlocks(id string) []string {
	t, ok := gateTable[id]
	if !ok {
		return nil
	}
	out := make([]string, len(t.legacy))
	for i, l := range t.legacy {
		out[i] = gateBlock(id, l.ask, l.ifText)
	}
	return out
}

var gateBlockRe = lazyRe(`(?m)^rule[ \t]+(gate-unlisted-(?:domains|ips))[ \t]*\{[\s\S]*?\n\}[ \t]*(\r?\n)?`)

func RewriteLegacyGateBlock(id, block string) (current string, ok bool) {
	t, known := gateTable[id]
	if !known {
		return "", false
	}
	norm := strings.ReplaceAll(block, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(norm, "\n"), "\n")
	if len(lines) != 9 {
		return "", false
	}
	em := enabledLineRe().FindStringSubmatch(lines[1])
	pm := priorityLineRe().FindStringSubmatch(lines[2])
	if em == nil || pm == nil {
		return "", false
	}
	priority, err := strconv.Atoi(pm[1])
	if err != nil {
		return "", false
	}
	enabled := em[1] == "true"
	have := strings.Join(lines, "\n") + "\n"
	for _, l := range t.legacy {
		if have != withHeader(gateBlock(id, l.ask, l.ifText), priority, enabled) {
			continue
		}
		current = withHeader(gateBlock(id, gateCurrentAsk, t.current), priority, enabled)
		if strings.Contains(block, "\r\n") {
			current = strings.ReplaceAll(current, "\n", "\r\n")
		}
		return current, true
	}
	return "", false
}

func MigrateGateRulesFile(path string) ([]string, error) {
	return migrateBlocksFile(path, gateBlockRe(), RewriteLegacyGateBlock)
}
