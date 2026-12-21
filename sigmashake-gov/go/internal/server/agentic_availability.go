package server

import (
	"context"
	"net/http"
	"runtime"
	"strconv"
	"sync"
	"time"
)

const (
	agenticModeInSSG = "in-ssg"
	agenticModeNone  = "none"
	agenticModeChild = "child"
	agenticModeHost  = "host"
	agenticModeNA    = "n/a"
)

const (
	agenticStateReady        = "ready"
	agenticStateNotRunning   = "not-running"
	agenticStateNotAvailable = "not-available"
)

const agenticAvailabilityPath = "/api/json/agentic/availability"

const (
	agenticReasonBun            = "needs the Bun runtime, which this install does not include"
	agenticReasonNoGate         = "the build gate does not run on Windows"
	agenticReasonNoDuckDB       = "needs the native DuckDB binding, which this OS does not have"
	agenticReasonOSUnknown      = "this OS is not supported by this install"
	agenticReasonNotRunning     = "the daemon does not answer; the SigmaShake Desktop app starts it"
	agenticReasonHostNotRunning = "the daemon is a Bun service of the SigmaShake workspace and does not answer on this computer"
)

type agenticCell struct {
	Mode   string
	Reason string
}

func agenticInSSG() agenticCell           { return agenticCell{Mode: agenticModeInSSG} }
func agenticNone() agenticCell            { return agenticCell{Mode: agenticModeNone} }
func agenticChild() agenticCell           { return agenticCell{Mode: agenticModeChild} }
func agenticHost() agenticCell            { return agenticCell{Mode: agenticModeHost} }
func agenticNA(reason string) agenticCell { return agenticCell{Mode: agenticModeNA, Reason: reason} }

var agenticAvailability = map[string]map[string]agenticCell{
	"linux": {
		"terminal":     agenticInSSG(),
		"factory":      agenticNone(),
		"workspace":    agenticNone(),
		"agent-os":     agenticHost(),
		"vitals":       agenticChild(),
		"openrig":      agenticChild(),
		"traffic":      agenticHost(),
		"mailbox":      agenticHost(),
		"messageboard": agenticHost(),
		"worktrees":    agenticHost(),
	},
	"darwin": {
		"terminal":     agenticInSSG(),
		"factory":      agenticNone(),
		"workspace":    agenticNone(),
		"agent-os":     agenticNA(agenticReasonBun),
		"vitals":       agenticChild(),
		"openrig":      agenticChild(),
		"traffic":      agenticHost(),
		"mailbox":      agenticNA(agenticReasonBun),
		"messageboard": agenticNA(agenticReasonBun + "; " + agenticReasonNoDuckDB),
		"worktrees":    agenticHost(),
	},
	"windows": {
		"terminal":     agenticInSSG(),
		"factory":      agenticNone(),
		"workspace":    agenticNone(),
		"agent-os":     agenticNA(agenticReasonBun),
		"vitals":       agenticChild(),
		"openrig":      agenticChild(),
		"traffic":      agenticNA(agenticReasonNoGate),
		"mailbox":      agenticNA(agenticReasonBun),
		"messageboard": agenticNA(agenticReasonBun + "; " + agenticReasonNoDuckDB),
		"worktrees":    agenticHost(),
	},
}

type agenticPluginInfo struct {
	ID   string
	Name string
	Port int

	HealthPath string
}

var agenticPluginOrder = []agenticPluginInfo{
	{"terminal", "Terminal", 0, ""},
	{"factory", "Software Factory", 0, ""},
	{"workspace", "Workspace", 0, ""},
	{"agent-os", "Agent OS", 7930, "/health"},
	{"vitals", "Vitals", 7914, "/healthz"},
	{"openrig", "OpenRig", 7957, "/healthz"},
	{"traffic", "Traffic", 7912, "/healthz"},
	{"mailbox", "Mailbox", 7944, "/health"},
	{"messageboard", "Message Board", 7934, "/health"},
	{"worktrees", "Worktrees", 7954, "/healthz"},
}

