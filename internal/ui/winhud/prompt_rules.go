package winhud

import (
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
)

// The prompt to type a request in, apart from the system: where it goes, when it may open and what
// happens to what was typed. It exists for the time between turns: it does not open during one and
// goes when one starts, and a request that isn't taken stays in it as a draft.

// The prompt's size and place, in logical pixels: centred, a fifth down the work area, clear of
// the capsule.
const (
	promptWidth  = 520
	promptHeight = 52
	promptMargin = 16
	promptDown   = 0.2
)

// promptBox is a rectangle in the system's own units.
type promptBox struct{ x, y, w, h float64 }

// placePrompt is where a prompt high units tall goes in the work area, where a logical pixel is
// unit units. ok is false when there is no room for it.
func placePrompt(work promptBox, high, unit float64) (at promptBox, ok bool) {
	margin := promptMargin * unit
	w := min(promptWidth*unit, work.w-2*margin)
	if w <= 2*margin || work.h < high {
		return promptBox{}, false
	}
	y := min(work.h*promptDown, work.h-high)
	return promptBox{work.x + float64(int((work.w-w)/2)), work.y + float64(int(y)), w, high}, true
}

// promptRules are the prompt's rules over a controller.
type promptRules struct{ ctl core.Controller }

// mayOpen reports that no turn runs: a request sent during one would be lost.
func (r promptRules) mayOpen() bool { return !r.ctl.Status().State.Busy() }

// promptRequest is what of text would be sent, "" for nothing.
func promptRequest(text string) string { return strings.TrimSpace(text) }

// idleSubmitter is a controller that says whether it took a request. Submit alone drops one
// without a word when a turn started since the state was read.
type idleSubmitter interface{ SubmitIfIdle(text string) bool }

// send hands a request to the controller and reports whether it took it.
func (r promptRules) send(request string) bool {
	if c, ok := r.ctl.(idleSubmitter); ok {
		return c.SubmitIfIdle(request)
	}
	if !r.mayOpen() {
		return false
	}
	r.ctl.Submit(request)
	return true
}

// promptEnds reports a turn starting, by voice or from the command line.
func promptEnds(ev core.Event) bool { return ev.Kind == core.EvState && ev.State.Busy() }

// keyHold says whether a window that takes the keyboard has it at its next showing. After a
// guard it does only if it had it before, and the guard was a capture's: after a pointer guard the
// app fazai worked in has the keyboard and must keep it.
type keyHold struct {
	key   bool
	yield bool // a pointer guard is why it goes
}

// want has the next showing take the keyboard: the user opened the window.
func (k *keyHold) want() { k.key = true }

// passing is a pointer guard about to hide the window.
func (k *keyHold) passing() { k.key, k.yield = false, true }

// hiding is the window going away, with the keyboard or without.
func (k *keyHold) hiding(has bool) { k.key = has && !k.yield }

// showing is the window coming up; it reports whether to take the keyboard.
func (k *keyHold) showing() bool {
	k.yield = false
	return k.key
}

// wordStart is where the word before at begins, with the spaces after it: what Ctrl+Backspace
// deletes. text is UTF-16, as Windows counts it.
func wordStart(text []uint16, at int) int {
	space := func(i int) bool { return text[i] == ' ' || text[i] == '\t' || text[i] == '\r' || text[i] == '\n' }
	at = min(at, len(text))
	for at > 0 && space(at-1) {
		at--
	}
	for at > 0 && !space(at-1) {
		at--
	}
	return at
}

// windowFacts is what decides whether the user can have been working in a window.
type windowFacts struct {
	id                          uintptr
	visible, minimized, cloaked bool
	aside                       bool // a tool window or one that never takes the keyboard
	shell                       bool // the taskbar or the tray's own windows
	hud                         bool // the capsule or another window of the HUD's own
}

// workedIn is the window to give the keyboard back to: the foreground one, or when the prompt was
// opened from the tray, which had taken it, the highest ordinary window. 0 is none.
func workedIn(front windowFacts, below []windowFacts) uintptr {
	if front.id != 0 && front.visible && !front.minimized && !front.shell && !front.hud {
		return front.id
	}
	for _, w := range below {
		if w.visible && !w.minimized && !w.cloaked && !w.aside && !w.shell && !w.hud {
			return w.id
		}
	}
	return 0
}
