package ruleinbox

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
)

const (
	autoStatePrefix   = "auto-state-"
	autoActivePrefix  = "auto-active-"
	maxAutoStateBytes = 4 << 20
	maxAutoSeen       = 4096
	maxAutoAttempts   = 4096
	maxAutoHolds      = 2048
	autoGoneKeep      = 7 * 24 * time.Hour
	autoGap           = 2 * time.Minute
	autoActiveStep    = 5 * time.Second
)

var ErrAutoHoldLimit = errors.New("ruleinbox: too many holds")

var ErrAutoAttemptLimit = errors.New("ruleinbox: too many automatic attempts")

var errAutoAbort = errors.New("ruleinbox: automatic install stopped")

type autoAttempt struct {
	At        int64  `json:"at"`
	InstallID string `json:"installId,omitempty"`
	Code      string `json:"code,omitempty"`
}

type autoDoc struct {
	Hold      map[string]int64       `json:"hold"`
	FirstSeen map[string]int64       `json:"firstSeen"`
	Attempts  map[string]autoAttempt `json:"attempts"`
	Gone      map[string]int64       `json:"gone"`
	ActiveAt  int64                  `json:"-"`
}

var autoMu sync.Mutex

func AutoScope(cfg Config) string {
	sum := sha256.Sum256([]byte(filepath.Clean(cfg.ProjectRoot) + "\x00" + filepath.Clean(cfg.RulesDir)))
	return hex.EncodeToString(sum[:8])
}

func autoStatePath(dir, scope string) string {
	return filepath.Join(dir, autoStatePrefix+scope+".json")
}

func autoActivePath(dir, scope string) string {
	return filepath.Join(dir, autoActivePrefix+scope+".json")
}

const autoSweepAge = 30 * 24 * time.Hour

func autoSweepOthers(dir, scope string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	newest := map[string]time.Time{}
	files := map[string][]string{}
	for _, e := range entries {
		other, ok := autoScopeOfFile(e.Name())
		if !ok || other == scope || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		files[other] = append(files[other], e.Name())
		if fi.ModTime().After(newest[other]) {
			newest[other] = fi.ModTime()
		}
	}
	for other, names := range files {
		if now.Sub(newest[other]) <= autoSweepAge {
			continue
		}
		autoSweepScope(dir, other, names)
	}
}

func autoSweepScope(dir, scope string, names []string) {
	d, err := readAutoState(autoStatePath(dir, scope))
	if err != nil {
		return
	}
	hasActive := slices.Contains(names, autoActivePrefix+scope+".json")
	switch {
	case len(d.Hold) == 0 && len(d.Attempts) == 0:
		for _, name := range names {
			_ = os.Remove(filepath.Join(dir, name))
		}
	case len(d.FirstSeen) == 0 && len(d.Gone) == 0 && !hasActive:
	default:
		autoCompactScope(dir, scope, d, hasActive)
	}
}

func autoCompactScope(dir, scope string, d autoDoc, hasActive bool) {
	kept := autoDoc{Hold: d.Hold, Attempts: d.Attempts, FirstSeen: map[string]int64{}, Gone: map[string]int64{}}
	if err := saveAutoDoc(dir, scope, kept); err != nil {
		return
	}
	if hasActive {
		_ = os.Remove(autoActivePath(dir, scope))
	}
}

func autoScopeOfFile(name string) (string, bool) {
	for _, prefix := range []string{autoStatePrefix, autoActivePrefix} {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		scope, ok := strings.CutSuffix(rest, ".json")
		if !ok || len(scope) != 16 {
			return "", false
		}
		for i := 0; i < len(scope); i++ {
			if c := scope[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return "", false
			}
		}
		return scope, true
	}
	return "", false
}

func autoLock() (func(), error) {
	autoMu.Lock()
	unlock, err := allowrule.LockFiles()
	if err != nil {
		autoMu.Unlock()
		return nil, err
	}
	return func() {
		unlock()
		autoMu.Unlock()
	}, nil
}

var errAutoNoSave = errors.New("ruleinbox: no change to save")

