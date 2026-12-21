package terminal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var now = time.Now

const discoverGraceWindow = 2 * time.Second

const maxDiscoverReadBytes = 64 * 1024

type discoverCandidate struct {
	id string
	ts time.Time
}

func takeEarliest(best *discoverCandidate, id string, ts time.Time) *discoverCandidate {
	if best == nil || ts.Before(best.ts) {
		return &discoverCandidate{id: id, ts: ts}
	}
	return best
}

func readFirstLineBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(io.LimitReader(f, maxBytes+1))
	line, err := r.ReadBytes('\n')
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(line) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	if int64(len(line)) > maxBytes {
		return nil, fmt.Errorf("agentdiscover: first line of %s exceeds %d bytes", path, maxBytes)
	}
	return bytes.TrimRight(line, "\n"), nil
}

func readFileBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("agentdiscover: %s exceeds %d bytes", path, maxBytes)
	}
	return data, nil
}

var codexHome = func() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

type codexRolloutMeta struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		ID  string `json:"id"`
		Cwd string `json:"cwd"`
	} `json:"payload"`
}

func codexDayDirs(from, to time.Time) []string {
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	to = time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	var days []string
	for d := from; !d.After(to) && len(days) < 3; d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format("2006/01/02"))
	}
	return days
}

func discoverCodexSessionID(cwd string, since time.Time, taken func(id string) bool) (string, bool) {
	root := codexHome()
	if root == "" {
		return "", false
	}
	sessionsDir := filepath.Join(root, "sessions")
	cutoff := since.Add(-discoverGraceWindow)
	wantCwd := filepath.Clean(cwd)

	var best *discoverCandidate
	for _, day := range codexDayDirs(cutoff.UTC(), now().UTC()) {
		best = discoverCodexDay(best, filepath.Join(sessionsDir, day), cutoff, wantCwd, taken)
	}
	if best == nil {
		return "", false
	}
	return best.id, true
}

func discoverCodexDay(best *discoverCandidate, dir string, cutoff time.Time, wantCwd string, taken func(id string) bool) *discoverCandidate {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return best
	}
	for _, ent := range entries {
		id, ts, ok := discoverCodexEntry(dir, ent, cutoff, wantCwd, taken)
		if ok {
			best = takeEarliest(best, id, ts)
		}
	}
	return best
}

func discoverCodexEntry(dir string, ent os.DirEntry, cutoff time.Time, wantCwd string, taken func(id string) bool) (string, time.Time, bool) {
	if !codexRolloutFresh(ent, cutoff) {
		return "", time.Time{}, false
	}
	line, err := readFirstLineBounded(filepath.Join(dir, ent.Name()), maxDiscoverReadBytes)
	if err != nil {
		return "", time.Time{}, false
	}
	var rec codexRolloutMeta
	if err := json.Unmarshal(line, &rec); err != nil {
		return "", time.Time{}, false
	}
	if !codexMetaMatches(&rec, wantCwd) {
		return "", time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
	if err != nil || ts.Before(cutoff) {
		return "", time.Time{}, false
	}
	if taken(rec.Payload.ID) {
		return "", time.Time{}, false
	}
	return rec.Payload.ID, ts, true
}

func codexRolloutFresh(ent os.DirEntry, cutoff time.Time) bool {
	name := ent.Name()
	if ent.IsDir() || !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
		return false
	}
	info, err := ent.Info()
	return err == nil && !info.ModTime().Before(cutoff)
}

func codexMetaMatches(rec *codexRolloutMeta, wantCwd string) bool {
	if rec.Type != "session_meta" || rec.Payload.ID == "" {
		return false
	}
	return filepath.Clean(rec.Payload.Cwd) == wantCwd
}

var openCodeDataDir = func() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "opencode")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "opencode")
}

var openCodeSessionIDPattern = lazyRe(`^ses_[A-Za-z0-9]{8,64}$`)

func isOpenCodeSessionID(id string) bool {
	return openCodeSessionIDPattern().MatchString(id)
}

type openCodeSessionFile struct {
	ID        string `json:"id"`
	Directory string `json:"directory"`
	Time      struct {
		Created int64 `json:"created"`
	} `json:"time"`
}

func discoverOpenCodeSessionID(cwd string, since time.Time, taken func(id string) bool) (string, bool) {
	root := openCodeDataDir()
	if root == "" {
		return "", false
	}
	sessionRoot := filepath.Join(root, "storage", "session")
	projectDirs, err := os.ReadDir(sessionRoot)
	if err != nil {
		return "", false
	}
	cutoff := since.Add(-discoverGraceWindow)
	wantCwd := filepath.Clean(cwd)

	var best *discoverCandidate
	for _, pd := range projectDirs {
		if !pd.IsDir() {
			continue
		}
		best = discoverOpenCodeProject(best, filepath.Join(sessionRoot, pd.Name()), cutoff, wantCwd, taken)
	}
	if best == nil {
		return "", false
	}
	return best.id, true
}

func discoverOpenCodeProject(best *discoverCandidate, projectDir string, cutoff time.Time, wantCwd string, taken func(id string) bool) *discoverCandidate {
	files, err := os.ReadDir(projectDir)
	if err != nil {
		return best
	}
	for _, f := range files {
		id, ts, ok := discoverOpenCodeFile(projectDir, f, cutoff, wantCwd, taken)
		if ok {
			best = takeEarliest(best, id, ts)
		}
	}
	return best
}

func discoverOpenCodeFile(projectDir string, f os.DirEntry, cutoff time.Time, wantCwd string, taken func(id string) bool) (string, time.Time, bool) {
	name := f.Name()
	if f.IsDir() || !strings.HasPrefix(name, "ses_") || !strings.HasSuffix(name, ".json") {
		return "", time.Time{}, false
	}
	data, err := readFileBounded(filepath.Join(projectDir, name), maxDiscoverReadBytes)
	if err != nil {
		return "", time.Time{}, false
	}
	var rec openCodeSessionFile
	if err := json.Unmarshal(data, &rec); err != nil {
		return "", time.Time{}, false
	}
	if rec.ID == "" || filepath.Clean(rec.Directory) != wantCwd {
		return "", time.Time{}, false
	}
	ts := time.UnixMilli(rec.Time.Created)
	if ts.Before(cutoff) || taken(rec.ID) {
		return "", time.Time{}, false
	}
	return rec.ID, ts, true
}
