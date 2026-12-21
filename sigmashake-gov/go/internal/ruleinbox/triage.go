package ruleinbox

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/govguard"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	BucketInstall = "install"
	BucketOlder   = "older"
	BucketCannot  = "cannot"

	KindAdd     = "add"
	KindReplace = "replace"
	KindMixed   = "mixed"

	maxPreviewLabel = 60
)

type Preview struct {
	Label     string   `json:"label"`
	Decisions []string `json:"decisions"`
}

func validBucket(b string) bool {
	return b == BucketInstall || b == BucketOlder || b == BucketCannot
}

func ValidBucket(b string) bool { return validBucket(b) }

func decisionLabel(pr rules.ParsedRule) string {
	if pr.Ambient {
		return "AMBIENT"
	}
	return labelOf(pr.Decision)
}

func labelOf(decision string) string {
	d := strings.ToLower(strings.TrimSpace(decision))
	if d == "block" {
		return "DENY"
	}
	return strings.ToUpper(d)
}

func blockChanged(b Block) bool {
	return b.Change == "add" || ruleLines(b.OldText) != ruleLines(b.NewText)
}

func changedIDs(blocks []Block) []string {
	var ids []string
	for _, b := range blocks {
		if blockChanged(b) {
			ids = append(ids, b.RuleID)
		}
	}
	return ids
}

func kindOf(blocks []Block) string {
	adds, repl := 0, 0
	for _, b := range blocks {
		switch {
		case !blockChanged(b):
		case b.Change == "add":
			adds++
		default:
			repl++
		}
	}
	switch {
	case adds > 0 && repl == 0:
		return KindAdd
	case repl > 0 && adds == 0:
		return KindReplace
	case adds+repl > 0:
		return KindMixed
	}
	return ""
}

func previewOf(summary string, staged *parsedFile) *Preview {
	label := summary
	if label == "" && len(staged.rules) > 0 {
		label = staged.rules[0].ID
		if n := len(staged.rules) - 1; n > 0 {
			label += " +" + strconv.Itoa(n)
		}
	}
	if utf8.RuneCountInString(label) > maxPreviewLabel {
		label = string([]rune(label)[:maxPreviewLabel])
	}
	pv := &Preview{Label: label, Decisions: []string{}}
	seen := map[string]bool{}
	for _, pr := range staged.rules {
		d := decisionLabel(pr)
		if !seen[d] {
			seen[d] = true
			pv.Decisions = append(pv.Decisions, d)
		}
	}
	return pv
}

const noFloor = govguard.NoFloor

var fleetActiveDirs = rulesync.FleetActiveDirs

type shadowFloor = govguard.ShadowFloor

func floorOf(s *scopeIndex) shadowFloor {
	f := govguard.NewShadowFloor()
	f.Known = len(fleetActiveDirs()) == 0
	for _, st := range s.stats {
		pf := s.parsed[st.path]
		if pf == nil || pf.err != nil {
			f.Known = false
			continue
		}
		for _, pr := range pf.rules {
			f.LowerRule(pr)
		}
	}
	return f
}

func shadowWhy(id, dec string, p int, f shadowFloor) string {
	sh, bad := f.Check(dec, p)
	switch {
	case !bad:
		return ""
	case sh.Unknown:
		return "rule " + id + " (" + dec + ") cannot be checked against all the installed rules. It needs a review"
	}
	return "rule " + id + " (" + dec + ", priority " + strconv.Itoa(sh.Priority) +
		") can hide installed rules with priority " + strconv.Itoa(sh.Priority) +
		" or below (the lowest is " + strconv.Itoa(sh.Floor) + "). It needs a review"
}

func ruleShadowWhy(pr rules.ParsedRule, f shadowFloor) string {
	for _, d := range govguard.RuleDecisions(pr) {
		if why := shadowWhy(pr.ID, labelOf(d), pr.Priority, f); why != "" {
			return why
		}
	}
	return ""
}

func bulkWhyOf(staged, tgt *parsedFile, floor shadowFloor) string {
	if why := destructiveWhy(staged); why != "" {
		return why
	}
	for _, pr := range staged.rules {
		if why := ruleBulkWhy(pr, floor); why != "" {
			return why
		}
		if why := replaceWhy(pr, tgt); why != "" {
			return why
		}
	}
	return ""
}

func actionRank(label string) int {
	switch label {
	case "DENY":
		return 3
	case "ASK":
		return 2
	case "LOG":
		return 1
	}
	return 0
}

func actionBounds(pr rules.ParsedRule) (weakest, strongest string) {
	if pr.Ambient {
		return "AMBIENT", "AMBIENT"
	}
	for _, d := range govguard.RuleDecisions(pr) {
		l := labelOf(d)
		if weakest == "" || actionRank(l) < actionRank(weakest) {
			weakest = l
		}
		if strongest == "" || actionRank(l) > actionRank(strongest) {
			strongest = l
		}
	}
	return weakest, strongest
}

func replaceWhy(pr rules.ParsedRule, tgt *parsedFile) string {
	if tgt == nil {
		return ""
	}
	if _, found := tgt.spanFor(pr.ID); !found {
		return ""
	}
	old, ok := installedRule(tgt, pr.ID)
	if !ok {
		return "Rule " + pr.ID + " replaces an installed rule that cannot be compared. Review it on its own row."
	}
	if why := replaceActionWhy(pr, old); why != "" {
		return why
	}
	if why := replaceKeepsWhy(pr, old); why != "" {
		return why
	}
	return replaceMatchWhy(pr, old)
}

