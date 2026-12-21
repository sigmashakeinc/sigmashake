package ruleinbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const archiveDirName = ".archive"

type RestoreResult struct {
	ProposalID  string   `json:"proposalId"`
	Status      string   `json:"status"`
	WouldRevert []Revert `json:"wouldRevert,omitempty"`
}

func Restore(cfg Config, id, sha string) (RestoreResult, error) {
	mu.Lock()
	defer mu.Unlock()
	defer invalidate()
	if _, _, lerr := locate(cfg, id, sha); lerr != nil {
		return RestoreResult{}, lerr
	}
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return RestoreResult{}, le
	}
	if !restorable(cachedProposal(id), &st, id) {
		return RestoreResult{}, errf(CodeConflict, "proposal %s is not superseded or installed", id)
	}
	now := time.Now().UnixMilli()
	st.Restored[id] = now
	st.History = append(st.History, historyEntry{Action: "restore", ProposalID: id, At: now})
	if err := saveState(cfg.StateDir, st); err != nil {
		return RestoreResult{}, errf(CodeIO, "cannot write state.json: %v", err)
	}
	invalidate()
	res := RestoreResult{ProposalID: id}
	if _, err := scanLocked(cfg); err == nil {
		if q := cachedProposal(id); q != nil {
			res.Status, res.WouldRevert = q.Status, q.WouldRevert
		}
	}
	return res, nil
}

func restorable(p *Proposal, st *stateDoc, id string) bool {
	if p == nil {
		return false
	}
	if p.Status == StatusSuperseded {
		return true
	}
	_, installed := st.Installed[id]
	_, wasRestored := st.Restored[id]
	return p.Status == StatusApplied && (p.SupersededBy != "" || installed && !wasRestored)
}

var archiveStepHook func(step int, batchID string) bool

func BatchArchive(cfg Config, digest string) (BatchResult, error) {
	mu.Lock()
	defer mu.Unlock()
	if _, le := loadStateForWrite(cfg.StateDir); le != nil {
		return BatchResult{}, le
	}
	rows, refused, err := archiveRows(cfg, digest)
	if err != nil {
		return refused, err
	}
	batchID := newInstallID()
	now := time.Now().UnixMilli()
	run, le := newArchiveRun(cfg, rows, batchID, now)
	if le != nil {
		return BatchResult{}, le
	}
	moves, e := planArchive(rows, stagingDirs(cfg), batchID, digest)
	if e != nil {
		return e.result, e.err
	}
	run.moves = moves
	defer run.roots.close()
	made, oe := makeArchiveDirs(run.roots, cfg, moves, batchID)
	if oe != nil {
		return BatchResult{}, oe
	}
	run.made = made
	run.st.Archived[batchID] = archiveBatch{At: now, Moves: moves, State: archiveMoving}
	if err := saveState(cfg.StateDir, run.st); err != nil {
		removeArchiveDirs(run.roots, made, batchID)
		return BatchResult{}, errf(CodeIO, "cannot write state.json: %v", err)
	}
	if oe := run.moveAll(); oe != nil {
		return BatchResult{}, oe
	}
	run.st.Archived[batchID] = archiveBatch{At: now, Moves: moves}
	run.st.History = append(run.st.History, historyEntry{Action: "archive", ProposalID: batchID, BatchID: batchID, At: now})
	if err := saveState(cfg.StateDir, run.st); err != nil {
		run.undo(len(moves))
		return BatchResult{}, errf(CodeIO, "cannot write state.json: %v", err)
	}
	res := BatchResult{BatchID: batchID, Results: []ItemResult{}, Count: len(rows)}
	finish(cfg, &res)
	return res, nil
}

func newArchiveRun(cfg Config, rows []Proposal, batchID string, now int64) (*archiveRun, *Error) {
	before, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return nil, le
	}
	cur, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return nil, le
	}
	run := &archiveRun{
		cfg: cfg, roots: stageRoots{}, batchID: batchID, now: now,
		before: before, st: cur,
	}
	for i := range rows {
		recordApplied(&run.st, &rows[i], now, coversOf(rows[i].ID), "archive")
	}
	return run, nil
}

