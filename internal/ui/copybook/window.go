package copybook

import "fmt"

// Main window copy: the product name and the sidebar's navigation. Each page's own
// headline and text live in that page's file.
const (
	// WindowTitle is the toplevel's title, shown by the compositor and task switchers, and
	// the brand at the top of the sidebar.
	WindowTitle Key = "fazai"

	// WindowNav is the accessible name of the sidebar's group of page buttons.
	WindowNav Key = "Pages"

	// Navigation items, one per page.
	WindowNavConversations Key = "Conversations"
	WindowNavSettings      Key = "Settings"
	WindowNavPlugins       Key = "Plugins"
	WindowNavSetup         Key = "Setup"
)

const windowRunsOn = "Runs on %s"

// WindowRunsOn names the saved agent at the foot of the sidebar, e.g. "Runs on Codex".
func WindowRunsOn(agent string) string { return fmt.Sprintf(windowRunsOn, agent) }
