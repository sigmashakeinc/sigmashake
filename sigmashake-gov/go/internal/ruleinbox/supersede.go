package ruleinbox

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	OlderInstalled  = "installed"
	OlderSuperseded = "superseded"
)

type Dropped struct {
	RuleID string `json:"ruleId"`
	By     string `json:"by"`
}

type Revert struct {
	RuleID string `json:"ruleId"`
	By     string `json:"by"`
}

type triageState struct {
	installed map[string]installedRec
	restored  map[string]int64
	root      string
}

var datePrefixRE = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(?:[-_.]|$)`)

func datePrefixMs(name string) int64 {
	m := datePrefixRE.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	t, err := time.Parse("2006-01-02", m[1])
	if err != nil || t.UnixMilli() <= 0 {
		return 0
	}
	return t.UnixMilli()
}

func sidecarProposedAt(source string) int64 {
	data, _, _ := readCapped(sidecarPath(source))
	now := time.Now().UnixMilli()
	var first int64
	for _, line := range bytes.Split(data, []byte("\n")) {
		var raw sidecarLine
		if json.Unmarshal(line, &raw) != nil {
			continue
		}
		ts, ok := parseTS(raw.Ts)
		if !ok || ts <= 0 || ts > now {
			continue
		}
		if first == 0 || ts < first {
			first = ts
		}
	}
	return first
}

func setProposedAt(all []Proposal, threads []fileStat) {
	has := make(map[string]bool, len(threads))
	for _, t := range threads {
		has[t.path] = true
	}
	for i := range all {
		p := &all[i]
		p.ProposedAt = p.CreatedAt
		if ms := datePrefixMs(filepath.Base(p.Source)); ms > 0 {
			p.ProposedAt = ms
		}
		if has[sidecarPath(p.Source)] {
			if ms := sidecarProposedAt(p.Source); ms > 0 {
				p.ProposedAt = ms
			}
		}
	}
}

type member struct {
	id      string
	idx     int
	order   int64
	pos     int
	ids     map[string]bool
	settled bool
}

func (m *member) newerThan(o *member) bool {
	return m.order > o.order || m.order == o.order && m.pos < o.pos
}

func triage(all []Proposal) { triageWith(all, triageState{}) }

func triageWith(all []Proposal, ts triageState) {
	for i := range all {
		p := &all[i]
		p.SupersededBy, p.OlderKind, p.Dropped, p.WouldRevert = "", "", nil, nil
		p.dropped, p.recorded, p.installID, p.installAt = nil, false, "", 0
	}
	markRecorded(all, ts)
	for _, ms := range memberGroups(all, ts) {
		supersedeGroup(all, ms, ts)
	}
	for i := range all {
		assignBucket(&all[i])
	}
}

func markRecorded(all []Proposal, ts triageState) {
	for i := range all {
		p := &all[i]
		if p.Status != StatusPending && p.Status != StatusApplied && p.Status != StatusNeedsTarget {
			continue
		}
		if _, restored := ts.restored[p.ID]; restored {
			continue
		}
		rec, ok := ts.installed[p.ID]
		if !ok || p.Status == StatusNeedsTarget && rec.Target == "" {
			continue
		}
		if p.Status == StatusNeedsTarget {
			p.Target, p.TargetRel = rec.Target, relTo(ts.root, rec.Target)
			p.Error, p.TargetHint, p.TargetCandidates, p.PlanSHA = "", "", nil, ""
		}
		p.Status, p.recorded, p.installID, p.installAt = StatusApplied, true, rec.InstallID, rec.At
	}
}

func ruleIDsOf(blocks []Block) map[string]bool {
	ids := make(map[string]bool, len(blocks))
	for _, b := range blocks {
		ids[b.RuleID] = true
	}
	return ids
}

func memberGroups(all []Proposal, ts triageState) map[string][]*member {
	groups := map[string][]*member{}
	byID := map[string]*member{}
	present, sources := rowMembers(all, groups, byID)
	recIDs := sortedRecordIDs(ts.installed)
	for k, id := range recIDs {
		rec := ts.installed[id]
		ids, ok := recordMemberIDs(all, ts, id, present, sources)
		if !ok {
			continue
		}
		m := &member{id: id, idx: -1, order: rec.Order, pos: len(all) + k, ids: ids, settled: true}
		groups[rec.Target] = append(groups[rec.Target], m)
		byID[id] = m
	}
	raiseCovering(recIDs, ts.installed, byID)
	return groups
}

func rowMembers(all []Proposal, groups map[string][]*member, byID map[string]*member) (map[string]bool, map[string]int) {
	present := make(map[string]bool, len(all))
	sources := make(map[string]int, len(all))
	for i := range all {
		p := &all[i]
		sources[p.Source] = i
		if !isMemberRow(p) {
			continue
		}
		m := &member{id: p.ID, idx: i, order: p.ProposedAt, pos: i, ids: ruleIDsOf(p.Blocks), settled: p.Status == StatusApplied}
		groups[p.Target] = append(groups[p.Target], m)
		byID[p.ID] = m
		present[p.ID] = true
	}
	return present, sources
}

func isMemberRow(p *Proposal) bool {
	return (p.Status == StatusPending || p.Status == StatusApplied) && p.Target != "" && len(p.Blocks) > 0
}

func recordMemberIDs(all []Proposal, ts triageState, id string, present map[string]bool, sources map[string]int) (map[string]bool, bool) {
	rec := ts.installed[id]
	_, restored := ts.restored[id]
	if present[id] || restored || rec.Target == "" || len(rec.RuleIDs) == 0 {
		return nil, false
	}
	ids := setOf(rec.RuleIDs)
	if oi, ok := sources[rec.Source]; ok && all[oi].ID != id {
		for r := range ruleIDsOf(all[oi].Blocks) {
			delete(ids, r)
		}
		if len(ids) == 0 {
			return nil, false
		}
	}
	return ids, true
}

func setOf(list []string) map[string]bool {
	set := make(map[string]bool, len(list))
	for _, s := range list {
		set[s] = true
	}
	return set
}

func raiseCovering(recIDs []string, installed map[string]installedRec, byID map[string]*member) {
	for _, id := range recIDs {
		m := byID[id]
		if m == nil {
			continue
		}
		for _, c := range installed[id].Covers {
			if cm := byID[c]; cm != nil && m.order <= cm.order {
				m.order = cm.order + 1
			}
		}
	}
}

func sortedRecordIDs(recs map[string]installedRec) []string {
	ids := make([]string, 0, len(recs))
	for id := range recs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := recs[ids[i]], recs[ids[j]]
		if a.At != b.At {
			return a.At < b.At
		}
		return ids[i] < ids[j]
	})
	return ids
}

func supersedeGroup(all []Proposal, ms []*member, ts triageState) {
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].newerThan(ms[j]) })
	byID := map[string][]*member{}
	for _, m := range ms {
		for id := range m.ids {
			byID[id] = append(byID[id], m)
		}
	}
	for _, m := range ms {
		if m.idx < 0 {
			continue
		}
		p := &all[m.idx]
		if p.Status != StatusPending || p.recorded {
			continue
		}
		if _, restored := ts.restored[p.ID]; restored {
			flagReverts(p, m, ms)
			continue
		}
		dropLost(p, m, byID)
	}
}

func dropLost(p *Proposal, m *member, byID map[string][]*member) {
	var dropped []Dropped
	var kept []Block
	skip := map[string]bool{}
	var settled, pending *member
	allSettled := true
	for _, b := range p.Blocks {
		w := byID[b.RuleID][0]
		if w == m {
			kept = append(kept, b)
			continue
		}
		skip[b.RuleID] = true
		dropped = append(dropped, Dropped{RuleID: b.RuleID, By: w.id})
		if s := newerSettled(byID[b.RuleID], m); s != nil {
			settled = newest(settled, s)
		} else {
			allSettled = false
			pending = newest(pending, w)
		}
	}
	if len(dropped) == 0 {
		return
	}
	p.Dropped = dropped
	if len(changedIDs(kept)) == 0 {
		if allSettled {
			p.Status, p.SupersededBy = StatusApplied, settled.id
		} else {
			p.Status, p.SupersededBy = StatusSuperseded, pending.id
		}
		return
	}
	p.dropped, p.Blocks = skip, kept
	p.Kind = kindOf(kept)
	p.PlanSHA = planSha(p.SHA, p.Target, kept)
}

func newerSettled(list []*member, m *member) *member {
	for _, o := range list {
		if o == m {
			return nil
		}
		if o.settled {
			return o
		}
	}
	return nil
}

func newest(cur, m *member) *member {
	if cur == nil || m.newerThan(cur) {
		return m
	}
	return cur
}

func flagReverts(p *Proposal, m *member, ms []*member) {
	var rv []Revert
	for _, b := range p.Blocks {
		if by, ok := revertedBy(b, m, ms); ok {
			rv = append(rv, Revert{RuleID: b.RuleID, By: by})
		}
	}
	if len(rv) == 0 {
		return
	}
	p.WouldRevert = rv
	p.BulkSafe, p.ReviewRequired = false, true
	if p.BulkWhy == "" {
		p.BulkWhy = revertWhy(rv)
	}
}

func revertedBy(b Block, m *member, ms []*member) (string, bool) {
	if b.Change != "replace" || !blockChanged(b) {
		return "", false
	}
	for _, s := range ms {
		if s != m && s.settled && s.ids[b.RuleID] && s.newerThan(m) {
			return s.id, true
		}
	}
	return "", false
}

func revertWhy(rv []Revert) string {
	ids := make([]string, len(rv))
	for i, r := range rv {
		ids[i] = r.RuleID
	}
	return "Installing this proposal would put an older text over the rules " + strings.Join(ids, ", ") +
		", which the newer proposal " + rv[0].By + " holds."
}

func assignBucket(p *Proposal) {
	switch p.Status {
	case StatusPending:
		p.Bucket = BucketInstall
	case StatusSuperseded:
		p.Bucket, p.OlderKind = BucketOlder, OlderSuperseded
		p.Kind, p.BulkSafe, p.ReviewRequired = "", false, true
		if p.BulkWhy == "" {
			p.BulkWhy = "A newer proposal replaces this one"
		}
	case StatusInvalid, StatusNeedsTarget:
		p.Bucket = BucketCannot
	case StatusApplied:
		p.Bucket, p.OlderKind = "", OlderInstalled
		if p.SupersededBy != "" {
			p.OlderKind = OlderSuperseded
		}
		p.Kind, p.BulkSafe, p.ReviewRequired = "", false, false
	default:
		p.Bucket = ""
		p.Kind, p.BulkSafe, p.ReviewRequired = "", false, false
	}
}

func cachedProposal(id string) *Proposal {
	for i := range cache.all {
		if cache.all[i].ID == id {
			return &cache.all[i]
		}
	}
	return nil
}

const supersededFmt = "a newer proposal %s for the same target is installed already"

func staleSuperseded(by string) *Error {
	return errf(CodeStale, supersededFmt, by)
}

func supersededRefusal(p *Proposal) *Error {
	if p != nil && p.Status == StatusApplied && p.SupersededBy != "" {
		return staleSuperseded(p.SupersededBy)
	}
	return nil
}

func recordedRefusal(p *Proposal) *Error {
	if p != nil && p.recorded {
		return errf(CodeApplied, "proposal %s is installed already. Restore it to install it", p.ID)
	}
	return nil
}

func dismissRefusal(p *Proposal) *Error {
	if p == nil || p.Status != StatusApplied {
		return nil
	}
	if p.SupersededBy != "" {
		return staleSuperseded(p.SupersededBy)
	}
	return errf(CodeApplied, "every block is installed already, there is nothing to hide")
}

func replacedRefusal(p *Proposal) *Error {
	if p != nil && p.Status == StatusSuperseded {
		return errf(CodeStale, "a newer proposal %s replaces this one. Restore it to install it", p.SupersededBy)
	}
	return nil
}

func revertError(p *Proposal) *Error {
	if p == nil || len(p.WouldRevert) == 0 {
		return nil
	}
	e := errf(CodeWouldRevert, "%s", revertWhy(p.WouldRevert))
	e.NewerID = p.WouldRevert[0].By
	for _, r := range p.WouldRevert {
		e.RuleIDs = append(e.RuleIDs, r.RuleID)
	}
	return e
}

func batchRefusal(p *Proposal) *Error {
	if e := supersededRefusal(p); e != nil {
		return e
	}
	if e := recordedRefusal(p); e != nil {
		return e
	}
	if e := replacedRefusal(p); e != nil {
		return e
	}
	return revertError(p)
}

func fullRuleIDs(p *Proposal) []string {
	n := len(p.Blocks) + len(p.Dropped)
	if n == 0 {
		return nil
	}
	ids := make([]string, 0, n)
	for _, b := range p.Blocks {
		ids = append(ids, b.RuleID)
	}
	for _, d := range p.Dropped {
		ids = append(ids, d.RuleID)
	}
	return ids
}

func coversOf(id string) []string { return coversIn(cache.all, id) }

func coversIn(all []Proposal, id string) []string {
	var out []string
	for i := range all {
		for _, d := range all[i].Dropped {
			if d.By == id {
				out = append(out, all[i].ID)
				break
			}
		}
	}
	return out
}