func archiveRows(cfg Config, digest string) ([]Proposal, BatchResult, error) {
	if _, err := scanLocked(cfg); err != nil {
		return nil, BatchResult{}, errf(CodeIO, "%v", err)
	}
	rows := cache.list.Older
	if d := digestOf(rows); d != digest {
		return nil, BatchResult{Count: len(rows), Digest: d},
			errf(CodeDigestMoved, "the older group changed, it now holds %d rows", len(rows))
	}
	if len(rows) == 0 {
		return nil, BatchResult{}, errf(CodeBadBody, "no installed or superseded row to archive")
	}
	return rows, BatchResult{}, nil
}

func makeArchiveDirs(roots stageRoots, cfg Config, moves []archiveMove, batchID string) ([]string, *Error) {
	var made []string
	for _, m := range moves {
		dir := filepath.Dir(m.From)
		if containsStr(made, dir) {
			continue
		}
		rt, oe := roots.open(cfg, dir)
		if oe == nil {
			oe = makeArchiveDir(rt, batchID)
		}
		if oe != nil {
			removeArchiveDirs(roots, made, batchID)
			return nil, oe
		}
		made = append(made, dir)
	}
	return made, nil
}

type archiveRun struct {
	cfg     Config
	roots   stageRoots
	made    []string
	batchID string
	now     int64
	moves   []archiveMove
	before  stateDoc
	st      stateDoc
}

func (a *archiveRun) moveAll() *Error {
	for i, m := range a.moves {
		if archiveStepHook != nil && archiveStepHook(i, a.batchID) {
			return errf(CodeIO, "the archive stopped after %d moves", i)
		}
		if oe := moveInto(a.roots, a.batchID, m); oe != nil {
			a.undo(i + 1)
			return oe
		}
	}
	return nil
}

func (a *archiveRun) undo(n int) {
	left := unmoveAll(a.roots, a.batchID, a.moves[:n])
	removeArchiveDirs(a.roots, a.made, a.batchID)
	if len(left) == 0 {
		_ = saveState(a.cfg.StateDir, a.before)
		return
	}
	a.st.History = a.before.History
	a.st.Archived[a.batchID] = archiveBatch{At: a.now, Moves: left, State: archivePartial}
	_ = saveState(a.cfg.StateDir, a.st)
}

func partialArchives(batches map[string]archiveBatch, dirs []string) []PartialArchive {
	out := []PartialArchive{}
	for id, b := range batches {
		if b.State != archivePartial && b.State != archiveMoving {
			continue
		}
		n := 0
		for _, m := range b.Moves {
			if !archiveMoveOK(dirs, id, m) {
				continue
			}
			if _, err := os.Lstat(m.To); err == nil {
				n++
			}
		}
		if n > 0 {
			out = append(out, PartialArchive{BatchID: id, Files: n})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BatchID < out[j].BatchID })
	return out
}

type archiveRefusal struct {
	err    *Error
	result BatchResult
}

func planArchive(rows []Proposal, dirs []string, batchID, digest string) ([]archiveMove, *archiveRefusal) {
	var moves []archiveMove
	for _, p := range rows {
		if data, err := os.ReadFile(p.Source); err != nil || shaHex(data) != p.SHA {
			return nil, &archiveRefusal{
				err:    errf(CodeDigestMoved, "the staged file %s changed after the scan", p.Source),
				result: BatchResult{Count: len(rows), Digest: digest},
			}
		}
		for _, src := range []string{p.Source, sidecarPath(p.Source)} {
			m, ok, e := planOne(dirs, batchID, src, src == p.Source)
			if e != nil {
				return nil, &archiveRefusal{err: e}
			}
			if ok {
				moves = append(moves, m)
			}
		}
	}
	return moves, nil
}

func recordApplied(st *stateDoc, p *Proposal, now int64, covers []string, origin string) {
	if !needsRecord(p) {
		return
	}
	_, restored := st.Restored[p.ID]
	rec, ok := st.Installed[p.ID]
	if ok && !restored {
		return
	}
	lines := make([]string, 0, len(p.Blocks))
	for _, b := range p.Blocks {
		lines = append(lines, ruleLines(b.NewText))
	}
	if len(covers) > maxCovers {
		covers = covers[:maxCovers]
	}
	rec.At, rec.Order, rec.Target, rec.Source = now, p.ProposedAt, p.Target, p.Source
	rec.RuleIDs, rec.Covers, rec.Origin = fullRuleIDs(p), covers, origin
	rec.Hash = shaHex([]byte(strings.Join(lines, "\n")))
	rec.InstallID = liveInstallID(st, p.ID)
	st.Installed[p.ID] = rec
	delete(st.Restored, p.ID)
}

