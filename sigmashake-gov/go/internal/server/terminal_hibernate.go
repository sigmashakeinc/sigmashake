package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	hibernateDefaultIdleMinutes = 30
	hibernateMinIdleMinutes     = 1
	hibernateMaxIdleMinutes     = 10080
	hibernateMaxBody            = 8 << 10
	hibernateMaxIDs             = 16
)

const (
	hibernateErrCodeBadQuery = "hibernate_invalid_query"
	hibernateErrCodeBadBody  = "hibernate_invalid_body"
)

func (r *Router) registerTerminalHibernate() {
	r.mux.HandleFunc("GET /api/terminal/hibernate", r.handleHibernateList)
	r.mux.HandleFunc("GET /api/terminal/hibernate/candidates", r.handleHibernateCandidates)
	r.mux.HandleFunc("POST /api/terminal/hibernate", r.handleHibernateRun)
	r.mux.HandleFunc("GET /api/terminal/memory", r.handleTerminalMemory)
	r.wireAutoHibernate()
}

func (r *Router) wireAutoHibernate() {
	if r.termHub == nil {
		return
	}
	p, warn := terminal.AutoHibernatePolicyFromEnv(nil)
	if warn != "" {
		log.Printf("[terminal/hibernate] %s", warn)
	}
	r.termHub.SetAutoHibernate(p)
}

type hibernateListJSON struct {
	Hibernated         []string             `json:"hibernated"`
	HibernatedAt       map[string]time.Time `json:"hibernatedAt"`
	HibernateSupported bool                 `json:"hibernateSupported"`
	MemorySupported    bool                 `json:"memorySupported"`
	Auto               hibernateAutoJSON    `json:"auto"`
}

type hibernateAutoJSON struct { //goperf:ignore GP001 wire key order
	Enabled         bool   `json:"enabled"`
	IdleMinutes     int    `json:"idleMinutes"`
	IncludeAttached bool   `json:"includeAttached"`
	LastSweepAt     string `json:"lastSweepAt"`
	Hibernated      int    `json:"hibernated"`
	FreedBytes      uint64 `json:"freedBytes"`
}

type hibernateCandidateJSON struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Agent          string  `json:"agent"`
	AgentSessionID string  `json:"agentSessionId,omitempty"`
	Cwd            string  `json:"cwd"`
	IdleSeconds    float64 `json:"idleSeconds"`
	IdleMinutes    int     `json:"idleMinutes"`
	Attached       int     `json:"attached"`
	Busy           string  `json:"busy"`
	RSSBytes       uint64  `json:"rssBytes"`
	SwapBytes      uint64  `json:"swapBytes"`
	MemoryBytes    uint64  `json:"memoryBytes"`
	MemoryKnown    bool    `json:"memoryKnown"`
	Hibernatable   bool    `json:"hibernatable"`
	ReasonCode     string  `json:"reasonCode"`
	Reason         string  `json:"reason"`
}

type hibernateCandidatesJSON struct {
	IdleMinutes        int                      `json:"idleMinutes"`
	HibernateSupported bool                     `json:"hibernateSupported"`
	MemorySupported    bool                     `json:"memorySupported"`
	TotalMemoryBytes   uint64                   `json:"totalMemoryBytes"`
	Sessions           []hibernateCandidateJSON `json:"sessions"`
}

type hibernateRequest struct {
	IDs         []string `json:"ids"`
	IdleMinutes int      `json:"idleMinutes"`
}

type hibernateResultJSON struct { //goperf:ignore GP001 wire key order
	ID          string `json:"id"`
	Result      string `json:"result"`
	OK          bool   `json:"ok"`
	FreedBytes  uint64 `json:"freedBytes"`
	MemoryKnown bool   `json:"memoryKnown"`
	Reaped      int    `json:"reaped"`
	ReasonCode  string `json:"reasonCode,omitempty"`
	Message     string `json:"message,omitempty"`
}

type hibernateRunJSON struct {
	Results    []hibernateResultJSON `json:"results"`
	Hibernated int                   `json:"hibernated"`
	Refused    int                   `json:"refused"`
	FreedBytes uint64                `json:"freedBytes"`
}

