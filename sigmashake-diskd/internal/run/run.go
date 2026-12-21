package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/sigmashakeinc/diskd/internal/classes"
	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/volume"
)

const (
	Cooldown        = 30 * time.Minute
	RetryAfterEmpty = 15 * time.Minute
	SweepEvery      = 6 * time.Hour
	RoutineEvery    = time.Hour
	ClassTimeout    = 10 * time.Minute
	enoughTTL       = 5 * time.Second
	keptCap         = 50
)

const (
	ExitOK    = 0
	ExitFail  = 1
	ExitAbort = 2
	ExitUsage = 64
	ExitBusy  = 75
)

const (
	ModeForce    = "force"
	ModeBelow    = "below-floor"
	ModeCooldown = "cooldown"
	ModeSweep    = "sweep"
	ModeRoutine  = "routine"
	ModeOK       = "ok"
	ModeLiveSkip = "live-skip"
)

var (
	ErrBusy     = errors.New("another diskd run holds the lock")
	ErrDenylist = errors.New("the denylist cannot be used")
)

func ExitCode(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, ErrBusy):
		return ExitBusy
	case errors.Is(err, ErrRunID):
		return ExitUsage
	case errors.Is(err, ErrDenylist), errors.Is(err, guard.ErrProtected):
		return ExitAbort
	}
	return ExitFail
}

type Config struct {
	Mono            string
	Home            string
	Scratch         string
	RunScratch      string
	RunScratchAge   time.Duration
	VarTmp          string
	VarTmpAge       time.Duration
	OptIn           []string
	Only            []string
	RunID           string
	OrphanArchive   string
	LocalAppData    string
	TempDirs        []string
	Repos           []string
	Holds           []core.Hold
	Deny            *guard.Denylist
	Routine         bool
	PitstopOptional bool
	DryRun          bool
	Force           bool
	KeptSizeBudget  time.Duration
	Now             time.Time
	StateDir        string
	Log             io.Writer
	Debug           io.Writer
	AlertPost       func(ctx context.Context, subject, body string) error

	stat         func(string) (volume.Usage, error)
	ordered      []core.Class
	runScope     []core.Class
	sweep        core.Class
	sweepExtra   []core.Class
	goCache      func(context.Context) string
	uvCaches     func(ctx context.Context, goCache string) []string
	pitstop      func(context.Context) string
	wallClock    func() time.Time
	classTimeout time.Duration
	sizeOf       func(ctx context.Context, path string) (int64, error)
	measure      func(ctx context.Context, path string) (n int64, complete bool, err error)
}

type VolumeReport struct {
	ID         string `json:"id"`
	Path       string `json:"path"`
	Roots      int    `json:"roots"`
	TotalBytes uint64 `json:"totalBytes"`
	FloorBytes uint64 `json:"floorBytes"`
	FreeBefore uint64 `json:"freeBefore"`
	FreeAfter  uint64 `json:"freeAfter"`
	Below      bool   `json:"below"`
}

type ClassReport struct {
	Name        string      `json:"name"`
	Sweep       bool        `json:"sweep"`
	Volume      string      `json:"volume,omitempty"`
	Removed     []core.Item `json:"removed"`
	Kept        []core.Item `json:"kept"`
	KeptDropped int         `json:"keptDropped"`
	KeptCount   int         `json:"keptCount"`
	KeptBytes   int64       `json:"keptBytes"`
	KeptUnsized int         `json:"keptUnsized"`
	FreedBytes  int64       `json:"freedBytes"`
	Errors      []string    `json:"errors,omitempty"`
	ElapsedMs   int64       `json:"elapsedMs"`
}

type Report struct {
	Mode       string         `json:"mode"`
	DryRun     bool           `json:"dryRun"`
	Force      bool           `json:"force"`
	StartedAt  time.Time      `json:"startedAt"`
	Volumes    []VolumeReport `json:"volumes"`
	Classes    []ClassReport  `json:"classes"`
	FreedBytes int64          `json:"freedBytes"`
	Errors     []string       `json:"errors,omitempty"`
}

func (c Config) normalize() (Config, error) {
	if err := c.checkRoots(); err != nil {
		return c, err
	}
	return c.withDefaults(), nil
}