func agenticCellFor(goos, id string) agenticCell {
	if row, ok := agenticAvailability[goos]; ok {
		if cell, ok := row[id]; ok {
			return cell
		}
	}
	switch id {
	case "terminal":
		return agenticInSSG()
	case "factory", "workspace":
		return agenticNone()
	}
	return agenticNA(agenticReasonOSUnknown)
}

type agenticPluginRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Daemon string `json:"daemon"`
	Port   int    `json:"port"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

type agenticAvailabilityReply struct {
	OK      bool               `json:"ok"`
	OS      string             `json:"os"`
	Plugins []agenticPluginRow `json:"plugins"`
}

var agenticGOOS = runtime.GOOS

const agenticProbeTimeout = 400 * time.Millisecond

var agenticProbeClient = &http.Client{
	Transport: &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

var agenticProbe = func(ctx context.Context, port int, healthPath string) bool {
	ctx, cancel := context.WithTimeout(ctx, agenticProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+healthPath, nil)
	if err != nil {
		return false
	}
	resp, err := agenticProbeClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func agenticPluginsInBuild() []agenticPluginInfo {
	out := make([]agenticPluginInfo, len(agenticPluginOrder))
	copy(out, agenticPluginOrder)
	return out
}

func agenticProbeRow(ctx context.Context, wg *sync.WaitGroup, row *agenticPluginRow, info agenticPluginInfo, onUp func(*agenticPluginRow), onDown func(*agenticPluginRow)) {
	defer wg.Done()
	if agenticProbe(ctx, row.Port, info.HealthPath) {
		if onUp != nil {
			onUp(row)
		}
		return
	}
	if onDown != nil {
		onDown(row)
	}
}

func agenticRowUp(row *agenticPluginRow) {
	row.State = agenticStateReady
	row.Reason = ""
}

func agenticRowDown(reason string) func(*agenticPluginRow) {
	return func(row *agenticPluginRow) {
		row.State = agenticStateNotRunning
		row.Reason = reason
	}
}

func agenticDownReason(mode string) string {
	if mode == agenticModeHost {
		return agenticReasonHostNotRunning
	}
	return agenticReasonNotRunning
}

func agenticStartProbe(ctx context.Context, wg *sync.WaitGroup, row *agenticPluginRow, info agenticPluginInfo, cell agenticCell) {
	switch cell.Mode {
	case agenticModeNA:
		row.State = agenticStateNotAvailable
		row.Reason = cell.Reason
		if info.Port > 0 {
			wg.Add(1)
			go agenticProbeRow(ctx, wg, row, info, agenticRowUp, nil)
		}
	case agenticModeChild, agenticModeHost:
		wg.Add(1)
		go agenticProbeRow(ctx, wg, row, info, nil, agenticRowDown(agenticDownReason(cell.Mode)))
	}
}

func agenticRows(ctx context.Context, goos string) []agenticPluginRow {
	infos := agenticPluginsInBuild()
	rows := make([]agenticPluginRow, len(infos))
	var wg sync.WaitGroup
	for i, info := range infos {
		cell := agenticCellFor(goos, info.ID)
		rows[i] = agenticPluginRow{ID: info.ID, Name: info.Name, Daemon: cell.Mode, Port: info.Port, State: agenticStateReady}
		agenticStartProbe(ctx, &wg, &rows[i], info, cell)
	}
	wg.Wait()
	return rows
}

func (r *Router) handleAgenticAvailability(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, agenticAvailabilityReply{
		OK:      true,
		OS:      agenticGOOS,
		Plugins: agenticRows(req.Context(), agenticGOOS),
	})
}

func browserPluginAvailabilityAllowed(pluginID, method, path string) bool {
	if method != http.MethodGet || path != agenticAvailabilityPath {
		return false
	}
	if pluginID == agentOSPluginID {
		return true
	}
	return agenticIsSeededID(pluginID) && agenticSeededInstallOnDisk(pluginID)
}
