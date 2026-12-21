package allowrule

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	WidenedAnchorRegex              = `^(?:curl|wget|git (?:clone|fetch|ls-remote)) `
	WidenedMetaGuardRegex           = CommandMetaGuardRegex + `|\.\.`
	WidenedFlagGuardRegex           = ` -(?![sSLfvInqO]+(?: |$))(?!-(?:silent|show-error|fail|location|compressed|verbose|head|include|quiet|no-verbose|spider)(?: |$))`
	WidenedSubcommandWordGuardRegex = `^(?:curl|wget) (?:.* )?(?:clone|fetch|ls-remote)(?: |$)`
)

func BuildDomainWidenedTokenRegex(p DomainPattern) string {
	sub := ""
	if p.Wildcard {
		sub = reWildcard
	}
	return ` (?!-)(?!https?://` + sub + escapeRegexLiteral(p.Base) + reCmdSuffix + `)(?!(?:clone|fetch|ls-remote)(?: |$))[^ ]`
}

type f7Arm struct {
	anchor, meta, flag, token, extra string
}

func f7ArmFor(p DomainPattern, widened bool) f7Arm {
	if widened {
		return f7Arm{
			anchor: WidenedAnchorRegex,
			meta:   WidenedMetaGuardRegex,
			flag:   WidenedFlagGuardRegex,
			token:  BuildDomainWidenedTokenRegex(p),
			extra:  WidenedSubcommandWordGuardRegex,
		}
	}
	return f7Arm{
		anchor: CommandAnchorRegex,
		meta:   CommandMetaGuardRegex,
		flag:   CommandFlagGuardRegex,
		token:  BuildDomainTokenRegex(p),
	}
}

func (a f7Arm) extraClause() string {
	if a.extra == "" {
		return ""
	}
	return ` AND command NOT REGEX "` + escapeRulesValue(a.extra) + `"`
}

var widenedAnchorRuleText = `command REGEX "` + escapeRulesValue(WidenedAnchorRegex) + `"`

func GroupsWidened(groupsJSON string) bool {
	var groups []rules.ConditionGroup
	if json.Unmarshal([]byte(groupsJSON), &groups) != nil {
		return false
	}
	for _, g := range groups {
		for _, c := range g.Conditions {
			if c.Negate || c.Field != "command" || !strings.EqualFold(c.Operator, "REGEX") {
				continue
			}
			if c.Value == WidenedAnchorRegex {
				return true
			}
		}
	}
	return false
}

func storedBlockWidened(filePath, ruleID string) bool {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return false
	}
	blockRe := regexp.MustCompile(`(?m)^rule[ \t]+` + regexp.QuoteMeta(ruleID) + `[ \t]*\{[\s\S]*?\n\}[ \t]*(\r?\n)?`)
	for _, block := range blockRe.FindAllString(string(raw), -1) {
		if strings.Contains(block, widenedAnchorRuleText) {
			return true
		}
	}
	return false
}
