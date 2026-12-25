package stage

import "github.com/nathabonfim59/fazai/internal/core"

// The X keysyms views answer to by name; GDK keyvals are X keysyms.
const (
	symEscape   = 0xff1b
	symTab      = 0xff09
	symBackTab  = 0xfe20
	symPageUp   = 0xff55
	symPageDown = 0xff56
	symHome     = 0xff50
	symEnd      = 0xff57
)

var keyNames = map[uint]string{
	0xff51: "left", 0xff96: "left",
	0xff52: "up", 0xff97: "up",
	0xff53: "right", 0xff98: "right",
	0xff54: "down", 0xff99: "down",
	0x0020: "space", 0xff80: "space",
	0xff0d: "enter", 0xff8d: "enter", 0xfe34: "enter",
}

// keyName is the ViewKey for a key that types r, or "" for one views don't get.
func keyName(sym uint, r rune) string {
	if n := keyNames[sym]; n != "" {
		return n
	}
	return printable(r)
}

// repeats reports whether holding the key goes on sending it. Only arrows do: a held letter is
// one command.
func repeats(name string) bool {
	switch name {
	case "left", "right", "up", "down":
		return true
	}
	return false
}

// scrollsItself reports a view that moves with the arrows on its own: a column with no item in
// focus, whose plugin has nothing to move.
func scrollsItself(v core.View) bool {
	return v.Index == 0 && (v.Layout == core.LayoutStack || v.Layout == core.LayoutGrid)
}