func replaceActionWhy(pr, old rules.ParsedRule) string {
	_, oldAct := actionBounds(old)
	newAct, _ := actionBounds(pr)
	switch {
	case actionRank(oldAct) == 0:
		return "Rule " + pr.ID + " replaces an installed rule with action " + oldAct +
			". Only DENY, ASK and LOG rules are replaced in bulk. Review it on its own row."
	case actionRank(newAct) < actionRank(oldAct):
		return "Rule " + pr.ID + " changes the installed rule from " + oldAct + " to " + newAct +
			". Review it on its own row."
	}
	return ""
}

func replaceKeepsWhy(pr, old rules.ParsedRule) string {
	if o, n := govguard.ClampPriority(old.Priority), govguard.ClampPriority(pr.Priority); n < o {
		return "Rule " + pr.ID + " lowers the priority of the installed rule from " + strconv.Itoa(o) +
			" to " + strconv.Itoa(n) + ". Review it on its own row."
	}
	if old.Run != pr.Run || old.Webhook != pr.Webhook || old.Substitute != pr.Substitute {
		return "Rule " + pr.ID + " drops or changes a RUN, WEBHOOK or SUBSTITUTE action of the installed rule." +
			" Review it on its own row."
	}
	return ""
}

type matchOf struct {
	Target   string
	Groups   [][]rules.Condition
	GroupsAt []int
	Branches [][2]string
}

func matchKey(pr rules.ParsedRule) matchOf {
	m := matchOf{Target: pr.Target}
	for _, g := range pr.Groups {
		m.Groups = append(m.Groups, g.Conditions)
		n := 0
		if g.Branch != nil {
			n = g.Branch.N
		}
		m.GroupsAt = append(m.GroupsAt, n)
	}
	for _, b := range pr.Branches {
		m.Branches = append(m.Branches, [2]string{strconv.Itoa(b.N), b.Target})
	}
	return m
}

func replaceMatchWhy(pr, old rules.ParsedRule) string {
	if _, oldAct := actionBounds(old); actionRank(oldAct) < actionRank("ASK") {
		return ""
	}
	if reflect.DeepEqual(matchKey(pr), matchKey(old)) {
		return ""
	}
	return "Rule " + pr.ID + " changes what the installed guard matches. Review it on its own row."
}

func installedRule(tgt *parsedFile, id string) (rules.ParsedRule, bool) {
	for _, r := range tgt.rules {
		if r.ID == id {
			return r, true
		}
	}
	return rules.ParsedRule{}, false
}

func destructiveWhy(staged *parsedFile) string {
	risk, id, _ := assess(staged, nil)
	if !risk.Destructive {
		return ""
	}
	first := whyUnreadable
	if len(risk.Why) > 0 {
		first = risk.Why[0]
	}
	who := "Rule " + id
	if id == "" {
		who = "This file"
	}
	return who + " is destructive. " + first + " Install it from its own row."
}

func ruleBulkWhy(pr rules.ParsedRule, floor shadowFloor) string {
	if rulesync.IsKernelID(pr.ID) {
		return "rule " + pr.ID + " uses a sealed kernel rule id. It needs a review"
	}
	d := decisionLabel(pr)
	switch d {
	case "DENY", "ASK", "LOG":
	default:
		return "rule " + pr.ID + " has decision " + d + ". Only DENY, ASK and LOG install in bulk"
	}
	if !pr.Enabled {
		return "rule " + pr.ID + " is disabled"
	}
	if pr.Run != "" || pr.Webhook != "" || pr.Substitute != "" {
		return "rule " + pr.ID + " has a RUN, WEBHOOK or SUBSTITUTE action. It needs a review"
	}
	return ruleShadowWhy(pr, floor)
}

func groupKey(p Proposal) string {
	if p.Bucket == BucketCannot && p.TargetHint != "" {
		return p.TargetHint
	}
	return p.TargetRel
}

func digestOf(rows []Proposal) string {
	ids := make([]string, len(rows))
	for i, p := range rows {
		ids[i] = p.ID
	}
	sort.Strings(ids)
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(sum[:])
}

func FilterBucket(l Listing, bucket string) ([]Proposal, string) {
	var rows []Proposal
	for _, group := range [][]Proposal{l.Proposals, l.Older} {
		for _, p := range group {
			if p.Bucket == bucket {
				rows = append(rows, p)
			}
		}
	}
	digest := digestOf(rows)

	type group struct {
		key    string
		newest int64
		rows   []Proposal
	}
	var groups []*group
	byKey := map[string]*group{}
	for _, p := range rows {
		k := groupKey(p)
		g := byKey[k]
		if g == nil {
			g = &group{key: k, newest: p.CreatedAt}
			byKey[k] = g
			groups = append(groups, g)
		}
		if p.CreatedAt > g.newest {
			g.newest = p.CreatedAt
		}
		g.rows = append(g.rows, p)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].newest != groups[j].newest {
			return groups[i].newest > groups[j].newest
		}
		return groups[i].key < groups[j].key
	})
	out := make([]Proposal, 0, len(rows))
	for _, g := range groups {
		out = append(out, g.rows...)
	}
	return out, digest
}
