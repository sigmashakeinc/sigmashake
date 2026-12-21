//go:build darwin

package terminal

func init() {
	sigtermReader = darwinSigtermReader
}

func darwinSigtermReader() sigtermProcReader {
	var table map[int]darwinProc
	load := func() bool {
		t, err := darwinProcTable()
		if err != nil {
			return false
		}
		table = t
		return true
	}
	return sigtermProcReader{
		findClaudes: func(shell int) []int {
			if !load() {
				return nil
			}
			children, comm := darwinTreeAccessors(table)
			return claudePidsFromTree(shell, children, comm)
		},
		cmdline: func(pid int) (string, bool) {
			c := darwinCmdline(pid)
			return c, c != ""
		},
		parent: func(pid int) (int, bool) {
			if table == nil && !load() {
				return 0, false
			}
			p, ok := table[pid]
			return p.ppid, ok
		},
		alive: darwinSigtermAlive,
	}
}

func darwinSigtermAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if table, err := darwinProcTable(); err == nil {
		if p, ok := table[pid]; ok {
			return !p.zombie
		}
	}
	return killAlive(pid)
}
