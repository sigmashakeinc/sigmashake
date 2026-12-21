package server

import "embed"

//go:embed terminal_plugin_dist/index.html terminal_plugin_dist/app.css terminal_plugin_dist/app.js
var terminalPluginEmbedFS embed.FS

const terminalPluginBundleSentinel = "<!-- ssg-terminal-plugin-placeholder -->"
