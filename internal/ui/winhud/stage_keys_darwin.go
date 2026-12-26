package winhud

import "github.com/nathabonfim59/fazai/internal/shortcut"

// keyboard: a full screen lies over the menu bar and every ordinary window of its display. So
// another app's window with the keyboard is in sight only on another display, which runEsc looks at,
// or when it is one of the few the system puts higher.
func (w *macView) keyboard() keyboardAt {
	if w.v.Key() {
		return keysOurs
	}
	hit, err := w.v.Hit()
	if err != nil || !hit || !w.visible {
		return keysElsewhere
	}
	return keysUnseen
}

func (p macStage) watchEsc(notify func()) handWatch { return p.h.esc(notify) }

// keysAt: AppKit answers only on the main thread.
func (macStage) keysAt(uintptr) (keyboardAt, bool) { return keysElsewhere, false }

func macEsc(notify func()) handWatch { return watchEsc(shortcut.Mac, notify) }
