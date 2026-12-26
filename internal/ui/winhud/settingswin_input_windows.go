//go:build windows

package winhud

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/shortcut"
)

// The settings window's input: fazai's own never reaches it, and the keyboard works as in a
// dialog.

var (
	procIsChild            = user32.NewProc("IsChild")
	procGetKeyState        = user32.NewProc("GetKeyState")
	procGetWindowTextLenSW = user32.NewProc("GetWindowTextLengthW")
)

const (
	wmKeyFirst   = 0x0100
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmNextDlgCtl = 0x0028
	wmSysKeyDown = 0x0104
	wmKeyLast    = 0x0109
	wmNCFirst    = 0x00A0
	wmNCRDown    = 0x00A4
	wmNCRDbl     = 0x00A6
	wmNCLast     = 0x00AD
	wmRDown      = 0x0204
	wmRDbl       = 0x0206
	wmMouseLast  = 0x020E

	vkTab    = 0x09
	vkShift  = 0x10
	vkReturn = 0x0D
	vkEscape = 0x1B
	vkApps   = 0x5D
	vkF10    = 0x79
	vkLWin   = 0x5B
	vkRWin   = 0x5C

	wmSysKeyUp = 0x0105
	wmSysChar  = 0x0106
)

func isInput(m uint32) bool {
	return (m >= wmKeyFirst && m <= wmKeyLast) || (m >= wmMouseMove && m <= wmMouseLast) ||
		(m >= wmNCFirst && m <= wmNCLast)
}

// blocked reports input that may be fazai's: a pointer guard holds, or the input was queued
// before the last guard change.
func (w *settingsWindow) blocked(at uint32) bool {
	return w.host.guarded() || stampTime(bootMillis(), at) <= w.since.Load()
}

// filter sees every message of the settings thread before it is dispatched; true consumes it.
func (w *settingsWindow) filter(m *msg) bool {
	hwnd := w.view.hwnd
	if hwnd == 0 || (m.hwnd != hwnd && !isChild(hwnd, m.hwnd)) {
		return false
	}
	if isInput(m.message) {
		if w.blocked(m.time) {
			return true
		}
		w.real = true
		defer func() { w.real = false }()
		if w.records(m) {
			return true
		}
		switch {
		// No popup menus: a menu is a window of its own, outside every guard.
		case (m.message >= wmRDown && m.message <= wmRDbl) || (m.message >= wmNCRDown && m.message <= wmNCRDbl):
			return true
		case (m.message == wmKeyDown || m.message == wmSysKeyDown) && (m.wParam == vkApps || m.wParam == vkF10):
			return true
		case m.message == wmKeyDown && m.wParam == vkReturn:
			w.enter(m.hwnd)
			return true
		case m.message == wmKeyDown && m.wParam == vkEscape:
			w.escape(m.hwnd)
			return true
		case m.message == wmMouseWheel && w.view.kinds[w.view.ids[m.hwnd]] != kindList:
			w.wheel(int(int16(uint16(m.wParam >> 16))))
			return true
		}
	}
	// ABI: IsDialogMessageW(HWND, MSG*) moves the focus for Tab, arrows and mnemonics and
	// dispatches what it takes; nonzero means it did.
	r, _ := call(procIsDialogMessageW, hwnd, uintptr(unsafe.Pointer(m)))
	if r == 0 && w.real {
		// Dispatched here, so that what it causes is known to be the user's.
		call(procDispatchMessageW, uintptr(unsafe.Pointer(m)))
		r = 1
	}
	runtime.KeepAlive(m)
	if r == 0 {
		return false
	}
	// Only for the keyboard: scrolling on a click would move the control from under the
	// pointer before the button is released.
	if m.message >= wmKeyFirst && m.message <= wmKeyLast {
		w.revealFocus()
	}
	return true
}

// records hands a key to the shortcut being recorded and reports that it was for that only.
func (w *settingsWindow) records(m *msg) bool {
	if w.rec == nil || !w.rec.Recording() {
		return false
	}
	switch m.message {
	case wmKeyDown, wmSysKeyDown:
	case wmKeyUp, wmSysKeyUp, wmChar, wmSysChar:
		return true
	default:
		return false
	}
	switch vk := uint32(m.wParam); vk {
	case vkShift, vkControl, vkMenu, vkLWin, vkRWin:
		return true
	default:
		c := chordOf(shortcut.Windows, vk, keyDown(vkControl), keyDown(vkMenu), keyDown(vkShift), keyDown(vkLWin) || keyDown(vkRWin))
		took := w.rec.Press(c, vk == vkEscape)
		w.refresh()
		return took
	}
}

