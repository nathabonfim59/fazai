package copybook

import "fmt"

// Plugins page copy. A plugin's own name, description, phrases and errors are shown as written.
const (
	PluginsHeadline Key = "Plugins"
	PluginsLoading  Key = "Reading the plugins…"

	PluginsEmpty     Key = "No plugins yet"
	PluginsEmptyHint Key = "A plugin teaches fazai new things to do and new things you can say."

	PluginsBuiltIn       Key = "Comes with fazai"
	PluginsUnknownAuthor Key = "Author not named"

	PluginsMay        Key = "May"
	PluginsMayNothing Key = "Needs no permissions"
	PluginsSay        Key = "Say"

	PluginsCancel Key = "Cancel"
	PluginsTurnOn Key = "Turn on"
	PluginsRemove Key = "Remove"

	// PluginsChanged is said when a plugin asks for something else than the list just shown.
	PluginsChanged Key = "What this plugin asks for has changed. Read the list again."

	PluginsInstallTitle   Key = "Install a plugin"
	PluginsInstallHint    Key = "Download the plugin as a zip file, then run this in a terminal:"
	PluginsInstallCommand Key = "fazai plugin install file.zip"
	PluginsInstallTrust   Key = "Install only plugins from people you trust."
)

const (
	pluginsBy         = "by %s"
	pluginsAskTurnOn  = "Turn on %s? It may:"
	pluginsAskRemove  = "Remove %s? This deletes its files and settings."
	pluginsNotRunning = "Not running: %s"
	pluginsA11ySwitch = "%s, on or off"
	pluginsA11yRemove = "Remove %s"
	pluginsA11yShow   = "Show details of %s"
	pluginsA11yHide   = "Hide details of %s"
)

// PluginsBy names a plugin's author, e.g. "by Ana".
func PluginsBy(author string) string { return fmt.Sprintf(pluginsBy, author) }

// PluginsAskTurnOn asks before a plugin gets its permissions, which are listed under it.
func PluginsAskTurnOn(name string) string { return fmt.Sprintf(pluginsAskTurnOn, name) }

// PluginsAskRemove asks before an installed plugin is deleted.
func PluginsAskRemove(name string) string { return fmt.Sprintf(pluginsAskRemove, name) }

// PluginsNotRunning says why a plugin that is on does nothing.
func PluginsNotRunning(reason string) string { return fmt.Sprintf(pluginsNotRunning, reason) }

// PluginsA11ySwitch names a plugin's switch for assistive technology.
func PluginsA11ySwitch(name string) string { return fmt.Sprintf(pluginsA11ySwitch, name) }

// PluginsA11yDetails names the row that shows or hides what a plugin is, for assistive technology.
func PluginsA11yDetails(name string, open bool) string {
	if open {
		return fmt.Sprintf(pluginsA11yHide, name)
	}
	return fmt.Sprintf(pluginsA11yShow, name)
}

// PluginsA11yRemove names a plugin's Remove button for assistive technology.
func PluginsA11yRemove(name string) string { return fmt.Sprintf(pluginsA11yRemove, name) }
