//go:build windows

package winhud

import (
	"time"

	"golang.org/x/sys/windows"
)

const keysTimer = 2 // holdTimer is 1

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
	take, wait := w.keys.next(time.Now(), w.keyboard())
	if take {
		w.reach()
	}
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

// dropKeys forgets about the keyboard.
func (w *winView) dropKeys() { call(procKillTimer, w.hwnd, keysTimer) }

func (w *winView) keyboard() keyboardAt { return keyboardOf(w.hwnd) }

// keyboardOf is viewWindow.keyboard for the full screen hwnd, from any thread.
func keyboardOf(hwnd uintptr) keyboardAt {
	fg := windows.GetForegroundWindow()
	switch {
	case uintptr(fg) == hwnd:
		return keysOurs
	case fg == 0 || fg == windows.GetShellWindow() || fg == windows.GetDesktopWindow() || !windows.IsWindowVisible(fg):
		return keysUnseen
	}
	mine, err := monitorOf(windows.HWND(hwnd))
	theirs, err2 := monitorOf(fg)
	if err != nil || err2 != nil || mine.area != theirs.area {
		return keysElsewhere
	}
	for h, _ := call(procGetWindow, hwnd, gwHwndNext); h != 0; h, _ = call(procGetWindow, h, gwHwndNext) {
		if h == uintptr(fg) {
			return keysUnseen
		}
	}
	return keysElsewhere // above it
}

func (p winStage) watchEsc(notify func()) handWatch { return p.esc(notify) }

func (winStage) keysAt(hwnd uintptr) (keyboardAt, bool) {
	if !windows.IsWindowVisible(windows.HWND(hwnd)) {
		return keysElsewhere, false
	}
	return keyboardOf(hwnd), true
}
