// Package plugins holds the plugins that come with fazai: one folder each, with its plugin.json
// and Lua code. docs/plugins-api.md describes the format.
package plugins

import "embed"

// FS has one folder per plugin at its root, named after the plugin's id.
//
//go:embed automations browser canvas gallery notes ttb
var FS embed.FS
