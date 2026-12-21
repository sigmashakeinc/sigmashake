package server

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
)

const discordPluginID = "discord"

const (
	discordPluginVersion = "1.0.0"
	discordPluginName    = "Discord"
)

//go:embed discord_plugin_dist/index.html
var discordPluginEmbedFS embed.FS

func discordPluginManifest() map[string]any {
	return map[string]any{
		"id":          discordPluginID,
		"version":     discordPluginVersion,
		"name":        discordPluginName,
		"description": "Discord chat bridge. Chat messages start and drive governed agent terminals.",
		"entry":       "index.html",
		"nav": []map[string]any{
			{"label": "Discord", "path": "/plugins/discord/", "section": "tools", "order": 31},
		},
		"capabilities": map[string]any{
			"api": []string{
				"GET /api/agent-threads",
				"GET /api/chatbridge/events",
				"GET /api/chatbridge/mirror",
				"GET /api/chatbridge/needs-input",
				"GET /api/chatbridge/state",
			},
		},
	}
}

func discordPluginInstallRecord(enabled bool) map[string]any {
	return map[string]any{
		"id":                  discordPluginID,
		"version":             discordPluginVersion,
		"installed_at":        time.Now().UTC().Format(time.RFC3339),
		"source_pack_id":      nil,
		"source_repo":         nil,
		"content_hash":        "",
		"signing_fingerprint": "",
		"enabled":             enabled,
		"category":            "tools",
		"author_github":       nil,
		"homepage_url":        nil,
		"repo_url":            nil,
	}
}

func discordPluginSeedEnabled() bool {
	cfg, err := chatbridge.LoadConfig("")
	if err != nil {
		return true
	}
	return cfg.Discord.BotToken != "" || (cfg.Slack.AppToken != "" && cfg.Slack.BotToken != "")
}

func discordPluginEnabled() bool {
	loaded, errMsg := pluginsLoadOne(pluginsRoot(), discordPluginID)
	return errMsg == "" && loaded.install.Enabled
}

func withoutDiscord(ts []chatbridge.Transport) []chatbridge.Transport {
	out := make([]chatbridge.Transport, 0, len(ts))
	for _, t := range ts {
		if t.Name() != "discord" {
			out = append(out, t)
		}
	}
	return out
}

func (r *Router) discordPluginToggled() {
	if m := r.chatbridge; m != nil {
		go m.reload()
	}
}

func seedDiscordPlugin(root string) {
	dir := filepath.Join(root, discordPluginID)
	distDir := filepath.Join(dir, "dist")
	installPath := filepath.Join(dir, ".installed.json")

	existing := pluginSeedReadInstall(installPath)
	if existing != nil && pluginSeedIsMarketplaceInstall(existing) {
		fmt.Fprintf(os.Stderr, "ssg: discord plugin seed: marketplace install found, leaving it as-is\n")
		return
	}
	if !pluginSeedPrepareDirs("discord", dir) {
		return
	}

	manifest, _ := json.MarshalIndent(discordPluginManifest(), "", "  ")
	if _, err := pluginSeedWriteIfChanged(filepath.Join(dir, "plugin.json"), append(manifest, '\n'), pluginSeedWriteTop); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: discord plugin seed: write plugin.json: %v\n", err)
	}

	if existing != nil {
		if factoryPluginConvergeInstallRecord(installPath) {
			fmt.Fprintf(os.Stderr, "ssg: discord plugin seed: converged local install record to built-in shape\n")
		}
	} else {
		record, _ := json.MarshalIndent(discordPluginInstallRecord(discordPluginSeedEnabled()), "", "  ")
		if err := pluginSeedWriteTop(installPath, append(record, '\n'), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "ssg: discord plugin seed: write .installed.json: %v\n", err)
		}
	}

	page, err := discordPluginEmbedFS.ReadFile("discord_plugin_dist/index.html")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: discord plugin seed: embedded index.html unreadable: %v\n", err)
		return
	}
	if _, err := pluginSeedWriteIfChanged(filepath.Join(distDir, "index.html"), page, pluginSeedWriteDist); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: discord plugin seed: write dist/index.html: %v\n", err)
	}
}

func (r *Router) registerDiscordPlugin() {
	serve := func(w http.ResponseWriter, req *http.Request) {
		if rel := req.PathValue("path"); rel != "" && rel != "/" {
			r.phostServeAsset(w, req, discordPluginID, rel)
			return
		}
		r.phostServeShell(w, req, discordPluginID)
	}
	r.mux.HandleFunc("GET /plugins/discord", serve)
	r.mux.HandleFunc("GET /plugins/discord/{path...}", serve)
}
