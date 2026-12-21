package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

type Row struct {
	At          time.Time        `json:"at"`
	CPUPct      float64          `json:"cpu_pct"`
	MemUsedPct  float64          `json:"mem_used_pct"`
	SwapUsedPct float64          `json:"swap_used_pct"`
	MemPSI10    *float64         `json:"mem_psi10"`
	Sessions    int              `json:"sessions"`
	MaxRisk     int              `json:"max_risk"`
	ForkRate    *float64         `json:"fork_rate"`
	ForkBand    *vmodel.ForkBand `json:"fork_band"`
}

type Store struct {
	ring     []Row
	path     string
	mu       sync.Mutex
	maxLines int
	ringSize int
	ringHead int
	lines    int
	ringFull bool
	counted  bool
}

func Open(path string, maxLines int, ringSize int) (*Store, error) {
	if maxLines <= 0 {
		maxLines = 10000
	}
	if ringSize <= 0 {
		ringSize = 120
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("store: mkdir %s: %w", filepath.Dir(path), err)
	}

	if err := os.Chmod(path, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("store: chmod %s: %w", path, err)
	}

	st := &Store{
		path:     path,
		maxLines: maxLines,
		ring:     make([]Row, ringSize),
		ringSize: ringSize,
	}

	st.loadRing()
	if st.ringHead == 0 && !st.ringFull {
		st.restoreFromBackup()
	}
	if n, err := countLines(path); err == nil {
		st.lines, st.counted = n, true
	}

	return st, nil
}

func (st *Store) Append(snap vmodel.Snapshot) error {
	row := project(snap)

	st.mu.Lock()
	defer st.mu.Unlock()

	st.ring[st.ringHead] = row
	st.ringHead = (st.ringHead + 1) % st.ringSize
	if st.ringHead == 0 {
		st.ringFull = true
	}

	return st.appendLine(row)
}

func (st *Store) appendLine(row Row) error {
	f, err := os.OpenFile(st.path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("store: open %s: %w", st.path, err)
	}

	sep, err := tailSeparator(f)
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("store: read tail: %w", err)
	}

	line, _ := json.Marshal(row)
	line = append(append(sep, line...), '\n')

	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("store: write: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("store: close: %w", err)
	}
	if st.counted {
		st.lines++
	}

	return st.rotateIfNeeded()
}

func tailSeparator(f *os.File) ([]byte, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Size() == 0 {
		return nil, nil
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], fi.Size()-1); err != nil {
		return nil, err
	}
	if last[0] == '\n' {
		return nil, nil
	}
	return []byte{'\n'}, nil
}

func (st *Store) keepAfterRotate() int {
	keep := st.maxLines * 9 / 10
	if keep < 1 {
		keep = 1
	}
	return keep
}

func (st *Store) rotateIfNeeded() error {
	if err := st.ensureCounted(); err != nil {
		return err
	}
	if st.lines <= st.maxLines {
		return nil
	}

	data, err := os.ReadFile(st.path)
	if err != nil {
		return fmt.Errorf("store: rotate read: %w", err)
	}
	lines := splitLines(data)
	bakErr := writeLinesAtomic(BackupPath(st.path), lines)
	if keep := st.keepAfterRotate(); len(lines) > keep {
		lines = lines[len(lines)-keep:]
	}
	if err := writeLinesAtomic(st.path, lines); err != nil {
		return err
	}
	st.lines = len(lines)
	if bakErr != nil {
		return fmt.Errorf("store: backup: %w", bakErr)
	}
	return nil
}

const backupSuffix = ".bak"

func BackupPath(path string) string { return path + backupSuffix }

func countRows(lines [][]byte) (valid, invalid int) {
	for _, l := range lines {
		var row Row
		if err := json.Unmarshal(l, &row); err != nil {
			invalid++
			continue
		}
		valid++
	}
	return valid, invalid
}

const corruptSuffix = ".corrupt"

