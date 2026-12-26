package winhud

import "github.com/nathabonfim59/fazai/internal/ui/plugins"

// formPane is a page a pluginForm shows: the plugins (plugins.Pane) or Setup (setup.Pane).
type formPane interface {
	Open()
	Hide()
	Close()
	Lines() []plugins.Line
	// TakeFocus is the control that should have the keyboard now, "" to leave it.
	TakeFocus() string

	Click(key string, on bool)
	Choose(key string, row int)
	Slide(key string, pos int)
	Type(key, text string)
	Send(key string)
	Revert(key string) bool

	// Picks says what a chooser is opened for when key is a button for one; Add and Refuse take
	// its answer.
	Picks(key string) (plugins.Pick, bool)
	Add(key string, paths []string)
	Refuse(key, why string)
}
