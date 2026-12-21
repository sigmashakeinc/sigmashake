package ruleinbox

import (
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const EvidenceWindowDays = 7

type Evidence struct {
	WouldFire  *int `json:"wouldFire"`
	WindowDays int  `json:"windowDays"`
	Low        bool `json:"low"`
}

func NewEvidence(wouldFire *int) Evidence {
	return Evidence{WouldFire: wouldFire, WindowDays: EvidenceWindowDays, Low: wouldFire != nil && *wouldFire == 0}
}

func ProposedRules(p Proposal) (rows []db.Rule, knowledgeOnly bool) {
	if p.Status != StatusPending {
		return nil, false
	}
	changed := changedBlocks(p.Blocks)
	if len(changed) == 0 {
		return nil, false
	}
	ambient := 0
	for _, b := range changed {
		prs, err := rules.ParseRulesText(b.NewText, "rules-inbox")
		if err != nil || len(prs) != 1 {
			return nil, false
		}
		if prs[0].Ambient {
			ambient++
			continue
		}
		row, err := rulesync.RuleFromBlock(b.NewText, "")
		if err != nil || row.Enabled == 0 {
			return nil, false
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, ambient > 0
	}
	return rows, false
}

func KnowledgeOnly(p Proposal) bool {
	_, k := ProposedRules(p)
	return k
}
