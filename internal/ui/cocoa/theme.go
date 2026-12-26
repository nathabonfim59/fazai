//go:build darwin

package cocoa

// Theme is how one window looks. The system's colours and controls follow it by themselves.
type Theme int

const (
	ThemeSystem Theme = iota // as the system does, following it live
	ThemeLight
	ThemeDark
)

// Ink is one colour for each look, as 0xRRGGBB, for text the system has no readable colour for: its
// own secondary and link colours are under 4.5:1 on a light window.
type Ink struct{ Light, Dark uint32 }

// The colours by role. A window's background is the system's, about windowLight or windowDark.
var (
	inkMuted = Ink{0x5a5a5a, 0xb8b8b8}
	inkWarn  = Ink{0x8a4f00, 0xffc266}
	inkBad   = Ink{0xb82618, 0xff8a80}
	inkLink  = Ink{0x005fb8, 0x7cbaff}

	// The lightest dark and the darkest light background macOS gives a window, with its tint.
	windowBehind = Ink{0xe7e7e7, 0x373737}
)

// inkOf is a control's text colour, none for the system's plain one.
func inkOf(c Control) (ink Ink, own bool) {
	switch {
	case c.Kind == ControlFlat:
		return inkLink, true
	case c.Tone == ToneWarn:
		return inkWarn, true
	case c.Tone == ToneBad:
		return inkBad, true
	case c.Muted, c.Kind == ControlItems: // of its second lines
		return inkMuted, true
	}
	return Ink{}, false
}
