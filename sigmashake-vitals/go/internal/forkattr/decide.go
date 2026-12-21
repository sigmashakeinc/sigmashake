package forkattr

import (
	"fmt"
	"sort"
	"strings"
)

const DefaultMinShare = 0.60

const DefaultMinEvents = 20

type Decision struct {
	Act    bool
	Cgroup string
	Count  int
	Total  int
	Share  float64
	PIDs   []int
	Comm   string
	Reason string
}

func Decide(s Sample, minShare float64, minEvents int) Decision {
	if s.Total < minEvents {
		return Decision{
			Act:   false,
			Total: s.Total,
			Reason: fmt.Sprintf(
				"insufficient evidence: only %d attributed process creation(s) in window (need >= %d)",
				s.Total, minEvents,
			),
		}
	}

	ranked := rankCgroups(s)
	if len(ranked) == 0 {
		return Decision{
			Act:    false,
			Total:  s.Total,
			Reason: "no cgroup had any attributed process creations in this window",
		}
	}

	top := ranked[0]

	if top.share < minShare {
		return Decision{
			Act:    false,
			Cgroup: top.stats.Path,
			Count:  top.stats.Count,
			Total:  s.Total,
			Share:  top.share,
			Comm:   top.stats.Comm,
			Reason: fmt.Sprintf(
				"ambiguous: broad-spectrum forking, top contender %s has only %.1f%% share (need >= %.1f%%); leaders: %s",
				pathLabel(top.stats.Path), top.share*100, minShare*100, leaderSummary(ranked),
			),
		}
	}

	if protected, why := isCgroupProtected(top.stats); protected {
		return Decision{
			Act:    false,
			Cgroup: top.stats.Path,
			Count:  top.stats.Count,
			Total:  s.Total,
			Share:  top.share,
			Comm:   top.stats.Comm,
			Reason: fmt.Sprintf(
				"top contender %s dominates at %.1f%% share but is protected: %s — not falling through to the next candidate",
				pathLabel(top.stats.Path), top.share*100, why,
			),
		}
	}

	if len(top.stats.PIDs) == 0 {
		return Decision{
			Act:    false,
			Cgroup: top.stats.Path,
			Count:  top.stats.Count,
			Total:  s.Total,
			Share:  top.share,
			Comm:   top.stats.Comm,
			Reason: fmt.Sprintf(
				"top contender %s dominates at %.1f%% share and is unprotected, but resolved zero candidate PIDs",
				pathLabel(top.stats.Path), top.share*100,
			),
		}
	}

	return Decision{
		Act:    true,
		Cgroup: top.stats.Path,
		Count:  top.stats.Count,
		Total:  s.Total,
		Share:  top.share,
		PIDs:   top.stats.PIDs,
		Comm:   top.stats.Comm,
		Reason: fmt.Sprintf(
			"runaway cgroup %s: %d/%d (%.1f%%) of attributed process creations in window, unprotected, %d candidate pid(s)",
			pathLabel(top.stats.Path), top.stats.Count, s.Total, top.share*100, len(top.stats.PIDs),
		),
	}
}

type rankedCgroup struct {
	stats *CgroupStats
	share float64
}

func rankCgroups(s Sample) []rankedCgroup {
	var out []rankedCgroup
	for _, cs := range s.Cgroups {
		if cs.Count == 0 {
			continue
		}
		share := 0.0
		if s.Total > 0 {
			share = float64(cs.Count) / float64(s.Total)
		}
		out = append(out, rankedCgroup{stats: cs, share: share})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].stats.Count != out[j].stats.Count {
			return out[i].stats.Count > out[j].stats.Count
		}
		return out[i].stats.Path < out[j].stats.Path
	})
	return out
}

func isCgroupProtected(cs *CgroupStats) (bool, string) {
	if len(cs.PIDs) == 0 {
		return IsProtected(cs.Path, cs.Comm, 0)
	}
	for _, pid := range cs.PIDs {
		if protected, reason := IsProtected(cs.Path, cs.Comm, pid); protected {
			return true, reason
		}
	}
	return false, ""
}

func leaderSummary(ranked []rankedCgroup) string {
	n := len(ranked)
	if n > 3 {
		n = 3
	}
	parts := make([]string, 0, n)
	for i := 0; i < n; i++ {
		parts = append(parts, fmt.Sprintf("%s=%.1f%%", pathLabel(ranked[i].stats.Path), ranked[i].share*100))
	}
	return strings.Join(parts, ", ")
}

func pathLabel(path string) string {
	if path == "" {
		return "<unknown/unparseable>"
	}
	return path
}
