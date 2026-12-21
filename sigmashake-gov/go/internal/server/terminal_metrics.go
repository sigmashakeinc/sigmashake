package server

import (
	"net/http"
	"sync"
	"time"
)

const terminalMetricsTTL = 5 * time.Second

type terminalMetricsCache struct {
	mu       sync.Mutex
	valid    bool
	dayStart int64
	at       time.Time
	response terminalMetricsResponse
}

var terminalMetricsCaches sync.Map

func (r *Router) terminalMetricsCache() *terminalMetricsCache {
	v, _ := terminalMetricsCaches.LoadOrStore(r, &terminalMetricsCache{})
	return v.(*terminalMetricsCache)
}

var terminalMetricDecisions = [...]string{"allow", "block", "ask", "log", "force", "shadow"}
var terminalMetricsNow = time.Now

type terminalMetricsResponse struct {
	AsOf      int64            `json:"as_of"`
	DayStart  int64            `json:"day_start"`
	Available bool             `json:"available"`
	Decisions map[string]int64 `json:"decisions,omitempty"`
	Total     *int64           `json:"total,omitempty"`
}

type terminalMetricRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func readTerminalMetricCounts(rows terminalMetricRows) (map[string]int64, int64, error) {
	counts := make(map[string]int64, len(terminalMetricDecisions))
	for _, decision := range terminalMetricDecisions {
		counts[decision] = 0
	}
	var total int64
	for rows.Next() {
		var decision string
		var count int64
		if err := rows.Scan(&decision, &count); err != nil {
			return nil, 0, err
		}
		counts[decision] = count
		total += count
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return counts, total, nil
}

func applyTerminalMetricRows(
	response *terminalMetricsResponse,
	rows terminalMetricRows,
) bool {
	counts, total, err := readTerminalMetricCounts(rows)
	if err != nil {
		return false
	}
	response.Available = true
	response.Decisions = counts
	response.Total = &total
	return true
}

func (r *Router) handleTerminalMetrics(w http.ResponseWriter, req *http.Request) {
	now := terminalMetricsNow()
	dayStart := time.Date(
		now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location(),
	)
	nextDayStart := dayStart.AddDate(0, 0, 1)
	response := terminalMetricsResponse{
		AsOf:      now.Unix(),
		DayStart:  dayStart.Unix(),
		Available: false,
	}
	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusOK, response)
		return
	}

	c := r.terminalMetricsCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if age := now.Sub(c.at); c.valid && c.dayStart == response.DayStart && age >= 0 && age < terminalMetricsTTL {
		writeJSON(w, http.StatusOK, c.response)
		return
	}

	rows, err := r.db.SQLDB().QueryContext(req.Context(),
		`SELECT decision, COUNT(*)
		 FROM audit_log
		 WHERE timestamp >= ?
		   AND timestamp < ?
		   AND tool != '__session'
		   AND decision IN ('allow', 'block', 'ask', 'log', 'force', 'shadow')
		 GROUP BY decision
		 LIMIT 6`,
		response.DayStart,
		nextDayStart.Unix(),
	)
	if err != nil {
		writeJSON(w, http.StatusOK, response)
		return
	}
	defer rows.Close()

	if !applyTerminalMetricRows(&response, rows) {
		writeJSON(w, http.StatusOK, response)
		return
	}
	c.valid, c.dayStart, c.at, c.response = true, response.DayStart, now, response
	writeJSON(w, http.StatusOK, response)
}
