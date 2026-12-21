package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	projectsJSONUnspecifiedID = "__unspecified__"

	projectsJSONUnspecifiedLabel = "Unspecified"

	projectsJSONActiveWindowS = 300

	projectsJSONMarkerWalkMax = 50

	projectsJSONResolveCacheMax = 512
)

var projectsJSONMarkers = []string{
	"CLAUDE.md",
	"package.json",
	"wrangler.toml",
	"wrangler.json",
	"wrangler.jsonc",
	"mix.exs",
	"Cargo.toml",
	".sigmashake",
	".git",
}

type projectsJSONResolvedProject struct {
	id    string
	label string
}

var projectsJSONResolveMu sync.Mutex

var projectsJSONResolveCache = make(map[string]projectsJSONResolvedProject, projectsJSONResolveCacheMax)
var projectsJSONResolveCacheKeys []string

func projectsJSONDirHasMarker(dir string) bool {
	for _, marker := range projectsJSONMarkers {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}

func projectsJSONNearestMarkerDir(startDir string) string {
	dir := startDir
	for depth := 0; depth < projectsJSONMarkerWalkMax; depth++ {
		if projectsJSONDirHasMarker(dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

func projectsJSONResolveProject(cwd string) projectsJSONResolvedProject {
	if cwd == "" {
		return projectsJSONResolvedProject{id: projectsJSONUnspecifiedID, label: projectsJSONUnspecifiedLabel}
	}

	projectsJSONResolveMu.Lock()
	hit, ok := projectsJSONResolveCache[cwd]
	projectsJSONResolveMu.Unlock()
	if ok {
		return hit
	}

	abs, err := filepath.Abs(cwd)
	if err != nil {
		abs = cwd
	}

	root := projectsJSONNearestMarkerDir(abs)
	if root == "" {
		root = abs
	}

	label := filepath.Base(root)
	if label == "" || label == "." || label == string(filepath.Separator) {
		label = root
	}

	resolved := projectsJSONResolvedProject{id: root, label: label}

	projectsJSONResolveMu.Lock()
	defer projectsJSONResolveMu.Unlock()

	if hit, ok := projectsJSONResolveCache[cwd]; ok {
		return hit
	}

	if len(projectsJSONResolveCacheKeys) >= projectsJSONResolveCacheMax {
		oldest := projectsJSONResolveCacheKeys[0]
		delete(projectsJSONResolveCache, oldest)
		projectsJSONResolveCacheKeys = projectsJSONResolveCacheKeys[1:]
	}
	projectsJSONResolveCache[cwd] = resolved
	projectsJSONResolveCacheKeys = append(projectsJSONResolveCacheKeys, cwd)
	return resolved
}

func projectsJSONSessionMapKey(client, sessionID string) string {
	return client + "::" + sessionID
}

type projectsJSONSessionInfo struct {
	cwd     string
	project projectsJSONResolvedProject
}

func projectsJSONLoadSessionProjectsCtx(ctx context.Context, sqlDB *sql.DB) (map[string]projectsJSONSessionInfo, error) {
	out := make(map[string]projectsJSONSessionInfo)
	if sqlDB == nil {
		return out, nil
	}

	rows, err := sqlDB.QueryContext(ctx,
		"SELECT client, session_id, input FROM audit_log WHERE tool = '__session' ORDER BY timestamp ASC")
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()

	sawOpen := make(map[string]bool)

	for rows.Next() {
		var clientNull sql.NullString
		var sessionIDNull sql.NullString
		var input string

		if err := rows.Scan(&clientNull, &sessionIDNull, &input); err != nil {
			continue
		}
		projectsJSONApplySessionRow(out, sawOpen, clientNull.String, sessionIDNull.String, input)
	}
	return out, rows.Err()
}

func projectsJSONApplySessionRow(out map[string]projectsJSONSessionInfo, sawOpen map[string]bool, client, sessionID, input string) {
	var parsed struct {
		Cwd   string `json:"cwd"`
		Event string `json:"event"`
	}
	if err := json.Unmarshal([]byte(input), &parsed); err != nil || parsed.Cwd == "" {
		return
	}
	key := projectsJSONSessionMapKey(client, sessionID)
	isOpen := parsed.Event == "open"
	if sawOpen[key] && !isOpen {
		return
	}
	out[key] = projectsJSONSessionInfo{
		cwd:     parsed.Cwd,
		project: projectsJSONResolveProject(parsed.Cwd),
	}
	if isOpen {
		sawOpen[key] = true
	}
}

type projectsJSONSummary struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Cwd          *string  `json:"cwd"`
	SessionCount int      `json:"session_count"`
	ActiveCount  int      `json:"active_count"`
	LastActivity int64    `json:"last_activity"`
	Clients      []string `json:"clients"`
}

func (r *Router) handleGetProjectsJSON(w http.ResponseWriter, req *http.Request) {
	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"projects":       []projectsJSONSummary{},
			"total_sessions": 0,
		})
		return
	}

	sqlDB := r.db.SQLDB()
	ctx := req.Context()

	readDB := r.db.ReadSQL()
	var sessionProjects map[string]projectsJSONSessionInfo
	projectsDone := make(chan struct{})
	go func() {
		defer close(projectsDone)
		sessionProjects = getSessionProjectsSnapshot(ctx, sqlDB, readDB)
	}()
	snap, err := getSessionsSnapshot(ctx, sqlDB, readDB)
	<-projectsDone
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"projects":       []projectsJSONSummary{},
			"total_sessions": 0,
			"error":          "projects list failed",
		})
		return
	}

	agg := make(map[string]*projectsJSONAgg)

	nowS := time.Now().Unix()
	totalSessions := 0

	for _, ent := range snap.entries {
		totalSessions++
		projectsJSONAggAdd(agg, ent, sessionProjects, nowS)
	}

	summaries := projectsJSONSortedSummaries(agg)

	writeJSON(w, http.StatusOK, map[string]any{
		"projects":       summaries,
		"total_sessions": totalSessions,
	})
}

