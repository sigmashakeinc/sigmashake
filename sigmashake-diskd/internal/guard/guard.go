package guard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const KeepMarker = ".diskd-keep"

var (
	ErrProtected         = errors.New("protected path")
	ErrProtectedInterior = errors.New("protected entry inside the tree")
	ErrOutsideRoots      = errors.New("path outside the allowed roots")
	ErrKeep              = errors.New("keep marker")
	ErrPartial           = errors.New("partial removal")
)

type Guard struct {
	deny        *Denylist
	roots       []string
	resolved    []string
	rootSet     rootSet
	resolvedSet rootSet
	dryRun      bool
	log         io.Writer
	freed       atomic.Int64
	remove      func(string) error
}

func New(d *Denylist, roots []string, dryRun bool, log io.Writer) *Guard {
	if log == nil {
		log = io.Discard
	}
	g := &Guard{deny: d, dryRun: dryRun, log: log, remove: os.Remove}
	for _, r := range roots {
		if r == "" {
			continue
		}
		abs, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		if filepath.Dir(abs) == abs {
			continue
		}
		g.roots = appendUnique(g.roots, abs)
		res := abs
		if ev, err := filepath.EvalSymlinks(abs); err == nil {
			res = filepath.Clean(ev)
			g.roots = appendUnique(g.roots, res)
		}
		g.resolved = appendUnique(g.resolved, res)
	}
	g.rootSet, g.resolvedSet = newRootSet(g.roots), newRootSet(g.resolved)
	return g
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func (g *Guard) logf(format string, args ...any) {
	fmt.Fprintf(g.log, format+"\n", args...)
}

func (g *Guard) Freed() int64 { return g.freed.Load() }

func within(p, root string) bool {
	p, root = norm(p), norm(root)
	if !strings.HasPrefix(p, root) {
		return false
	}
	return len(p) == len(root) || strings.HasSuffix(root, "/") || p[len(root)] == '/'
}

type rootSet map[string]struct{}

func newRootSet(roots []string) rootSet {
	s := make(rootSet, len(roots))
	for _, r := range roots {
		s[norm(r)] = struct{}{}
	}
	return s
}

func (s rootSet) in(p string) bool {
	for n := norm(p); n != ""; {
		if _, ok := s[n]; ok {
			return true
		}
		i := strings.LastIndexByte(n, '/')
		if i < 0 {
			return false
		}
		n = n[:i]
	}
	return false
}

func (s rootSet) is(p string) bool {
	_, ok := s[norm(p)]
	return ok
}

func inAny(p string, roots []string) bool {
	for _, r := range roots {
		if within(p, r) {
			return true
		}
	}
	return false
}

func isRoot(p string, roots []string) bool {
	for _, r := range roots {
		if norm(p) == norm(r) {
			return true
		}
	}
	return false
}

func (g *Guard) Check(path string) error {
	p := filepath.Clean(path)
	if !filepath.IsAbs(p) || !g.rootSet.in(p) {
		return fmt.Errorf("%w: %s", ErrOutsideRoots, path)
	}
	if tok, ok := g.deny.Match(p); ok {
		return fmt.Errorf("%w: %s matches %q", ErrProtected, p, tok)
	}
	d := p
	if fi, err := os.Lstat(p); err != nil || !fi.IsDir() {
		d = filepath.Dir(p)
	}
	for g.rootSet.in(d) {
		if _, err := os.Lstat(filepath.Join(d, KeepMarker)); err == nil {
			return fmt.Errorf("%w: %s", ErrKeep, filepath.Join(d, KeepMarker))
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return nil
}

func (g *Guard) checkParent(p string) error {
	if g.rootSet.is(p) {
		return nil
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(p))
	if err != nil {
		return fmt.Errorf("resolve parent of %s: %w", p, err)
	}
	if !g.resolvedSet.in(filepath.Clean(parent)) {
		return fmt.Errorf("%w: parent of %s resolves to %s", ErrOutsideRoots, p, parent)
	}
	if tok, ok := g.deny.Match(filepath.Join(parent, filepath.Base(p))); ok {
		return fmt.Errorf("%w: %s resolves to a path that matches %q", ErrProtected, p, tok)
	}
	return nil
}

func regularSize(fi fs.FileInfo) int64 {
	if fi.Mode().IsRegular() {
		return fi.Size()
	}
	return 0
}

func (g *Guard) removeEntry(p string, mode fs.FileMode, chmodParent bool) error {
	err := g.remove(p)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	if chmodParent {
		dir := filepath.Dir(p)
		if fi, serr := os.Stat(dir); serr == nil {
			_ = os.Chmod(dir, fi.Mode().Perm()|0o700)
		}
	}
	if mode&fs.ModeSymlink == 0 {
		_ = os.Chmod(p, mode.Perm()|0o200)
	}
	err = g.remove(p)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

type treeEntry struct {
	path string
	mode fs.FileMode
	size int64
}

func ExemptGit(rel string) bool {
	return rel == ".git" || strings.HasPrefix(rel, ".git/")
}

const ctxEvery = 63

type ctxTicker struct {
	ctx context.Context
	n   int
}

func (t *ctxTicker) tick() error {
	if t.n++; t.n&ctxEvery == 0 {
		return t.ctx.Err()
	}
	return nil
}

func (g *Guard) vetTop(p string) (fs.FileInfo, error) {
	if err := g.Check(p); err != nil {
		return nil, err
	}
	if g.rootSet.is(p) {
		return nil, fmt.Errorf("%w: %s is a root", ErrOutsideRoots, p)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if err := g.checkParent(p); err != nil {
		return nil, err
	}
	return fi, nil
}

type treeWalk struct {
	g       *Guard
	top     string
	exempt  func(rel string) bool
	collect bool
	ticker  ctxTicker
	ents    []treeEntry
}

func (w *treeWalk) visit(q string, d fs.DirEntry, werr error) error {
	if werr != nil {
		return werr
	}
	if err := w.ticker.tick(); err != nil {
		return err
	}
	if err := w.checkEntry(q, d); err != nil {
		return err
	}
	if !w.collect {
		return nil
	}
	return w.addEntry(q, d)
}

func (w *treeWalk) checkEntry(q string, d fs.DirEntry) error {
	if strings.EqualFold(d.Name(), KeepMarker) {
		return fmt.Errorf("%w: %s", ErrKeep, q)
	}
	if d.Type()&fs.ModeSocket != 0 {
		return fmt.Errorf("%w: %s is a unix socket", ErrProtectedInterior, q)
	}
	tok, ok := w.g.deny.Match(q)
	if !ok || q == w.top {
		return nil
	}
	rel, rerr := filepath.Rel(w.top, q)
	if rerr != nil || w.exempt == nil || !w.exempt(filepath.ToSlash(rel)) {
		return fmt.Errorf("%w: %s matches %q", ErrProtectedInterior, q, tok)
	}
	return nil
}

func (w *treeWalk) addEntry(q string, d fs.DirEntry) error {
	if w.g.dryRun && !d.Type().IsRegular() {
		w.ents = append(w.ents, treeEntry{path: q, mode: d.Type()})
		return nil
	}
	info, err := d.Info()
	if err != nil {
		return err
	}
	w.ents = append(w.ents, treeEntry{q, info.Mode(), regularSize(info)})
	return nil
}

func (g *Guard) scanTree(ctx context.Context, path string, exempt func(rel string) bool, collect bool) (p string, ents []treeEntry, err error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	p = filepath.Clean(path)
	fi, err := g.vetTop(p)
	if err != nil || fi == nil {
		return p, nil, err
	}
	if !fi.IsDir() {
		ents = []treeEntry{}
		if collect {
			ents = append(ents, treeEntry{p, fi.Mode(), regularSize(fi)})
		}
		return p, ents, nil
	}
	w := &treeWalk{g: g, top: p, exempt: exempt, collect: collect, ticker: ctxTicker{ctx: ctx}, ents: []treeEntry{}}
	if err := filepath.WalkDir(p, w.visit); err != nil {
		return p, nil, err
	}
	return p, w.ents, nil
}

func (g *Guard) VetTree(ctx context.Context, path string, exempt func(rel string) bool) error {
	_, _, err := g.scanTree(ctx, path, exempt, false)
	return err
}

func (g *Guard) RemoveTree(path string) (freed int64, err error) {
	return g.RemoveTreeExemptCtx(context.Background(), path, nil)
}

func (g *Guard) RemoveTreeCtx(ctx context.Context, path string) (freed int64, err error) {
	return g.RemoveTreeExemptCtx(ctx, path, nil)
}

func (g *Guard) RemoveTreeExempt(path string, exempt func(rel string) bool) (freed int64, err error) {
	return g.RemoveTreeExemptCtx(context.Background(), path, exempt)
}

func (g *Guard) RemoveTreeExemptCtx(ctx context.Context, path string, exempt func(rel string) bool) (freed int64, err error) {
	p, ents, err := g.scanTree(ctx, path, exempt, true)
	if err != nil || ents == nil {
		return 0, err
	}
	if g.dryRun {
		return g.countTree(p, ents), nil
	}
	freed, fails, ctxErr := g.removeTreeEntries(ctx, p, ents)
	g.freed.Add(freed)
	if ctxErr != nil {
		g.logf("stopped remove %s %d bytes: %v", p, freed, ctxErr)
		return freed, ctxErr
	}
	if len(fails.paths) > 0 {
		g.logf("partial remove %s %d bytes, %d kept", p, freed, len(fails.paths))
		return freed, fails.partial("entries", p)
	}
	g.logf("removed %s %d bytes", p, freed)
	return freed, nil
}

func (g *Guard) countTree(p string, ents []treeEntry) (freed int64) {
	for _, e := range ents {
		freed += e.size
	}
	g.freed.Add(freed)
	g.logf("would remove %s %d bytes", p, freed)
	return freed
}

type removeFailures struct {
	paths []string
	first error
}

func (f *removeFailures) add(path string, err error) {
	f.paths = append(f.paths, path)
	if f.first == nil {
		f.first = err
	}
}

func (f *removeFailures) partial(noun, under string) error {
	return fmt.Errorf("%w: %d %s kept under %s, first %s: %v", ErrPartial, len(f.paths), noun, under, f.paths[0], f.first)
}

func (g *Guard) removeTreeEntries(ctx context.Context, p string, ents []treeEntry) (freed int64, fails removeFailures, ctxErr error) {
	kept := map[string]bool{}
	for i := len(ents) - 1; i >= 0; i-- {
		if i&ctxEvery == 0 {
			if ctxErr = ctx.Err(); ctxErr != nil {
				break
			}
		}
		e := ents[i]
		if kept[e.path] {
			kept[filepath.Dir(e.path)] = true
			continue
		}
		if rerr := g.removeEntry(e.path, e.mode, e.path != p); rerr != nil {
			kept[filepath.Dir(e.path)] = true
			fails.add(e.path, rerr)
			continue
		}
		freed += e.size
	}
	return freed, fails, ctxErr
}

func (g *Guard) RemoveFilesOlder(root string, age time.Duration, now time.Time, match func(rel string, d fs.DirEntry) bool) (freed int64, skipped int, err error) {
	return g.RemoveFilesOlderCtx(context.Background(), root, age, now, match)
}

func (g *Guard) RemoveFilesOlderCtx(ctx context.Context, root string, age time.Duration, now time.Time, match func(rel string, d fs.DirEntry) bool) (freed int64, skipped int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	r := filepath.Clean(root)
	exists, err := g.vetOlderRoot(r)
	if err != nil || !exists {
		return 0, 0, err
	}
	w := &olderWalk{g: g, root: r, cutoff: now.Add(-age), match: match, ticker: ctxTicker{ctx: ctx}, touched: map[string]bool{}}
	walkErr := filepath.WalkDir(r, w.visit)
	g.freed.Add(w.freed)
	if !g.dryRun {
		g.pruneEmpty(r, w.touched)
	}
	g.logf("files older than %s under %s: %d bytes, %d skipped", age, r, w.freed, w.skipped)
	if walkErr != nil {
		return w.freed, w.skipped, walkErr
	}
	if len(w.fails.paths) > 0 {
		return w.freed, w.skipped, w.fails.partial("files", r)
	}
	return w.freed, w.skipped, nil
}

func (g *Guard) vetOlderRoot(r string) (exists bool, err error) {
	if err := g.Check(r); err != nil {
		return false, err
	}
	fi, err := os.Lstat(r)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("%s is not a directory", r)
	}
	if err := g.checkParent(r); err != nil {
		return false, err
	}
	return true, nil
}

type olderWalk struct {
	g       *Guard
	root    string
	cutoff  time.Time
	match   func(rel string, d fs.DirEntry) bool
	ticker  ctxTicker
	keeps   []string
	touched map[string]bool
	fails   removeFailures
	freed   int64
	skipped int
}

func (w *olderWalk) visit(q string, d fs.DirEntry, werr error) error {
	if err := w.ticker.tick(); err != nil {
		return err
	}
	if werr != nil {
		return nil
	}
	if d.IsDir() {
		if _, serr := os.Lstat(filepath.Join(q, KeepMarker)); serr == nil {
			w.keeps = append(w.keeps, q)
		}
		return nil
	}
	info, ok := w.oldFile(d)
	if !ok || !w.matches(q, d) {
		return nil
	}
	w.dispose(q, info)
	return nil
}

func (w *olderWalk) oldFile(d fs.DirEntry) (fs.FileInfo, bool) {
	if !d.Type().IsRegular() {
		return nil, false
	}
	info, err := d.Info()
	if err != nil || !info.ModTime().Before(w.cutoff) {
		return nil, false
	}
	return info, true
}

func (w *olderWalk) matches(q string, d fs.DirEntry) bool {
	if w.match == nil {
		return true
	}
	rel, err := filepath.Rel(w.root, q)
	return err == nil && w.match(filepath.ToSlash(rel), d)
}

func (w *olderWalk) dispose(q string, info fs.FileInfo) {
	if _, ok := w.g.deny.Match(q); ok || inAny(q, w.keeps) {
		w.skipped++
		return
	}
	if w.g.dryRun {
		w.freed += info.Size()
		w.g.logf("would remove %s %d bytes", q, info.Size())
		return
	}
	if err := w.g.removeEntry(q, info.Mode(), false); err != nil {
		w.fails.add(q, err)
		return
	}
	w.freed += info.Size()
	w.touched[filepath.Dir(q)] = true
}

func (g *Guard) pruneEmpty(root string, touched map[string]bool) {
	for d := range touched {
		for !isRoot(d, []string{root}) && within(d, root) {
			if _, ok := g.deny.Match(d); ok {
				break
			}
			if err := g.remove(d); err != nil {
				break
			}
			d = filepath.Dir(d)
		}
	}
}

func (g *Guard) Truncate(path string) (freed int64, err error) {
	p := filepath.Clean(path)
	if err := g.Check(p); err != nil {
		return 0, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	if !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("truncate %s: not a regular file", p)
	}
	if err := g.checkParent(p); err != nil {
		return 0, err
	}
	freed = fi.Size()
	if g.dryRun {
		g.freed.Add(freed)
		g.logf("would truncate %s %d bytes", p, freed)
		return freed, nil
	}
	if err := os.Truncate(p, 0); err != nil {
		return 0, err
	}
	g.freed.Add(freed)
	g.logf("truncated %s %d bytes", p, freed)
	return freed, nil
}
