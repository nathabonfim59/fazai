// Package docs embeds the pages fazai itself reads.
package docs

import _ "embed"

// PluginsAPI is the plugin reference, which the agent reads through the plugin_guide tool.
//
//go:embed plugins-api.md
var PluginsAPI string
