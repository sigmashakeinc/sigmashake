package classes

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const worktreeOrphansName = "worktree-orphans"

const (
	WorktreeOrphansAge = 96 * time.Hour
	woArchiveAge       = 14 * idleDay
	woTarSuffix        = ".tar.gz"
	woPartSuffix       = ".tar.gz.partial"
	woSkipDir          = "node_modules"
)

var woArchiveMaxBytes = int64(8) << 30

var (
	woTakeOpen   = proc.TakeOpen
	woClaims     = boardLiveClaims
	woRegistered = woGitRegistered
	woWriteTar   = woWriteArchive
	woVerifyTar  = woVerifyArchive
)

func NewWorktreeOrphans() core.Class { return worktreeOrphans{} }

type worktreeOrphans struct{}

func (worktreeOrphans) Name() string { return worktreeOrphansName }

func (worktreeOrphans) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(worktreeOrphansName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: worktreeOrphansName}, err
	}
	mono := slBase(o.Mono)
	if mono == "" {
		return r.finish()
	}
	w := &woRun{slRun: r, mono: mono, home: slBase(o.Home), archive: slBase(o.OrphanArchive)}
	w.run()
	return r.finish()
}

type woRun struct {
	*slRun
	mono, home, archive string
	age                 time.Duration
	claims              []string
	registered          []string
	busy                *busyChecker
}

func (w *woRun) run() {
	cands := w.candidates()
	if len(cands) > 0 {
		w.readSources()
		w.busy = newBusyChecker(woTakeOpen, w.o.DryRun)
		for _, c := range cands {
			if w.stop() {
				return
			}
			w.judge(c)
		}
	}
	if !w.stop() {
		w.prune()
	}
}

func (w *woRun) candidates() []string {
	parent := filepath.Dir(w.mono)
	entries, err := os.ReadDir(parent)
	if err != nil {
		w.readErr(parent, err)
		return nil
	}
	prefix := wtLower(filepath.Base(w.mono) + ".")
	var dirs []os.DirEntry
	for _, e := range entries {
		if e.Type().IsDir() && strings.HasPrefix(wtLower(e.Name()), prefix) && len(e.Name()) > len(prefix) && !strings.HasSuffix(wtLower(e.Name()), ".diskd-probe") {
			if w.o.InVolume(filepath.Join(parent, e.Name())) {
				dirs = append(dirs, e)
			}
		}
	}
	var out []string
	for _, e := range oldestFirst(parent, dirs) {
		out = append(out, filepath.Join(parent, e.Name()))
	}
	return out
}

func (w *woRun) readSources() {
	w.age = WorktreeOrphansAge
	list, err := woRegistered(w.mono)
	if err != nil {
		w.registered = nil
		w.fail(w.mono, fmt.Errorf("cannot list the worktrees: %w", err))
	} else {
		w.registered = list
		if list == nil {
			w.registered = []string{}
		}
	}
	claims, berr := woClaims(w.ctx, w.now)
	w.claims = claims
	if berr != nil {
		w.age = max(w.age, srBlindAge)
		w.logf("worktree-orphans: the board cannot be read, so a dir needs %s of idle time: %v", w.age, berr)
	}
}

func (w *woRun) isRegistered(p string) bool {
	for _, f := range proc.Roots(p) {
		for _, reg := range w.registered {
			for _, rf := range proc.Roots(reg) {
				if wtLower(f) == wtLower(rf) {
					return true
				}
			}
		}
	}
	return false
}

func (w *woRun) judge(p string) {
	if w.registered == nil {
		w.keep(p, "git could not list the worktrees, so diskd cannot tell if this dir is an orphan")
		return
	}
	if w.isRegistered(p) {
		w.keep(p, "git lists it as a worktree: the worktrees class judges it")
		return
	}
	if cerr := w.g.Check(p); cerr != nil {
		w.keep(p, cerr.Error())
		return
	}
	if claimNames(w.claims, filepath.Base(p)) {
		w.keep(p, "a live claim on the board names it")
		return
	}
	if why := w.idleWhy(p); why != "" {
		w.keep(p, why)
		return
	}
	if why := w.cloneWhy(p); why != "" {
		w.keep(p, why)
		return
	}
	if why := w.liveWhy(p); why != "" {
		w.keep(p, why)
		return
	}
	w.archiveAndRemove(p)
}

