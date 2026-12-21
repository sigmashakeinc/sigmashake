package rulesync

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesyncdeny"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var KernelRuleIDs = []string{
	"ssg_self_preservation_cli",
	"ssg_self_preservation_state",
	"ssg_self_preservation_desktop",
	"ssg_kernel_mode_off",
	"ssg_kernel_rule_sync",
	"ssg_kernel_rules_write",
	"ssg_kernel_allow_ask",
	"ssg_kernel_fleet_admin",
	"ssg_kernel_exceptions_ask",
	"ssg_kernel_dashboard_token",
}

var kernelIDSet = func() map[string]bool {
	m := make(map[string]bool, len(KernelRuleIDs))
	for _, id := range KernelRuleIDs {
		m[id] = true
	}
	return m
}()

const BuiltinIDReason = "rule id uses a reserved built-in block prefix (ssg_hardblock_, ssg_guard_)"

func IsKernelID(id string) bool { return kernelIDSet[id] }

const (
	kernelAllowSep   = `(^|[;&|(\"']|[` + "`" + `])[ ]*`
	kernelAllowWord  = `(nice|timeout|command|time|nohup|exec|npx|bunx|pnpx|setsid|ionice|stdbuf|taskset|chrt|doas|sudo|env|xargs|script|unbuffer) +`
	kernelAllowWord1 = `(sudo|doas|env|xargs|command|exec|time|nohup|setsid|script|unbuffer) +`
	kernelAllowWord2 = `(nice|timeout|ionice|stdbuf|taskset|chrt|npx|bunx|pnpx) +`
	kernelAllowOpt   = `(-[^ ;&|]+ +([A-Za-z0-9_./:,-]+ +)?)?`
	kernelAllowArgs  = kernelAllowOpt + kernelAllowOpt + `([0-9][0-9a-z.]* +)?([A-Za-z_][A-Za-z0-9_]*=[^ ;&|]* +)?`
	kernelAllowTail  = `['\"]*([^ ;&|]*[/\\\\])?` + rulesyncdeny.ProgPattern + `[ \t]+(-[^ ;&|]+[ \t]+)?(-[^ ;&|]+[ \t]+)?` + rulesyncdeny.QuotePattern +
		`(allow|import)([ ;&|)\"']|[` + "`" + `]|$)`
)

const (
	kernelOffEnd = rulesyncdeny.QuotePattern + `[Oo][Ff][Ff]` + rulesyncdeny.QuotePattern + `([^a-zA-Z0-9_-]|$)`
	kernelOffOpt = `(-[^ ;&|]+[ \t]+([^ \t;&|]+[ \t]+)?)?`
	kernelOffA   = rulesyncdeny.ProgPattern + `[ \t]+` + kernelOffEnd
	kernelOffB   = rulesyncdeny.ProgPattern + `[ \t]+` + rulesyncdeny.QuotePattern + `[Mm][Oo][Dd][Ee]` +
		rulesyncdeny.QuotePattern + `[ \t]+` + kernelOffOpt + kernelOffOpt + kernelOffEnd
)

