package kit

import "github.com/nathabonfim59/fazai/internal/core"

// Repeats reports whether holding the key goes on sending it. Only arrows do: a held letter is
// one command.
func Repeats(name string) bool {
	switch name {
	case "left", "right", "up", "down":
		return true
	}
	return false
}

// ScrollsItself reports a view that moves with the arrows on its own: a column with no item in
// focus, whose plugin has nothing to move.
func ScrollsItself(v core.View) bool {
	return v.Index == 0 && (v.Layout == core.LayoutStack || v.Layout == core.LayoutGrid)
}
