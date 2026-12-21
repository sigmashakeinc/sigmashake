package monoprogress

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	SourceEvents     = "events"
	SourceTranscript = "transcript"
)

const (
	MaxPanes          = 64
	MaxTranscriptTail = 512 << 10
	maxMentions       = 16
)

type Pane struct {
	SessionID      string
	AgentSessionID string
	TranscriptPath string
}

var mentionRegexp = regexp.MustCompile(strings.Trim(RunIDRegexp.String(), "^$") + `\b`)

var mentionCache = map[cacheKey][]string{}

var tailReader = readTail

type binder struct {
	dataDir string
	now     time.Time
	seenF   map[cacheKey]Followups
	seenM   map[cacheKey][]string
	claimed map[string]bool
	owned   map[string]string
	live    map[string]bool
	shared  map[string]bool
}

func (snap *Snapshot) bind(dataDir string, now time.Time, panes []Pane, seenF map[cacheKey]Followups) map[cacheKey][]string {
	b := &binder{dataDir: dataDir, now: now, seenF: seenF, seenM: map[cacheKey][]string{}, claimed: map[string]bool{}, owned: map[string]string{}, live: map[string]bool{}, shared: sharedAgentIDs(panes)}
	if len(panes) > MaxPanes {
		panes = panes[:MaxPanes]
	}
	snap.joinEvents(b, panes)
	for _, p := range panes {
		snap.addTranscriptRun(b, p)
	}
	return b.seenM
}

func sharedAgentIDs(panes []Pane) map[string]bool {
	count := map[string]int{}
	for _, p := range panes {
		if p.AgentSessionID != "" {
			count[p.AgentSessionID]++
		}
	}
	shared := map[string]bool{}
	for id, n := range count {
		if n > 1 {
			shared[id] = true
		}
	}
	return shared
}

func (snap *Snapshot) joinEvents(b *binder, panes []Pane) {
	kept := map[string]int{}
	for i := range snap.Runs {
		run := &snap.Runs[i]
		b.claimed[run.RunID] = true
		run.joinPane(panes, b.shared)
		id := run.TerminalSessionID
		if id == "" {
			continue
		}
		j, ok := kept[id]
		switch {
		case !ok:
			kept[id] = i
		case run.UpdatedAt > snap.Runs[j].UpdatedAt:
			snap.Runs[j].TerminalSessionID = ""
			kept[id] = i
		default:
			run.TerminalSessionID = ""
		}
	}
	for id, i := range kept {
		b.owned[id] = snap.Runs[i].UpdatedAt
		b.live[id] = snap.Runs[i].State == "active"
	}
}

func (snap *Snapshot) addTranscriptRun(b *binder, p Pane) {
	run, ok := b.transcriptRun(p)
	if !ok {
		return
	}
	if u, has := b.owned[p.SessionID]; has {
		if b.live[p.SessionID] {
			return
		}
		if run.UpdatedAt <= u {
			return
		}
		snap.unbindEvents(p.SessionID)
	}
	b.claimed[run.RunID] = true
	snap.Runs = append(snap.Runs, run)
}

func (snap *Snapshot) unbindEvents(sessionID string) {
	for i := range snap.Runs {
		if snap.Runs[i].Source == SourceEvents && snap.Runs[i].TerminalSessionID == sessionID {
			snap.Runs[i].TerminalSessionID = ""
		}
	}
}

func (r *Run) joinPane(panes []Pane, shared map[string]bool) {
	if r.TerminalSessionID != "" || r.AgentSessionID == "" || shared[r.AgentSessionID] {
		return
	}
	for _, p := range panes {
		if p.AgentSessionID == r.AgentSessionID {
			r.TerminalSessionID = p.SessionID
			return
		}
	}
}

func (b *binder) transcriptRun(p Pane) (Run, bool) {
	if p.AgentSessionID == "" || p.TranscriptPath == "" || b.shared[p.AgentSessionID] {
		return Run{}, false
	}
	for _, id := range b.mentions(p.TranscriptPath) {
		dir := filepath.Join(b.dataDir, DirPrefix+id)
		di, err := os.Lstat(dir)
		if err != nil || !di.IsDir() {
			continue
		}
		if b.claimed[id] {
			return Run{}, false
		}
		return b.newRun(id, dir, di.ModTime(), p), true
	}
	return Run{}, false
}

func (b *binder) newRun(id, dir string, dirTime time.Time, p Pane) Run {
	run := Run{RunID: id, TerminalSessionID: p.SessionID, AgentSessionID: p.AgentSessionID,
		PhasesSeen: []string{}, Source: SourceTranscript}
	run.State = "stale"
	stamp := dirTime
	if fu, mtime, ok := readFollowups(dir, b.seenF); ok {
		run.Followups, stamp = fu, mtime
		run.State = activeState(mtime, b.now)
	}
	run.UpdatedAt = stamp.UTC().Format(time.RFC3339)
	return run
}

func (b *binder) mentions(path string) []string {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	k := keyOf(path, fi)
	cacheMu.Lock()
	ids, ok := mentionCache[k]
	cacheMu.Unlock()
	if !ok {
		ids = parseMentions(tailReader(path, fi.Size(), MaxTranscriptTail))
	}
	b.seenM[k] = ids
	return ids
}

func parseMentions(data []byte) []string {
	all := mentionRegexp.FindAll(data, -1)
	ids := []string{}
	seen := map[string]bool{}
	for i := len(all) - 1; i >= 0 && len(ids) < maxMentions; i-- {
		if id := string(all[i]); !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}