func (c Config) checkRoots() error {
	if c.Home == "" || !filepath.IsAbs(c.Home) {
		return fmt.Errorf("run: Home %q is not an absolute path", c.Home)
	}
	if c.Mono == "" && c.Deny != nil {
		return nil
	}
	if c.Mono == "" || !filepath.IsAbs(c.Mono) {
		return fmt.Errorf("run: Mono %q is not an absolute path", c.Mono)
	}
	return nil
}

func (c Config) withDefaults() Config {
	if c.Now.IsZero() {
		c.Now = time.Now()
	}
	if c.StateDir == "" {
		c.StateDir = DefaultStateDir(c.Home)
	}
	if c.OrphanArchive == "" && c.Mono != "" {
		c.OrphanArchive = DefaultOrphanArchive(c.Home, c.RunScratch)
	}
	if c.stat == nil {
		c.stat = volume.Stat
	}
	if c.ordered == nil {
		c.ordered = classes.Ordered()
		if c.Mono == "" {
			c.ordered = monoFree(c.ordered)
		}
	}
	if c.sweep == nil {
		c.sweep = classes.Sweep()
		if c.sweepExtra == nil {
			c.sweepExtra = classes.SweepExtra()
		}
	}
	if c.goCache == nil {
		local := c.LocalAppData
		c.goCache = func(ctx context.Context) string { return goCacheDir(ctx, runtime.GOOS, local) }
	}
	if c.uvCaches == nil {
		c.uvCaches = func(ctx context.Context, goCache string) []string { return uvCacheDirs(ctx, c, goCache) }
	}
	return c.withPitstopDefaults()
}

func (c Config) withPitstopDefaults() Config {
	if c.pitstop == nil {
		optional := c.PitstopOptional
		c.pitstop = func(ctx context.Context) string { return pitstopReason(ctx, PitstopURL, optional) }
	}
	if c.wallClock == nil {
		c.wallClock = time.Now
	}
	if c.classTimeout == 0 {
		c.classTimeout = ClassTimeout
	}
	return c
}

func Tick(ctx context.Context, cfg Config) (Report, error) {
	if cfg.RunID != "" {
		return Report{}, fmt.Errorf("%w: a pass with a work id is the run scope. Use RunScope", ErrRunID)
	}
	c, err := cfg.normalize()
	if err != nil {
		return Report{}, err
	}
	rep := Report{DryRun: c.DryRun, Force: c.Force, StartedAt: c.Now}
	var dropped []string
	c.TempDirs, dropped = safeTempDirs(c)
	rep.Errors = append(rep.Errors, dropped...)
	c.VarTmp, dropped = safeVarTmp(c)
	rep.Errors = append(rep.Errors, dropped...)
	deny, err := c.denylist()
	if err != nil {
		return rep, fmt.Errorf("%w: %v", ErrDenylist, err)
	}
	deny = deny.WithTempScope(tempScopeDirs(c))
	if !c.DryRun {
		release, err := lockRun(c.StateDir)
		if err != nil {
			return rep, err
		}
		defer release()
	}
	st := loadStateOrReset(c.StateDir, &rep)
	goCache := c.goCache(ctx)
	roots := buildRoots(c, goCache, c.uvCaches(ctx, goCache)...)
	groups, usage, err := volume.GroupFunc(roots, c.stat)
	if err != nil {
		return rep, fmt.Errorf("measure the volumes: %w", err)
	}
	w := &worker{c: c, deny: deny, rep: &rep, usage: usage, groups: groups}
	ids, below := w.reportVolumes()
	all := below
	rep.Mode, below = chooseMode(c, st, below, w.urgent(below))
	below = w.gateLive(ctx, below)
	partial, runErr := w.tickPass(ctx, ids, all, below, roots, &st)
	w.finishKept(ctx)
	w.measureAfter(&rep)
	sumFreed(&rep)
	if c.DryRun {
		return rep, runErr
	}
	st.Alerts = w.raiseAlerts(ctx, st.Alerts)
	return rep, saveRun(c, st, rep, partial, runErr)
}

func (w *worker) tickPass(ctx context.Context, ids, all, below, roots []string, st *State) (partial bool, runErr error) {
	partial = w.rep.Mode == ModeBelow && len(below) < len(all)
	runErr = w.runMode(ctx, below, roots, st)
	if runErr == nil {
		runErr = w.sweepOthers(ctx, ids, all, st)
	}
	if runErr == nil {
		runErr = w.routineOthers(ctx, ids, all, st)
	}
	return partial, runErr
}