func needsRecord(p *Proposal) bool {
	applied := p.Status == StatusApplied || p.Status == StatusDismissed && p.textApplied
	return applied && p.SupersededBy == "" && p.Target != "" && len(p.Blocks) > 0
}

func liveInstallID(st *stateDoc, id string) string {
	cur := ""
	undone := map[string]bool{}
	for _, h := range st.History {
		switch {
		case h.Action == "undo":
			undone[h.InstallID] = true
		case h.Action == "install" && h.ProposalID == id:
			cur = h.InstallID
		}
	}
	if undone[cur] {
		return ""
	}
	return cur
}

func backfillInstalled(cfg Config, st *stateDoc, all []Proposal) bool {
	if st.BackfilledAt != 0 {
		return false
	}
	now := time.Now().UnixMilli()
	added := 0
	hiddenCopy := hiddenCopies(st)
	for i := range all {
		p := &all[i]
		if _, ok := st.Installed[p.ID]; ok || hiddenCopy[p.ID] {
			continue
		}
		if _, ok := st.Restored[p.ID]; ok {
			continue
		}
		n := len(st.Installed)
		recordApplied(st, p, now, coversIn(all, p.ID), "backfill")
		added += len(st.Installed) - n
	}
	if added == 0 {
		return false
	}
	st.BackfilledAt = now
	return saveState(cfg.StateDir, *st) == nil
}

func hiddenCopies(st *stateDoc) map[string]bool {
	hidden := map[string]bool{}
	for _, h := range st.History {
		for _, id := range h.HiddenIDs {
			if at, ok := st.Dismissed[id]; ok && at == h.At {
				hidden[id] = true
			}
		}
	}
	return hidden
}

func planOne(dirs []string, batchID, src string, must bool) (archiveMove, bool, *Error) {
	fi, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) && !must {
			return archiveMove{}, false, nil
		}
		return archiveMove{}, false, errf(CodeNotFound, "staged file is gone: %s", src)
	}
	dir := filepath.Dir(src)
	if !fi.Mode().IsRegular() || !containsStr(dirs, dir) {
		return archiveMove{}, false, errf(CodeInvalid, "%s is not a regular file in a staging dir", src)
	}
	return archiveMove{From: src, To: filepath.Join(dir, archiveDirName, batchID, filepath.Base(src))}, true, nil
}

type stageRoots map[string]*os.Root

func (r stageRoots) open(cfg Config, dir string) (*os.Root, *Error) {
	if rt, ok := r[dir]; ok {
		return rt, nil
	}
	rt, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errf(CodeIO, "cannot open the staging dir %s: %v", dir, err)
	}
	if stageOpenHook != nil {
		stageOpenHook(dir)
	}
	if !rootInSafeDir(rt, dir, cfg.ScopeDirs) {
		_ = rt.Close()
		return nil, errf(CodeInvalid, "%s is not a safe staging dir", dir)
	}
	r[dir] = rt
	return rt, nil
}

var stageOpenHook func(dir string)

func rootInSafeDir(rt *os.Root, dir string, scope []string) bool {
	real, ok := realPath(dir)
	if !ok {
		return false
	}
	rs, err := rt.Stat(".")
	if err != nil {
		return false
	}
	if ds, err := os.Stat(real); err != nil || !os.SameFile(rs, ds) {
		return false
	}
	under, resolved := underAnyChecked(real, scope)
	return !under && resolved
}

func (r stageRoots) close() {
	for _, rt := range r {
		_ = rt.Close()
	}
}

func archiveRel(batchID, base string) string {
	return filepath.Join(archiveDirName, batchID, base)
}

