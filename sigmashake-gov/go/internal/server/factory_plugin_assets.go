package server

import "embed"

//go:embed factory_plugin_dist/index.html factory_plugin_dist/app.css factory_plugin_dist/app.js
var factoryPluginEmbedFS embed.FS

const factoryPluginBundleSentinel = "<!-- ssg-factory-plugin-placeholder -->"
