package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const claudeCronProofTailMax = 256 << 10

var claudeCronProofTails = readClaudeCronProofTails

var claudeTranscriptNonTurnTypes = map[string]bool{
	"attachment":            true,
	"system":                true,
	"last-prompt":           true,
	"mode":                  true,
	"permission-mode":       true,
	"atis-latch":            true,
	"cost-state":            true,
	"history-suppression":   true,
	"bridge-session":        true,
	"api-request-blob":      true,
	"ai-title":              true,
	"custom-title":          true,
	"agent-name":            true,
	"file-history-snapshot": true,
	"isolation-latch":       true,
}

func claudeCronProofSlotOK(store *ClaudeAccountStore, slot, sharedReal string) bool {
	if slot == "" {
		return true
	}
	if slot == "." || slot == ".." || filepath.Base(slot) != slot || store.accountsRoot == "" {
		return false
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(store.accountsRoot, slot, "projects"))
	return err == nil && resolved == sharedReal
}

func readClaudeCronProofTails(store *ClaudeAccountStore, slots []string, sid string) (tails [][]byte, ok bool) {
	if store == nil || !ValidAgentSessionID(sid) {
		return nil, false
	}
	sharedReal, err := filepath.EvalSymlinks(filepath.Join(store.claudeHome, "projects"))
	if err != nil {
		return nil, false
	}
	for _, slot := range slots {
		if !claudeCronProofSlotOK(store, slot, sharedReal) {
			return nil, false
		}
	}
	dirs, err := os.ReadDir(sharedReal)
	if err != nil {
		return nil, false
	}
	for _, d := range dirs {
		tail, found, readOK := readClaudeCronProofCopy(sharedReal, d, sid)
		if !readOK {
			return nil, false
		}
		if found {
			tails = append(tails, tail)
		}
	}
	return tails, len(tails) > 0
}

func readClaudeCronProofCopy(sharedReal string, d os.DirEntry, sid string) (tail []byte, found, readOK bool) {
	if d.Type().IsRegular() {
		return nil, false, true
	}
	path := filepath.Join(sharedReal, d.Name(), sid+".jsonl")
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
		return nil, false, true
	}
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false, false
	}
	tail = readClaudeTranscriptFileTail(path)
	if tail == nil {
		return nil, false, false
	}
	return tail, true, true
}

func readClaudeTranscriptFileTail(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil
	}
	off := max(end-claudeCronProofTailMax, 0)
	buf := make([]byte, min(end, claudeCronProofTailMax))
	n, err := f.ReadAt(buf, off)
	if err != nil && err != io.EOF {
		return nil
	}
	buf = buf[:n]
	if off > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil
		}
		buf = buf[i+1:]
	}
	return buf
}

func claudeTranscriptNoTurnAfter(tail []byte, reportMs int64) bool {
	var newest int64
	sawTurn := false
	for len(tail) > 0 {
		line := tail
		if i := bytes.IndexByte(tail, '\n'); i >= 0 {
			line, tail = tail[:i], tail[i+1:]
		} else {
			tail = nil
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
		}
		if json.Unmarshal(line, &e) != nil {
			return false
		}
		if claudeTranscriptNonTurnTypes[e.Type] {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, e.Timestamp)
		if err != nil {
			return false
		}
		sawTurn = true
		if ms := at.UnixMilli(); ms > newest {
			newest = ms
		}
	}
	return sawTurn && newest <= reportMs
}

func ProveClaudeHookCronZero(ev ClaudeHookEvent) int64 {
	if ev.Event != hookEvSessionStart || ev.Source == "compact" || !ValidAgentSessionID(ev.SessionID) {
		return 0
	}
	reportMs, paneSlot := claudeHookCronZeroReport(ev)
	if reportMs <= 0 {
		return 0
	}
	if !claudeTranscriptQuietSince(ev.SessionID, reportMs, paneSlot, clipHookText(ev.Slot, claudeHookMaxField)) {
		return 0
	}
	return reportMs
}

func claudeHookCronZeroReport(ev ClaudeHookEvent) (reportMs int64, paneSlot string) {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	p := claudeHookStore.panes[ev.Pane]
	if p != nil && p.sessionID == ev.SessionID && p.cronKnown && p.cronCount == 0 && p.cronQuiet {
		return p.cronReportMs, p.slot
	}
	return 0, ""
}

func claudeTranscriptQuietSince(sid string, reportMs int64, slots ...string) bool {
	if reportMs <= 0 || !ValidAgentSessionID(sid) {
		return false
	}
	tails, ok := claudeCronProofTails(ActiveClaudeAccountStore(), slots, sid)
	if !ok || len(tails) == 0 {
		return false
	}
	for _, tail := range tails {
		if !claudeTranscriptNoTurnAfter(tail, reportMs) {
			return false
		}
	}
	return true
}
