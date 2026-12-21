//go:build darwin

package terminal

import (
	"context"
	"os/exec"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const psTableTimeout = 2 * time.Second

func runPsTable() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), psTableTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,ppid=,rss=")
	winhide.Hide(cmd)
	return cmd.Output()
}

func readPsTable() *procTable {
	out, err := runPsTable()
	if err != nil {
		return newProcTable(nil)
	}
	return newProcTable(parsePsTable(out))
}

var psTableCache = newProcTableCache(readPsTable)

func sessionTreeMem(s *Session) (HibernateMem, bool) {
	pid := s.RootPID()
	if pid <= 0 {
		return HibernateMem{}, false
	}
	r := psTableCache.sumTrees([]int{pid})[pid]
	return r.mem, r.ok
}

func sampleTrees(roots []int) map[int]treeReading {
	return readPsTable().sumTrees(roots)
}
