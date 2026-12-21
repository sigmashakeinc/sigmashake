package classes

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
)

const mediaName = "media"

const mdAge = 31 * idleDay

var mdReason = fmt.Sprintf("media %d days old or more", int(mdAge/idleDay))

var mdRoots = []string{"story-cut", "segments", "theme-anim"}

var mdExts = map[string]bool{
	".mp4": true, ".mov": true, ".mkv": true, ".webm": true, ".m4a": true,
	".wav": true, ".aac": true, ".mp3": true, ".flac": true, ".png": true,
	".jpg": true, ".jpeg": true, ".gif": true, ".ts": true,
}

var mdSkipWords = []string{"queue", "pending", "inbox", "state"}

var mdTerminal = map[string]bool{
	"posted": true, "failed": true, "skipped_low_signal": true, "skipped_scorer_unavailable": true,
}

var mdLedgerMaxLine = 64 << 20

func NewMedia() core.Class { return mediaClass{} }

type mediaClass struct{}

func (mediaClass) Name() string { return mediaName }

func (mediaClass) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(mediaName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: mediaName}, err
	}
	home := slBase(o.Home)
	if home == "" {
		return r.finish()
	}
	h := filepath.Join(home, ".sigmashake")
	cutoff := r.now.Add(-mdAge)
	for _, name := range mdRoots {
		if r.stop() {
			break
		}
		root := filepath.Join(h, name)
		fi, serr := os.Lstat(root)
		if serr != nil {
			r.readErr(root, serr)
			continue
		}
		if !fi.IsDir() {
			continue
		}
		var ledger *mdLedgerIDs
		if name == "segments" {
			ids, lerr := mdSegmentIDs(filepath.Join(h, "segments.jsonl"), r.now)
			if lerr != nil {
				r.keep(root, "segment ledger not usable: "+lerr.Error())
				continue
			}
			ledger = ids
		}
		r.mediaRoot(root, cutoff, ledger)
	}
	return r.finish()
}

type mdCand struct {
	path string
	mod  time.Time
}

func (r *slRun) mediaRoot(root string, cutoff time.Time, ledger *mdLedgerIDs) {
	cands, err := mdCandidates(root, cutoff)
	if err != nil {
		r.fail(root, err)
		return
	}
	for _, c := range cands {
		if why := ledger.hold(c.path); why != "" {
			r.keep(c.path, why)
			continue
		}
		if r.stop() {
			return
		}
		r.remove(c.path, mdReason)
	}
}

type mdLedgerIDs struct {
	keep []string
	free []string
}

func (l *mdLedgerIDs) hold(path string) string {
	if l == nil {
		return ""
	}
	if id := mdHeldID(path, l.keep); id != "" {
		return "segment " + id + " is still in flight"
	}
	for _, id := range l.free {
		if mdWholeID(path, id) {
			return ""
		}
	}
	return "no ledger row names this segment file"
}

func mdWholeID(path, id string) bool {
	for from := 0; from < len(path); {
		i := strings.Index(path[from:], id)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(id)
		if (i == 0 || !isNameChar(path[i-1])) && (end == len(path) || !isNameChar(path[end])) {
			return true
		}
		from = i + 1
	}
	return false
}

func mdHeldID(path string, ids []string) string {
	for _, id := range ids {
		if strings.Contains(path, id) {
			return id
		}
	}
	return ""
}

func mdExcluded(rel string) bool {
	lower := strings.ToLower(rel)
	for _, w := range mdSkipWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	segs := strings.Split(rel, "/")
	if strings.HasPrefix(segs[0], "_") {
		return true
	}
	for _, s := range segs[:len(segs)-1] {
		if strings.EqualFold(s, "_watch") || strings.EqualFold(s, "stage") {
			return true
		}
	}
	return false
}

func mdCandidates(root string, cutoff time.Time) ([]mdCand, error) {
	w := &mdWalker{root: root, cutoff: cutoff}
	if err := filepath.WalkDir(root, w.visit); err != nil {
		return nil, err
	}
	out := w.out
	sort.Slice(out, func(i, j int) bool { return mdCandBefore(out[i], out[j]) })
	return out, nil
}

func mdCandBefore(a, b mdCand) bool {
	if !a.mod.Equal(b.mod) {
		return a.mod.Before(b.mod)
	}
	return a.path < b.path
}

type mdWalker struct {
	root   string
	cutoff time.Time
	out    []mdCand
}

func (w *mdWalker) visit(q string, d fs.DirEntry, werr error) error {
	if q == w.root {
		return werr
	}
	if werr != nil {
		return nil
	}
	rel, rerr := filepath.Rel(w.root, q)
	if rerr != nil {
		return nil
	}
	rel = filepath.ToSlash(rel)
	if d.IsDir() {
		if mdExcluded(rel + "/x") {
			return filepath.SkipDir
		}
		return nil
	}
	if c, ok := mdFileCand(q, rel, d, w.cutoff); ok {
		w.out = append(w.out, c)
	}
	return nil
}

func mdFileCand(q, rel string, d fs.DirEntry, cutoff time.Time) (mdCand, bool) {
	if !d.Type().IsRegular() || !mdExts[strings.ToLower(filepath.Ext(d.Name()))] || mdExcluded(rel) {
		return mdCand{}, false
	}
	info, ierr := d.Info()
	if ierr != nil || info.ModTime().After(cutoff) {
		return mdCand{}, false
	}
	return mdCand{path: q, mod: info.ModTime()}, true
}

func mdSegmentIDs(ledger string, now time.Time) (*mdLedgerIDs, error) {
	f, err := os.Open(ledger)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	last, err := mdReadLedger(f)
	if err != nil {
		return nil, err
	}
	if len(last) == 0 {
		return nil, errors.New("ledger holds no segment")
	}
	ids := &mdLedgerIDs{}
	for id, row := range last {
		status, _ := row["status"].(string)
		if !mdTerminal[status] || mdFuture(row["delete_after"], now) {
			ids.keep = append(ids.keep, id)
		} else {
			ids.free = append(ids.free, id)
		}
	}
	sort.Strings(ids.keep)
	sort.Strings(ids.free)
	return ids, nil
}

func mdReadLedger(f *os.File) (map[string]map[string]any, error) {
	last := map[string]map[string]any{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, mdLedgerMaxLine)
	for n := 1; sc.Scan(); n++ {
		row, err := mdParseRow(sc.Text(), n)
		if err != nil {
			return nil, err
		}
		if id, _ := row["id"].(string); id != "" {
			last[id] = row
		}
	}
	if serr := sc.Err(); serr != nil {
		return nil, serr
	}
	return last, nil
}

func mdParseRow(raw string, n int) (map[string]any, error) {
	if !utf8.ValidString(raw) {
		return nil, fmt.Errorf("row %d: not valid UTF-8", n)
	}
	line := strings.TrimSpace(raw)
	if line == "" {
		return nil, nil
	}
	var v any
	if jerr := json.Unmarshal([]byte(line), &v); jerr != nil {
		return nil, fmt.Errorf("row %d: %w", n, jerr)
	}
	row, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("row %d is not a JSON object", n)
	}
	return row, nil
}

func mdFuture(v any, now time.Time) bool {
	if v == nil {
		return false
	}
	s, ok := v.(string)
	if !ok {
		return true
	}
	if s == "" {
		return false
	}
	for _, layout := range []string{
		time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.After(now)
		}
	}
	return true
}
