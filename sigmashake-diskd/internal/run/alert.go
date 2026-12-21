package run

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/volume"
)

const (
	AlertEvery      = 6 * time.Hour
	AlertRetry      = 30 * time.Minute
	alertTopN       = 5
	alertSized      = 30
	alertSizeBudget = 10 * time.Second
)

func (w *worker) raiseAlerts(ctx context.Context, prev map[string]AlertStamp) map[string]AlertStamp {
	if w.c.AlertPost == nil || ctx.Err() != nil {
		return prev
	}
	out := maps.Clone(prev)
	if out == nil {
		out = map[string]AlertStamp{}
	}
	for _, v := range w.rep.Volumes {
		if v.TotalBytes == 0 || v.FreeAfter >= v.FloorBytes || !alertDue(out[v.ID], w.c.Now) {
			continue
		}
		stamp := AlertStamp{PostedAt: out[v.ID].PostedAt, TriedAt: w.c.Now}
		subject, body := w.alertText(ctx, v)
		if err := w.c.AlertPost(ctx, subject, body); err != nil {
			w.logf("diskd: alert for volume %s not posted: %v", v.ID, err)
		} else {
			stamp.PostedAt = w.c.Now
			w.logf("diskd: alert posted for volume %s: %s free, floor %s", v.ID, volume.Human(v.FreeAfter), volume.Human(v.FloorBytes))
		}
		out[v.ID] = stamp
	}
	return out
}

func (w *worker) logf(format string, args ...any) {
	if w.c.Log != nil {
		fmt.Fprintf(w.c.Log, format+"\n", args...)
	}
}

func alertDue(s AlertStamp, now time.Time) bool {
	posted, tried := s.PostedAt, s.TriedAt
	if posted.After(now) {
		posted = time.Time{}
	}
	if tried.After(now) {
		tried = time.Time{}
	}
	return now.Sub(posted) >= AlertEvery && now.Sub(tried) >= AlertRetry
}

type candidate struct {
	class, path, reason string
	bytes               int64
}

func (w *worker) alertText(ctx context.Context, v VolumeReport) (subject, body string) {
	subject = fmt.Sprintf("diskd: volume %s (%s) has %s free, below its %s floor",
		v.ID, v.Path, volume.Human(v.FreeAfter), volume.Human(v.FloorBytes))
	var b strings.Builder
	fmt.Fprintf(&b, "diskd low-space alert\nvolume %s (measured at %s)\n", v.ID, v.Path)
	fmt.Fprintf(&b, "free: %s\nfloor: %s\ntotal: %s\n", volume.Human(v.FreeAfter), volume.Human(v.FloorBytes), volume.Human(v.TotalBytes))
	fmt.Fprintf(&b, "run: mode %s, freed %s\n", w.rep.Mode, volume.Human(uint64(max(w.rep.FreedBytes, 0))))
	top := w.topCandidates(ctx, v.ID)
	if len(top) == 0 {
		b.WriteString("No kept candidate was sized. Run diskd report for the full list.\n")
		return subject, b.String()
	}
	fmt.Fprintf(&b, "Largest kept candidates (diskd keeps them by its rules; run diskd report for the full list):\n")
	for i, c := range top {
		fmt.Fprintf(&b, "%d. %s  %s  (%s: %s)\n", i+1, volume.Human(uint64(c.bytes)), c.path, c.class, c.reason)
	}
	return subject, b.String()
}

func (w *worker) topCandidates(ctx context.Context, volumeID string) []candidate {
	ctx, cancel := context.WithTimeout(ctx, alertSizeBudget)
	defer cancel()
	size := w.c.sizeOf
	if size == nil {
		size = sizeWithin
	}
	var all []candidate
	for _, k := range w.keptOn(volumeID) {
		if ctx.Err() != nil {
			break
		}
		if k.Bytes > 0 {
			all = append(all, candidate{class: k.Class, path: k.Path, reason: k.Reason, bytes: k.Bytes})
			continue
		}
		if n, err := size(ctx, k.Path); err == nil {
			all = append(all, candidate{class: k.Class, path: k.Path, reason: k.Reason, bytes: n})
		}
	}
	slices.SortStableFunc(all, func(a, b candidate) int { return cmp.Compare(b.bytes, a.bytes) })
	return all[:min(len(all), alertTopN)]
}

func (w *worker) keptOn(volumeID string) []core.Item {
	seen := map[string]bool{}
	var out []core.Item
	for _, cr := range w.rep.Classes {
		if cr.Volume != "" && cr.Volume != volumeID {
			continue
		}
		for _, k := range cr.Kept {
			if len(out) >= alertSized {
				return out
			}
			if !seen[k.Path] {
				seen[k.Path] = true
				out = append(out, k)
			}
		}
	}
	return out
}

func sizeWithin(ctx context.Context, path string) (int64, error) {
	var total int64
	n := 0
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if p == path {
				return werr
			}
			return nil
		}
		if n++; n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}
