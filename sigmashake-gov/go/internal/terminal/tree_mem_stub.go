//go:build !linux && !darwin && !windows

package terminal

func sessionTreeMem(_ *Session) (HibernateMem, bool) { return HibernateMem{}, false }

func sampleTrees(roots []int) map[int]treeReading { return newProcTable(nil).sumTrees(roots) }