func makeArchiveDir(rt *os.Root, batchID string) *Error {
	if err := rt.Mkdir(archiveDirName, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return errf(CodeIO, "cannot create the archive dir: %v", err)
	}
	if !rootRealDir(rt, archiveDirName) {
		return errf(CodeInvalid, "%s is not a real dir", filepath.Join(rt.Name(), archiveDirName))
	}
	sub := filepath.Join(archiveDirName, batchID)
	if err := rt.Mkdir(sub, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errf(CodeConflict, "%s exists already", filepath.Join(rt.Name(), sub))
		}
		return errf(CodeIO, "cannot create the archive dir: %v", err)
	}
	if !rootRealDir(rt, sub) {
		return errf(CodeInvalid, "%s is not a real dir", filepath.Join(rt.Name(), sub))
	}
	return nil
}

func rootRealDir(rt *os.Root, rel string) bool {
	fi, err := rt.Lstat(rel)
	return err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0
}

func archiveDirsOK(rt *os.Root, batchID string) bool {
	return rootRealDir(rt, archiveDirName) && rootRealDir(rt, filepath.Join(archiveDirName, batchID))
}

func removeArchiveDirs(roots stageRoots, dirs []string, batchID string) {
	for _, d := range dirs {
		rt := roots[d]
		if rt == nil {
			continue
		}
		if archiveDirsOK(rt, batchID) {
			_ = rt.Remove(filepath.Join(archiveDirName, batchID))
		}
		if rootRealDir(rt, archiveDirName) {
			_ = rt.Remove(archiveDirName)
		}
	}
}

var linkedHook func(src string)

var removedHook func(src string)

var rollbackHook func(src string)

func rootMove(rt *os.Root, src, dst string) *Error {
	if e := rootLink(rt, src, dst); e != nil {
		return e
	}
	if linkedHook != nil {
		linkedHook(src)
	}
	if !sameLinked(rt, src, dst) {
		return errf(CodeConflict, "%s changed during the move", filepath.Join(rt.Name(), src))
	}
	if removedHook != nil {
		removedHook(src)
	}
	if err := rt.Remove(src); err != nil {
		return rootMoveRollback(rt, src, dst, err)
	}
	return nil
}

func rootLink(rt *os.Root, src, dst string) *Error {
	err := rt.Link(src, dst)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrExist):
		return errf(CodeConflict, "%s exists already", filepath.Join(rt.Name(), dst))
	case errors.Is(err, syscall.EXDEV):
		return errf(CodeIO, "cannot move %s: it would cross a device", filepath.Join(rt.Name(), src))
	}
	return errf(CodeIO, "cannot move %s: %v", filepath.Join(rt.Name(), src), err)
}

func rootMoveRollback(rt *os.Root, src, dst string, err error) *Error {
	if errors.Is(err, fs.ErrNotExist) || !sameLinked(rt, src, dst) {
		return errf(CodeConflict, "%s changed during the move", filepath.Join(rt.Name(), src))
	}
	if rollbackHook != nil {
		rollbackHook(src)
	}
	_ = rt.Link(dst, src)
	if !sameLinked(rt, src, dst) {
		return errf(CodeConflict, "%s changed during the move", filepath.Join(rt.Name(), src))
	}
	_ = rt.Remove(dst)
	return errf(CodeIO, "cannot move %s: %v", filepath.Join(rt.Name(), src), err)
}

func sameLinked(rt *os.Root, a, b string) bool {
	fa, err := rt.Lstat(a)
	if err != nil {
		return false
	}
	fb, err := rt.Lstat(b)
	return err == nil && os.SameFile(fa, fb)
}

func moveInto(roots stageRoots, batchID string, m archiveMove) *Error {
	rt := roots[filepath.Dir(m.From)]
	if rt == nil {
		return errf(CodeInvalid, "%s is not in an open staging dir", m.From)
	}
	return rootMove(rt, filepath.Base(m.From), archiveRel(batchID, filepath.Base(m.From)))
}

func unmoveAll(roots stageRoots, batchID string, moves []archiveMove) (left []archiveMove) {
	for i := len(moves) - 1; i >= 0; i-- {
		rt := roots[filepath.Dir(moves[i].From)]
		if rt == nil {
			continue
		}
		base := filepath.Base(moves[i].From)
		rel := archiveRel(batchID, base)
		if _, err := rt.Lstat(rel); err != nil {
			continue
		}
		if rootMove(rt, rel, base) != nil {
			left = append(left, moves[i])
		}
	}
	return left
}

