package classes

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/diskd/internal/proc"
)

const (
	wtOrphanAge        = 24 * time.Hour
	wtOrphanRunQuiet   = 24 * time.Hour
	wtWsHeadAge        = 2 * time.Hour
	wtRecordsMaxBytes  = 64 << 20
	wtSystemctlTimeout = 10 * time.Second
	wtPaneScopePrefix  = "ssg-pane-"
	wtPaneScopeSuffix  = ".scope"
)

var (
	wtScopeActive = systemdScopeActive
	wtActiveUnits = systemdActiveUnits
	wtArgv        = proc.ArgvText
	wtAlive       = wtPidAlive
)

var wsHeadName = regexp.MustCompile(`^ws-head-[0-9a-f]{7,64}-([0-9]+)$`)

func wtIsWsHead(p, scratch string) (pid int, ok bool) {
	if scratch == "" {
		return 0, false
	}
	m := wsHeadName.FindStringSubmatch(filepath.Base(p))
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 2 || n > math.MaxInt32 {
		return 0, false
	}
	for _, par := range proc.Roots(scratch) {
		if wtLower(filepath.Dir(p)) == wtLower(par) {
			return n, true
		}
	}
	return 0, false
}

type wtPolicy struct {
	landed, unlanded time.Duration
	kind             string
}

func (t *wtTick) policy(ctx context.Context, e wtEntry) wtPolicy {
	landed, unlanded := t.ages(ctx)
	p := wtPolicy{landed: landed, unlanded: unlanded}
	if t.o.RunID != "" || t.claimErr != nil {
		return p
	}
	switch {
	case t.wsHeadGone(e.path):
		return wtPolicy{min(landed, wtWsHeadAge), min(unlanded, wtWsHeadAge), "ws-head snapshot with no live pid"}
	case t.orphan(ctx, e):
		return wtPolicy{0, min(unlanded, wtOrphanAge), "orphan"}
	}
	return p
}

func (t *wtTick) wsHeadGone(path string) bool {
	forms := proc.Roots(path)
	pid, ok := wtIsWsHead(forms[len(forms)-1], t.o.RunScratch)
	return ok && !wtAlive(pid)
}

type wtRecord struct {
	V         int    `json:"v"`
	Path      string `json:"path"`
	Branch    string `json:"branch"`
	PaneScope string `json:"pane_scope"`
	RunID     string `json:"run_id"`
}

type wtOrphanState struct {
	once    sync.Once
	records map[string]wtRecord
	trees   map[string][]string
	unknown bool

	mu     sync.Mutex
	scopes map[string]bool
	quiet  map[string]bool

	argvOnce sync.Once
	argv     string
	argvErr  error
}

func wtRecordsPath(home string) string {
	return filepath.Join(home, ".sigmashake", "wt", "trees.jsonl")
}

func wtLoadRecords(home string) (out map[string]wtRecord, ok bool) {
	out = map[string]wtRecord{}
	f, err := os.Open(wtRecordsPath(home))
	if err != nil {
		return out, wtMissing(err)
	}
	defer func() { _ = f.Close() }()
	if fi, serr := f.Stat(); serr != nil || fi.Size() > wtRecordsMaxBytes {
		return out, false
	}
	sc := bufio.NewScanner(io.LimitReader(f, wtRecordsMaxBytes))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var r wtRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil || !filepath.IsAbs(r.Path) {
			continue
		}
		out[wtLower(filepath.Clean(r.Path))] = r
	}
	return out, sc.Err() == nil
}

func wtLoadRunTrees(home string) (out map[string][]string, ok bool) {
	out = map[string][]string{}
	ok = true
	base := filepath.Join(home, ".sigmashake")
	entries, err := os.ReadDir(base)
	if err != nil {
		return out, wtMissing(err)
	}
	for _, e := range entries {
		id, isRun := strings.CutPrefix(e.Name(), liveRunPrefix)
		if !isRun || !e.IsDir() {
			continue
		}
		trees, terr := wtRunTrees(home, id)
		if terr != nil {
			ok = false
		}
		for _, p := range trees {
			key := wtLower(p)
			out[key] = append(out[key], id)
		}
	}
	return out, ok
}

func (t *wtTick) sources() *wtOrphanState {
	o := &t.orph
	o.once.Do(func() {
		var recOK, treesOK bool
		o.records, recOK = wtLoadRecords(t.o.Home)
		o.trees, treesOK = wtLoadRunTrees(t.o.Home)
		o.unknown = !recOK || !treesOK
	})
	return o
}

func (t *wtTick) recordFor(path string) (wtRecord, bool) {
	o := t.sources()
	for _, f := range proc.Roots(path) {
		if r, ok := o.records[wtLower(filepath.Clean(f))]; ok {
			return r, true
		}
	}
	return wtRecord{}, false
}

