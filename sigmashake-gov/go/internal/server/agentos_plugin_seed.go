package server

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const agentOSPluginID = "agent-os"

const agentOSPluginVersion = "0.1.0"

const agentOSPluginName = "Agent OS"

//go:embed agentos_plugin_dist/index.html agentos_plugin_dist/styles.css agentos_plugin_dist/health.js agentos_plugin_dist/plugin.json
var agentOSPluginEmbedFS embed.FS

var agentOSBundleFiles = []string{"index.html", "styles.css", "health.js"}

func agentOSManifestFrom(raw []byte) map[string]any {
	doc := map[string]any{}
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		doc = map[string]any{}
	}
	doc["id"] = agentOSPluginID
	doc["version"] = agentOSPluginVersion
	doc["name"] = agentOSPluginName
	doc["entry"] = "index.html"
	return doc
}

func agentOSInstallRecord() map[string]any {
	return map[string]any{
		"id":                  agentOSPluginID,
		"version":             agentOSPluginVersion,
		"installed_at":        time.Now().UTC().Format(time.RFC3339),
		"source_pack_id":      nil,
		"source_repo":         nil,
		"content_hash":        "",
		"signing_fingerprint": "",
		"enabled":             true,
		"category":            "observability",
		"author_github":       nil,
		"homepage_url":        nil,
		"repo_url":            nil,
	}
}

func seedAgentOSPlugin(root string) {
	dir := filepath.Join(root, agentOSPluginID)
	distDir := filepath.Join(dir, "dist")
	installPath := filepath.Join(dir, ".installed.json")

	existing := pluginSeedReadInstall(installPath)
	if existing != nil && pluginSeedIsMarketplaceInstall(existing) {
		fmt.Fprintf(os.Stderr, "ssg: agent-os plugin seed: marketplace install found, leaving it as-is\n")
		return
	}
	if !pluginSeedPrepareDirs("agent-os", dir) {
		return
	}

	agentOSSeedManifest(dir)
	agentOSSeedInstallRecord(installPath, existing != nil)
	wrote := agentOSSeedBundle(distDir)
	fmt.Fprintf(os.Stderr, "ssg: agent-os plugin seed: ok (root=%s, bundle=wrote %d/%d files)\n", root, wrote, len(agentOSBundleFiles))
}

func agentOSSeedManifest(dir string) {
	template, _ := agentOSPluginEmbedFS.ReadFile("agentos_plugin_dist/plugin.json")
	manifest, _ := json.MarshalIndent(agentOSManifestFrom(template), "", "  ")
	if _, err := pluginSeedWriteIfChanged(filepath.Join(dir, "plugin.json"), append(manifest, '\n'), pluginSeedWriteTop); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: agent-os plugin seed: write plugin.json: %v\n", err)
	}
}

func agentOSSeedInstallRecord(installPath string, exists bool) {
	if exists {
		if factoryPluginConvergeInstallRecord(installPath) {
			fmt.Fprintf(os.Stderr, "ssg: agent-os plugin seed: converged local install record to built-in shape\n")
		}
		return
	}
	record, _ := json.MarshalIndent(agentOSInstallRecord(), "", "  ")
	if err := pluginSeedWriteTop(installPath, append(record, '\n'), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: agent-os plugin seed: write .installed.json: %v\n", err)
	}
}

func agentOSSeedBundle(distDir string) int {
	wrote := 0
	for _, name := range agentOSBundleFiles {
		data, err := agentOSPluginEmbedFS.ReadFile("agentos_plugin_dist/" + name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ssg: agent-os plugin seed: embedded %s unreadable: %v\n", name, err)
			continue
		}
		changed, err := pluginSeedWriteIfChanged(filepath.Join(distDir, name), data, pluginSeedWriteDist)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ssg: agent-os plugin seed: write dist/%s: %v\n", name, err)
			continue
		}
		if changed {
			wrote++
		}
	}
	return wrote
}

func (r *Router) handleAgentOSPluginShell(w http.ResponseWriter, req *http.Request) {
	r.agentOSServeShell(w, req)
}

func agentOSStaticFileIsPublic(req *http.Request) bool {
	return isPluginStaticAssetRequest(req) && req.PathValue("path") != agentOSNoteName
}

func (r *Router) handleAgentOSPluginAssetOrShell(w http.ResponseWriter, req *http.Request) {
	if rel := req.PathValue("path"); rel != "" && rel != "/" {
		if rel == agentOSNoteName {
			agentOSServeNote(w)
			return
		}
		r.phostServeAsset(w, req, agentOSPluginID, rel)
		return
	}
	r.agentOSServeShell(w, req)
}

func (r *Router) registerAgentOSPlugin() {
	r.mux.HandleFunc("GET /plugins/agent-os", r.handleAgentOSPluginShell)
	r.mux.HandleFunc("GET /plugins/agent-os/{path...}", r.handleAgentOSPluginAssetOrShell)
}
