package classes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const (
	rebuildableName = "rebuildable"
	day             = 24 * time.Hour
	goCacheAge      = 5 * day
	gateCacheAge    = 7 * day
	pkgCacheAge     = 14 * day
	tempHomeAge     = day
	packAge         = day
	goEnvTimeout    = 5 * time.Second
	readBatch       = 1024
)

var gateCacheSubdirs = []string{"bun", "go-build", "nm"}

var tempPrefixes = []string{
	"ssg-",
	"wsdr-test-home-",
	"sigmashake-empty-tuning-",
	"go-build",
	"bun-",
	"apply-test-",
	"afk-grant-outbox-test-",
}

var tempKeepPrefixes = []string{"ssg-zdotdir-", "ssg-accept-judge-", "bun-node-"}

var errEnough = errors.New("enough space")

type Rebuildable struct {
	goCacheDir func(ctx context.Context) (string, error)
	uvCacheDir func(ctx context.Context) (string, error)
	tryLock    func(path string) (func(), error)
	owned      func(path string, fi os.FileInfo) bool
	inUse      func(path string) (bool, error)
	snapshot   func() (*proc.Snapshot, error)
	goos       string
}

var _ core.Class = Rebuildable{}

func (Rebuildable) Name() string { return rebuildableName }

func (c Rebuildable) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r := &rebuildRun{c: c, ctx: ctx, g: g, o: o, enough: enough, res: core.Result{Class: rebuildableName}}
	err := r.all()
	if errors.Is(err, errEnough) {
		err = nil
	}
	return r.res, err
}

type rebuildRun struct {
	c      Rebuildable
	ctx    context.Context
	g      *guard.Guard
	o      core.Options
	enough func() bool
	res    core.Result

	goDir  string
	goErr  error
	goDone bool

	snap     *proc.Snapshot
	snapErr  error
	snapDone bool
}

type unit int

const (
	unitFile unit = iota
	unitKeyDir
	unitNewest
)

type target struct {
	root  string
	age   time.Duration
	label string
	unit  unit
	match func(rel string, d os.DirEntry) bool
}

func (r *rebuildRun) all() error {
	steps := []func() error{r.goCache}
	for _, t := range r.dirTargets() {
		steps = append(steps, func() error { return r.sweep(t) })
	}
	steps = append(steps, r.tempHomes, r.packs)
	for _, step := range steps {
		if err := r.next(); err != nil {
			return err
		}
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (r *rebuildRun) next() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.enough != nil && r.enough() {
		return errEnough
	}
	return nil
}

func (r *rebuildRun) logf(format string, args ...any) {
	if r.o.Log != nil {
		fmt.Fprintf(r.o.Log, "rebuildable: "+format+"\n", args...)
	}
}

func (r *rebuildRun) removed(path, reason string, bytes int64) {
	r.res.Removed = append(r.res.Removed, core.Item{Class: rebuildableName, Path: path, Reason: reason, Bytes: bytes})
	r.res.FreedBytes += bytes
}

func (r *rebuildRun) kept(path, reason string) {
	r.res.Kept = append(r.res.Kept, core.Item{Class: rebuildableName, Path: path, Reason: reason})
}

func (r *rebuildRun) settle(path string, err error, fatal bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, guard.ErrProtected):
		if fatal {
			return err
		}
		r.kept(path, err.Error())
	case errors.Is(err, guard.ErrProtectedInterior), errors.Is(err, guard.ErrKeep),
		errors.Is(err, guard.ErrOutsideRoots), errors.Is(err, guard.ErrPartial):
		r.kept(path, err.Error())
	default:
		r.res.Errors = append(r.res.Errors, fmt.Sprintf("%s: %v", path, err))
	}
	return nil
}

func (r *rebuildRun) goCacheResolved() (string, error) {
	if !r.goDone {
		find := r.c.goCacheDir
		if find == nil {
			goos := r.c.goos
			if goos == "" {
				goos = runtime.GOOS
			}
			local := r.o.LocalAppData
			find = func(ctx context.Context) (string, error) { return goCacheDirFor(ctx, goos, local) }
		}
		ctx := r.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		r.goDir, r.goErr = find(ctx)
		r.goDone = true
	}
	return r.goDir, r.goErr
}

