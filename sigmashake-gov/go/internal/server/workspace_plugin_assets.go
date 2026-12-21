package server

import "embed"

//go:embed workspace_plugin_dist/index.html workspace_plugin_dist/app.css workspace_plugin_dist/app.js
var workspacePluginEmbedFS embed.FS

const workspacePluginBundleSentinel = "<!-- ssg-workspace-plugin-placeholder -->"