func BatchUnarchive(cfg Config, batchID string) (BatchResult, error) {
	if !exactInstallIDPattern.MatchString(batchID) {
		return BatchResult{}, errf(CodeNotFound, "unknown batch %q", batchID)
	}
	mu.Lock()
	defer mu.Unlock()
	if _, err := scanLocked(cfg); err != nil {
		return BatchResult{}, errf(CodeIO, "%v", err)
	}
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return BatchResult{}, le
	}
	b, ok := st.Archived[batchID]
	if !ok {
		return BatchResult{}, errf(CodeNotFound, "unknown batch %q", batchID)
	}
	roots := stageRoots{}
	defer roots.close()
	res, left := unarchiveAll(cfg, roots, batchID, b)
	now := time.Now().UnixMilli()
	if len(left) == 0 {
		delete(st.Archived, batchID)
	} else {
		st.Archived[batchID] = archiveBatch{At: b.At, Moves: left, State: b.State}
	}
	st.History = append(st.History, historyEntry{Action: "unarchive", ProposalID: batchID, BatchID: batchID, At: now})
	if err := saveState(cfg.StateDir, st); err != nil {
		return BatchResult{}, errf(CodeIO, "cannot write state.json: %v", err)
	}
	res.Count = len(res.Restored)
	finish(cfg, &res)
	return res, nil
}

func unarchiveAll(cfg Config, roots stageRoots, batchID string, b archiveBatch) (BatchResult, []archiveMove) {
	dirs := stagingDirs(cfg)
	res := BatchResult{BatchID: batchID, Results: []ItemResult{}, Restored: []string{}, Skipped: []string{}}
	var left []archiveMove
	for i, m := range b.Moves {
		switch unarchiveOne(cfg, roots, dirs, batchID, i, m, b.State == archiveMoving) {
		case unarchiveMoved:
			res.Restored = append(res.Restored, m.From)
		case unarchiveSkipped:
			res.Skipped, left = append(res.Skipped, m.To), append(left, m)
		}
	}
	for _, rt := range roots {
		if archiveDirsOK(rt, batchID) {
			_ = rt.Remove(filepath.Join(archiveDirName, batchID))
		}
	}
	return res, left
}

const (
	unarchiveMoved = iota
	unarchiveSkipped
	unarchiveDropped
)

func unarchiveOne(cfg Config, roots stageRoots, dirs []string, batchID string, step int, m archiveMove, moving bool) int {
	if !archiveMoveOK(dirs, batchID, m) {
		return unarchiveSkipped
	}
	rt, e := roots.open(cfg, filepath.Dir(m.From))
	if e != nil || !archiveDirsOK(rt, batchID) {
		return unarchiveSkipped
	}
	base := filepath.Base(m.From)
	rel := archiveRel(batchID, base)
	if res, ok := archivedFile(rt, rel, moving); !ok {
		return res
	}
	if archiveStepHook != nil {
		archiveStepHook(step, batchID)
	}
	return moveBack(rt, base, rel)
}

func archivedFile(rt *os.Root, rel string, moving bool) (int, bool) {
	fi, err := rt.Lstat(rel)
	if err != nil && moving && errors.Is(err, fs.ErrNotExist) {
		return unarchiveDropped, false
	}
	if err != nil || !fi.Mode().IsRegular() {
		return unarchiveSkipped, false
	}
	return unarchiveMoved, true
}

func moveBack(rt *os.Root, base, rel string) int {
	if sameLinked(rt, base, rel) {
		if rt.Remove(rel) != nil {
			return unarchiveSkipped
		}
		return unarchiveMoved
	}
	if rootMove(rt, rel, base) != nil {
		return unarchiveSkipped
	}
	return unarchiveMoved
}

func archiveMoveOK(dirs []string, batchID string, m archiveMove) bool {
	dir := filepath.Dir(m.From)
	return exactInstallIDPattern.MatchString(batchID) && containsStr(dirs, dir) && m.To == filepath.Join(dir, archiveDirName, batchID, filepath.Base(m.From))
}