func (r *rebuildRun) goCache() error {
	dir, err := r.goCacheResolved()
	if err != nil {
		r.logf("skip the Go cache: %v", err)
		return nil
	}
	if dir == "" || dir == "off" || !filepath.IsAbs(dir) {
		r.logf("skip the Go cache: GOCACHE is %q", dir)
		return nil
	}
	if !isGoCacheDir(dir) {
		r.logf("skip the Go cache: no README file in %s", dir)
		return nil
	}
	if !r.o.DryRun {
		release, err := r.lockGoCache()
		if err != nil {
			return nil
		}
		defer release()
	}
	return r.sweepFiles(target{root: dir, age: goCacheAge, label: "Go build cache files", match: goCacheEntry})
}

func isGoCacheDir(dir string) bool {
	fi, err := os.Lstat(filepath.Join(dir, "README"))
	return err == nil && fi.Mode().IsRegular()
}

func (r *rebuildRun) lockGoCache() (func(), error) {
	dir := os.Getenv("BUILD_GATE_DIR")
	if dir == "" {
		dir = filepath.Join(r.o.Home, ".sigmashake", "locks")
	}
	lock := filepath.Join(dir, "gocache-prune.lock")
	try := r.c.tryLock
	if try == nil {
		try = TryLockFile
	}
	release, err := try(lock)
	switch {
	case err == nil:
		return release, nil
	case errors.Is(err, ErrLockBusy):
		r.kept(lock, "the gate is walking the Go cache now (lock busy)")
		return nil, err
	default:
		r.logf("no Go cache lock (%v). Continue without it.", err)
		return func() {}, nil
	}
}

func DefaultGoCacheDir(ctx context.Context) (string, error) {
	return goCacheDirFor(ctx, runtime.GOOS, os.Getenv("LOCALAPPDATA"))
}

func GoCacheDirFor(ctx context.Context, goos, localAppData string) (string, error) {
	return goCacheDirFor(ctx, goos, localAppData)
}

func goCacheDirFor(ctx context.Context, goos, localAppData string) (string, error) {
	dir, err := goEnvCacheDir(ctx)
	if err != nil {
		if fb := goCacheFallback(goos, localAppData); fb != "" {
			return fb, nil
		}
	}
	return dir, err
}

func goCacheFallback(goos, localAppData string) string {
	if goos != "windows" || localAppData == "" || !filepath.IsAbs(localAppData) {
		return ""
	}
	return filepath.Join(localAppData, "go-build")
}

func goEnvCacheDir(ctx context.Context) (string, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, goEnvTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, "env", "GOCACHE")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go env GOCACHE: %w", err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line), nil
}

