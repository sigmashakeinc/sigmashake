package server

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"
)

//go:embed agentic_plugin_dist
var agenticPluginEmbedFS embed.FS

const agenticPluginDistRoot = "agentic_plugin_dist"

const agenticStatusDir = "status"

var agenticStatusFiles = []string{"index.html", "status.js", "status.css"}

var agenticPageFiles = []string{"index.html", "theme-init.js", "app.js", "app.css", "tokens.css", "shell.css"}

var agenticOpenRigFiles = []string{"index.html", "app.js", "app.css"}

var agenticScionFiles = []string{"index.html", "app.js", "app.css"}

type agenticPluginSpec struct {
	ID          string
	Name        string
	Version     string
	Description string
	Category    string
	Icon        string
	NavLabel    string
	NavOrder    int
	PageDir     string
	PageFiles   []string
	LocalPage   bool
}

var agenticPluginSpecs = []agenticPluginSpec{
	{
		ID: "vitals", Name: "Vitals", Version: "0.1.2", Category: "observability", Icon: "❤️",
		Description: "Live host health and session risk: CPU, memory, swap, load and pressure.",
		NavLabel:    "Vitals", NavOrder: 37, PageDir: "vitals", PageFiles: agenticPageFiles,
	},
	{
		ID: "traffic", Name: "Traffic", Version: "0.1.3", Category: "observability", Icon: "🚦",
		Description: "Live traffic light for the build gate: who holds a slot and who waits.",
		NavLabel:    "Traffic", NavOrder: 38, PageDir: "traffic", PageFiles: agenticPageFiles,
	},
	{
		ID: "openrig", Name: "OpenRig", Version: "0.1.0", Category: "observability", Icon: "🤝",
		Description: "Teams of governed Claude Code seats: rigs, seats, edges and queue items. Read-only.",
		NavLabel:    "Rigs", NavOrder: 40, PageDir: "openrig", PageFiles: agenticOpenRigFiles,
	},
	{
		ID: scionPluginID, Name: "Scion", Version: "0.1.0", Category: "observability", Icon: "🌿",
		Description: "Scion health, the land queue, live progress of active lands and pushes, recent lands, 24 h metrics and failures. The page reads the local ssg daemon.",
		NavLabel:    "Scion", NavOrder: 39, PageDir: "sigmashake-scion", PageFiles: agenticScionFiles, LocalPage: true,
	},
	{
		ID: "mailbox", Name: "Mailbox", Version: "0.1.0", Category: "observability", Icon: "📬",
		Description: "Status of the agent mailbox daemon on this OS.",
		NavLabel:    "Mailbox", NavOrder: 41,
	},
	{
		ID: "messageboard", Name: "Message Board", Version: "0.1.0", Category: "observability", Icon: "📋",
		Description: "Status of the shared coordination board daemon on this OS.",
		NavLabel:    "Message Board", NavOrder: 42,
	},
	{
		ID: "worktrees", Name: "Worktrees", Version: "0.1.0", Category: "observability", Icon: "\U0001F333",
		Description: "Worktree hygiene for the monorepo: which git worktrees are active, stale, landed or live. Read-only.",
		NavLabel:    "Worktrees", NavOrder: 43, PageDir: "worktrees", PageFiles: agenticPageFiles,
	},
}

func agenticBundle(spec agenticPluginSpec, goos string) (string, []string) {
	mode := agenticCellFor(goos, spec.ID).Mode
	if spec.PageDir != "" && (spec.LocalPage || mode == agenticModeChild || mode == agenticModeHost) {
		return spec.PageDir, spec.PageFiles
	}
	return agenticStatusDir, agenticStatusFiles
}

func agenticManifest(spec agenticPluginSpec) map[string]any {
	return map[string]any{
		"id":          spec.ID,
		"version":     spec.Version,
		"name":        spec.Name,
		"description": spec.Description,
		"category":    spec.Category,
		"entry":       "index.html",
		"icon":        spec.Icon,
		"nav": []map[string]any{{
			"label":   spec.NavLabel,
			"path":    "/plugins/" + spec.ID + "/",
			"section": "tools",
			"order":   spec.NavOrder,
		}},
	}
}