func (w *woRun) cloneWhy(p string) string {
	if fi, err := os.Lstat(filepath.Join(p, ".git")); err == nil && fi.IsDir() {
		return "it is a full clone (its .git is a dir), not a worktree orphan: it can hold work that no remote has"
	}
	scan, err := scanScratchEntry(p, w.now, w.age)
	switch {
	case err != nil:
		return "cannot read the whole tree: " + err.Error()
	case scan.recent:
		return fmt.Sprintf("changed in the last %s", w.age)
	case scan.gitfile != "":
		return "a git worktree or submodule is registered: " + scan.gitfile
	}
	why, _ := clonesKept(p, scan.repos)
	return why
}

func (w *woRun) idleWhy(p string) string {
	changed, err := treeChanged(p, w.now, w.age, false)
	switch {
	case err != nil:
		return "cannot read the whole tree: " + err.Error()
	case changed:
		return fmt.Sprintf("changed in the last %s", w.age)
	}
	return ""
}

func (w *woRun) liveWhy(p string) string {
	if why := sessionCwdWhy(w.home, p); why != "" {
		return why
	}
	why, _, stuck := w.busy.why(p)
	if stuck != nil {
		w.fail(p, stuck)
		w.canceled = true
		return "the in-use check could not restore the dir: " + stuck.Error()
	}
	return why
}

func (w *woRun) archiveAndRemove(p string) {
	entries, size, err := woWalk(p)
	switch {
	case err != nil:
		w.keep(p, "cannot archive it: "+err.Error())
		return
	case size > woArchiveMaxBytes:
		w.keep(p, fmt.Sprintf("its files are %d bytes, more than the archive limit of %d bytes", size, woArchiveMaxBytes))
		return
	case w.archive == "":
		w.keep(p, "there is no archive dir, so diskd cannot keep a copy")
		return
	}
	if verr := w.g.VetTree(w.ctx, p, nil); verr != nil {
		w.account(p, "", 0, verr)
		return
	}
	newest := woNewest(entries)
	if w.o.DryRun {
		w.removeTree(worktreeOrphansName, p, fmt.Sprintf("dry run: would archive %d entries to %s and remove the orphan dir, idle %s or more", len(entries), w.archive, w.age), newest, nil)
		return
	}
	tarPath, terr := w.makeArchive(p, entries, size)
	if terr != nil {
		w.res.Errors = append(w.res.Errors, fmt.Sprintf("%s: the archive failed, so the dir stays: %v", p, terr))
		w.keep(p, "the archive failed, so the dir stays: "+terr.Error())
		return
	}
	if why := w.recheck(p); why != "" {
		_ = os.Remove(tarPath)
		w.keep(p, why+" (after the archive, so the archive was removed)")
		return
	}
	before, keptBefore := len(w.res.Removed), len(w.res.Kept)
	w.removeTree(worktreeOrphansName, p, fmt.Sprintf("orphan dir idle %s or more, archived %d entries", w.age, len(entries)), newest, nil)
	if len(w.res.Removed) > before {
		w.res.Removed[len(w.res.Removed)-1].Archive = tarPath
		if fi, serr := os.Stat(tarPath); serr == nil {
			w.res.FreedBytes -= min(fi.Size(), w.res.FreedBytes)
		}
		w.logf("worktree-orphans: archived %s to %s", p, tarPath)
	} else if len(w.res.Kept) > keptBefore {
		_ = os.Remove(tarPath)
	} else {
		w.res.Errors = append(w.res.Errors, fmt.Sprintf("%s: the removal stopped part way; the archive stays at %s", p, tarPath))
		w.logf("worktree-orphans: the removal of %s stopped part way; the archive stays at %s", p, tarPath)
	}
}

func woNewest(entries []woEntry) time.Time {
	var newest time.Time
	for _, e := range entries {
		if e.info.ModTime().After(newest) {
			newest = e.info.ModTime()
		}
	}
	return newest
}

func (w *woRun) recheck(p string) string {
	if why := w.idleWhy(p); why != "" {
		return why
	}
	claims, berr := woClaims(w.ctx, w.now)
	if berr != nil && w.age < srBlindAge {
		return "the board cannot be read after the archive: " + berr.Error()
	}
	if claimNames(claims, filepath.Base(p)) {
		return "a live claim on the board names it"
	}
	w.busy = newBusyChecker(woTakeOpen, w.o.DryRun)
	return w.liveWhy(p)
}