func goCacheEntry(rel string, _ os.DirEntry) bool {
	dir, name, ok := strings.Cut(rel, "/")
	if !ok || len(dir) != 2 || !isHex(dir) || strings.Contains(name, "/") {
		return false
	}
	if !strings.HasSuffix(name, "-a") && !strings.HasSuffix(name, "-d") {
		return false
	}
	return isHex(name[:len(name)-2])
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (r *rebuildRun) dirTargets() []target {
	if r.o.Home == "" {
		r.logf("skip the gate caches and the package caches: no home dir")
		return nil
	}
	gate := filepath.Join(r.o.Home, ".sigmashake", "gate-cache")
	ts := []target{
		{root: filepath.Join(gate, "bun"), age: gateCacheAge, label: "gate cache entries", unit: unitNewest, match: entryName},
		{root: filepath.Join(gate, "go-build"), age: gateCacheAge, label: "gate cache files", match: goCacheEntry},
		{root: filepath.Join(gate, "nm"), age: gateCacheAge, label: "gate cache entries", unit: unitKeyDir, match: nmKey},
	}
	goos := r.c.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	ts = append(ts, packageCaches(goos, r.o.Home, r.o.LocalAppData)...)
	ts = append(ts, r.movedUVCaches(ts)...)
	return append(ts, r.dockerGoCaches()...)
}

func (r *rebuildRun) movedUVCaches(have []target) []target {
	goCache, _ := r.goCacheResolved()
	var ts []target
	for _, dir := range UVCacheDirs(r.ctx, goCache, r.c.uvCacheDir, r.o.Home, r.o.Mono) {
		dup := false
		for _, t := range have {
			dup = dup || filepath.Clean(t.root) == dir
		}
		if !dup {
			ts = append(ts, uvTarget(dir))
		}
	}
	return ts
}

func DockerGoCacheRoot(home string) string {
	base := os.Getenv("XDG_CACHE_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "sigmashake", "docker-go")
}

func (r *rebuildRun) dockerGoCaches() []target {
	goCache, _ := r.goCacheResolved()
	var ts []target
	for _, root := range DockerGoCacheRoots(r.o.Home, goCache, r.o.Mono) {
		ts = append(ts, r.dockerGoCachesIn(root)...)
	}
	return ts
}

func (r *rebuildRun) dockerGoCachesIn(root string) []target {
	ents, err := os.ReadDir(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			r.res.Errors = append(r.res.Errors, fmt.Sprintf("%s: %v", root, err))
		}
		return nil
	}
	var ts []target
	for _, e := range ents {
		dir := filepath.Join(root, e.Name(), "gobuild")
		if !e.Type().IsDir() || !isGoCacheDir(dir) {
			continue
		}
		ts = append(ts, target{root: dir, age: goCacheAge, label: "docker Go build cache files", match: goCacheEntry})
	}
	return ts
}

func packageCaches(goos, home, localAppData string) []target {
	bun := target{root: filepath.Join(home, ".bun", "install", "cache"), label: "package cache entries", unit: unitNewest, match: entryName}
	npm := target{root: filepath.Join(home, ".npm", "_cacache"), label: "package cache files"}
	uv := uvTarget(filepath.Join(home, ".cache", "uv"))
	if goos == "windows" {
		local := localAppData
		if local == "" || !filepath.IsAbs(local) {
			local = filepath.Join(home, "AppData", "Local")
		}
		npm.root = filepath.Join(local, "npm-cache", "_cacache")
		uv.root = filepath.Join(local, "uv", "cache")
	}
	out := []target{bun, npm, uv}
	for i := range out {
		out[i].age = pkgCacheAge
	}
	return out
}

func entryName(name string, _ os.DirEntry) bool {
	return !strings.HasPrefix(name, ".") && name != "CACHEDIR.TAG"
}

func nmKey(name string, d os.DirEntry) bool {
	return d.IsDir() && isHex(name)
}

func (r *rebuildRun) sweep(t target) error {
	if t.unit == unitFile {
		return r.sweepFiles(t)
	}
	return r.sweepEntries(t)
}

func (r *rebuildRun) rootDir(root string) bool {
	fi, err := os.Lstat(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			r.res.Errors = append(r.res.Errors, fmt.Sprintf("%s: %v", root, err))
		}
		return false
	}
	if !fi.IsDir() {
		r.kept(root, "not a directory")
		return false
	}
	return true
}

func (r *rebuildRun) sweepFiles(t target) error {
	if !r.rootDir(t.root) {
		return nil
	}
	freed, skipped, err := r.g.RemoveFilesOlderCtx(r.ctx, t.root, t.age, r.o.Now, t.match)
	if freed > 0 {
		r.removed(t.root, fmt.Sprintf("%s older than %d d", t.label, int(t.age/day)), freed)
	}
	if skipped > 0 {
		r.kept(t.root, fmt.Sprintf("%d protected files stay", skipped))
	}
	return r.settle(t.root, err, true)
}

func (r *rebuildRun) sweepEntries(t target) error {
	if !r.rootDir(t.root) {
		return nil
	}
	if err := r.g.Check(t.root); err != nil {
		return r.settle(t.root, err, true)
	}
	ents, err := os.ReadDir(t.root)
	if err != nil {
		r.res.Errors = append(r.res.Errors, fmt.Sprintf("%s: %v", t.root, err))
		return nil
	}
	s := &entrySweep{t: t, cutoff: r.o.Now.Add(-t.age)}
	defer func() {
		if s.n > 0 {
			r.removed(t.root, fmt.Sprintf("%d %s older than %d d", s.n, t.label, int(t.age/day)), s.freed)
		}
	}()
	for _, e := range ents {
		if err := r.sweepEntry(s, e); err != nil {
			return err
		}
	}
	return nil
}

type entrySweep struct {
	t      target
	cutoff time.Time
	freed  int64
	n      int
}

