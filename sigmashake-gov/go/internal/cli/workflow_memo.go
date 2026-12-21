package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var wfMemoDefaultIgnore = []string{
	".last-*-result*",
	"*.generated.ts",
	".ai-native-latency.json",
	".checkpoints/",
	".memo/",
	"*.tmp",
	"*.bak",
	".DS_Store",
}

const wfMemoDefaultTTLHours = 24

const wfMemoHitMarker = "[[MEMO_HIT]] key="

type wfMemoRecord struct {
	Key   string `json:"key"`
	At    int64  `json:"at"`
	RunID string `json:"run_id"`
}

func wfMemoDir() string {
	return filepath.Join(workflowFindDir(), ".memo")
}

func wfMemoStorePath(gateID string) string {
	return filepath.Join(wfMemoDir(), gateID+".json")
}

func wfMemoCheck(gate wfGate) (key string, hit bool) {
	key, err := wfMemoComputeKey(gate)
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(wfMemoStorePath(gate.id))
	if err != nil {
		return key, false
	}
	var rec wfMemoRecord
	if json.Unmarshal(data, &rec) != nil {
		return key, false
	}
	if rec.Key != key {
		return key, false
	}
	ttl := gate.memoTTLHours
	if ttl <= 0 {
		ttl = wfMemoDefaultTTLHours
	}
	age := time.Now().Unix() - rec.At
	if age < 0 || age >= int64(ttl)*3600 {
		return key, false
	}
	return key, true
}

func wfMemoWrite(gate wfGate, runID string) {
	key, err := wfMemoComputeKey(gate)
	if err != nil {
		return
	}
	rec := wfMemoRecord{Key: key, At: time.Now().Unix(), RunID: runID}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	dir := wfMemoDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = atomicWrite(wfMemoStorePath(gate.id), string(b))
}

func wfMemoComputeKey(gate wfGate) (string, error) {
	h := sha256.New()
	h.Write([]byte(gate.id))
	h.Write([]byte{0})
	h.Write([]byte(gate.mustPass))
	h.Write([]byte{0})

	ignore := append(append([]string(nil), wfMemoDefaultIgnore...), gate.memoIgnore...)

	paths := append([]string(nil), gate.memoPaths...)
	sort.Strings(paths)
	for _, p := range paths {
		ph, err := wfMemoHashPath(p, ignore)
		if err != nil {
			return "", fmt.Errorf("memo_paths %q: %w", p, err)
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write([]byte(ph))
		h.Write([]byte{0})
	}

	customIgnore := append([]string(nil), gate.memoIgnore...)
	sort.Strings(customIgnore)
	for _, pat := range customIgnore {
		h.Write([]byte(pat))
		h.Write([]byte{0})
	}

	h.Write([]byte(runtime.Version()))
	return hex.EncodeToString(h.Sum(nil)), nil
}

var wfMemoSkipDirNames = map[string]bool{".git": true, "node_modules": true}

func wfMemoIgnoreMatch(patterns []string, base, relSlash string, isDir bool) bool {
	for _, pat := range patterns {
		p := pat
		if strings.HasSuffix(p, "/") {
			if !isDir {
				continue
			}
			p = strings.TrimSuffix(p, "/")
		}
		if ok, _ := path.Match(p, base); ok {
			return true
		}
		if ok, _ := path.Match(p, relSlash); ok {
			return true
		}
	}
	return false
}

func wfMemoHashPath(root string, ignore []string) (string, error) {
	if fi, statErr := os.Stat(root); statErr == nil && fi.IsDir() {
		if h, ok := wfMemoHashPathGit(root, ignore); ok {
			return h, nil
		}
	}
	return wfMemoHashPathWalk(root, ignore)
}

func wfMemoPathSegmentSkipped(relSlash string) bool {
	segs := strings.Split(relSlash, "/")
	for _, seg := range segs[:len(segs)-1] {
		if wfMemoSkipDirNames[seg] || strings.HasPrefix(seg, "dist") || strings.HasPrefix(seg, "coverage") {
			return true
		}
	}
	return false
}

func wfMemoGitEntrySkipped(ignore []string, relSlash string) bool {
	segs := strings.Split(relSlash, "/")
	base := segs[len(segs)-1]
	if strings.HasSuffix(base, ".log") {
		return true
	}
	if wfMemoPathSegmentSkipped(relSlash) {
		return true
	}
	for _, pat := range ignore {
		if !strings.HasSuffix(pat, "/") {
			continue
		}
		trimmed := strings.TrimSuffix(pat, "/")
		for _, seg := range segs[:len(segs)-1] {
			if ok, _ := path.Match(trimmed, seg); ok {
				return true
			}
		}
	}
	return wfMemoIgnoreMatch(ignore, base, relSlash, false)
}

func wfMemoHashPathGit(root string, ignore []string) (hash string, ok bool) {
	cmd := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	type entry struct {
		rel  string
		hash string
	}
	var entries []entry
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel == "" {
			continue
		}
		relSlash := filepath.ToSlash(rel)
		if wfMemoGitEntrySkipped(ignore, relSlash) {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if rerr != nil {
			continue
		}
		sum := sha256.Sum256(data)
		entries = append(entries, entry{rel: relSlash, hash: hex.EncodeToString(sum[:])})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	h := sha256.New()
	for _, e := range entries {
		h.Write([]byte(e.rel))
		h.Write([]byte{0})
		h.Write([]byte(e.hash))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

func wfMemoHashPathWalk(root string, ignore []string) (string, error) {
	var entries []wfMemoWalkRow

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		row, werr := wfMemoWalkVisit(root, ignore, p, d)
		if row != nil {
			entries = append(entries, *row)
		}
		return werr
	})
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	h := sha256.New()
	for _, e := range entries {
		h.Write([]byte(e.rel))
		h.Write([]byte{0})
		h.Write([]byte(e.hash))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type wfMemoWalkRow struct {
	rel  string
	hash string
}

func wfMemoWalkVisit(root string, ignore []string, p string, d fs.DirEntry) (*wfMemoWalkRow, error) {
	base := d.Name()
	rel, relErr := filepath.Rel(root, p)
	if relErr != nil {
		rel = p
	}
	relSlash := filepath.ToSlash(rel)
	if d.IsDir() {
		if p != root && wfMemoWalkDirSkipped(p, base, relSlash, ignore) {
			return nil, filepath.SkipDir
		}
		return nil, nil
	}
	if wfMemoWalkFileSkipped(base, relSlash, ignore) {
		return nil, nil
	}
	data, rerr := os.ReadFile(p)
	if rerr != nil {
		return nil, rerr
	}
	sum := sha256.Sum256(data)
	return &wfMemoWalkRow{rel: rel, hash: hex.EncodeToString(sum[:])}, nil
}

func wfMemoWalkDirSkipped(p, base, relSlash string, ignore []string) bool {
	if wfMemoSkipDirNames[base] || strings.HasPrefix(base, "dist") || strings.HasPrefix(base, "coverage") {
		return true
	}
	if base == ".memo" && filepath.Base(filepath.Dir(p)) == "workflows" {
		return true
	}
	return wfMemoIgnoreMatch(ignore, base, relSlash, true)
}

func wfMemoWalkFileSkipped(base, relSlash string, ignore []string) bool {
	return strings.HasSuffix(base, ".log") || wfMemoIgnoreMatch(ignore, base, relSlash, false)
}
