package terminal

type SessionMemory struct {
	ID    string
	Known bool
	Mem   HibernateMem
	Procs int
}

func (h *Hub) SampleMemory() []SessionMemory {
	sessions := h.List()
	out := make([]SessionMemory, len(sessions))
	pidOf := make([]int, len(sessions))
	var roots []int
	for i, s := range sessions {
		out[i].ID = s.ID
		if s.isDormant() {
			continue
		}
		if pid := s.RootPID(); pid > 0 {
			pidOf[i] = pid
			roots = append(roots, pid)
		}
	}
	if len(roots) == 0 {
		return out
	}
	readings := sampleTrees(roots)
	for i, pid := range pidOf {
		if pid == 0 {
			continue
		}
		if r, ok := readings[pid]; ok && r.ok {
			out[i].Known = true
			out[i].Mem = r.mem
			out[i].Procs = r.procs
		}
	}
	return out
}
