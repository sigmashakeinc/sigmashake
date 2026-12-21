//go:build darwin

package terminal

func detectRemoteLauncher(s *Session) bool {
	shell := s.ptyPid()
	if shell <= 0 {
		return false
	}
	table, err := darwinProcTable()
	if err != nil {
		return true
	}
	return darwinRemoteLauncherUnder(shell, table)
}

func darwinRemoteLauncherUnder(shell int, table map[int]darwinProc) bool {
	children, comm := darwinTreeAccessors(table)
	kids := func(pid int) ([]int, bool) { return children(pid), true }
	names := func(pid int) (string, bool) { return comm(pid), true }
	argvOf := func(pid int) ([]string, bool) {
		if p, ok := table[pid]; ok && p.zombie {
			return nil, true
		}
		blob, err := darwinProcArgs(pid)
		if err != nil {
			return nil, false
		}
		argv, _, ok := parseProcArgs2(blob)
		return argv, ok
	}
	return nixRemoteLauncherUnder(shell, kids, names, argvOf)
}