type projectsJSONAgg struct {
	id           string
	label        string
	cwd          string
	sessionCount int
	activeCount  int
	lastActivity int64
	clients      map[string]struct{}
}

func projectsJSONAggAdd(agg map[string]*projectsJSONAgg, ent sessionsSnapshotEntry, sessionProjects map[string]projectsJSONSessionInfo, nowS int64) {
	client := ent.client
	sessionID := ent.sessionID.String
	lastTS := ent.ended

	key := projectsJSONSessionMapKey(client, sessionID)
	info, hasInfo := sessionProjects[key]

	var projectID, projectLabel, projectCwd string
	if hasInfo {
		projectID = info.project.id
		projectLabel = info.project.label
		projectCwd = info.cwd
	} else {
		projectID = projectsJSONUnspecifiedID
		projectLabel = projectsJSONUnspecifiedLabel
	}

	a, exists := agg[projectID]
	if !exists {
		a = &projectsJSONAgg{
			id:      projectID,
			label:   projectLabel,
			cwd:     projectCwd,
			clients: make(map[string]struct{}),
		}
		agg[projectID] = a
	}
	a.sessionCount++
	if nowS-lastTS < projectsJSONActiveWindowS {
		a.activeCount++
	}
	if lastTS > a.lastActivity {
		a.lastActivity = lastTS
	}
	if client != "" {
		a.clients[client] = struct{}{}
	}
	if a.cwd == "" && projectCwd != "" {
		a.cwd = projectCwd
	}
}

func projectsJSONSortedSummaries(agg map[string]*projectsJSONAgg) []projectsJSONSummary {
	summaries := make([]projectsJSONSummary, 0, len(agg))
	for _, a := range agg {
		clients := make([]string, 0, len(a.clients))
		for c := range a.clients {
			clients = append(clients, c)
		}
		sort.Strings(clients)

		var cwdPtr *string
		if a.cwd != "" {
			s := a.cwd
			cwdPtr = &s
		}

		summaries = append(summaries, projectsJSONSummary{
			ID:           a.id,
			Label:        a.label,
			Cwd:          cwdPtr,
			SessionCount: a.sessionCount,
			ActiveCount:  a.activeCount,
			LastActivity: a.lastActivity,
			Clients:      clients,
		})
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].LastActivity > summaries[j].LastActivity
	})
	return summaries
}

func (r *Router) registerProjectsJSON() {
	r.mux.HandleFunc("GET /api/json/projects", r.handleGetProjectsJSON)
}
