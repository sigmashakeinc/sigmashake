package terminal

import (
	"strings"
	"time"
)

const liveAgentCacheTTL = 2 * time.Second

func (s *Session) LiveAgent() string {
	s.liveAgentMu.Lock()
	defer s.liveAgentMu.Unlock()
	if time.Since(s.liveAgentCacheAt) < liveAgentCacheTTL {
		return s.liveAgentCache
	}
	s.liveAgentCache = detectLiveAgent(s)
	s.liveAgentCacheAt = time.Now()
	return s.liveAgentCache
}

func (s *Session) liveAgentFresh() string {
	s.liveAgentMu.Lock()
	defer s.liveAgentMu.Unlock()
	s.liveAgentCache = detectLiveAgent(s)
	s.liveAgentCacheAt = time.Now()
	return s.liveAgentCache
}

const maxCommLen = 15

const (
	liveAgentMaxDepth = 8
	liveAgentMaxNodes = 512
)

var liveAgentComm = buildLiveAgentComm()

func buildLiveAgentComm() map[string]string {
	out := make(map[string]string, len(knownAgents))
	for _, a := range knownAgents {
		if a.Bin == "" {
			continue
		}
		out[a.ID] = a.Bin
	}
	return out
}

func liveAgentFromTree(root int, children func(int) []int, comm func(int) string, known map[string]string) string {
	id, _ := liveAgentPidFromTree(root, children, comm, known)
	return id
}

func liveAgentPidFromTree(root int, children func(int) []int, comm func(int) string, known map[string]string) (string, int) {
	if !liveAgentWalkArgsOK(root, children, comm, known) {
		return "", 0
	}

	type queued struct {
		pid   int
		depth int
	}
	queue := []queued{{pid: root, depth: 0}}
	visited := 0

	for len(queue) > 0 && visited < liveAgentMaxNodes {
		cur := queue[0]
		queue = queue[1:]
		visited++

		if name := comm(cur.pid); name != "" {
			if id, ok := liveAgentMatchComm(name, known); ok {
				return id, cur.pid
			}
		}

		if cur.depth >= liveAgentMaxDepth {
			continue
		}
		for _, child := range children(cur.pid) {
			queue = append(queue, queued{pid: child, depth: cur.depth + 1})
		}
	}
	return "", 0
}

func liveAgentWalkArgsOK(root int, children func(int) []int, comm func(int) string, known map[string]string) bool {
	return root > 0 && len(known) > 0 && children != nil && comm != nil
}

func liveAgentMatchComm(name string, known map[string]string) (string, bool) {
	for id, bin := range known {
		if commMatches(name, bin) {
			return id, true
		}
	}
	return "", false
}

const claudeToolShellMarker = "/shell-snapshots/snapshot-"

func treeHasCmdlineMarker(root int, children func(int) []int, cmdline func(int) string, marker string) bool {
	if !markerWalkArgsOK(root, children, cmdline, marker) {
		return false
	}
	type queued struct {
		pid   int
		depth int
	}
	queue := []queued{{pid: root, depth: 0}}
	visited := 0
	for len(queue) > 0 && visited < liveAgentMaxNodes {
		cur := queue[0]
		queue = queue[1:]
		visited++
		if cur.pid != root && strings.Contains(cmdline(cur.pid), marker) {
			return true
		}
		if cur.depth >= liveAgentMaxDepth {
			continue
		}
		for _, child := range children(cur.pid) {
			queue = append(queue, queued{pid: child, depth: cur.depth + 1})
		}
	}
	return false
}

func markerWalkArgsOK(root int, children func(int) []int, cmdline func(int) string, marker string) bool {
	return root > 0 && children != nil && cmdline != nil && marker != ""
}

func commMatches(comm, bin string) bool {
	if comm == "" || bin == "" {
		return false
	}
	if comm == bin {
		return true
	}
	if len(bin) > maxCommLen && comm == bin[:maxCommLen] {
		return true
	}
	return false
}