func (w *woRun) makeArchive(p string, entries []woEntry, size int64) (final string, err error) {
	if err := os.MkdirAll(w.archive, 0o700); err != nil {
		return "", fmt.Errorf("make the archive dir: %w", err)
	}
	stamp := w.now.UTC().Format("20060102T150405Z")
	name := filepath.Base(p) + "-" + stamp
	part := filepath.Join(w.archive, name+woPartSuffix)
	final = filepath.Join(w.archive, name+woTarSuffix)
	if _, serr := os.Lstat(final); serr == nil {
		return "", fmt.Errorf("%s exists", final)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(part)
		}
	}()
	if err := woWriteTar(part, filepath.Base(p), entries); err != nil {
		return "", fmt.Errorf("write the tar: %w", err)
	}
	if err := woVerifyTar(part, filepath.Base(p), entries, size); err != nil {
		return "", fmt.Errorf("check the tar: %w", err)
	}
	if err := os.Rename(part, final); err != nil {
		return "", fmt.Errorf("rename the tar: %w", err)
	}
	woSyncDir(w.archive)
	return final, nil
}

func (w *woRun) prune() {
	if w.archive == "" {
		return
	}
	entries, err := os.ReadDir(w.archive)
	if err != nil {
		if !wtMissing(err) {
			w.readErr(w.archive, err)
		}
		return
	}
	for _, e := range entries {
		if w.stop() {
			return
		}
		name := e.Name()
		if !e.Type().IsRegular() || !(strings.HasSuffix(name, woTarSuffix) || strings.HasSuffix(name, woPartSuffix)) {
			continue
		}
		p := filepath.Join(w.archive, name)
		fi, ierr := e.Info()
		if ierr != nil {
			w.fail(p, ierr)
			continue
		}
		if w.now.Sub(fi.ModTime()) < woArchiveAge {
			continue
		}
		w.remove(p, fmt.Sprintf("archive of an orphan dir, %s old or more", woArchiveAge))
	}
}

type woEntry struct {
	path, rel string
	info      fs.FileInfo
	link      string
}

func (e woEntry) tarName(base string) string {
	name := base
	if e.rel != "." {
		name = base + "/" + filepath.ToSlash(e.rel)
	}
	if e.info.IsDir() {
		name += "/"
	}
	return name
}

func woWalk(dir string) (entries []woEntry, size int64, err error) {
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p != dir && d.IsDir() && d.Name() == woSkipDir {
			return filepath.SkipDir
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return rerr
		}
		e := woEntry{path: p, rel: rel, info: info}
		switch m := info.Mode(); {
		case m.IsDir():
		case m.IsRegular():
			size += info.Size()
		case m&fs.ModeSymlink != 0:
			if e.link, ierr = os.Readlink(p); ierr != nil {
				return ierr
			}
		default:
			return fmt.Errorf("%s is not a file, a dir or a link (%s)", p, m.Type())
		}
		entries = append(entries, e)
		return nil
	})
	return entries, size, err
}

func woWriteArchive(path, base string, entries []woEntry) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if err := woAddEntry(tw, base, e); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return f.Sync()
}

func woAddEntry(tw *tar.Writer, base string, e woEntry) error {
	hdr, err := tar.FileInfoHeader(e.info, e.link)
	if err != nil {
		return err
	}
	hdr.Name = e.tarName(base)
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if !e.info.Mode().IsRegular() {
		return nil
	}
	src, err := os.Open(e.path)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	n, err := io.Copy(tw, io.LimitReader(src, hdr.Size))
	if err != nil {
		return err
	}
	if n != hdr.Size {
		return fmt.Errorf("%s shrank from %d to %d bytes while diskd read it", e.path, hdr.Size, n)
	}
	return nil
}

func woVerifyArchive(path, base string, want []woEntry, size int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	count, total := 0, int64(0)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if count >= len(want) {
			return fmt.Errorf("the tar holds more than the %d entries of the walk", len(want))
		}
		if got, exp := hdr.Name, want[count].tarName(base); got != exp {
			return fmt.Errorf("entry %d is %q, want %q", count, got, exp)
		}
		n, err := io.Copy(io.Discard, tr)
		if err != nil {
			return err
		}
		if want[count].info.Mode().IsRegular() && (hdr.Size != want[count].info.Size() || n != hdr.Size) {
			return fmt.Errorf("entry %q holds %d bytes (header %d), the walk saw %d", hdr.Name, n, hdr.Size, want[count].info.Size())
		}
		total += n
		count++
	}
	if count != len(want) {
		return fmt.Errorf("the tar holds %d entries, the walk found %d", count, len(want))
	}
	if total != size {
		return fmt.Errorf("the tar holds %d bytes of files, the walk found %d", total, size)
	}
	return nil
}

func woSyncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

func woGitRegistered(mono string) ([]string, error) {
	out, err := runGit(mono, "", "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range wtParseList([]byte(out)) {
		paths = append(paths, e.path)
	}
	return paths, nil
}
