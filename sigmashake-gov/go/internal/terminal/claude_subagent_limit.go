package terminal

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const claudeSubagentMaxFiles = 16

type claudeAgentFile struct {
	path string
	mod  time.Time
}

func readClaudeSubagentTails(claudeHome, sid string, notBefore time.Time) [][]byte {
	if !ValidAgentSessionID(sid) {
		return nil
	}
	projects := filepath.Join(claudeHome, "projects")
	dirs, err := os.ReadDir(projects)
	if err != nil {
		return nil
	}
	files := make([]claudeAgentFile, 0, len(dirs))
	for _, d := range dirs {
		dir := filepath.Join(projects, d.Name(), sid, "subagents")
		files = append(files, claudeAgentFilesIn(dir, notBefore)...)
	}
	return claudeNewestAgentTails(files)
}

func claudeAgentFilesIn(dir string, notBefore time.Time) []claudeAgentFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []claudeAgentFile
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && !fi.ModTime().Before(notBefore) {
			files = append(files, claudeAgentFile{filepath.Join(dir, name), fi.ModTime()})
		}
	}
	return files
}

func claudeNewestAgentTails(files []claudeAgentFile) [][]byte {
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	var tails [][]byte
	for i := 0; i < len(files) && i < claudeSubagentMaxFiles; i++ {
		if tail := readClaudeFileTail(files[i].path); tail != nil {
			tails = append(tails, tail)
		}
	}
	return tails
}

func (s *Session) claudeSubagentFloor() time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.lastSwitchAt
}

func (s *Session) claudeEpisodeAnchor(anchor time.Time) time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if at := s.claudeFO.episodeAnchorLocked(); !at.IsZero() && at.Before(anchor) {
		return at
	}
	return anchor
}

func claudeSubagentConfirm(store *ClaudeAccountStore, sid string, latchAt, floor time.Time) (claudeTranscriptLimit, bool) {
	notBefore := latchAt.Add(-claudeTranscriptSlack)
	if floor.After(notBefore) {
		notBefore = floor
	}
	for _, tail := range readClaudeSubagentTails(store.claudeHome, sid, notBefore) {
		if hit, ok := scanClaudeTranscriptLimit(tail, notBefore); ok {
			return hit, true
		}
	}
	return claudeTranscriptLimit{}, false
}
