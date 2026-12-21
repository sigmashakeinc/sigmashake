package configguard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

var ErrNoBaseline = fmt.Errorf("configguard: no baseline for path")

var ErrUnknownVersion = fmt.Errorf("configguard: hash is not a known version of this path")

var ErrVersionUnavailable = fmt.Errorf("configguard: version content blob unavailable")

type RestoreResult struct {
	Path         string `json:"path"`
	Restored     bool   `json:"restored"`
	Deleted      bool   `json:"deleted"`
	BaselineHash string `json:"baselineHash"`
	Detail       string `json:"detail"`
}

func (w *Watcher) Restore(ctx context.Context, path string) (RestoreResult, error) {
	res := RestoreResult{Path: path}

	w.mu.Lock()
	base, known := w.baselines[path]
	w.mu.Unlock()
	if !known {
		return res, ErrNoBaseline
	}

	driftedHash := hashPath(path)

	switch base.State {
	case stateAbsent:
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return res, fmt.Errorf("configguard: restore-delete %q: %w", path, err)
		}
		res.Deleted = true
		res.Detail = "removed file (baseline was absent)"
	default:
		blob, ok := w.readBaselineBlob(base.SHA256Baseline)
		if !ok {
			return res, fmt.Errorf("configguard: baseline content for %q unavailable (hash %s)", path, shortHash(base.SHA256Baseline))
		}
		if err := atomicWrite(path, blob, os.FileMode(base.Mode)); err != nil {
			return res, fmt.Errorf("configguard: restore-write %q: %w", path, err)
		}
		res.Restored = true
		res.BaselineHash = base.SHA256Baseline
		res.Detail = "reverted to baseline content"
	}

	now := time.Now().UnixMilli()

	w.mu.Lock()
	b := w.baselines[path]
	b.Status = statusOK
	b.SHA256Last = b.SHA256Baseline
	b.LastState = b.State
	if b.State == statePresent {
		st := statPath(path)
		b.Size = st.size
		b.Mode = st.modeBits
		b.MTimeNS = st.mtimeNS
	}
	b.LastCheckAt = now
	w.baselines[path] = b
	w.mu.Unlock()

	_ = w.store.UpsertBaseline(ctx, b)
	_ = w.store.ResolveDrift(ctx, path, now)
	if w.audit != nil {
		w.audit.logAction(ctx, "restore", path, driftedHash, base.SHA256Baseline)
	}
	if w.hub != nil {
		w.hub.Broadcast(w.sseEvent(), map[string]any{
			"path": path, "action": "restore", "at": now,
		})
	}
	return res, nil
}

func (w *Watcher) RestoreVersion(ctx context.Context, path, targetHash string) (RestoreResult, error) {
	res := RestoreResult{Path: path}

	w.mu.Lock()
	base, known := w.baselines[path]
	w.mu.Unlock()
	if !known {
		return res, ErrNoBaseline
	}

	if targetHash == "" || targetHash == base.SHA256Baseline {
		return w.Restore(ctx, path)
	}

	if _, ok := w.knownVersionHashes(ctx, path, base)[targetHash]; !ok {
		return res, ErrUnknownVersion
	}
	blob, ok := w.restoreVersionBlob(path, targetHash)
	if !ok {
		return res, ErrVersionUnavailable
	}

	driftedHash := hashPath(path)

	mode := os.FileMode(base.Mode)
	if mode == 0 {
		mode = 0o600
	}
	if err := atomicWrite(path, blob, mode); err != nil {
		return res, fmt.Errorf("configguard: restore-version write %q: %w", path, err)
	}
	res.Restored = true
	res.BaselineHash = targetHash
	res.Detail = "checked out version " + shortHash(targetHash)

	now := time.Now().UnixMilli()

	b := w.restoreVersionReanchor(path, targetHash, now)

	w.writeBaselineBlob(targetHash, blob)
	_ = w.store.UpsertBaseline(ctx, b)
	_ = w.store.ResolveDrift(ctx, path, now)
	if w.audit != nil {
		w.audit.logAction(ctx, "restore", path, driftedHash, targetHash)
	}
	if w.hub != nil {
		w.hub.Broadcast(w.sseEvent(), map[string]any{
			"path": path, "action": "restore", "version": shortHash(targetHash), "at": now,
		})
	}
	return res, nil
}

func (w *Watcher) restoreVersionBlob(path, targetHash string) ([]byte, bool) {
	blob, ok := w.readBaselineBlob(targetHash)
	if !ok {
		if gitBlob, gok := w.gitBytesForContentHash(path, targetHash); gok {
			blob = gitBlob
			ok = true
		}
	}
	return blob, ok
}

func (w *Watcher) restoreVersionReanchor(path, targetHash string, now int64) baseline {
	w.mu.Lock()
	b := w.baselines[path]
	b.State = statePresent
	b.LastState = statePresent
	b.SHA256Baseline = targetHash
	b.SHA256Last = targetHash
	b.Status = statusOK
	st := statPath(path)
	b.Size = st.size
	b.Mode = st.modeBits
	b.MTimeNS = st.mtimeNS
	b.LastCheckAt = now
	w.baselines[path] = b
	w.mu.Unlock()
	return b
}

