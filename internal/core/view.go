package core

// View is a screen a plugin asks fazai to draw: a declarative list of items, never code or
// markup the plugin runs. The UI owns every pixel, so a view always looks like fazai and is hidden
// from captures like its other surfaces.
type View struct {
	Plugin   string // the plugin that owns it; a view is identified by Plugin and ID
	ID       string
	Title    string
	Subtitle string
	Hint     string // one quiet line at the foot: what the user can say or press
	Mode     ViewMode
	Layout   ViewLayout
	Index    int // 1-based item in focus; 0 means the first
	Items    []ViewItem
	Preload  []string // images likely shown next, so they are decoded early; at most 4

	// HTML, when set, is a whole page drawn in place of Layout and Items, and needs
	// Settings.AllowHTML. The page is untrusted: it has no network, no files but those under
	// Assets, and no way out but messages to its plugin.
	HTML   string
	Assets string // absolute folder the page may load its own files from; "" for none
}

// ViewMode is where a View is drawn.
type ViewMode string

const (
	ViewFullscreen ViewMode = "fullscreen" // covers one output
	ViewWindow     ViewMode = "window"     // a normal window
	ViewPanel      ViewMode = "panel"      // a small overlay in a corner; never takes keyboard focus
)

// ViewLayout is how a View arranges its items.
type ViewLayout string

const (
	LayoutSlides ViewLayout = "slides" // one item at a time, Index picks it
	LayoutGrid   ViewLayout = "grid"   // cards in columns, Index is highlighted
	LayoutStack  ViewLayout = "stack"  // one scrolling column
)

// ViewItemKind is what a ViewItem shows.
type ViewItemKind string

const (
	ItemImage   ViewItemKind = "image" // Path, a local file the plugin may read
	ItemHeading ViewItemKind = "heading"
	ItemText    ViewItemKind = "text"
	ItemCode    ViewItemKind = "code"
	ItemStat    ViewItemKind = "stat" // Text is the figure, Title its name
	ItemDivider ViewItemKind = "divider"

	ItemRow      ViewItemKind = "row"      // Items side by side
	ItemColumn   ViewItemKind = "column"   // Items below each other
	ItemCard     ViewItemKind = "card"     // a column on a raised surface, with an optional Title
	ItemButton   ViewItemKind = "button"   // Text; pressing it sends ViewPress with ID
	ItemProgress ViewItemKind = "progress" // Value 0..1, or below 0 while the amount is unknown
)

// ViewItem is one block of a View. All text is plain: the UI never parses markup in it.
type ViewItem struct {
	Kind    ViewItemKind
	Title   string
	Caption string
	Text    string
	Path    string // ItemImage: absolute path
	Tone    string // "" (default), "accent", "ok" or "warn"

	ID     string     // names the item in a ViewPress; a card with an ID can be pressed too
	Value  float64    // ItemProgress
	Weight float64    // share of the width inside a row; 0 takes what the content needs
	Items  []ViewItem // children of a row, column or card, nested at most 6 deep
}

// ViewEventKind names a ViewEvent.
type ViewEventKind string

const (
	ViewKey     ViewEventKind = "key"     // Key: "left", "right", "up", "down", "space", "enter" or one printable character
	ViewSelect  ViewEventKind = "select"  // Index: the user picked an item with the pointer
	ViewPress   ViewEventKind = "press"   // Item: the ID of the button or card the user pressed
	ViewMessage ViewEventKind = "message" // Data: JSON an HTML page sent
	ViewClosed  ViewEventKind = "closed"  // the user closed it (Esc or the window's close button)
)

// ViewEvent is what the user did in a View.
type ViewEvent struct {
	Plugin string
	View   string
	Kind   ViewEventKind
	Key    string
	Index  int
	Item   string
	Data   string
	// Columns is how many columns a grid has right now, so a plugin can move up and down in it;
	// 1 for other layouts.
	Columns int
}

