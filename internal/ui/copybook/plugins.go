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

	PluginsSettings    Key = "Settings"
	PluginsReset       Key = "Reset"
	PluginsNotNumber   Key = "That isn't a number."
	PluginsSettingGone Key = "The plugin no longer has this setting."
	PluginsFolders     Key = "Folders"

	// Lists of paths. Adding one is the user's yes to what the line above the list says.
	PluginsCanRead        Key = "It can read these."
	PluginsCanWrite       Key = "It can read, change and delete these."
	PluginsAlsoWrites     Key = "It can also change and delete what is in it."
	PluginsNoFolders      Key = "No folders"
	PluginsNoFiles        Key = "No files"
	PluginsAddFolder      Key = "Add folder…"
	PluginsAddFile        Key = "Add file…"
	PluginsShowFewer      Key = "Show fewer"
	PluginsPickReadable   Key = "Choose what the plugin can read"
	PluginsPickWritable   Key = "Choose what the plugin can read, change and delete"
	PluginsChooserMissing Key = "The file chooser didn't open. Type the whole path instead."
	PluginsPathExample    Key = "~/Pictures"
	PluginsPath           Key = "Path"
	PluginsAdd            Key = "Add"

	PluginsCancel Key = "Cancel"
	PluginsTurnOn Key = "Turn on"
	PluginsRemove Key = "Remove"
	// PluginsMore is in place of Turn on until the whole question was on screen, and goes on with it.
	PluginsMore Key = "Show the rest"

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
	pluginsA11yReset  = "Reset %s to its default"
	pluginsA11yFolder = "Use of %s"
	pluginsA11yRemove = "Remove %s"
	pluginsShowAll    = "Show all %d"
	pluginsA11yOpen   = "Show %s"
	pluginsA11yClose  = "Hide %s"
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

// PluginsShowAll opens a long list of paths.
func PluginsShowAll(n int) string { return fmt.Sprintf(pluginsShowAll, n) }

// PluginsMissing says how many paths of a list aren't on this computer. others is whether the list
// has more than those.
func PluginsMissing(n int, others bool) string {
	what := "that aren't on this computer"
	if n == 1 {
		what = "that isn't on this computer"
	}
	if others {
		what = "more " + what
	}
	return fmt.Sprintf("%d %s", n, what)
}

// PluginsA11yMissing names the line that shows or hides those paths, for assistive technology.
func PluginsA11yMissing(line string, open bool) string {
	if open {
		return fmt.Sprintf(pluginsA11yClose, line)
	}
	return fmt.Sprintf(pluginsA11yOpen, line)
}

// PluginsA11yReset names the button that puts a plugin's setting back.
func PluginsA11yReset(setting string) string { return fmt.Sprintf(pluginsA11yReset, setting) }

// PluginsA11yFolder names the switch of a folder a plugin asks for.
func PluginsA11yFolder(path string) string { return fmt.Sprintf(pluginsA11yFolder, path) }

// PluginsA11yRemove names the Remove button of a plugin or a path for assistive technology.
func PluginsA11yRemove(name string) string { return fmt.Sprintf(pluginsA11yRemove, name) }
