package configguard

import (
	"context"
	"sort"
	"time"
)

type FileState string

const (
	FileBaselined FileState = "baselined"
	FileAbsent    FileState = "absent"
	FileDrift     FileState = "drift"
)

type FileStatus struct {
	Path        string    `json:"path"`
	Harness     Harness   `json:"harness"`
	Kind        Kind      `json:"kind"`
	State       FileState `json:"state"`
	Severity    Severity  `json:"severity,omitempty"`
	DriftKind   DriftKind `json:"driftKind,omitempty"`
	LastCheckAt int64     `json:"lastCheckAt"`

	Size         int64  `json:"size"`
	BaselineHash string `json:"baselineHash"`
	CurrentHash  string `json:"currentHash"`
	LastModified int64  `json:"lastModified"`
	VersionCount int    `json:"versionCount"`
	TamperCount  int64  `json:"tamperCount"`
}

type FilesResult struct {
	Enabled bool         `json:"enabled"`
	Count   int          `json:"count"`
	Files   []FileStatus `json:"files"`
}

func (w *Watcher) Files() FilesResult {
	if w == nil {
		return FilesResult{Enabled: false, Count: 0, Files: []FileStatus{}}
	}

	ctx := context.Background()
	drifts := w.store.LatestOpenDriftByPath(ctx)
	driftCounts := w.store.DriftCountsByPath(ctx)

	w.mu.Lock()
	roster := make([]FileStatus, 0, len(w.baselines))
	for _, b := range w.baselines {
		roster = append(roster, fileStatusFromBaseline(b, driftCounts, drifts))
	}
	enabled := w.started.Load() && w.baselined.Load() && len(w.baselines) > 0 && w.enabled.Load()
	w.mu.Unlock()

	sort.Slice(roster, func(i, j int) bool {
		if roster[i].Harness != roster[j].Harness {
			return roster[i].Harness < roster[j].Harness
		}
		return roster[i].Path < roster[j].Path
	})

	return FilesResult{Enabled: enabled, Count: len(roster), Files: roster}
}

func fileStatusFromBaseline(b baseline, driftCounts map[string]int, drifts map[string]driftSummary) FileStatus {
	versionCount := 1 + driftCounts[b.Path]
	lastMod := int64(0)
	if b.MTimeNS > 0 {
		lastMod = b.MTimeNS / int64(time.Millisecond)
	}
	fs := FileStatus{
		Path:         b.Path,
		Harness:      b.Harness,
		Kind:         b.Kind,
		LastCheckAt:  b.LastCheckAt,
		Size:         b.Size,
		BaselineHash: shortHash(b.SHA256Baseline),
		CurrentHash:  shortHash(b.SHA256Last),
		LastModified: lastMod,
		VersionCount: versionCount,
		TamperCount:  b.TamperCount,
	}
	if b.Status == statusDrift {
		fs.State = FileDrift
		if d, ok := drifts[b.Path]; ok {
			fs.Severity = d.severity
			fs.DriftKind = d.kind
		}
	} else if b.State == statePresent {
		fs.State = FileBaselined
	} else {
		fs.State = FileAbsent
	}
	return fs
}
