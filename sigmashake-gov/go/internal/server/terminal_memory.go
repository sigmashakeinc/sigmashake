package server

import (
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const termMemCacheTTL = 2 * time.Second

var (
	termMemNow    = time.Now
	termMemSample = func(h *terminal.Hub) []terminal.SessionMemory { return h.SampleMemory() }
)

type termMemCache struct {
	mu   sync.Mutex
	have bool
	at   time.Time
	body terminalMemoryJSON
}

type terminalMemoryRowJSON struct {
	ID        string `json:"id"`
	Known     bool   `json:"known"`
	RSSBytes  uint64 `json:"rssBytes"`
	SwapBytes uint64 `json:"swapBytes"`
	Bytes     uint64 `json:"bytes"`
	Procs     int    `json:"procs"`
}

type terminalMemoryJSON struct {
	Supported  bool                    `json:"supported"`
	SampledAt  string                  `json:"sampledAt"`
	TotalBytes uint64                  `json:"totalBytes"`
	Sessions   []terminalMemoryRowJSON `json:"sessions"`
}

func (r *Router) handleTerminalMemory(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.termMem.sampleBody(r.termHub))
}

func (c *termMemCache) sampleBody(h *terminal.Hub) terminalMemoryJSON {
	if h == nil {
		return buildTerminalMemory(nil, termMemNow())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := termMemNow()
	if age := now.Sub(c.at); c.have && age >= 0 && age < termMemCacheTTL {
		return c.body
	}
	c.body = buildTerminalMemory(termMemSample(h), now)
	c.at = termMemNow()
	c.have = true
	return c.body
}

func buildTerminalMemory(rows []terminal.SessionMemory, at time.Time) terminalMemoryJSON {
	out := terminalMemoryJSON{
		Supported: terminal.HibernateMemorySupported(),
		SampledAt: at.UTC().Format(time.RFC3339),
		Sessions:  make([]terminalMemoryRowJSON, 0, len(rows)),
	}
	for _, m := range rows {
		row := terminalMemoryRowJSON{ID: m.ID}
		if m.Known {
			row.Known = true
			row.RSSBytes = m.Mem.RSSBytes
			row.SwapBytes = m.Mem.SwapBytes
			row.Bytes = m.Mem.Total()
			row.Procs = m.Procs
			out.TotalBytes += row.Bytes
		}
		out.Sessions = append(out.Sessions, row)
	}
	return out
}