func autoUpdate(dir, scope string, fn func(*autoDoc) error) error {
	unlock, err := autoLock()
	if err != nil {
		return err
	}
	defer unlock()
	d, err := loadAutoDoc(dir, scope)
	if err != nil {
		return err
	}
	if err := fn(&d); err != nil {
		if errors.Is(err, errAutoNoSave) {
			return nil
		}
		return err
	}
	return saveAutoDoc(dir, scope, d)
}

func loadAutoDoc(dir, scope string) (autoDoc, error) {
	d, err := readAutoState(autoStatePath(dir, scope))
	if err != nil {
		return autoDoc{}, err
	}
	if d.Hold == nil {
		d.Hold = map[string]int64{}
	}
	if d.FirstSeen == nil {
		d.FirstSeen = map[string]int64{}
	}
	if d.Attempts == nil {
		d.Attempts = map[string]autoAttempt{}
	}
	if d.Gone == nil {
		d.Gone = map[string]int64{}
	}
	d.ActiveAt = readAutoActive(dir, scope)
	return d, nil
}

func readAutoState(path string) (autoDoc, error) {
	var d autoDoc
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return d, nil
	}
	if err != nil {
		return autoDoc{}, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxAutoStateBytes {
		return autoDoc{}, fmt.Errorf("ruleinbox: %s is not a regular file or is too large", filepath.Base(path))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return autoDoc{}, err
	}
	if len(data) > maxAutoStateBytes {
		return autoDoc{}, fmt.Errorf("ruleinbox: %s is too large", filepath.Base(path))
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return autoDoc{}, fmt.Errorf("ruleinbox: %s is damaged: %w", filepath.Base(path), err)
	}
	return d, nil
}