const KernelRulesDSL = `rule ssg_self_preservation_cli {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, kernel
  DENY execution
  IF command CONTAINS "ssg uninstall"
  OR command REGEX "(npm|pnpm|yarn|bun|brew) +(uninstall|remove|rm|unlink) +.*sigmashake"
  OR command REGEX "(npm|pnpm|yarn|bun) +(uninstall|remove|rm|un) +.*@sigmashake/ssg"
  MESSAGE "BLOCKED: removing the SigmaShake (ssg) CLI disables governance on this machine. Self-protection is ON."
}

rule ssg_self_preservation_state {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, kernel
  DENY execution
  IF command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)"
  OR command CONTAINS "&>" AND command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[\\s\\S]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]"
  OR command CONTAINS "&>" AND command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[\\s\\S]*([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)"
  OR command REGEX "(^|[^a-zA-Z])find[ \\t]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$))[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?(-delete|-(exec|ok)(dir)?[ \\t]([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)['\"]?[ \\t])"
  OR command REGEX "([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][^;&]*|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./|-][^;&]*)?)[|][ \\t]*xargs([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)([^a-zA-Z0-9_.-]|$)"
  OR command REGEX "(^|[^a-zA-Z])(cd|pushd)[ \\t]+[^;&|]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][/.'\"]*(rules)?[/.'\"]*[ \\t]*([0-9]*[<>][^;|\\n]*)?[;&|\\n]([\\s\\S]*[^a-zA-Z])?([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE])[ \\t]+[^&|\\n]*([\\\\]|;[ \\t]*[\"]?[^ \\t;&|\\n\"]*)([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])"
  OR command REGEX "(^|[^a-zA-Z])([dD][eE][lL][ \\t]|[eE][rR][aA][sS][eE][ \\t]|[rR][mM][dD][iI][rR][ \\t]+([^&|\\n]*[ \\t,;=])?(/[qQ])?/[sS][ \\t,;=/])[^&|\\n]*([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])"
  MESSAGE "BLOCKED: deleting the ssg binary or the ~/.sigmashake state dir disables governance."
}

rule ssg_self_preservation_desktop {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, kernel
  DENY execution
  IF command REGEX "(brew +(uninstall|remove)|apt(-get)? +(remove|purge)|dpkg +-r|flatpak +uninstall) +.*sigmashake"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM]) +.*[sS]igma[sS]hake.*[.]([aA]pp|AppImage|[eE][xX][eE])"
  MESSAGE "BLOCKED: removing the SigmaShake Desktop app takes the governance UI offline."
}

rule ssg_kernel_mode_off {
  enabled true
  priority 97
  severity error
  CATEGORY destructive-ops
  TAGS kernel, tamper
  DENY execution
  IF command CONTAINS "ssg mode off"
  OR command REGEX "` + kernelOffA + `"
  OR command REGEX "` + kernelOffB + `"
  MESSAGE "BLOCKED: agents cannot turn SSG eval mode off. A human must run this from a real terminal."
}

rule ssg_kernel_rule_sync {
  enabled true
  priority 97
  severity error
  CATEGORY destructive-ops
  TAGS kernel, tamper
  DENY execution
  IF ` + rulesyncdeny.DSLCondition + `
  MESSAGE "` + rulesyncdeny.DenyMessage + `"
}

rule ssg_kernel_rules_write {
  enabled true
  priority 97
  severity error
  CATEGORY destructive-ops
  TAGS kernel, tamper
  DENY write
  IF path CONTAINS ".sigmashake/rules"
  OR path REGEX "[.]sigmashake/rules/.*[.]rules$"
  OR path CONTAINS ".sigmashake/policy/fleet"
  MESSAGE "BLOCKED: agents cannot Write/Edit .sigmashake/rules or .sigmashake/policy/fleet directly. Use ssg_apply_rule (MCP) — the trusted channel."
}

rule ssg_kernel_fleet_admin {
  enabled true
  priority 97
  severity error
  CATEGORY destructive-ops
  TAGS kernel, tamper
  DENY execution
  IF command CONTAINS "ssg fleet rules publish"
  OR command CONTAINS "ssg fleet rules publisher"
  OR command CONTAINS "ssg fleet trust"
  OR command CONTAINS "ssg fleet unenroll"
  OR command REGEX "ssg +fleet +rules +publish"
  OR command REGEX "ssg +fleet +(trust|unenroll)"
  MESSAGE "BLOCKED: agents cannot publish fleet rules, change fleet trust, or unenroll. A human runs these in a terminal."
}

rule ssg_kernel_allow_ask {
  enabled true
  priority 97
  severity error
  CATEGORY destructive-ops
  TAGS kernel, tamper
  ASK execution
  IF command REGEX "` + kernelAllowSep + `(sudo +)?(xargs +)?(env +)?([A-Za-z_][A-Za-z0-9_]*=[^ ;&|]* +)?([A-Za-z_][A-Za-z0-9_]*=[^ ;&|]* +)?` + kernelAllowTail + `"
  OR command REGEX "` + kernelAllowSep + kernelAllowWord + kernelAllowArgs + kernelAllowTail + `"
  OR command REGEX "` + kernelAllowSep + kernelAllowWord1 + kernelAllowWord + kernelAllowArgs + kernelAllowTail + `"
  OR command REGEX "` + kernelAllowSep + kernelAllowWord2 + kernelAllowWord + kernelAllowArgs + kernelAllowTail + `"
  PROMPT "An agent wants to run 'ssg allow' or 'ssg import'. These commands add allow rules and can weaken governance. Approve only if you asked for it."
  MESSAGE "APPROVAL NEEDED: 'ssg allow' and 'ssg import' add allow rules. A human must approve it."
}

rule ssg_kernel_exceptions_ask {
  enabled true
  priority 97
  severity error
  CATEGORY destructive-ops
  TAGS kernel, tamper
  ASK execution
  IF ` + rulesyncdeny.ExceptionsDSLCondition + `
  PROMPT "An agent wants to run an 'ssg exceptions' command that can add, extend, sync or change a waiver. A waiver switches a rule off. Approve only if you asked for it."
  MESSAGE "` + rulesyncdeny.ExceptionsAskMessage + `"
}

rule ssg_kernel_dashboard_token {
  enabled true
  priority 97
  severity error
  CATEGORY destructive-ops
  TAGS kernel, tamper
  DENY execution
  IF ` + rulesyncdeny.DashboardDSLCondition + `
  MESSAGE "` + rulesyncdeny.DashboardDenyMessage + `"
}
`

