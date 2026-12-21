package run

import (
	"cmp"
	"context"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
)

const (
	KeptSizeBudget    = 30 * time.Second
	keptSizeWorkers   = 8
	keptSizeFirstDiv  = 4
	keptSizeGrow      = 4
	measureCheckEvery = 256
)

func (w *worker) finishKept(ctx context.Context) {
	lists := make([][]core.Item, 0, len(w.fullKept))
	for _, f := range w.fullKept {
		lists = append(lists, f.items)
	}
	w.sizeKept(ctx, lists)
	for _, f := range w.fullKept {
		items := f.items
		sortKept(items)
		cr := &w.rep.Classes[f.class]
		cr.KeptBytes, cr.KeptUnsized = keptTotals(items)
		if len(items) > keptCap {
			cr.KeptDropped = len(items) - keptCap
			items = items[:keptCap]
		}
		cr.Kept = items
	}
	w.fullKept = nil
}

func (w *worker) sizeKept(ctx context.Context, lists [][]core.Item) {
	budget := w.c.KeptSizeBudget
	if budget < 0 || ctx.Err() != nil {
		return
	}
	if budget == 0 {
		budget = KeptSizeBudget
	}
	first := map[string]*core.Item{}
	var todo, dups []*core.Item
	for _, items := range lists {
		for i := range items {
			it := &items[i]
			if it.Bytes != 0 {
				continue
			}
			if !filepath.IsAbs(it.Path) {
				it.SizeState = core.SizeUnknown
				continue
			}
			if f, ok := first[it.Path]; ok {
				if f != it {
					dups = append(dups, it)
				}
				continue
			}
			first[it.Path] = it
			todo = append(todo, it)
		}
	}
	if len(todo) == 0 {
		return
	}
	bctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	measure := w.c.measure
	if measure == nil {
		measure = measureTree
	}
	share := budget * keptSizeWorkers / time.Duration(len(todo)) / keptSizeFirstDiv
	share = max(share, time.Millisecond)
	for pending := todo; len(pending) > 0 && bctx.Err() == nil; share = min(share*keptSizeGrow, budget) {
		failed := sizeRound(bctx, pending, min(share, budget), measure)
		var again []*core.Item
		for j, it := range pending {
			if it.SizeState == core.SizePartial && !failed[j] {
				again = append(again, it)
			}
		}
		slices.SortStableFunc(again, func(a, b *core.Item) int { return cmp.Compare(b.Bytes, a.Bytes) })
		pending = again
	}
	for _, it := range todo {
		if it.SizeState == "" {
			it.SizeState = core.SizeUnknown
		}
	}
	for _, it := range dups {
		f := first[it.Path]
		it.Bytes, it.SizeState = f.Bytes, f.SizeState
	}
}

func sizeRound(bctx context.Context, pending []*core.Item, share time.Duration,
	measure func(context.Context, string) (int64, bool, error)) (failed []bool) {
	failed = make([]bool, len(pending))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(keptSizeWorkers, len(pending)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				j := int(next.Add(1)) - 1
				if j >= len(pending) || bctx.Err() != nil {
					return
				}
				it := pending[j]
				ictx, icancel := context.WithTimeout(bctx, share)
				n, complete, err := measure(ictx, it.Path)
				icancel()
				switch {
				case err != nil:
					failed[j] = true
					if it.SizeState != core.SizePartial {
						it.SizeState = core.SizeUnknown
					}
				case complete:
					it.Bytes, it.SizeState = n, core.SizeExact
				default:
					it.Bytes, it.SizeState = max(it.Bytes, n), core.SizePartial
				}
			}
		}()
	}
	wg.Wait()
	return failed
}

func sortKept(items []core.Item) {
	slices.SortStableFunc(items, func(a, b core.Item) int { return cmp.Compare(b.Bytes, a.Bytes) })
}

func keptTotals(items []core.Item) (bytes int64, unsized int) {
	paths := make([]string, 0, len(items))
	for _, it := range items {
		if it.SizeState == core.SizePartial || it.SizeState == core.SizeUnknown {
			unsized++
		}
		paths = append(paths, it.Path)
	}
	slices.Sort(paths)
	covered := map[string]bool{}
	var tops []string
	for _, p := range paths {
		if !nestedIn(p, tops) {
			tops = append(tops, p)
		}
	}
	for _, p := range tops {
		covered[p] = true
	}
	for _, it := range items {
		if covered[it.Path] {
			bytes += it.Bytes
			delete(covered, it.Path)
		}
	}
	return bytes, unsized
}

func nestedIn(p string, tops []string) bool {
	for i := len(tops) - 1; i >= 0; i-- {
		if p == tops[i] {
			return true
		}
		if strings.HasPrefix(p, strings.TrimSuffix(tops[i], string(filepath.Separator))+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func measureTree(ctx context.Context, path string) (total int64, complete bool, err error) {
	n := 0
	werr := filepath.WalkDir(path, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if p == path {
				return werr
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if n++; n%measureCheckEvery == 1 && ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	switch {
	case werr == nil:
		return total, true, nil
	case ctx.Err() != nil:
		return total, false, nil
	}
	return 0, false, werr
}
