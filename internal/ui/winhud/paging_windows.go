//go:build windows

package winhud

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/shortcut"
)

var (
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
)

const (
	wmMouseWheel = 0x020A
	wmHotkey     = 0x0312
	// pageKeyBase is the first shortcut's id; ids are per window, 0 to 0xBFFF for an app.
	pageKeyBase   = 1
	answerKeyBase = pageKeyBase + uintptr(pageKeys)
)

var (
	_ pageKeyOps   = (*hudWindow)(nil)
	_ answerKeyOps = (*hudWindow)(nil)
)

// registerHotKey makes a chord a system-wide shortcut that posts WM_HOTKEY to w. Windows refuses one
// another app registered.
func (w *hudWindow) registerHotKey(id uintptr, chord string, mods, vk uint32) error {
	if w.hwnd == 0 {
		return errors.New("winhud: HUD window is destroyed")
	}
	// ABI: RegisterHotKey(HWND, int id, UINT fsModifiers, UINT vk) returns BOOL.
	if r, lastErr := call(procRegisterHotKey, uintptr(w.hwnd), id, uintptr(mods), uintptr(vk)); r == 0 {
		return failed("register "+chord, lastErr)
	}
	return nil
}

// unregisterHotKey gives a chord back. Destroying the window releases it too.
func (w *hudWindow) unregisterHotKey(id uintptr, chord string) error {
	if w.hwnd == 0 {
		return nil
	}
	// ABI: UnregisterHotKey(HWND, int id) returns BOOL.
	r, lastErr := call(procUnregisterHotKey, uintptr(w.hwnd), id)
	if r == 0 && !errors.Is(lastErr, windows.ERROR_HOTKEY_NOT_REGISTERED) {
		return failed("release "+chord, lastErr)
	}
	return nil
}

func (w *hudWindow) registerAnswerKey(k answerKey) error {
	if k >= answerKeys {
		return fmt.Errorf("winhud: no shortcut %d for an answer", k)
	}
	c := answerBindings[k].chord
	vk, ok := c.Code(shortcut.Windows)
	if !ok {
		return errors.New("winhud: no such key on Windows")
	}
	return w.registerHotKey(answerKeyBase+uintptr(k), c.String(), chordMods(c), vk)
}

func (w *hudWindow) unregisterAnswerKey(k answerKey) error {
	if k >= answerKeys {
		return fmt.Errorf("winhud: no shortcut %d for an answer", k)
	}
	return w.unregisterHotKey(answerKeyBase+uintptr(k), answerBindings[k].chord.String())
}

func (w *hudWindow) registerPageKey(k pageKey) error {
	if k >= pageKeys {
		return fmt.Errorf("winhud: no paging shortcut %d", k)
	}
	b := pageBindings[k]
	return w.registerHotKey(pageKeyBase+uintptr(k), b.chord, b.mods, b.vk)
}

func (w *hudWindow) unregisterPageKey(k pageKey) error {
	if k >= pageKeys {
		return fmt.Errorf("winhud: no paging shortcut %d", k)
	}
	return w.unregisterHotKey(pageKeyBase+uintptr(k), pageBindings[k].chord)
}

// pageMessage hands a shortcut or a wheel step to the loop. The wheel reaches a window that
// never has the focus only when Windows scrolls inactive windows, and then only where the
// window takes the pointer: over the buttons.
func (w *hudWindow) pageMessage(m uint32, wp uintptr) {
	switch {
	case w.in == nil:
	case m == wmHotkey:
		if wp >= pageKeyBase && wp < pageKeyBase+uintptr(pageKeys) {
			w.in(pointerPageKey, int(wp-pageKeyBase), 0, messageTime())
		} else if wp >= answerKeyBase && wp < answerKeyBase+uintptr(answerKeys) {
			w.in(pointerAnswerKey, int(wp-answerKeyBase), 0, messageTime())
		}
	case m == wmMouseWheel:
		if w.role == roleInteractive && w.through {
			return
		}
		w.in(pointerWheel, wheelDelta(wp), 0, messageTime())
	}
}

// wheelDelta is GET_WHEEL_DELTA_WPARAM: positive away from the user.
func wheelDelta(wp uintptr) int { return int(int16(uint16(wp >> 16))) }
