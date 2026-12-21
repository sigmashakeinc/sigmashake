package agentthreads

import "time"

func (m *Mirror) pruneStore(now time.Time) {
	m.mu.Lock()
	if now.Sub(m.lastPrune) < pruneEvery {
		m.mu.Unlock()
		return
	}
	m.lastPrune = now
	keep := make(map[string]bool, 2*len(m.ents))
	for k := range m.ents {
		keep[k] = true
		keep[m.opt.Store.Resolve(k)] = true
	}
	m.mu.Unlock()
	n, err := m.opt.Store.Prune(now, pruneAge, keep)
	if err != nil {
		m.ReportError(err)
	} else if n > 0 {
		m.opt.Logf("removed %d old ended threads from the store", n)
	}
}
