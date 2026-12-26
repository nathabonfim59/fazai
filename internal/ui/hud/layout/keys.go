package layout

import "github.com/nathabonfim59/fazai/internal/ui/hudmodel"

// X keysyms the HUD answers to. GDK keyvals are X keysyms, so these match gdk.KEY_*.
const (
	keyReturn   = 0xff0d
	keyKPEnter  = 0xff8d
	keyISOEnter = 0xfe34
	keyEscape   = 0xff1b
)

// KeyOf maps a GDK keyval to the model's key.
func KeyOf(keyval uint) hudmodel.Key {
	switch keyval {
	case keyReturn, keyKPEnter, keyISOEnter:
		return hudmodel.KeyEnter
	case keyEscape:
		return hudmodel.KeyEscape
	default:
		return hudmodel.KeyUnknown
	}
}

// Scroll is how far a key moves a long question.
type Scroll int8

const (
	ScrollNone     Scroll = 0
	ScrollLineUp   Scroll = -1
	ScrollLineDown Scroll = 1
	ScrollPageUp   Scroll = -2
	ScrollPageDown Scroll = 2
)

// ScrollOf maps a GDK keyval to the scrolling it asks for. There is no key to the end: that would
// skip what a question has to show before it can be allowed.
func ScrollOf(keyval uint) Scroll {
	switch keyval {
	case 0xff52, 0xff97: // Up, KP_Up
		return ScrollLineUp
	case 0xff54, 0xff99: // Down, KP_Down
		return ScrollLineDown
	case 0xff55, 0xff9a: // Page_Up, KP_Page_Up
		return ScrollPageUp
	case 0xff56, 0xff9b: // Page_Down, KP_Page_Down
		return ScrollPageDown
	}
	return ScrollNone
}

// Held tracks keys pressed while the HUD had focus. GTK repeats a held key as further
// presses with no release between them; the first press is the only one that acts. A key
// already down when the HUD took focus produces no press at all, so it cannot act either.
type Held struct {
	down map[uint]struct{}
}

// Press records keyval and reports whether it is a repeat of a press not yet released.
func (h *Held) Press(keyval uint) (repeat bool) {
	if _, ok := h.down[keyval]; ok {
		return true
	}
	if h.down == nil {
		h.down = make(map[uint]struct{}, 2)
	}
	h.down[keyval] = struct{}{}
	return false
}

// Release forgets keyval.
func (h *Held) Release(keyval uint) {
	delete(h.down, keyval)
}

// Reset forgets every key, for when the HUD loses focus and will miss their releases.
func (h *Held) Reset() {
	clear(h.down)
}
