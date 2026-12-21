package server

import (
	"context"
	"database/sql"
	"io/fs"
	"net/http"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	graphTreeMaxPaths = 2500

	graphTreeMaxDepth = 8

	graphTreeGitTimeout = 3 * time.Second

	graphTreeCacheTTL = 60 * time.Second
)

var graphTreeSkipDirs = map[string]bool{
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"public":       true,
	"coverage":     true,
	"target":       true,
	"vendor":       true,
}

type graphTreeResponse struct {
	Project   string   `json:"project"`
	Root      string   `json:"root"`
	Files     []string `json:"files"`
	Truncated bool     `json:"truncated"`
	Total     int      `json:"total"`
}

type graphTreeCacheEntry struct {
	resp      graphTreeResponse
	expiresAt time.Time
}

var (
	graphTreeCacheMu sync.Mutex
	graphTreeCache   = map[string]graphTreeCacheEntry{}
)

func (r *Router) registerGraphTree() {
	r.mux.HandleFunc("GET /api/json/graph/tree", r.handleGraphTree)
}

func (r *Router) handleGraphTree(w http.ResponseWriter, req *http.Request) {
	projectID := req.URL.Query().Get("project")
	if projectID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "project required"})
		return
	}
	if r.db == nil || r.db.SQLDB() == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown project"})
		return
	}
	cwd, ok := graphTreeResolveProjectCwdCtx(req.Context(), r.db.SQLDB(), r.db.ReadSQLCtx(req.Context()), projectID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown project"})
		return
	}
	writeJSON(w, http.StatusOK, graphTreeBuildCached(req.Context(), projectID, cwd))
}

func graphTreeResolveProjectCwdCtx(ctx context.Context, sqlDB, readDB *sql.DB, projectID string) (string, bool) {
	if sqlDB == nil || projectID == "" || projectID == projectsJSONUnspecifiedID {
		return "", false
	}
	for _, info := range getSessionProjectsSnapshot(ctx, sqlDB, readDB) {
		if info.project.id == projectID && info.cwd != "" {
			return info.cwd, true
		}
	}
	return "", false
}

func graphTreeBuildCached(ctx context.Context, projectID, cwd string) graphTreeResponse {
	now := time.Now()

	graphTreeCacheMu.Lock()
	if e, ok := graphTreeCache[projectID]; ok && now.Before(e.expiresAt) {
		resp := e.resp
		graphTreeCacheMu.Unlock()
		return resp
	}
	graphTreeCacheMu.Unlock()

	files, gitOK := graphTreeListGit(ctx, cwd)
	if !gitOK {
		files = graphTreeListWalk(cwd)
	}
	capped, truncated, total := graphTreeCapFiles(files)
	resp := graphTreeResponse{
		Project:   projectID,
		Root:      cwd,
		Files:     capped,
		Truncated: truncated,
		Total:     total,
	}

	graphTreeCacheMu.Lock()
	graphTreeCache[projectID] = graphTreeCacheEntry{resp: resp, expiresAt: now.Add(graphTreeCacheTTL)}
	graphTreeCacheMu.Unlock()

	return resp
}

func graphTreeListGit(ctx context.Context, cwd string) (files []string, ok bool) {
	gitCtx, cancel := context.WithTimeout(ctx, graphTreeGitTimeout)
	defer cancel()

	cmd := exec.CommandContext(gitCtx, "git", "-C", cwd, "ls-files", "-z")
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" {
			continue
		}
		files = append(files, filepath.ToSlash(p))
	}
	return files, true
}

func graphTreeListWalk(cwd string) []string {
	root := filepath.Clean(cwd)
	var files []string

	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == root {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		depth := strings.Count(rel, "/") + 1

		if d.IsDir() {
			name := d.Name()
			if strings.HasPrefix(name, ".") || graphTreeSkipDirs[name] || depth > graphTreeMaxDepth {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || depth > graphTreeMaxDepth {
			return nil
		}
		files = append(files, rel)
		return nil
	})
	return files
}

func graphTreeCapFiles(files []string) ([]string, bool, int) {
	total := len(files)
	sort.Slice(files, func(i, j int) bool {
		di := strings.Count(files[i], "/")
		dj := strings.Count(files[j], "/")
		if di != dj {
			return di < dj
		}
		return files[i] < files[j]
	})
	if total > graphTreeMaxPaths {
		return files[:graphTreeMaxPaths], true, total
	}
	if files == nil {
		files = []string{}
	}
	return files, false, total
}