func (w *Watcher) AcceptDrift(ctx context.Context, path string) (RestoreResult, error) {
	res := RestoreResult{Path: path}
	if w == nil {
		return res, ErrNoBaseline
	}

	w.mu.Lock()
	_, known := w.baselines[path]
	w.mu.Unlock()
	if !known {
		return res, ErrNoBaseline
	}

	snap, curBytes, curHash, present := acceptDriftReadCurrent(path)

	now := time.Now().UnixMilli()

	b, driftedFrom := w.acceptDriftReanchor(path, snap, present, curHash, now, &res)

	if present && curHash != "" {
		w.writeBaselineBlob(curHash, curBytes)
		if w.gitEnabled() {
			w.mu.Lock()
			w.gitAcceptCommit(path, curBytes, false)
			w.mu.Unlock()
		}
	} else if !present && w.gitEnabled() {
		w.mu.Lock()
		w.gitAcceptCommit(path, nil, true)
		w.mu.Unlock()
	}

	_ = w.store.UpsertBaseline(ctx, b)
	_ = w.store.ResolveDrift(ctx, path, now)
	if w.audit != nil {
		w.audit.logAction(ctx, "accept", path, driftedFrom, curHash)
	}
	if w.hub != nil {
		w.hub.Broadcast(w.sseEvent(), map[string]any{
			"path": path, "action": "accept", "version": shortHash(curHash), "at": now,
		})
	}
	return res, nil
}

func acceptDriftReadCurrent(path string) (snap fileSnapshot, curBytes []byte, curHash string, present bool) {
	snap = statPath(path)
	present = snap.exists
	if present {
		if data, err := os.ReadFile(path); err == nil {
			if len(data) > hashMaxBytes {
				data = data[:hashMaxBytes]
			}
			curBytes = data
			curHash = hashBytes(data)
		} else {
			present = false
		}
	}
	return snap, curBytes, curHash, present
}

func (w *Watcher) acceptDriftReanchor(path string, snap fileSnapshot, present bool, curHash string, now int64, res *RestoreResult) (baseline, string) {
	w.mu.Lock()
	b := w.baselines[path]
	driftedFrom := b.SHA256Baseline
	if present {
		b.State = statePresent
		b.LastState = statePresent
		b.SHA256Baseline = curHash
		b.SHA256Last = curHash
		b.Size = snap.size
		b.Mode = snap.modeBits
		b.MTimeNS = snap.mtimeNS
		res.Restored = true
		res.BaselineHash = curHash
		res.Detail = "accepted current content as new baseline"
	} else {
		b.State = stateAbsent
		b.LastState = stateAbsent
		b.SHA256Baseline = ""
		b.SHA256Last = ""
		b.Size = 0
		res.Deleted = true
		res.Detail = "accepted absence as new baseline"
	}
	b.Status = statusOK
	b.LastCheckAt = now
	w.baselines[path] = b
	w.mu.Unlock()
	return b, driftedFrom
}

type QuarantineResult struct {
	Path           string `json:"path"`
	QuarantinePath string `json:"quarantinePath"`
	Restored       bool   `json:"restored"`
}

func (w *Watcher) Quarantine(ctx context.Context, path string, restoreAfter bool) (QuarantineResult, error) {
	res := QuarantineResult{Path: path}

	w.mu.Lock()
	_, known := w.baselines[path]
	w.mu.Unlock()
	if !known {
		return res, ErrNoBaseline
	}

	if _, err := os.Stat(path); err != nil {
		return res, fmt.Errorf("configguard: quarantine: %q not present: %w", path, err)
	}

	qDir := filepath.Join(filepath.Dir(path), ".configguard-quarantine")
	if err := os.MkdirAll(qDir, 0o700); err != nil {
		return res, fmt.Errorf("configguard: quarantine mkdir: %w", err)
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	qPath := filepath.Join(qDir, fmt.Sprintf("%s.%s.quarantine", filepath.Base(path), stamp))

	driftedHash := hashPath(path)
	if err := moveAside(path, qPath); err != nil {
		return res, fmt.Errorf("configguard: quarantine move: %w", err)
	}
	res.QuarantinePath = qPath

	if w.audit != nil {
		w.audit.logAction(ctx, "quarantine", path, driftedHash, "")
	}
	if w.hub != nil {
		w.hub.Broadcast(w.sseEvent(), map[string]any{
			"path": path, "action": "quarantine", "quarantinePath": qPath, "at": time.Now().UnixMilli(),
		})
	}

	if restoreAfter {
		if _, err := w.Restore(ctx, path); err == nil {
			res.Restored = true
		}
	}
	return res, nil
}

func (w *Watcher) blobPathFor(hashHex string) string {
	if hashHex == "" {
		return ""
	}
	return filepath.Join(w.blobDir(), hashHex)
}

func (w *Watcher) readBaselineBlob(hashHex string) ([]byte, bool) {
	p := w.blobPathFor(hashHex)
	if p == "" {
		return nil, false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	return data, true
}

func (w *Watcher) writeBaselineBlob(hashHex string, data []byte) {
	p := w.blobPathFor(hashHex)
	if p == "" {
		return
	}
	if _, err := os.Stat(p); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	_ = atomicWrite(p, data, 0o600)
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o600
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cg-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func moveAside(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := atomicWrite(dst, data, 0o600); err != nil {
		return err
	}
	return os.Remove(src)
}
