package rules

import "fmt"

func (r *v2Rule) finish(endLine int) error {
	if err := r.flush(endLine); err != nil {
		return err
	}
	if len(r.branches) > 1 && !r.ended {
		return r.err(endLine, CodeMissingEnd, "a rule with ELSE IF or ELSE needs END before }",
			"write END on its own line after the last branch")
	}
	if r.rule.Ambient {
		return r.finishAmbient(endLine)
	}
	multi := len(r.branches) > 1
	for _, b := range r.branches {
		if err := r.checkBranch(b, endLine, multi); err != nil {
			return err
		}
	}
	r.assemble()
	return r.chargeData(endLine)
}

func (r *v2Rule) chargeData(endLine int) error {
	seen := map[string]bool{}
	n := 0
	for _, g := range r.rule.Groups {
		for _, c := range g.Conditions {
			if c.Data != nil && !seen[c.Data.Name] {
				seen[c.Data.Name] = true
				n += dataBytes(c.Data)
			}
		}
	}
	if r.f.ruleBytes += n; r.f.ruleBytes > MaxRuleDataBytes {
		return r.err(endLine, CodeTooComplex,
			fmt.Sprintf("the rules of this file use more than %d bytes of data in total", MaxRuleDataBytes),
			"each rule holds a copy of the data that it uses: use fewer rules with a big data block, or a smaller block")
	}
	return nil
}

func (r *v2Rule) finishAmbient(endLine int) error {
	b := r.branches[0]
	if len(r.branches) > 1 || len(b.groups) > 0 {
		return r.err(endLine, CodeAmbientHasCondition,
			fmt.Sprintf("Ambient rule %q cannot have IF/OR conditions — ambient rules carry knowledge, they never gate a tool call", r.rule.ID),
			"remove the conditions, or remove AMBIENT")
	}
	if b.ref.Message == "" {
		return r.err(endLine, CodeMissingMessage, fmt.Sprintf("Rule %q is missing MESSAGE", r.rule.ID),
			"add a line: MESSAGE \"text\"")
	}
	if r.rule.Context == "" {
		return r.err(endLine, CodeSyntax,
			fmt.Sprintf("Ambient rule %q must have a CONTEXT — that is the knowledge surfaced to the agent at session start", r.rule.ID),
			"add a line: CONTEXT \"text\"")
	}
	r.rule.Message = b.ref.Message
	if b.haveDec {
		r.rule.Decision, r.rule.Target = b.ref.Decision, b.ref.Target
	}
	return nil
}

func (r *v2Rule) checkBranch(b *v2Branch, endLine int, multi bool) error {
	line := b.ref.Line
	if line == 0 {
		line = endLine
	}
	what := fmt.Sprintf("Rule %q", r.rule.ID)
	if multi {
		what = fmt.Sprintf("Rule %q branch %d", r.rule.ID, b.ref.N)
	}
	switch {
	case len(b.groups) == 0 && !b.isElse:
		return r.err(line, CodeBranchNoCondition, what+" has no conditions (IF/OR)",
			"start the branch with IF <condition>")
	case !b.haveDec && multi:
		return r.err(line, CodeBranchNoDecision, what+" has no decision line",
			"add a line such as: DENY execution")
	case b.ref.Message == "":
		return r.err(line, CodeMissingMessage, what+" is missing MESSAGE", "add a line: MESSAGE \"text\"")
	}
	if !b.haveDec {
		b.ref.Decision, b.ref.Target = "log", "any"
	}
	return r.checkBranchText(b, line, what)
}

func (r *v2Rule) checkBranchText(b *v2Branch, line int, what string) error {
	switch {
	case b.ref.Decision == "ask" && b.ref.Prompt == "":
		return r.err(line, CodeMissingPrompt, what+" with ASK decision must have PROMPT", "add a line: PROMPT \"question\"")
	case b.ref.Decision == "force" && b.ref.Substitute == "":
		return r.err(line, CodeMissingSubstitute, what+" with FORCE decision must have SUBSTITUTE",
			"add a line: SUBSTITUTE \"command\"")
	}
	return nil
}

func (r *v2Rule) assemble() {
	refs := make([]BranchRef, len(r.branches))
	for k, b := range r.branches {
		refs[k] = b.ref
	}
	r.rule.Branches = refs
	for k, b := range r.branches {
		groups := b.groups
		if len(groups) == 0 {
			groups = []ConditionGroup{{Conditions: []Condition{}}}
		}
		for _, g := range groups {
			g.Branch = &r.rule.Branches[k]
			r.rule.Groups = append(r.rule.Groups, g)
		}
	}
	r.rule.Decision, r.rule.Target, r.rule.Message, r.rule.Prompt, r.rule.Substitute = summarizeBranches(refs)
}
