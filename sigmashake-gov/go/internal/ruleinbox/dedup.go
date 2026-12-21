package ruleinbox

import (
	"sort"
	"strings"
	"time"
)

type dupRef struct {
	ID        string
	Source    string
	SHA       string
	CreatedAt int64
	header    []string
}

func dupKeyOf(path string, pf *parsedFile) string {
	if pf == nil || pf.err != nil || len(pf.spans) == 0 {
		return ""
	}
	name, err := targetNameFor(path, pf)
	if err != nil {
		return ""
	}
	parts := make([]string, 0, len(pf.spans))
	for _, s := range pf.spans {
		parts = append(parts, s.id+"\n"+ruleLines(pf.blockText(s)))
	}
	sort.Strings(parts)
	return shaHex([]byte(nameKey(name) + "\x00" + strings.Join(parts, "\x00")))
}

func duplicateGroups(all []Proposal) [][]int {
	byKey := map[string][]int{}
	for i := range all {
		if all[i].Status == StatusPending && all[i].dupKey != "" {
			byKey[all[i].dupKey] = append(byKey[all[i].dupKey], i)
		}
	}
	var groups [][]int
	for _, idx := range byKey {
		if len(idx) < 2 {
			continue
		}
		sort.Slice(idx, func(a, b int) bool {
			pa, pb := all[idx[a]], all[idx[b]]
			if pa.CreatedAt != pb.CreatedAt {
				return pa.CreatedAt < pb.CreatedAt
			}
			return pa.Source < pb.Source
		})
		groups = append(groups, idx)
	}
	return groups
}

func mergeDuplicates(all []Proposal) ([]Proposal, []string) {
	drop := map[int]bool{}
	var folded []string
	for _, idx := range duplicateGroups(all) {
		keep := &all[idx[0]]
		for _, j := range idx[1:] {
			d := all[j]
			keep.dups = append(keep.dups, dupRef{
				ID: d.ID, Source: d.Source, SHA: d.SHA, CreatedAt: d.CreatedAt, header: d.header,
			})
			drop[j] = true
			//goperf:ignore GP003 the folded ids are one per duplicate, and the count is not known before the loop
			folded = append(folded, d.ID)
		}
	}
	if len(drop) == 0 {
		return all, nil
	}
	out := make([]Proposal, 0, len(all)-len(drop))
	for i := range all {
		if !drop[i] {
			out = append(out, all[i])
		}
	}
	return out, folded
}

func (p *Proposal) dupIDs() []string {
	if len(p.dups) == 0 {
		return nil
	}
	ids := make([]string, len(p.dups))
	for i, d := range p.dups {
		ids[i] = d.ID
	}
	return ids
}

func withDuplicates(ids []string, byID map[string]*Proposal) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id)
		if p := byID[id]; p != nil {
			out = append(out, p.dupIDs()...)
		}
	}
	return out
}

func hideDuplicates(st *stateDoc, ids []string, at time.Time) {
	for _, id := range ids {
		st.Dismissed[id] = at.UnixMilli()
	}
}

func showHidden(st *stateDoc, install *historyEntry) {
	for _, id := range install.HiddenIDs {
		if at, ok := st.Dismissed[id]; ok && at == install.At {
			delete(st.Dismissed, id)
		}
	}
}

func hideEntry(st *stateDoc, id string, at time.Time) {
	st.Dismissed[id] = at.UnixMilli()
	if p := entryByID(id); p != nil {
		hideDuplicates(st, p.dupIDs(), at)
	}
}

func entryByID(id string) *Proposal {
	for i := range cache.all {
		if cache.all[i].ID == id {
			return &cache.all[i]
		}
	}
	return nil
}
