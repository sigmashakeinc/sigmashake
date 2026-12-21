package ruleinbox

import (
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

func planStaged(cfg Config, scope *scopeIndex, staged []fileStat) ([]Proposal, []string) {
	last := map[string]memoEntry{}
	if key := memoKeyOf(cfg); key == planMemoKey {
		last = planMemo
	} else {
		planMemoKey = key
	}
	next := make(map[string]memoEntry, len(staged))
	all := make([]Proposal, 0, len(staged))
	var hidden []string
	for _, f := range staged {
		e := memoPlan(cfg, scope, f, last)
		next[f.path] = e
		if e.hidden {
			hidden = append(hidden, e.prop.ID)
			continue
		}
		all = append(all, e.prop)
	}
	planMemo = next
	return all, hidden
}

func askItem(path string, pl planned) bool {
	pf := pl.staged
	if pf == nil || pf.err != nil {
		return (pf == nil || len(pf.rules) == 0) && askNamed(path)
	}
	if changed := changedBlocks(pl.prop.Blocks); len(changed) > 0 {
		return allBlocksAsk(changed, pf)
	}
	return len(pf.rules) > 0 && allRulesAsk(pf.rules)
}

func askNamed(path string) bool {
	toks := strings.FieldsFunc(filepath.Base(path), func(r rune) bool {
		return r == '.' || r == '-' || r == '_'
	})
	for _, t := range toks {
		if strings.EqualFold(t, "ask") {
			return true
		}
	}
	return false
}

func changedBlocks(blocks []Block) []Block {
	var out []Block
	for _, b := range blocks {
		if blockChanged(b) {
			out = append(out, b)
		}
	}
	return out
}

func ruleLines(text string) string {
	var keep []string
	for _, ln := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(ln); t != "" && !strings.HasPrefix(t, "#") {
			keep = append(keep, t)
		}
	}
	return strings.Join(keep, "\n")
}

func allBlocksAsk(blocks []Block, pf *parsedFile) bool {
	byID := make(map[string]rules.ParsedRule, len(pf.rules))
	for _, pr := range pf.rules {
		byID[pr.ID] = pr
	}
	for _, b := range blocks {
		pr, ok := byID[b.RuleID]
		if !ok || strings.TrimSpace(b.NewText) == "" {
			pr, ok = oldRule(b.OldText)
		}
		if !ok || !ruleIsAsk(pr) {
			return false
		}
	}
	return true
}

func oldRule(text string) (rules.ParsedRule, bool) {
	prs, err := rules.ParseRulesText(text, "block")
	if err != nil || len(prs) == 0 {
		return rules.ParsedRule{}, false
	}
	return prs[0], true
}

func ruleIsAsk(pr rules.ParsedRule) bool {
	if pr.Ambient || pr.Decision != "ask" {
		return false
	}
	for _, b := range pr.Branches {
		if b.Decision != "ask" {
			return false
		}
	}
	return true
}

func allRulesAsk(prs []rules.ParsedRule) bool {
	for _, pr := range prs {
		if !ruleIsAsk(pr) {
			return false
		}
	}
	return true
}
