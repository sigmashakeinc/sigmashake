package ruleinbox

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/sigmashakeinc/ssg-go/internal/govguard"
)

var planFileCalls atomic.Uint64

type memoEntry struct {
	stat     fileStat
	prop     Proposal
	name     string
	ruleIDs  []string
	dep      string
	hidden   bool
	floorDep bool
}

var (
	planMemo    = map[string]memoEntry{}
	planMemoKey string
)

func memoKeyOf(cfg Config) string {
	return fmt.Sprintf("%s|%s|%v", cfg.ProjectRoot, cfg.RulesDir, foldNames)
}

func memoPlan(cfg Config, scope *scopeIndex, f fileStat, last map[string]memoEntry) memoEntry {
	if e, ok := last[f.path]; ok && e.prop.SHA != "" && e.stat == f && e.dep == depOf(&e, scope) {
		return e
	}
	pl := planFile(cfg, scope, f)
	e := memoEntry{stat: f, prop: pl.prop, hidden: pl.hidden, ruleIDs: pl.ruleIDs}
	if !pl.hidden && pl.prop.Status == StatusPending {
		e.prop.dupKey = dupKeyOf(f.path, pl.staged)
	}
	if pl.staged != nil && pl.staged.err == nil {
		if name, err := targetNameFor(f.path, pl.staged); err == nil {
			e.name = name
		}
		e.floorDep = readsFloor(pl.staged)
	}
	e.dep = depOf(&e, scope)
	return e
}

func readsFloor(staged *parsedFile) bool {
	for _, pr := range staged.rules {
		for _, d := range govguard.RuleDecisions(pr) {
			if !isDenyWord(d) {
				return true
			}
		}
	}
	return false
}

func isDenyWord(d string) bool {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "block", "deny":
		return true
	}
	return false
}

func depOf(e *memoEntry, scope *scopeIndex) string {
	var b strings.Builder
	if e.name != "" {
		scope.writeFiles(&b, scope.byName[nameKey(e.name)])
	}
	for _, id := range e.ruleIDs {
		b.WriteString("|")
		scope.writeFiles(&b, scope.idFiles[id])
	}
	if t := e.prop.Target; t != "" {
		if fi, err := os.Lstat(t); err == nil {
			fmt.Fprintf(&b, "|t:%v:%d:%d", fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		} else {
			b.WriteString("|t:absent")
		}
	}
	if e.floorDep {
		fmt.Fprintf(&b, "|f:%+v", scope.floor)
	}
	return b.String()
}

func (s *scopeIndex) writeFiles(b *strings.Builder, paths []string) {
	for _, p := range paths {
		st := s.statOf[p]
		fmt.Fprintf(b, "%s:%d:%d;", p, st.size, st.mtime)
	}
}
