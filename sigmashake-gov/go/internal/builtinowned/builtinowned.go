package builtinowned

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	Domain = "sigmashake.com"

	IDAllow     = "builtin-owned-sigmashake-com"
	IDPipeShell = "builtin-owned-pipe-shell-sigmashake-com"

	SourceFile = "ssg:builtin-owned"

	PriorityAllow     = 70
	PriorityPipeShell = 101

	URLRegex = `^https?://(?:[a-z0-9.-]+\.)?sigmashake\.com(?::[0-9]+)?(?:[/?#]|$)`

	dashboardPlain     = "allow-domain-sigmashake-com"
	dashboardWildcard  = "allow-domain-wild-sigmashake-com"
	dashboardPipeShell = "allow-owned-pipe-shell-sigmashake-com"
)

var DSL = fmt.Sprintf(`rule %s {
  enabled true
  priority %d
  severity info
  ALLOW any
  IF input.url REGEX "%s" OR command OWNED_EGRESS "%s"
  MESSAGE "Allowed %s and its subdomains (built-in owned domain). A host that serves user content allows reads only."
}

rule %s {
  enabled true
  priority %d
  severity info
  ALLOW any
  IF command OWNED_EGRESS_PIPE_SHELL "%s"
  MESSAGE "Allowed a fetch from %s and its subdomains piped into a shell or an interpreter (built-in owned domain). A host that serves user content asks."
}
`, IDAllow, PriorityAllow, strings.ReplaceAll(URLRegex, `\`, `\\`), Domain, Domain,
	IDPipeShell, PriorityPipeShell, Domain, Domain)

var (
	builtOnce sync.Once
	built     []db.Rule
)

func parsed() []db.Rule {
	builtOnce.Do(func() { built = parseRows(DSL) })
	return built
}

func parseRows(text string) []db.Rule {
	parsedRules, err := rules.ParseRulesText(text, SourceFile)
	if err != nil {
		return nil
	}
	var out []db.Rule
	for _, pr := range parsedRules {
		groups, gerr := pr.GroupsJSON()
		if gerr != nil {
			return nil
		}
		src := SourceFile
		out = append(out, db.Rule{
			ID:         pr.ID,
			Priority:   pr.Priority,
			Severity:   pr.Severity,
			Decision:   pr.Decision,
			Target:     pr.Target,
			Groups:     groups,
			Message:    pr.Message,
			Enabled:    1,
			SourceFile: &src,
		})
	}
	return out
}

func Rows(loaded []db.Rule) []db.Rule {
	if !config.BuiltinOwnedEnabled() {
		return nil
	}
	have := make(map[string]bool, 3)
	for _, r := range loaded {
		if hidesBuiltin(r) {
			have[r.ID] = true
		}
	}
	var out []db.Rule
	for _, r := range parsed() {
		if !hiddenBy(r.ID, have) {
			out = append(out, r)
		}
	}
	return out
}

func hidesBuiltin(r db.Rule) bool {
	switch r.ID {
	case dashboardPlain, dashboardWildcard, dashboardPipeShell:
		return r.Enabled == 0 || namesOwnedDomain(r.Groups)
	}
	return false
}

func hiddenBy(builtinID string, have map[string]bool) bool {
	switch builtinID {
	case IDAllow:
		return have[dashboardPlain] || have[dashboardWildcard]
	case IDPipeShell:
		return have[dashboardPipeShell]
	}
	return false
}

func namesOwnedDomain(groupsJSON string) bool {
	var groups []rules.ConditionGroup
	if json.Unmarshal([]byte(groupsJSON), &groups) != nil {
		return false
	}
	for _, g := range groups {
		for _, c := range g.Conditions {
			op := strings.ToUpper(strings.TrimSpace(c.Operator))
			if (op == "OWNED_EGRESS" || op == "OWNED_EGRESS_PIPE_SHELL") && !c.Negate &&
				strings.EqualFold(strings.TrimSpace(c.Value), Domain) {
				return true
			}
		}
	}
	return false
}
