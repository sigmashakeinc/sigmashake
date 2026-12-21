package cli

type procParent struct {
	pid, ppid int
}

func childPIDsOf(procs []procParent, self int) []int {
	var pids []int
	for _, p := range procs {
		if p.ppid == self && p.pid > 1 {
			pids = append(pids, p.pid)
		}
	}
	return pids
}