func sumFreed(rep *Report) {
	for _, cr := range rep.Classes {
		rep.FreedBytes += cr.FreedBytes
	}
}

func loadStateOrReset(dir string, rep *Report) State {
	st, _, err := LoadState(dir)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		return State{}
	}
	return st
}

func chooseMode(c Config, st State, below, urgent []string) (string, []string) {
	if c.Force {
		return ModeForce, below
	}
	if len(below) > 0 {
		return chooseModeBelow(c, st, below, urgent)
	}
	return chooseModeAbove(c, st, below)
}

func chooseModeBelow(c Config, st State, below, urgent []string) (string, []string) {
	switch {
	case c.Now.Sub(st.LastBelowRun) >= Cooldown:
		return ModeBelow, below
	case len(urgent) > 0:
		return ModeBelow, urgent
	}
	return ModeCooldown, below
}

func chooseModeAbove(c Config, st State, below []string) (string, []string) {
	switch {
	case c.Routine && routineDue(c.Now, st):
		return ModeRoutine, below
	case c.Routine:
		return ModeOK, below
	case c.Now.Sub(st.LastSweep) >= SweepEvery:
		return ModeSweep, below
	}
	return ModeOK, below
}

func routineDue(now time.Time, st State) bool { return now.Sub(st.LastRoutineRun) >= RoutineEvery }

func (w *worker) urgent(below []string) []string {
	var out []string
	for _, id := range below {
		if u := w.usage[id]; u.Free < volume.Floor(u.Total)/emergencyDivisor {
			out = append(out, id)
		}
	}
	return out
}

func (c Config) denylist() (*guard.Denylist, error) {
	if c.Deny != nil {
		return c.Deny, nil
	}
	return guard.LoadDenylist(filepath.Join(c.Mono, "scripts", "lib", "disk-guard.denylist"))
}

func monoFree(list []core.Class) []core.Class {
	return slices.DeleteFunc(slices.Clone(list), func(cl core.Class) bool {
		return !slices.Contains(classes.MonoFreeClasses, cl.Name())
	})
}

func (c Config) pick(list []core.Class) []core.Class {
	if len(c.Only) == 0 {
		return list
	}
	return slices.DeleteFunc(slices.Clone(list), func(cl core.Class) bool { return !slices.Contains(c.Only, cl.Name()) })
}

func (w *worker) runMode(ctx context.Context, below, roots []string, st *State) error {
	switch w.rep.Mode {
	case ModeForce:
		return w.force(ctx, roots)
	case ModeBelow:
		return w.belowFloor(ctx, below)
	case ModeSweep:
		err := w.sweepRun(ctx, roots)
		stampSweep(ctx, st, w.c.Now)
		return err
	case ModeRoutine:
		err := w.force(ctx, roots)
		stampRoutine(ctx, st, w.c.Now)
		return err
	}
	return nil
}

func (w *worker) routineOthers(ctx context.Context, ids, all []string, st *State) error {
	if w.c.Force || !w.c.Routine || len(all) == 0 || !routineDue(w.c.Now, *st) {
		return nil
	}
	if !w.c.DryRun && w.livePause(ctx) != "" {
		return nil
	}
	var ok []string
	for _, id := range ids {
		if !slices.Contains(all, id) {
			ok = append(ok, w.groups[id]...)
		}
	}
	if len(ok) == 0 {
		return nil
	}
	err := w.force(ctx, ok)
	stampRoutine(ctx, st, w.c.Now)
	return err
}

func stampRoutine(ctx context.Context, st *State, now time.Time) {
	if ctx.Err() == nil {
		st.LastRoutineRun = now
	}
}

func (w *worker) sweepOthers(ctx context.Context, ids, below []string, st *State) error {
	if w.c.Force || w.c.Routine || len(below) == 0 || w.c.Now.Sub(st.LastSweep) < SweepEvery {
		return nil
	}
	if !w.c.DryRun && w.livePause(ctx) != "" {
		return nil
	}
	var ok []string
	for _, id := range ids {
		if !slices.Contains(below, id) {
			ok = append(ok, w.groups[id]...)
		}
	}
	if len(ok) == 0 {
		return nil
	}
	err := w.sweepRun(ctx, ok)
	stampSweep(ctx, st, w.c.Now)
	return err
}

