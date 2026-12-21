package configguard

import (
	"context"
	"sort"
)

type VersionEntry struct {
	Hash       string `json:"hash"`
	ShortHash  string `json:"shortHash"`
	At         int64  `json:"at"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity,omitempty"`
	Size       int64  `json:"size"`
	IsBaseline bool   `json:"isBaseline"`
	IsCurrent  bool   `json:"isCurrent"`
	CanRestore bool   `json:"canRestore"`

	GitCommit      string `json:"gitCommit,omitempty"`
	GitShortCommit string `json:"gitShortCommit,omitempty"`
	GitSubject     string `json:"gitSubject,omitempty"`
	GitAt          int64  `json:"gitAt,omitempty"`
}

type GitCommitEntry struct {
	Commit      string `json:"commit"`
	ShortCommit string `json:"shortCommit"`
	At          int64  `json:"at"`
	Subject     string `json:"subject"`
}

type HistoryResult struct {
	Path          string         `json:"path"`
	Harness       string         `json:"harness"`
	Kind          string         `json:"kind"`
	BaselineState string         `json:"baselineState"`
	CurrentState  string         `json:"currentState"`
	Count         int            `json:"count"`
	Versions      []VersionEntry `json:"versions"`

	GitTracked bool             `json:"gitTracked"`
	GitCommits []GitCommitEntry `json:"gitCommits"`
}

func (w *Watcher) History(ctx context.Context, path string) HistoryResult {
	res := HistoryResult{Path: path, Versions: []VersionEntry{}}
	if w == nil {
		return res
	}

	w.mu.Lock()
	base, known := w.baselines[path]
	w.mu.Unlock()
	if !known {
		return res
	}

	res.Harness = string(base.Harness)
	res.Kind = string(base.Kind)
	res.BaselineState = base.State
	res.CurrentState = base.LastState
	if res.CurrentState == "" {
		res.CurrentState = base.State
	}

	lineage := w.historyLineage(ctx, path, base)

	commitByContentHash := w.gitCommitContentMap(path)
	if len(commitByContentHash) > 0 {
		res.GitTracked = true
	}

	for _, h := range lineage.order {
		ve := lineage.seen[h]
		w.historyAnnotateVersion(ve, h, base, commitByContentHash)
		res.Versions = append(res.Versions, *ve)
	}

	for _, gc := range w.gitLogForRelPath(path) {
		res.GitCommits = append(res.GitCommits, GitCommitEntry{
			Commit: gc.FullHash, ShortCommit: gc.ShortHash, At: gc.UnixTS, Subject: gc.Subject,
		})
	}

	sort.SliceStable(res.Versions, func(i, j int) bool {
		if res.Versions[i].At != res.Versions[j].At {
			return res.Versions[i].At > res.Versions[j].At
		}
		return res.Versions[i].IsCurrent && !res.Versions[j].IsCurrent
	})
	res.Count = len(res.Versions)
	return res
}

type versionLineage struct {
	order []string
	seen  map[string]*VersionEntry
}

func (l *versionLineage) add(hash, kind, sev string, at int64) {
	if hash == "" {
		return
	}
	if e, ok := l.seen[hash]; ok {
		if at > 0 && (e.At == 0 || at < e.At) {
			e.At = at
		}
		if e.Kind == "baseline" && kind != "" && kind != "baseline" {
			e.Kind = kind
			e.Severity = sev
		}
		return
	}
	l.seen[hash] = &VersionEntry{Hash: hash, ShortHash: shortHash(hash), At: at, Kind: kind, Severity: sev}
	l.order = append(l.order, hash)
}

func (w *Watcher) historyLineage(ctx context.Context, path string, base baseline) *versionLineage {
	l := &versionLineage{order: make([]string, 0, 8), seen: make(map[string]*VersionEntry)}
	if base.State == statePresent {
		l.add(base.SHA256Baseline, "baseline", "", base.CreatedAt)
	}
	for _, d := range w.store.DriftHistory(ctx, path) {
		l.add(d.oldHash, "baseline", "", d.atMs)
		if d.state == statePresent {
			l.add(d.newHash, d.kind, d.severity, d.atMs)
		}
	}
	return l
}

func (w *Watcher) historyAnnotateVersion(ve *VersionEntry, h string, base baseline, commitByContentHash map[string]gitCommitMeta) {
	if blob, ok := w.readBaselineBlob(h); ok {
		ve.CanRestore = true
		ve.Size = int64(len(blob))
	}
	ve.IsBaseline = h == base.SHA256Baseline
	ve.IsCurrent = h == base.SHA256Last
	if gc, ok := commitByContentHash[h]; ok {
		ve.GitCommit = gc.FullHash
		ve.GitShortCommit = gc.ShortHash
		ve.GitSubject = gc.Subject
		ve.GitAt = gc.UnixTS
		ve.CanRestore = true
	}
}

func (w *Watcher) gitLogForRelPath(path string) []gitCommitMeta {
	rel, ok := sanitizeRelPath(path)
	if !ok {
		return nil
	}
	return w.gitLogForRel(rel)
}

func (w *Watcher) gitCommitContentMap(path string) map[string]gitCommitMeta {
	out := map[string]gitCommitMeta{}
	rel, ok := sanitizeRelPath(path)
	if !ok {
		return out
	}
	metas := w.gitLogForRel(rel)
	for i := len(metas) - 1; i >= 0; i-- {
		gc := metas[i]
		data, ok := w.gitShowBytes(gc.FullHash, rel)
		if !ok {
			continue
		}
		out[hashBytes(data)] = gc
	}
	return out
}

func (w *Watcher) knownVersionHashes(ctx context.Context, path string, base baseline) map[string]struct{} {
	set := make(map[string]struct{}, 8)
	if base.SHA256Baseline != "" {
		set[base.SHA256Baseline] = struct{}{}
	}
	if base.SHA256Last != "" {
		set[base.SHA256Last] = struct{}{}
	}
	for _, d := range w.store.DriftHistory(ctx, path) {
		if d.oldHash != "" {
			set[d.oldHash] = struct{}{}
		}
		if d.newHash != "" {
			set[d.newHash] = struct{}{}
		}
	}
	return set
}