func parseHibernateIdleMinutes(raw string) (int, string) {
	if raw == "" {
		return hibernateDefaultIdleMinutes, ""
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < hibernateMinIdleMinutes || n > hibernateMaxIdleMinutes {
		return 0, "idleMinutes must be an integer from " + strconv.Itoa(hibernateMinIdleMinutes) +
			" to " + strconv.Itoa(hibernateMaxIdleMinutes)
	}
	return n, ""
}

func (r *Router) handleHibernateList(w http.ResponseWriter, _ *http.Request) {
	ids, at := r.termHub.HibernatedIDs()
	a := r.termHub.AutoHibernateStatus()
	auto := hibernateAutoJSON{
		Enabled:         a.Enabled,
		IdleMinutes:     a.IdleMinutes,
		IncludeAttached: a.IncludeAttached,
		Hibernated:      a.Hibernated,
		FreedBytes:      a.FreedBytes,
	}
	if !a.LastSweepAt.IsZero() {
		auto.LastSweepAt = a.LastSweepAt.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, hibernateListJSON{
		Hibernated:         ids,
		HibernatedAt:       at,
		HibernateSupported: terminal.HibernateSupported(),
		MemorySupported:    terminal.HibernateMemorySupported(),
		Auto:               auto,
	})
}

func (r *Router) handleHibernateCandidates(w http.ResponseWriter, req *http.Request) {
	minutes, msg := parseHibernateIdleMinutes(req.URL.Query().Get("idleMinutes"))
	if msg != "" {
		writeTerminalError(w, http.StatusBadRequest, hibernateErrCodeBadQuery, msg)
		return
	}
	cands := r.termHub.HibernateCandidates(time.Duration(minutes) * time.Minute)
	out := hibernateCandidatesJSON{
		IdleMinutes:        minutes,
		HibernateSupported: terminal.HibernateSupported(),
		MemorySupported:    terminal.HibernateMemorySupported(),
		Sessions:           make([]hibernateCandidateJSON, 0, len(cands)),
	}
	for _, c := range cands {
		row := hibernateCandidateJSON{
			ID:             c.ID,
			Title:          c.Title,
			Agent:          c.Agent,
			AgentSessionID: c.AgentSessionID,
			Cwd:            r.cwdForSession(c.ID),
			IdleSeconds:    c.IdleSeconds,
			IdleMinutes:    int(c.IdleSeconds / 60),
			Attached:       c.Attached,
			Busy:           c.Busy,
			RSSBytes:       c.Mem.RSSBytes,
			SwapBytes:      c.Mem.SwapBytes,
			MemoryBytes:    c.Mem.Total(),
			MemoryKnown:    c.MemKnown,
			Hibernatable:   c.Hibernatable,
			ReasonCode:     c.ReasonCode,
			Reason:         c.Reason,
		}
		if c.Hibernatable && c.MemKnown {
			out.TotalMemoryBytes += row.MemoryBytes
		}
		out.Sessions = append(out.Sessions, row)
	}
	writeJSON(w, http.StatusOK, out)
}

func decodeHibernateRequest(w http.ResponseWriter, req *http.Request) (hibernateRequest, string) {
	var body hibernateRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, hibernateMaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return body, "request body is too large"
		}
		return body, "request body must be JSON {\"ids\": [...], \"idleMinutes\": N}"
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return body, "request body has data after the JSON value"
	}
	if len(body.IDs) == 0 {
		return body, "ids must hold at least one session id"
	}
	if len(body.IDs) > hibernateMaxIDs {
		return body, "ids may hold at most " + strconv.Itoa(hibernateMaxIDs) + " session ids"
	}
	if body.IdleMinutes < 0 || body.IdleMinutes > hibernateMaxIdleMinutes {
		return body, "idleMinutes must be 0 or an integer up to " + strconv.Itoa(hibernateMaxIdleMinutes)
	}
	return body, ""
}

func (r *Router) handleHibernateRun(w http.ResponseWriter, req *http.Request) {
	body, msg := decodeHibernateRequest(w, req)
	if msg != "" {
		writeTerminalError(w, http.StatusBadRequest, hibernateErrCodeBadBody, msg)
		return
	}
	minIdle := time.Duration(body.IdleMinutes) * time.Minute
	out := hibernateRunJSON{Results: make([]hibernateResultJSON, 0, len(body.IDs))}
	seen := map[string]bool{}
	for _, raw := range body.IDs {
		id := strings.TrimSpace(raw)
		if seen[id] {
			continue
		}
		seen[id] = true
		res := r.hibernateOne(id, minIdle)
		if res.OK {
			out.Hibernated++
			out.FreedBytes += res.FreedBytes
		} else {
			out.Refused++
		}
		out.Results = append(out.Results, res)
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *Router) hibernateOne(id string, minIdle time.Duration) hibernateResultJSON {
	refuse := func(code, msg string) hibernateResultJSON {
		return hibernateResultJSON{ID: id, Result: "refused:" + code, ReasonCode: code, Message: msg}
	}
	sess := r.termHub.Get(id)
	if id == "" || sess == nil {
		return refuse(terminal.HibernateReasonNotFound, "session not found")
	}
	res, err := sess.Hibernate(minIdle)
	if err != nil {
		return refuse(terminal.HibernateReasonCode(err), err.Error())
	}
	return hibernateResultJSON{
		ID:          id,
		Result:      "ok",
		OK:          true,
		FreedBytes:  res.FreedBytes,
		MemoryKnown: res.MemKnown,
		Reaped:      res.Reaped,
	}
}
