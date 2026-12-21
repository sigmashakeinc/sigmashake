package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	dslrules "github.com/sigmashakeinc/ssg-go/internal/rules"
)

const (
	lintCodePathRealPermissive = "LINT_PATH_REAL_PERMISSIVE"
	lintCodePathRealNoWrite    = "LINT_PATH_REAL_NO_WRITE"
	lintCodePathRealNoNegated  = "LINT_PATH_REAL_NO_NEGATED_PATH"
	lintCodeUnknownTag         = "LINT_UNKNOWN_SCOPE_TAG"
	lintCodeScopeCodeIgnored   = "LINT_SCOPE_CODE_IGNORED"
)

const (
	tagPathReal  = "path:real"
	tagScopeCode = "scope:code"
)

func scopeTagKind(tag string) string {
	switch {
	case strings.HasPrefix(tag, "path:"):
		return "path"
	case strings.HasPrefix(tag, "scope:"):
		return "scope"
	}
	return ""
}

func ruleDecisionsTargets(r dslrules.ParsedRule) (decisions, targets []string) {
	if r.Branches == nil {
		return []string{r.Decision}, []string{r.Target}
	}
	for _, b := range r.Branches {
		decisions = append(decisions, b.Decision)
		targets = append(targets, b.Target)
	}
	return decisions, targets
}

func permissiveDecision(d string) bool {
	return d != "block" && d != "force" && d != "ask"
}

func coversWrite(target string) bool {
	return target == "write" || target == "edit" || target == "any"
}

func hasNegatedPath(groups []dslrules.ConditionGroup) bool {
	for _, g := range groups {
		for _, c := range g.Conditions {
			if c.Negate && c.Field == "path" {
				return true
			}
		}
	}
	return false
}

func scopeTagFindings(r dslrules.ParsedRule) (errs, warns []scopeFinding) {
	for _, tag := range r.Tags {
		switch {
		case tag == tagPathReal:
			e, w := pathRealFindings(r)
			errs, warns = append(errs, e...), append(warns, w...)
		case tag == tagScopeCode:
			warns = append(warns, scopeFinding{lintCodeScopeCodeIgnored,
				fmt.Sprintf("rule %q: tag %q is not supported and is ignored", r.ID, tag)})
		case scopeTagKind(tag) != "":
			warns = append(warns, scopeFinding{lintCodeUnknownTag,
				fmt.Sprintf("rule %q: unknown tag %q is ignored", r.ID, tag)})
		}
	}
	return errs, warns
}

type scopeFinding struct{ code, msg string }

func pathRealFindings(r dslrules.ParsedRule) (errs, warns []scopeFinding) {
	decisions, targets := ruleDecisionsTargets(r)
	for _, d := range decisions {
		if permissiveDecision(d) {
			errs = append(errs, scopeFinding{lintCodePathRealPermissive,
				fmt.Sprintf("rule %q: tag path:real on a rule with an ALLOW, LOG or SHADOW decision is not allowed", r.ID)})
			break
		}
	}
	write := false
	for _, t := range targets {
		write = write || coversWrite(t)
	}
	if !write {
		errs = append(errs, scopeFinding{lintCodePathRealNoWrite,
			fmt.Sprintf("rule %q: tag path:real needs a write, edit or any target (Write, Edit, MultiEdit)", r.ID)})
	}
	if !hasNegatedPath(r.Groups) {
		warns = append(warns, scopeFinding{lintCodePathRealNoNegated,
			fmt.Sprintf("rule %q: tag path:real has no effect on a rule with no negated path condition", r.ID)})
	}
	return errs, warns
}

func (l *lintRun) scopeTagChecks(rules []dslrules.ParsedRule) {
	for _, r := range rules {
		if r.Ambient {
			continue
		}
		errs, warns := scopeTagFindings(r)
		for _, f := range errs {
			msg := l.path + ": " + f.msg
			l.fail(msg, lintDiag(l.path, r.StartLine, r.ID, f.code, "error", f.msg, "remove the tag or fix the rule"))
		}
		for _, f := range warns {
			msg := l.path + ": " + f.msg
			l.warn(msg, lintDiag(l.path, r.StartLine, r.ID, f.code, "warning", f.msg, "remove the tag or fix the rule"))
		}
	}
}

var writeToolInputKeys = []string{"file_path", "path", "notebook_path"}

func realPathNote(tool string, input json.RawMessage) string {
	switch strings.ToLower(tool) {
	case "write", "edit", "multiedit":
	default:
		return ""
	}
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range writeToolInputKeys {
		raw, ok := m[k].(string)
		if !ok || raw == "" {
			continue
		}
		if resolved := resolveRealPath(raw); resolved != "" && resolved != raw {
			return fmt.Sprintf("real path: %s (raw path: %s)", resolved, raw)
		}
		return ""
	}
	return ""
}

func resolveRealPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	tail := ""
	cur := abs
	for {
		if res, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(res, tail)
		} else if !os.IsNotExist(err) {
			return ""
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}