func (t *wtTick) orphan(ctx context.Context, e wtEntry) bool {
	if t.sources().unknown {
		return false
	}
	if rec, ok := t.recordFor(e.path); ok {
		return rec.PaneScope != "" && t.scopeGone(ctx, rec.PaneScope)
	}
	suffixes, ok := t.runSuffixes(e)
	if !ok || len(suffixes) == 0 {
		return false
	}
	for _, s := range suffixes {
		if !t.runQuiet(s) {
			return false
		}
	}
	return true
}

func (t *wtTick) scopeGone(ctx context.Context, scope string) bool {
	if !strings.HasPrefix(scope, wtPaneScopePrefix) || !strings.HasSuffix(scope, wtPaneScopeSuffix) {
		return false
	}
	o := &t.orph
	o.mu.Lock()
	defer o.mu.Unlock()
	if gone, ok := o.scopes[scope]; ok {
		return gone
	}
	active, err := wtScopeActive(ctx, scope)
	if o.scopes == nil {
		o.scopes = map[string]bool{}
	}
	o.scopes[scope] = err == nil && !active
	return o.scopes[scope]
}

func wtTail6(name string) string {
	i := strings.LastIndexByte(name, '-')
	if i < 0 {
		return ""
	}
	s := strings.ToLower(name[i+1:])
	if len(s) != wtRunHexLen || !isHex(s) {
		return ""
	}
	return s
}

func (t *wtTick) runSuffixes(e wtEntry) (list []string, ok bool) {
	add := func(s string) {
		if s != "" && !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	add(wtTail6(e.branch))
	if base := filepath.Base(e.path); !wsHeadName.MatchString(base) {
		add(wtTail6(base))
	}
	o := t.sources()
	for _, f := range proc.Roots(e.path) {
		for _, id := range o.trees[wtLower(filepath.Clean(f))] {
			s, err := RunIDSuffix(id)
			if err != nil {
				return nil, false
			}
			add(s)
		}
	}
	return list, true
}

func (t *wtTick) runQuiet(suffix string) bool {
	o := &t.orph
	o.mu.Lock()
	defer o.mu.Unlock()
	if q, ok := o.quiet[suffix]; ok {
		return q
	}
	if o.quiet == nil {
		o.quiet = map[string]bool{}
	}
	o.quiet[suffix] = t.runQuietNow(suffix)
	return o.quiet[suffix]
}

func (t *wtTick) runQuietNow(suffix string) bool {
	for _, c := range t.claims {
		if strings.Contains(strings.ToLower(c), suffix) {
			return false
		}
	}
	if found, quiet := t.runDirsQuiet(suffix); !found || !quiet {
		return false
	}
	o := &t.orph
	o.argvOnce.Do(func() { o.argv, o.argvErr = wtArgv() })
	return o.argvErr == nil && !strings.Contains(strings.ToLower(o.argv), suffix)
}

func (t *wtTick) runDirsQuiet(suffix string) (found, quiet bool) {
	for _, base := range []string{filepath.Join(t.o.Home, ".sigmashake"), filepath.Join(t.o.Home, ".cache")} {
		f, q := t.runDirsQuietIn(base, suffix)
		found = found || f
		if !q {
			return found, false
		}
	}
	return found, true
}

func (t *wtTick) runDirsQuietIn(base, suffix string) (found, quiet bool) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return false, wtMissing(err)
	}
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if !strings.HasPrefix(name, liveRunPrefix) || !strings.Contains(name, suffix) {
			continue
		}
		found = true
		if newest, err := wtNewestWrite(filepath.Join(base, e.Name())); err != nil || t.o.Now.Sub(newest) < wtOrphanRunQuiet {
			return found, false
		}
	}
	return found, true
}

func wtNewestWrite(dir string) (time.Time, error) {
	var newest time.Time
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
		return nil
	})
	return newest, err
}

func systemctlUser(ctx context.Context, args ...string) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("systemd user units exist on linux only")
	}
	ctx, cancel := context.WithTimeout(ctx, wtSystemctlTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	cmd.Stdout = &out
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	return out.String(), err
}

func systemdScopeActive(ctx context.Context, scope string) (bool, error) {
	out, err := systemctlUser(ctx, "is-active", "--", scope)
	return wtScopeAnswer(out, err)
}

func wtScopeAnswer(out string, err error) (bool, error) {
	switch strings.TrimSpace(out) {
	case "active", "activating", "reloading", "refreshing", "deactivating":
		return true, nil
	case "inactive", "failed":
		return false, nil
	}
	if err == nil {
		err = errors.New("unexpected answer " + strconv.Quote(strings.TrimSpace(out)))
	}
	return false, err
}

func systemdActiveUnits(ctx context.Context) ([]string, error) {
	if runtime.GOOS != "linux" {
		return nil, nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil, nil
	}
	out, err := systemctlUser(ctx, "list-units", "--all", "--state=active,activating,reloading,deactivating",
		"--no-legend", "--no-pager", "--plain", "--full")
	if err != nil {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}
