package main

import (
	"strings"
	"testing"
)

// The browsers' folders below ~/.config, and where "all" writes a manifest, in order.
const (
	chromeDir   = "google-chrome"
	chromiumDir = "chromium"
	edgeDir     = "microsoft-edge"
	braveDir    = "BraveSoftware/Brave-Browser"
)

var allBrowserDirs = []string{chromeDir, chromiumDir, edgeDir, "net.imput.helium", braveDir}

// The Linux help text, byte for byte.
func TestBrowserUsageLinux(t *testing.T) {
	if browserUsage != "usage: fazai browser install [--browser chrome|chromium|edge|helium|brave|all]" {
		t.Errorf("browserUsage = %q", browserUsage)
	}
	const before = `usage: fazai [command]

  daemon            run fazai (default)
    --demo          scripted demo turn, no Hex/Claude/compositor input
    --headless      no GTK UI (events logged to stderr)
  ctl talk          start listening, or stop and send if listening (bind to a key)
  ctl talk start|stop|cancel
  ctl ask <text>    send a typed request
  ctl cancel        stop the current turn
  ctl approve|deny  answer the pending approval
  ctl new           start a new conversation
  ctl show [hud|window|settings|conversations]
  ctl yolo on|off|toggle  toggle approvals between yolo (ask for nothing) and the default
  ctl status        print the current state as JSON
  plugin <command>  list, install, turn on or write plugins; see "fazai plugin"
  voice <command>   list voices, get the local voice model or try it; see "fazai voice"
  mcp               MCP stdio server for the selected agent (fazai starts it)
  doctor            check Hex, the selected agent, compositor, input group, protocols
  browser install [--browser chrome|chromium|edge|helium|brave|all]
                    let the fazai browser extension reach fazai (writes native host files)
  browser-host      native messaging host (the browser starts it)
  version
`
	if usage != before {
		t.Errorf("usage changed:\n%s", usage)
	}
	if _, _, err := parseBrowserArgs([]string{"install", "--browser", "firefox"}); err == nil || !strings.Contains(err.Error(), "--browser must be chrome, chromium, edge, helium, brave or all") {
		t.Errorf("edge on Linux: err = %v", err)
	}
}