func agenticInstallRecord(spec agenticPluginSpec) map[string]any {
	return map[string]any{
		"id":                  spec.ID,
		"version":             spec.Version,
		"installed_at":        time.Now().UTC().Format(time.RFC3339),
		"source_pack_id":      nil,
		"source_repo":         nil,
		"content_hash":        "",
		"signing_fingerprint": "",
		"enabled":             true,
		"category":            spec.Category,
		"author_github":       nil,
		"homepage_url":        nil,
		"repo_url":            nil,
	}
}

func seedAgenticPlugins(root string) {
	for _, spec := range agenticPluginSpecs {
		seedAgenticPlugin(root, spec, runtime.GOOS)
	}
}

func seedAgenticPlugin(root string, spec agenticPluginSpec, goos string) {
	dir := filepath.Join(root, spec.ID)
	installPath := filepath.Join(dir, ".installed.json")

	existing := pluginSeedReadInstall(installPath)
	if existing != nil && pluginSeedIsMarketplaceInstall(existing) {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: marketplace install found, leaving it as-is\n", spec.ID)
		return
	}
	if !pluginSeedPrepareDirs(spec.ID, dir) {
		return
	}

	agenticSeedManifest(dir, spec)
	agenticSeedInstallRecord(installPath, spec, existing != nil)
	embedDir, files := agenticBundle(spec, goos)
	agenticSeedPruneDist(dir, spec.ID, files)
	wrote := agenticSeedBundle(filepath.Join(dir, "dist"), spec.ID, embedDir, files)
	agenticSeedRemoveStatusFiles(dir, spec.ID, files)
	fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: ok (root=%s, bundle=%s, wrote %d/%d files)\n", spec.ID, root, embedDir, wrote, len(files))
}

func agenticSeedManifest(dir string, spec agenticPluginSpec) {
	manifest, _ := json.MarshalIndent(agenticManifest(spec), "", "  ")
	if _, err := pluginSeedWriteIfChanged(filepath.Join(dir, "plugin.json"), append(manifest, '\n'), pluginSeedWriteTop); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: write plugin.json: %v\n", spec.ID, err)
	}
}

func agenticSeedInstallRecord(installPath string, spec agenticPluginSpec, exists bool) {
	if exists {
		if factoryPluginConvergeInstallRecord(installPath) {
			fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: converged local install record to built-in shape\n", spec.ID)
		}
		pluginSeedConvergeRecordVersion(installPath, spec.Version, spec.ID)
		return
	}
	record, _ := json.MarshalIndent(agenticInstallRecord(spec), "", "  ")
	if err := pluginSeedWriteTop(installPath, append(record, '\n'), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: write .installed.json: %v\n", spec.ID, err)
	}
}

func agenticSeedBundle(distDir, id, embedDir string, files []string) int {
	wrote := 0
	for _, name := range files {
		data, err := agenticPluginEmbedFS.ReadFile(agenticPluginDistRoot + "/" + embedDir + "/" + name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: embedded %s/%s unreadable: %v\n", id, embedDir, name, err)
			continue
		}
		changed, err := pluginSeedWriteIfChanged(filepath.Join(distDir, name), data, pluginSeedWriteDist)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: write dist/%s: %v\n", id, name, err)
			continue
		}
		if changed {
			wrote++
		}
	}
	return wrote
}

func agenticOpenDistRoot(pluginDir, id string) (*os.Root, func()) {
	pluginRoot, err := pluginSeedRoot(pluginDir)
	if err != nil {
		return nil, nil
	}
	pr, err := os.OpenRoot(pluginRoot)
	if err != nil {
		return nil, nil
	}
	fi, err := pr.Lstat(pluginSeedDistName)
	if err != nil || !fi.IsDir() {
		_ = pr.Close()
		return nil, nil
	}
	dr, err := pr.OpenRoot(pluginSeedDistName)
	if err != nil {
		_ = pr.Close()
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: prune dist/: %v\n", id, err)
		return nil, nil
	}
	return dr, func() {
		_ = dr.Close()
		_ = pr.Close()
	}
}

func agenticReadDistEntries(dr *os.Root, id string) []fs.DirEntry {
	d, err := dr.Open(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: prune dist/: %v\n", id, err)
		return nil
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: prune dist/: %v\n", id, err)
		return nil
	}
	return entries
}