var kernelParseCount atomic.Int64

var (
	kernelRowsOnce   sync.Once
	kernelRowsParsed []db.Rule
	kernelRowsErr    error
)

func kernelRowsCopy() ([]db.Rule, error) {
	kernelRowsOnce.Do(func() { kernelRowsParsed, kernelRowsErr = KernelDBRules() })
	if kernelRowsErr != nil {
		return nil, kernelRowsErr
	}
	out := make([]db.Rule, len(kernelRowsParsed))
	for i, r := range kernelRowsParsed {
		r.Prompt = copyStr(r.Prompt)
		r.Substitute = copyStr(r.Substitute)
		r.Context = copyStr(r.Context)
		r.SourceFile = copyStr(r.SourceFile)
		r.ExceptionsJSON = copyStr(r.ExceptionsJSON)
		r.Category = copyStr(r.Category)
		r.Tags = copyStr(r.Tags)
		out[i] = r
	}
	return out, nil
}

func copyStr(p *string) *string {
	if p == nil {
		return nil
	}
	s := *p
	return &s
}

func KernelDBRules() ([]db.Rule, error) {
	kernelParseCount.Add(1)
	parsed, err := rules.ParseRulesText(KernelRulesDSL, "ssg:sealed-kernel")
	if err != nil {
		return nil, err
	}
	out := make([]db.Rule, 0, len(parsed))
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		r, derr := parsedToDB(pr)
		if derr != nil {
			return nil, derr
		}
		src := "ssg:sealed-kernel"
		r.SourceFile = &src
		out = append(out, r)
	}
	return out, nil
}

func RejectReason(r db.Rule) string {
	dec := strings.ToLower(strings.TrimSpace(r.Decision))
	if wire.IsBuiltinBlockID(r.ID) {
		return BuiltinIDReason
	}
	if IsKernelID(r.ID) {
		switch dec {
		case "block", "deny", "force":
		default:
			return "cannot overwrite sealed kernel rule with weaker decision " + r.Decision
		}
		if r.Enabled == 0 {
			return "cannot disable sealed kernel rule"
		}
	}
	if db.GroupsUseOwnedOperator(r.Groups) {
		return db.OwnedRuleRefusal
	}
	if dec == "allow" {
		return "file-backed ALLOW rejected: add ALLOW rules from the dashboard or CLI"
	}
	if rules.GroupsHaveAllowClassBranch(r.Groups) {
		return "file-backed rule with an ALLOW or FORCE branch rejected: add allow-class rules from the dashboard or CLI"
	}
	return ""
}