func (st *Store) restoreFromBackup() {
	data, err := os.ReadFile(BackupPath(st.path))
	if err != nil {
		return
	}
	lines := splitLines(data)
	if valid, _ := countRows(lines); valid == 0 {
		return
	}
	live, err := os.ReadFile(st.path)
	switch {
	case err == nil:
		if valid, _ := countRows(splitLines(live)); valid > 0 {
			return
		}
		if len(live) > 0 {
			if err := os.Rename(st.path, st.path+corruptSuffix); err != nil {
				log.Printf("store: cannot keep the damaged %s, restore skipped: %v", st.path, err)
				return
			}
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		log.Printf("store: cannot read %s, restore skipped: %v", st.path, err)
		return
	}
	if err := writeLinesAtomic(st.path, lines); err != nil {
		log.Printf("store: restore from %s failed: %v", BackupPath(st.path), err)
		return
	}
	log.Printf("store: %s held no readable row, restored %d lines from %s", st.path, len(lines), BackupPath(st.path))
	st.loadRing()
}

type DrillResult struct {
	Backup   string
	Valid    int
	Invalid  int
	Restored int
}

func RestoreDrill(path string, ringSize int) (DrillResult, error) {
	res := DrillResult{Backup: BackupPath(path)}
	if ringSize <= 0 {
		ringSize = 120
	}
	data, err := os.ReadFile(res.Backup)
	if err != nil {
		return res, fmt.Errorf("store: no backup to drill: %w", err)
	}
	lines := splitLines(data)
	res.Valid, res.Invalid = countRows(lines)
	if res.Valid == 0 {
		return res, fmt.Errorf("store: backup %s holds no readable row", res.Backup)
	}
	if res.Invalid*10 > res.Valid {
		return res, fmt.Errorf("store: backup %s has %d unreadable lines for %d rows", res.Backup, res.Invalid, res.Valid)
	}

	scratch, err := os.MkdirTemp(filepath.Dir(path), ".restore-drill-*")
	if err != nil {
		return res, fmt.Errorf("store: drill scratch dir: %w", err)
	}
	defer os.RemoveAll(scratch)
	copyPath := filepath.Join(scratch, "telemetry.jsonl")
	if err := writeLinesAtomic(copyPath, lines); err != nil {
		return res, err
	}
	st, err := Open(copyPath, len(lines)+1, ringSize)
	if err != nil {
		return res, fmt.Errorf("store: drill open: %w", err)
	}
	defer st.Close()
	rows := st.Recent(ringSize)
	res.Restored = len(rows)
	want := res.Valid
	if want > ringSize {
		want = ringSize
	}
	if len(rows) != want {
		return res, fmt.Errorf("store: drill loaded %d rows, want %d", len(rows), want)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].At.Before(rows[i-1].At) {
			return res, fmt.Errorf("store: drill rows are out of order at %d", i)
		}
	}
	return res, nil
}

func (st *Store) ensureCounted() error {
	if st.counted {
		return nil
	}
	n, err := countLines(st.path)
	if err != nil {
		return err
	}
	st.lines, st.counted = n, true
	return nil
}

func writeLinesAtomic(path string, lines [][]byte) error {
	tmp := path + ".tmp"
	tf, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("store: rotate create tmp: %w", err)
	}
	if err := tf.Chmod(0o600); err != nil {
		_ = tf.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("store: rotate chmod tmp: %w", err)
	}
	w := bufio.NewWriter(tf)
	for _, l := range lines {
		if len(l) == 0 {
			continue
		}
		_, _ = w.Write(l)
		_ = w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		_ = tf.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("store: rotate flush: %w", err)
	}
	if err := tf.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("store: rotate close: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("store: rotate rename: %w", err)
	}
	return nil
}

func (st *Store) Recent(n int) []Row {
	st.mu.Lock()
	defer st.mu.Unlock()

	var size int
	if st.ringFull {
		size = st.ringSize
	} else {
		size = st.ringHead
	}

	if n > size {
		n = size
	}
	if n <= 0 {
		return nil
	}

	out := make([]Row, n)
	start := 0
	if st.ringFull {
		start = st.ringHead
	}
	total := size
	skip := total - n
	for i := 0; i < n; i++ {
		idx := (start + skip + i) % st.ringSize
		out[i] = st.ring[idx]
	}
	return out
}

func (st *Store) Close() error {
	return nil
}

func project(snap vmodel.Snapshot) Row {
	row := Row{
		At:          snap.GeneratedAt,
		CPUPct:      snap.Host.CPU.TotalPct,
		MemUsedPct:  snap.Host.Mem.UsedPct,
		SwapUsedPct: snap.Host.Mem.SwapUsedPct,
		Sessions:    len(snap.Sessions),
	}
	if snap.Host.Supports(vmodel.MetricPSI) {
		v := snap.Host.PSI.MemSome10
		row.MemPSI10 = &v
	}
	if snap.Host.Supports(vmodel.MetricForkRate) {
		rate, band := snap.Host.ForkRate, snap.Host.ForkBand
		row.ForkRate = &rate
		row.ForkBand = &band
	}
	for _, s := range snap.Sessions {
		if s.Risk.Score > row.MaxRisk {
			row.MaxRisk = s.Risk.Score
		}
	}
	return row
}

func (st *Store) loadRing() {
	data, err := os.ReadFile(st.path)
	if err != nil {
		return
	}
	lines := splitLines(data)
	if len(lines) > st.ringSize {
		lines = lines[len(lines)-st.ringSize:]
	}
	for _, l := range lines {
		if len(l) == 0 {
			continue
		}
		var row Row
		if err := json.Unmarshal(l, &row); err != nil {
			continue
		}
		st.ring[st.ringHead] = row
		st.ringHead = (st.ringHead + 1) % st.ringSize
		if st.ringHead == 0 {
			st.ringFull = true
		}
	}
}

func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		if len(sc.Text()) > 0 {
			n++
		}
	}
	return n, sc.Err()
}

func splitLines(data []byte) [][]byte {
	var out [][]byte
	start := 0
	for i := 0; i <= len(data); i++ {
		if i == len(data) || data[i] == '\n' {
			line := data[start:i]
			if len(line) > 0 {
				out = append(out, line)
			}
			start = i + 1
		}
	}
	return out
}