func agenticSeedPruneDist(pluginDir, id string, files []string) {
	dr, closeRoots := agenticOpenDistRoot(pluginDir, id)
	if dr == nil {
		return
	}
	defer closeRoots()
	for _, entry := range agenticReadDistEntries(dr, id) {
		name := entry.Name()
		if slices.Contains(files, name) && entry.Type().IsRegular() {
			continue
		}
		if err := dr.RemoveAll(name); err != nil {
			fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: prune dist/%s: %v\n", id, name, err)
			continue
		}
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: pruned dist/%s (not in the embedded bundle)\n", id, name)
	}
}

func agenticSeedRemoveStatusFiles(pluginDir, id string, files []string) {
	root, err := pluginSeedRoot(pluginDir)
	if err != nil {
		return
	}
	for _, name := range agenticStatusFiles {
		if slices.Contains(files, name) {
			continue
		}
		err := safeRemoveUnderRoot(root, filepath.Join(pluginSeedDistName, name))
		switch {
		case err == nil:
			fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: removed old dist/%s of the status page\n", id, name)
		case !errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: remove dist/%s: %v\n", id, name, err)
		}
	}
}

func (r *Router) agenticShellHandler(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.phostServeShell(w, req, id)
	}
}

func (r *Router) agenticAssetHandler(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if rel := req.PathValue("path"); rel != "" && rel != "/" {
			r.phostServeAsset(w, req, id, rel)
			return
		}
		r.phostServeShell(w, req, id)
	}
}

func (r *Router) registerAgenticPlugins() {
	r.mux.HandleFunc("GET "+agenticAvailabilityPath, r.handleAgenticAvailability)

	r.mux.HandleFunc("GET /plugins/vitals", r.agenticShellHandler("vitals"))
	r.mux.HandleFunc("GET /plugins/vitals/{path...}", r.agenticAssetHandler("vitals"))
	r.mux.HandleFunc("GET /plugins/traffic", r.agenticShellHandler("traffic"))
	r.mux.HandleFunc("GET /plugins/traffic/{path...}", r.agenticAssetHandler("traffic"))
	r.mux.HandleFunc("GET /plugins/openrig", r.agenticShellHandler("openrig"))
	r.mux.HandleFunc("GET /plugins/openrig/{path...}", r.agenticAssetHandler("openrig"))
	r.mux.HandleFunc("GET /plugins/sigmashake-scion", r.agenticShellHandler("sigmashake-scion"))
	r.mux.HandleFunc("GET /plugins/sigmashake-scion/{path...}", r.agenticAssetHandler("sigmashake-scion"))
	r.mux.HandleFunc("GET /plugins/mailbox", r.agenticShellHandler("mailbox"))
	r.mux.HandleFunc("GET /plugins/mailbox/{path...}", r.agenticAssetHandler("mailbox"))
	r.mux.HandleFunc("GET /plugins/messageboard", r.agenticShellHandler("messageboard"))
	r.mux.HandleFunc("GET /plugins/messageboard/{path...}", r.agenticAssetHandler("messageboard"))
	r.mux.HandleFunc("GET /plugins/worktrees", r.agenticShellHandler("worktrees"))
	r.mux.HandleFunc("GET /plugins/worktrees/{path...}", r.agenticAssetHandler("worktrees"))
}

func agenticIsSeededID(id string) bool {
	for _, spec := range agenticPluginSpecs {
		if spec.ID == id {
			return true
		}
	}
	return false
}

func agenticSeededInstallOnDisk(id string) bool {
	for _, spec := range agenticPluginSpecs {
		if spec.ID != id {
			continue
		}
		loaded, reason := pluginsLoadOne(pluginsRoot(), id)
		if reason != "" || loaded.install.Source != "" {
			return false
		}
		shape := phostSeededShape{id: spec.ID, version: spec.Version, name: spec.Name, scope: browserPluginScopeOrdinary}
		return phostSeededShapeMatches(loaded.manifest, loaded.install, shape)
	}
	return false
}

func AgenticIsSeededID(id string) bool {
	return agenticIsSeededID(id)
}

func AgenticSeededIDs() []string {
	ids := make([]string, 0, len(agenticPluginSpecs))
	for _, spec := range agenticPluginSpecs {
		ids = append(ids, spec.ID)
	}
	return ids
}