func (w *worker) reportVolumes() (ids, below []string) {
	ids = slices.Sorted(maps.Keys(w.usage))
	for _, id := range ids {
		u := w.usage[id]
		floor := volume.Floor(u.Total)
		vr := VolumeReport{
			ID: id, Path: u.Path, Roots: len(w.groups[id]), TotalBytes: u.Total,
			FloorBytes: floor, FreeBefore: u.Free, FreeAfter: u.Free,
			Below: u.Total > 0 && u.Free < floor,
		}
		if u.Total == 0 {
			w.rep.Errors = append(w.rep.Errors, fmt.Sprintf("volume %s reports a size of 0, so diskd does not judge it", id))
		}
		if vr.Below {
			below = append(below, id)
		}
		w.rep.Volumes = append(w.rep.Volumes, vr)
	}
	return ids, below
}

func saveRun(c Config, st State, rep Report, partial bool, runErr error) error {
	st.LastRun = c.Now
	if rep.Mode == ModeBelow && !partial {
		st.LastBelowRun = c.Now
		if belowFreed(rep) <= 0 {
			st.LastBelowRun = c.Now.Add(-(Cooldown - RetryAfterEmpty))
		}
	}
	st.Mode = rep.Mode
	st.Volumes = nil
	for _, v := range rep.Volumes {
		st.Volumes = append(st.Volumes, VolumeState{
			ID: v.ID, TotalBytes: v.TotalBytes, FloorBytes: v.FloorBytes, FreeBefore: v.FreeBefore, FreeAfter: v.FreeAfter,
		})
	}
	st.FreedByClass = map[string]int64{}
	st.Errors = append([]string(nil), rep.Errors...)
	for _, cr := range rep.Classes {
		st.FreedByClass[cr.Name] += cr.FreedBytes
		st.Errors = append(st.Errors, cr.Errors...)
	}
	st.ExitCode = ExitCode(runErr)
	if werr := writeState(c.StateDir, st); werr != nil {
		return errors.Join(runErr, fmt.Errorf("write the state file: %w", werr))
	}
	return runErr
}

func belowFreed(rep Report) int64 {
	var n int64
	for _, cr := range rep.Classes {
		if cr.Volume != "" {
			n += cr.FreedBytes
		}
	}
	return n
}

func stampSweep(ctx context.Context, st *State, now time.Time) {
	if ctx.Err() == nil {
		st.LastSweep = now
	}
}

func lockRun(stateDir string) (func(), error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create the state dir: %w", err)
	}
	return acquire(filepath.Join(stateDir, "run.lock"))
}

type worker struct {
	c        Config
	deny     *guard.Denylist
	rep      *Report
	usage    map[string]volume.Usage
	groups   map[string][]string
	asked    bool
	pause    string
	fullKept []fullKept
}

type fullKept struct {
	class int
	items []core.Item
}

func (w *worker) options() core.Options {
	return core.Options{
		DryRun: w.c.DryRun, Now: w.c.Now, Home: w.c.Home, Mono: w.c.Mono,
		TempDirs: w.c.TempDirs, Scratch: w.c.Scratch, RunScratch: w.c.RunScratch, RunScratchAge: w.c.RunScratchAge,
		VarTmp: w.c.VarTmp, VarTmpAge: w.c.VarTmpAge, OptIn: w.c.OptIn,
		OrphanArchive: w.c.OrphanArchive, LocalAppData: w.c.LocalAppData, RunID: w.c.RunID,
		Log: w.c.Log, Debug: w.c.Debug,
		StateDir: w.c.StateDir, Repos: w.c.Repos, Holds: w.c.Holds,
	}
}

func (w *worker) force(ctx context.Context, roots []string) error {
	g := guard.New(w.deny, roots, w.c.DryRun, w.c.Log)
	never := func() bool { return false }
	for _, cl := range w.c.pick(w.c.ordered) {
		if err := w.runClass(ctx, cl, g, never, false, ""); err != nil {
			return err
		}
	}
	return nil
}