// stopRecording is the window losing the keyboard.
func (w *settingsWindow) stopRecording() {
	if w.rec != nil && w.rec.Recording() {
		w.rec.Stop()
		w.refresh()
	}
}

// byUser is pluginsWindow.byUser for this window.
func (w *settingsWindow) byUser() bool {
	sent, _ := call(procInSendMessageEx, 0)
	return w.real && sent == 0
}

// access is what may use the controls that act at once; the rest only change the draft.
func (w *settingsWindow) access() pluginAccess {
	return pluginAccess{
		open: func() bool { return !w.host.guarded() },
		busy: func() bool { return w.ctl.Status().State.Busy() },
	}
}

// enter saves from a field, moves from the search to the list and presses a focused button.
// focus is the control the key was sent to.
func (w *settingsWindow) enter(focus uintptr) {
	id, ok := w.view.ids[focus]
	if !ok {
		return
	}
	switch w.view.kinds[id] {
	case kindButton, kindRadio, kindCheck:
		sendMsg(focus, bmClick, 0, 0)
	case kindEdit:
		if id == ctlSearch {
			setFocus(w.view.ctls[ctlModels])
			w.revealFocus()
			return
		}
		w.click(ctlSave, false)
	}
}

// escape clears a search being typed, else closes the window.
func (w *settingsWindow) escape(focus uintptr) {
	search := w.view.ctls[ctlSearch]
	if focus == search && windowTextOf(search) != "" {
		setText(search, "")
		return
	}
	w.close()
}

// close hides the window for the user. A voice being tested stops; a download goes on.
func (w *settingsWindow) close() {
	if w.speech != nil {
		w.speech.Hush()
	}
	w.host.dismiss()
}

func isChild(parent, child uintptr) bool {
	// ABI: IsChild(HWND parent, HWND child) returns BOOL.
	r, _ := call(procIsChild, parent, child)
	return r != 0
}

// ownsFocus reports the keyboard focus on hwnd or inside it.
func ownsFocus(hwnd uintptr) bool {
	f := getFocus()
	return f != 0 && (f == hwnd || isChild(hwnd, f))
}

// guardVisible shows or hides the window for the overlay and reports that it is confirmed.
func (w *settingsWindow) guardVisible(on bool) bool {
	w.since.Store(bootMillis())
	return guardShow(w.view.hwnd, on, &w.view.lastFocus)
}

// rememberFocus notes which control of hwnd has the focus. The window itself has it for a moment when
// it is given the keyboard while hidden, as when a guard closes a dialog over it: that says nothing
// about where the user was.
func rememberFocus(hwnd uintptr, last *uintptr) {
	if f := getFocus(); f != hwnd && ownsFocus(hwnd) {
		*last = f
	}
}

// leaveForeground hands the foreground to the desktop when the hidden window hwnd has it.
func leaveForeground(hwnd uintptr) {
	if uintptr(windows.GetForegroundWindow()) == hwnd && !windows.IsWindowVisible(windows.HWND(hwnd)) {
		call(procSetForegroundWindow, uintptr(windows.GetShellWindow()))
	}
}

// guardShow shows or hides a window of the settings thread. A hidden one must hold neither the
// keyboard focus nor the foreground; lastFocus is where the focus was.
func guardShow(hwnd uintptr, on bool, lastFocus *uintptr) bool {
	if on {
		// SW_SHOWNA keeps a minimized or maximized window as it was, without activating it.
		call(procShowWindow, hwnd, swShowNA)
		if uintptr(windows.GetForegroundWindow()) == hwnd && getFocus() == hwnd {
			// It was given the keyboard while hidden: a control should have it.
			sendMsg(hwnd, wmSetFocus, 0, 0)
		}
		return windows.IsWindowVisible(windows.HWND(hwnd))
	}
	// End any mouse capture and modal move, size or scroll loop first.
	sendMsg(hwnd, wmCancelMode, 0, 0)
	rememberFocus(hwnd, lastFocus)
	call(procShowWindow, hwnd, swHide)
	if ownsFocus(hwnd) {
		setFocus(0)
	}
	leaveForeground(hwnd)
	return !windows.IsWindowVisible(windows.HWND(hwnd)) && !ownsFocus(hwnd) &&
		uintptr(windows.GetForegroundWindow()) != hwnd
}
