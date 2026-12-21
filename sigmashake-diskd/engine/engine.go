package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/run"
)

//go:embed disk-guard.denylist
var embeddedDenylist []byte

const (
	ModeOff       = "off"
	ModeIdle      = "idle"
	ModeRoutine   = "routine"
	ModeEmergency = "emergency"
	ModeManual    = "manual"
	ModeCooldown  = "cooldown"
	ModeLiveSkip  = "live-skip"
)

var ErrLocked = run.ErrBusy

var runTick = run.Tick

const lastReportFile = "engine-last.json"

type Options struct {
	Home                     string
	Mono                     string
	Apply                    bool
	Log, Debug               io.Writer
	Now                      func() time.Time
	Repos                    []string
	RunScratchAge, VarTmpAge time.Duration
	Alert                    func(ctx context.Context, subject, body string) error
	Holds                    []WorktreeHold
}

type Report struct {
	Mode         string           `json:"mode"`
	StartedAt    time.Time        `json:"startedAt"`
	DurationMs   int64            `json:"durationMs"`
	FreedBytes   int64            `json:"freedBytes"`
	Removed      int              `json:"removed"`
	Archived     int              `json:"archived"`
	Kept         int              `json:"kept"`
	Errors       int              `json:"errors"`
	FreedByClass map[string]int64 `json:"freedByClass"`
	Version      string           `json:"version"`
}

func Tick(ctx context.Context, o Options) (Report, error) {
	start := time.Now()
	rep := Report{Mode: ModeOff, StartedAt: o.now(), Version: Version()}
	sw, err := ReadSwitch(o.Home)
	if err != nil || !sw.Enabled {
		rep.DurationMs = time.Since(start).Milliseconds()
		return rep, err
	}
	return o.pass(ctx, start, false)
}

func Run(ctx context.Context, o Options) (Report, error) {
	return o.pass(ctx, time.Now(), true)
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o Options) pass(ctx context.Context, start time.Time, manual bool) (Report, error) {
	cfg, err := o.config(manual)
	if err != nil {
		return Report{Mode: ModeOff, StartedAt: o.now(), Version: Version()}, err
	}
	r, err := runTick(ctx, cfg)
	rep := summarize(r)
	rep.DurationMs = time.Since(start).Milliseconds()
	if o.Apply && ranPass(rep.Mode) {
		if werr := writeLast(o.Home, rep); werr != nil && err == nil {
			err = fmt.Errorf("write the report of the run: %w", werr)
		}
	}
	return rep, err
}

func ranPass(mode string) bool {
	return mode == ModeRoutine || mode == ModeEmergency || mode == ModeManual
}

func (o Options) config(manual bool) (run.Config, error) {
	if o.Home == "" || !filepath.IsAbs(o.Home) {
		return run.Config{}, fmt.Errorf("engine: Home %q is not an absolute path", o.Home)
	}
	if o.Mono != "" && !filepath.IsAbs(o.Mono) {
		return run.Config{}, fmt.Errorf("engine: Mono %q is not an absolute path", o.Mono)
	}
	isDir := func(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
	cfg := run.Config{
		Mono: o.Mono, Home: o.Home, Repos: o.Repos,
		TempDirs: run.DefaultTempDirs(runtime.GOOS, os.TempDir()), LocalAppData: os.Getenv("LOCALAPPDATA"),
		DryRun: !o.Apply, Force: manual, Routine: !manual, PitstopOptional: o.Mono == "",
		Now: o.now(), Log: o.Log, Debug: o.Debug, AlertPost: o.Alert, Holds: o.Holds,
	}
	if sw, err := ReadSwitch(o.Home); err == nil {
		cfg.OptIn = sw.OptIn
	}
	if o.Mono != "" {
		cfg.Scratch = run.DefaultScratch(o.Home, isDir)
		cfg.RunScratch = run.DefaultRunScratch(runtime.GOOS, o.Home, isDir)
		cfg.VarTmp = run.DefaultVarTmp(runtime.GOOS, isDir)
		cfg.RunScratchAge, cfg.VarTmpAge = o.RunScratchAge, o.VarTmpAge
	} else {
		deny, err := guard.ParseDenylist("the denylist of the engine", embeddedDenylist)
		if err != nil {
			return cfg, err
		}
		cfg.Deny = deny
	}
	return cfg, nil
}

func summarize(r run.Report) Report {
	rep := Report{Mode: modeOf(r.Mode), StartedAt: r.StartedAt, FreedBytes: r.FreedBytes, Errors: len(r.Errors), Version: Version(),
		FreedByClass: map[string]int64{}}
	for _, cr := range r.Classes {
		rep.FreedByClass[cr.Name] += max(cr.FreedBytes, 0)
		rep.Removed += len(cr.Removed)
		rep.Kept += cr.KeptCount
		rep.Errors += len(cr.Errors)
		for _, it := range cr.Removed {
			if it.Archive != "" {
				rep.Archived++
			}
		}
	}
	return rep
}

func modeOf(m string) string {
	switch m {
	case run.ModeForce:
		return ModeManual
	case run.ModeBelow:
		return ModeEmergency
	case run.ModeRoutine, run.ModeSweep:
		return ModeRoutine
	case run.ModeCooldown:
		return ModeCooldown
	case run.ModeLiveSkip:
		return ModeLiveSkip
	}
	return ModeIdle
}

func LastReport(home string) (*Report, error) {
	data, err := os.ReadFile(filepath.Join(run.DefaultStateDir(home), lastReportFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rep Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("parse the report of the last run: %w", err)
	}
	return &rep, nil
}

func writeLast(home string, rep Report) error {
	data, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(run.DefaultStateDir(home), lastReportFile), append(data, '\n'))
}

func NextRoutineAt(home string) (time.Time, bool) {
	st, found, err := run.LoadState(run.DefaultStateDir(home))
	if err != nil || !found || st.LastRoutineRun.IsZero() {
		return time.Time{}, false
	}
	return st.LastRoutineRun.Add(run.RoutineEvery), true
}