func (w *worker) sweepRun(ctx context.Context, roots []string) error {
	g := guard.New(w.deny, roots, w.c.DryRun, w.c.Log)
	never := func() bool { return false }
	list := append([]core.Class{w.c.sweep}, w.c.sweepExtra...)
	if w.c.Mono == "" {
		list = monoFree(list)
	}
	list = w.c.pick(list)
	for _, cl := range list {
		if err := w.runClass(ctx, cl, g, never, true, ""); err != nil {
			return err
		}
	}
	return nil
}

func (w *worker) belowFloor(ctx context.Context, below []string) error {
	for _, id := range below {
		u := w.usage[id]
		g := guard.New(w.deny, w.groups[id], w.c.DryRun, w.c.Log)
		en := &enoughCheck{
			stat: w.c.stat, paths: w.groups[id], floor: volume.Floor(u.Total),
			clock: w.c.wallClock,
		}
		var offset int64
		if w.c.DryRun {
			en.extra = func() int64 { return g.Freed() + offset }
		}
		for _, cl := range w.c.pick(w.c.ordered) {
			if en.check(true) {
				break
			}
			before, seen := g.Freed(), len(w.rep.Classes)
			if err := w.runClass(ctx, cl, g, func() bool { return en.check(false) }, false, id); err != nil {
				return err
			}
			if w.c.DryRun && len(w.rep.Classes) > seen {
				offset += max(w.rep.Classes[seen].FreedBytes-(g.Freed()-before), 0)
			}
		}
	}
	return nil
}

func (w *worker) runClass(ctx context.Context, cl core.Class, g *guard.Guard, enough func() bool, sweep bool, vol string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, w.c.classTimeout)
	defer cancel()
	began := time.Now()
	o := w.options()
	if vol != "" {
		o.VolumeRoots = w.groups[vol]
	}
	res, err := cl.Run(cctx, g, o, enough)
	if vol != "" {
		res.Kept = slices.DeleteFunc(res.Kept, func(it core.Item) bool { return w.onOtherVolume(it.Path, vol) })
	}
	ran := time.Since(began)
	cr := ClassReport{
		ElapsedMs: ran.Milliseconds(),
		Name:      cl.Name(), Sweep: sweep, Volume: vol,
		Removed: res.Removed, Kept: res.Kept, FreedBytes: res.FreedBytes, Errors: res.Errors,
	}
	cr.KeptCount = len(cr.Kept)
	if err != nil {
		cr.Errors = append(cr.Errors, err.Error())
	}
	w.rep.Classes = append(w.rep.Classes, cr)
	w.fullKept = append(w.fullKept, fullKept{class: len(w.rep.Classes) - 1, items: res.Kept})
	if errors.Is(err, guard.ErrProtected) || ctx.Err() != nil {
		return err
	}
	return nil
}

func (w *worker) onOtherVolume(path, vol string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	u, err := w.c.stat(path)
	return err == nil && u.ID != "" && u.ID != vol
}

func (w *worker) measureAfter(rep *Report) {
	for i := range rep.Volumes {
		u, err := statAny(w.c.stat, w.groups[rep.Volumes[i].ID])
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("measure %s after the run: %v", rep.Volumes[i].Path, err))
			continue
		}
		rep.Volumes[i].FreeAfter = u.Free
	}
}

func statAny(stat func(string) (volume.Usage, error), paths []string) (volume.Usage, error) {
	err := errors.New("the volume has no root")
	for _, p := range paths {
		u, serr := stat(p)
		if serr == nil {
			return u, nil
		}
		err = serr
	}
	return volume.Usage{}, err
}

type enoughCheck struct {
	stat  func(string) (volume.Usage, error)
	paths []string
	floor uint64
	clock func() time.Time
	extra func() int64

	at   time.Time
	free uint64
	ok   bool
}

func (e *enoughCheck) check(fresh bool) bool {
	now := e.clock()
	if fresh || !e.ok || now.Sub(e.at) >= enoughTTL {
		u, err := statAny(e.stat, e.paths)
		if err != nil {
			e.ok = false
			return false
		}
		e.at, e.free, e.ok = now, u.Free, true
	}
	free := e.free
	if e.extra != nil {
		free += uint64(max(e.extra(), 0))
	}
	return free >= e.floor
}