func readAutoActive(dir, scope string) int64 {
	data, ok := readSmallFile(autoActivePath(dir, scope))
	if !ok {
		return 0
	}
	var a struct {
		ActiveAt int64 `json:"activeAt"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return 0
	}
	return a.ActiveAt
}

func writeAutoActive(dir, scope string, ms int64) error {
	data, err := json.Marshal(struct {
		ActiveAt int64 `json:"activeAt"`
	}{ms})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return allowrule.WriteFileAtomic(autoActivePath(dir, scope), data, 0o600)
}

func saveAutoDoc(dir, scope string, d autoDoc) error {
	capAutoDoc(&d)
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(data) > maxAutoStateBytes {
		return fmt.Errorf("ruleinbox: %s would be too large", filepath.Base(autoStatePath(dir, scope)))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return allowrule.WriteFileAtomic(autoStatePath(dir, scope), data, 0o600)
}

func capAutoDoc(d *autoDoc) {
	if len(d.FirstSeen) > maxAutoSeen {
		d.FirstSeen = newestOf(d.FirstSeen, maxAutoSeen)
	}
}

func newestOf(m map[string]int64, n int) map[string]int64 {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(m[b], m[a]), cmp.Compare(a, b))
	})
	if len(ids) > n {
		ids = ids[:n]
	}
	out := make(map[string]int64, len(ids))
	for _, id := range ids {
		out[id] = m[id]
	}
	return out
}

func SetHold(dir, scope, id string, hold bool, now time.Time) error {
	mu.Lock()
	defer mu.Unlock()
	return autoUpdate(dir, scope, func(d *autoDoc) error {
		if hold {
			if _, ok := d.Hold[id]; !ok && len(d.Hold) >= maxAutoHolds {
				return ErrAutoHoldLimit
			}
			d.Hold[id] = now.UnixMilli()
		} else {
			delete(d.Hold, id)
		}
		return nil
	})
}

func autoObserve(dir, scope string, ids, known []string, now time.Time) error {
	unlock, err := autoLock()
	if err != nil {
		return err
	}
	defer unlock()
	autoSweepOthers(dir, scope, now)
	d, err := loadAutoDoc(dir, scope)
	if err != nil {
		return err
	}
	if autoTrackSeen(&d, ids, known, now) {
		if err := saveAutoDoc(dir, scope, d); err != nil {
			return err
		}
	}
	if d.ActiveAt == 0 || now.Sub(time.UnixMilli(d.ActiveAt)) >= autoActiveStep {
		return writeAutoActive(dir, scope, now.UnixMilli())
	}
	return nil
}

func autoTrackSeen(d *autoDoc, ids, known []string, now time.Time) (changed bool) {
	nowMs := now.UnixMilli()
	if d.ActiveAt == 0 || now.Sub(time.UnixMilli(d.ActiveAt)) > autoGap {
		changed = len(d.FirstSeen) > 0 || len(d.Gone) > 0
		d.FirstSeen = map[string]int64{}
		d.Gone = map[string]int64{}
	}
	live := make(map[string]bool, len(ids))
	for _, id := range ids {
		live[id] = true
		if _, ok := d.FirstSeen[id]; !ok {
			d.FirstSeen[id] = nowMs
			changed = true
		}
	}
	for id := range d.FirstSeen {
		if !live[id] {
			delete(d.FirstSeen, id)
			changed = true
		}
	}
	return autoPruneGone(d, known, nowMs) || changed
}

func autoPruneGone(d *autoDoc, known []string, nowMs int64) (changed bool) {
	inList := make(map[string]bool, len(known))
	for _, id := range known {
		inList[id] = true
	}
	keep := autoGoneKeep.Milliseconds()
	tracked := make(map[string]bool, len(d.Hold)+len(d.Attempts))
	for id := range d.Hold {
		tracked[id] = true
	}
	for id := range d.Attempts {
		tracked[id] = true
	}
	for id := range tracked {
		changed = autoGoneStep(d, id, inList[id], nowMs, keep) || changed
	}
	for id := range d.Gone {
		if !tracked[id] {
			delete(d.Gone, id)
			changed = true
		}
	}
	return changed
}

func autoGoneStep(d *autoDoc, id string, inList bool, nowMs, keep int64) bool {
	since, missing := d.Gone[id]
	switch {
	case inList:
		if !missing {
			return false
		}
		delete(d.Gone, id)
	case !missing:
		d.Gone[id] = nowMs
	case nowMs-since > keep:
		delete(d.Hold, id)
		delete(d.Attempts, id)
		delete(d.Gone, id)
	default:
		return false
	}
	return true
}

func autoBeginAttempt(dir, scope, id string, at int64) error {
	return autoUpdate(dir, scope, func(d *autoDoc) error {
		if _, held := d.Hold[id]; held || !AutoActive(dir) {
			return errAutoAbort
		}
		if _, done := d.Attempts[id]; done {
			return errAutoAbort
		}
		if len(d.Attempts) >= maxAutoAttempts {
			return ErrAutoAttemptLimit
		}
		d.Attempts[id] = autoAttempt{At: at}
		return nil
	})
}

func autoRecordAttempt(dir, scope, id string, a autoAttempt) error {
	return autoUpdate(dir, scope, func(d *autoDoc) error {
		d.Attempts[id] = a
		return nil
	})
}

func autoClearAttempt(dir, scope, id string) error {
	return autoUpdate(dir, scope, func(d *autoDoc) error {
		a, ok := d.Attempts[id]
		if !ok || a.Code != "" || a.InstallID != "" {
			return errAutoNoSave
		}
		delete(d.Attempts, id)
		return nil
	})
}

func autoPrecheck(dir, scope, id string) error {
	autoMu.Lock()
	d, err := loadAutoDoc(dir, scope)
	autoMu.Unlock()
	if err != nil {
		return err
	}
	if _, held := d.Hold[id]; held || !AutoActive(dir) {
		return errAutoAbort
	}
	return nil
}

func AutoTag(dir, scope string) string {
	var out strings.Builder
	for _, name := range []string{autoSettingsFile, AutoPauseFile, filepath.Base(autoStatePath(dir, scope))} {
		if fi, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			out.WriteString(name + ":" + strconv.FormatInt(fi.Size(), 10) + ":" + strconv.FormatInt(fi.ModTime().UnixNano(), 10) + ";")
		}
	}
	if os.Getenv(AutoEnv) == "0" {
		out.WriteString("env0;")
	}
	return out.String()
}