func (r *rebuildRun) sweepEntry(s *entrySweep, e os.DirEntry) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if !s.t.wants(e) {
		return nil
	}
	p := filepath.Join(s.t.root, e.Name())
	old, err := r.entryOld(s.t.unit, p, s.cutoff)
	if err != nil {
		return r.entryUnreadable(p, err)
	}
	if !old {
		return nil
	}
	f, err := r.g.RemoveTreeCtx(r.ctx, p)
	if entryFreed(f, err) {
		s.freed += f
		s.n++
	}
	return r.settleStep(p, err)
}

func (t target) wants(e os.DirEntry) bool {
	return t.match == nil || t.match(e.Name(), e)
}

func (r *rebuildRun) entryUnreadable(p string, err error) error {
	if cerr := r.ctx.Err(); cerr != nil {
		return cerr
	}
	r.kept(p, "cannot read the entry: "+err.Error())
	return nil
}

func entryFreed(f int64, err error) bool {
	return countsFreed(err) && (f > 0 || err == nil || errors.Is(err, guard.ErrPartial))
}

func (r *rebuildRun) satisfied() bool {
	return r.enough != nil && r.enough()
}

func (r *rebuildRun) settleStep(p string, err error) error {
	if err := r.settle(p, err, false); err != nil {
		return err
	}
	if r.satisfied() {
		return errEnough
	}
	return nil
}

func (r *rebuildRun) entryOld(u unit, p string, cutoff time.Time) (bool, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return false, err
	}
	if u == unitKeyDir || !fi.IsDir() {
		return fi.ModTime().Before(cutoff), nil
	}
	return r.allOlder(p, cutoff)
}

func (r *rebuildRun) allOlder(p string, cutoff time.Time) (bool, error) {
	old := true
	err := filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.ModTime().Before(cutoff) {
			old = false
			return fs.SkipAll
		}
		return nil
	})
	return old && err == nil, err
}

func tempHomeName(name string) bool {
	if tempKeepName(name) {
		return false
	}
	for _, p := range tempPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return goTestUpperName(name) || goTestTempName(name)
}

func tempKeepName(name string) bool {
	for _, p := range tempKeepPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return ssgSocketDirName(name)
}

func ssgSocketDirName(name string) bool {
	rest, ok := strings.CutPrefix(name, "ssg-")
	uid, _, found := strings.Cut(rest, "-")
	return ok && found && uid != "" && strings.Trim(uid, "0123456789") == ""
}

func goTestUpperName(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	return ok && rest != "" && ((rest[0] >= 'A' && rest[0] <= 'Z') || rest[0] == '_')
}

func goTestTempName(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	if !ok || rest == "" || (rest[0] >= 'a' && rest[0] <= 'z') || !allNameChars(rest) {
		return false
	}
	body := strings.TrimRight(rest, "0123456789")
	return body != "" && body != rest
}

func allNameChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isNameChar(s[i]) {
			return false
		}
	}
	return true
}

func isNameChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

func (r *rebuildRun) tempHomes() error {
	seen := map[string]bool{}
	for _, dir := range r.o.TempDirs {
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if err := r.tempDir(dir); err != nil {
			return err
		}
	}
	return nil
}

func tempNames(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	for {
		ents, err := f.ReadDir(readBatch)
		for _, e := range ents {
			if e.IsDir() && tempHomeName(e.Name()) {
				names = append(names, e.Name())
			}
		}
		if errors.Is(err, io.EOF) {
			return names, nil
		}
		if err != nil {
			return names, err
		}
	}
}

func (r *rebuildRun) cwdUnder(p string) (bool, error) {
	if !r.snapDone {
		take := r.c.snapshot
		if take == nil {
			take = proc.TakeOpen
		}
		r.snap, r.snapErr = take()
		r.snapDone = true
	}
	if r.snapErr != nil {
		return false, r.snapErr
	}
	return r.snap.Under(p), nil
}

func (r *rebuildRun) busy(p string) string {
	check := r.c.inUse
	if check == nil {
		check = r.cwdUnder
	}
	used, err := check(p)
	switch {
	case errors.Is(err, proc.ErrUnsupported):
		return ""
	case err != nil:
		return "cannot list the working directories and open files of processes: " + err.Error()
	case used:
		return "a live process has its working directory, its program or an open file inside"
	}
	return ""
}

const (
	vetWorkers = 64
	vetChunk   = 256
)

