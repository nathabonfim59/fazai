//go:build windows

package winhud

import (
	"log/slog"
	"time"

	"golang.org/x/sys/windows"
)

const (
	keysTimer = 2 // holdTimer is 1
	escKeyID  = 1 // ids are per window
)

// watchKeys looks where the keyboard is and does something about it when it isn't where it should
// be: see fullKeys.
func (w *winView) watchKeys() {
	if w.framed() {
		return
	}
	if !w.hold || !w.visible || w.through {
		switch {
		case w.foreground():
			w.yield()
		case w.keys.settling(time.Now()):
			w.lookIn(lookSoon)
		default:
			w.dropKeys()
		}
		return
	}
	take, esc, wait := w.keys.next(time.Now(), w.keyboard())
	if take && w.reach() {
		esc = false
	}
	w.askEsc(esc)
	if wait == 0 {
		call(procKillTimer, w.hwnd, keysTimer)
		return
	}
	w.lookIn(wait)
}

func (w *winView) lookIn(d time.Duration) {
	// ABI: SetTimer(HWND, UINT_PTR id, UINT ms, TIMERPROC NULL) replaces the timer with that id.
	call(procSetTimer, w.hwnd, keysTimer, uintptr(d/time.Millisecond), 0)
}

// dropKeys forgets about the keyboard. Whatever has fazai type or click comes through here first,
// so an Esc of its own never lands on the view.
func (w *winView) dropKeys() {
	call(procKillTimer, w.hwnd, keysTimer)
	w.askEsc(false)
}

// askEsc has Windows send Esc here although the keyboard is elsewhere, or no longer.
func (w *winView) askEsc(on bool) {
	if on == w.escAsked {
		return
	}
	if !on {
		// ABI: UnregisterHotKey(HWND, int id) returns BOOL.
		call(procUnregisterHotKey, w.hwnd, escKeyID)
		w.escAsked = false
		return
	}
	// ABI: RegisterHotKey(HWND, int id, UINT modifiers, UINT vk) returns BOOL and posts WM_HOTKEY.
	r, lastErr := call(procRegisterHotKey, w.hwnd, escKeyID, modNoRepeat, vkEscape)
	if r == 0 {
		slog.Debug("winhud: another app has Esc", "err", lastErr)
		return // tried again at the next look
	}
	w.escAsked = true
}

// keyboard is who has the keyboard now.
func (w *winView) keyboard() keyboardAt {
	fg := windows.GetForegroundWindow()
	switch {
	case uintptr(fg) == w.hwnd:
		return keysOurs
	case fg == 0 || fg == windows.GetShellWindow() || fg == windows.GetDesktopWindow() || !windows.IsWindowVisible(fg):
		return keysUnseen
	}
	mine, err := monitorOf(windows.HWND(w.hwnd))
	theirs, err2 := monitorOf(fg)
	if err != nil || err2 != nil || mine.area != theirs.area {
		return keysElsewhere
	}
	for h, _ := call(procGetWindow, w.hwnd, gwHwndNext); h != 0; h, _ = call(procGetWindow, h, gwHwndNext) {
		if h == uintptr(fg) {
			return keysUnseen
		}
	}
	return keysElsewhere // above it
}