// Stage draws plugin views; the UI implements it. Every method is safe from any goroutine and
// returns without waiting for the UI.
type Stage interface {
	// ShowView opens v, or updates it in place when the same Plugin and ID is open. The error says
	// why nothing can be drawn (no UI on this platform, shutting down).
	ShowView(v View) error
	// CloseView closes a view; an unknown one does nothing. It sends no ViewClosed.
	CloseView(plugin, id string)
	// PostToView hands JSON to the page of an open HTML view; it is dropped when there is none.
	PostToView(plugin, id, data string)
	// HTMLStatus is "" when HTML views can be drawn here, else why not ("WebKitGTK isn't
	// installed"). It doesn't look at Settings.AllowHTML and must be quick.
	HTMLStatus() string
	// SetViewEvents sets the one receiver of view events. fn is called on the UI thread and must
	// not block.
	SetViewEvents(fn func(ViewEvent))
}

// PluginInfo describes an installed plugin for the UI and `fazai plugin list`.
type PluginInfo struct {
	ID          string
	Name        string
	Version     string
	Description string
	Author      string
	BuiltIn     bool     // ships with fazai: can be turned off, not removed
	Enabled     bool     // the user's choice
	Error       string   // why an enabled plugin isn't running, "" when it is
	Permissions []string // plain sentences: "Run “ttb pane ls”", "Reach api.example.com"
	Tools       []string // names of the tools it adds
	Phrases     []string // what the user can say, as written in the plugin

	Settings []PluginSetting // what the plugin lets the user choose, in its order
	// Folders is every folder it may use: those it asks for, which the user can switch off, and
	// those the user added. TakesFolders says whether adding one makes sense for this plugin.
	Folders      []PluginFolder
	TakesFolders bool
}

// PluginSettingType is the kind of control a plugin's setting gets.
type PluginSettingType string

const (
	SettingToggle PluginSettingType = "toggle" // bool
	SettingNumber PluginSettingType = "number" // float64, typed
	SettingSlider PluginSettingType = "slider" // float64, dragged between Min and Max
	SettingText   PluginSettingType = "text"   // string, one line
	SettingChoice PluginSettingType = "choice" // string, the Value of one of Choices
	SettingPaths  PluginSettingType = "paths"  // []string, folders or files, "~/…" or absolute
)

// PathAccess is what being in a SettingPaths lets the plugin do with a path.
type PathAccess string

const (
	PathNone  PathAccess = "none"  // nothing: the paths are only information for the plugin
	PathRead  PathAccess = "read"  // read it, and for a folder all that is in it
	PathWrite PathAccess = "write" // also change and delete
)

// PluginSetting is one setting a plugin declares, with what the user chose. Its label, hint and
// choices are the plugin's words: show them as text only.
type PluginSetting struct {
	Key     string
	Type    PluginSettingType
	Label   string
	Hint    string // "" for none
	Value   any    // bool, float64, string or []string by Type; always valid
	Default any    // the same type
	// Min and Max bound a number or slider; nil means no bound, and a slider always has both.
	Min, Max *float64
	Step     float64 // of a number or slider, always above 0
	Unit     string  // shown after a number, such as "s"; "" for none
	Choices  []PluginChoice
	// Of a SettingPaths. Putting a path in the list is the user's yes to Access, and taking it out
	// takes that back. The plugin can't change the list.
	Access PathAccess
	Files  bool // the list is of files, else of folders
	// Missing are the paths of Value that aren't on this computer now: allowed, but of no use yet.
	Missing []string
}

// PluginChoice is one answer to a SettingChoice.
type PluginChoice struct{ Value, Label string }

// PluginFolder is one folder a plugin may use.
type PluginFolder struct {
	Path  string // for people and for SetFolder: "~/Pictures"
	On    bool   // false when the user switched off one the plugin asks for
	Write bool   // it may also change and delete what is in it
	Added bool   // by the user: SetFolder with on false removes it from the list
}

// Plugins is what the UI and ctl can ask of the plugin system. Every method may touch the disk:
// never call one on the UI thread.
type Plugins interface {
	List() []PluginInfo
	// SetEnabled turns a plugin on or off. Turning one on grants the permissions List reports.
	SetEnabled(id string, on bool) error
	Remove(id string) error
	// SetSetting changes one setting at once; a nil value goes back to the default. The error says
	// in plain words why a value isn't allowed.
	SetSetting(id, key string, value any) error
	// SetFolder switches a folder on or off, or adds one. path is absolute or starts with "~/".
	// The error says why a folder can't be had, for example because it keeps keys.
	SetFolder(id, path string, on, write bool) error
}