func forEachParallel(n int, fn func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < min(vetWorkers, n); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
}

func stillOld(p string, probe os.FileInfo, cutoff time.Time) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir() && os.SameFile(probe, fi) && fi.ModTime().Before(cutoff)
}

func countsFreed(err error) bool {
	return err == nil || errors.Is(err, guard.ErrPartial) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

type tempProbe struct {
	fi  os.FileInfo
	vet error
}

func (r *rebuildRun) probeTemp(dir string, names []string, cutoff time.Time) []tempProbe {
	probes := make([]tempProbe, len(names))
	forEachParallel(len(names), func(i int) {
		p := filepath.Join(dir, names[i])
		fi, err := os.Lstat(p)
		if err != nil || !fi.IsDir() || !fi.ModTime().Before(cutoff) {
			return
		}
		if !os.SameFile(fi, fi) {
			return
		}
		probes[i] = tempProbe{fi: fi, vet: r.g.VetTree(r.ctx, p, nil)}
	})
	return probes
}

type tempSweep struct {
	dir    string
	cutoff time.Time
	owned  func(path string, fi os.FileInfo) bool
}

func (r *rebuildRun) tempDir(dir string) error {
	names := r.tempList(dir)
	owned := r.c.owned
	if owned == nil {
		owned = ownedByMe
	}
	ts := tempSweep{dir: dir, cutoff: r.o.Now.Add(-tempHomeAge), owned: owned}
	for start := 0; start < len(names); start += vetChunk {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		chunk := names[start:min(start+vetChunk, len(names))]
		if err := r.tempChunk(ts, chunk); err != nil {
			return err
		}
	}
	return nil
}

func (r *rebuildRun) tempList(dir string) []string {
	names, err := tempNames(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.res.Errors = append(r.res.Errors, fmt.Sprintf("%s: %v", dir, err))
	}
	return names
}

func (r *rebuildRun) tempChunk(ts tempSweep, chunk []string) error {
	probes := r.probeTemp(ts.dir, chunk, ts.cutoff)
	for i, name := range chunk {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if err := r.tempCandidate(ts, filepath.Join(ts.dir, name), probes[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *rebuildRun) tempCandidate(ts tempSweep, p string, pr tempProbe) error {
	if pr.fi == nil || !ts.owned(p, pr.fi) {
		return nil
	}
	if why := r.busy(p); why != "" {
		r.kept(p, why)
		return nil
	}
	if !r.o.DryRun && !stillOld(p, pr.fi, ts.cutoff) {
		return nil
	}
	return r.removeProbed(p, pr)
}

func (r *rebuildRun) removeProbed(p string, pr tempProbe) error {
	var freed int64
	err := pr.vet
	if err == nil {
		freed, err = r.g.RemoveTreeCtx(r.ctx, p)
	}
	if countsFreed(err) && (freed > 0 || err == nil) {
		r.removed(p, "test temp dir older than 1 d", freed)
	}
	return r.settleStep(p, err)
}

func (r *rebuildRun) packs() error {
	dir, ok := r.packDir()
	if !ok {
		return nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		r.res.Errors = append(r.res.Errors, fmt.Sprintf("%s: %v", dir, err))
		return nil
	}
	cutoff := r.o.Now.Add(-packAge)
	for _, e := range ents {
		if !abortedPackName(e) {
			continue
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if err := r.packEntry(filepath.Join(dir, e.Name()), cutoff); err != nil {
			return err
		}
	}
	return nil
}

func (r *rebuildRun) packDir() (string, bool) {
	if r.o.Mono == "" {
		return "", false
	}
	dir := filepath.Join(r.o.Mono, ".git", "objects", "pack")
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", false
	}
	return dir, true
}

func abortedPackName(e os.DirEntry) bool {
	name := e.Name()
	return e.Type().IsRegular() && (strings.HasPrefix(name, "tmp_pack_") || strings.HasPrefix(name, "tmp_idx_"))
}

func (r *rebuildRun) packEntry(p string, cutoff time.Time) error {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || !fi.ModTime().Before(cutoff) {
		return nil
	}
	freed, err := r.g.RemoveTreeCtx(r.ctx, p)
	if err == nil {
		r.removed(p, "aborted git pack older than 1 d", freed)
	}
	return r.settleStep(p, err)
}
