package winhud

import (
	"log/slog"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/winsys"
)

var procNotifyWinEvent = user32.NewProc("NotifyWinEvent")

const (
	eventLiveRegionChanged = 0x8019 // EVENT_OBJECT_LIVEREGIONCHANGED

	roleStaticText = 0x29 // ROLE_SYSTEM_STATICTEXT
	rolePushButton = 0x2b // ROLE_SYSTEM_PUSHBUTTON
	liveAssertive  = 2

	accSetHwndProp = 6
	vtI4           = 3
)

var (
	propRole = windows.GUID{Data1: 0xcb905ff2, Data2: 0x7bd1, Data3: 0x4c05, Data4: [8]byte{0xb3, 0xc8, 0xe6, 0xc2, 0x41, 0x36, 0x4d, 0x70}}
	// propLive is LiveSetting_Property_GUID, which UI Automation reads through the same annotation.
	propLive = windows.GUID{Data1: 0xc12bcd8e, Data2: 0x2a8e, Data3: 0x4950, Data4: [8]byte{0x8a, 0xe7, 0x36, 0x25, 0x11, 0x1d, 0x58, 0xeb}}
)

var _ spokenSurface = (*hudWindow)(nil)

// describe gives the window its text, which is its name to screen readers, and its role.
func (w *hudWindow) describe(d spoken) {
	text := d.text
	if text == "" {
		text = hudWindowTitle
	}
	if s, err := windows.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", " ")); err == nil {
		// ABI: SetWindowTextW(HWND, LPCWSTR) returns BOOL. The window is this thread's own.
		call(procSetWindowTextW, uintptr(w.hwnd), uintptr(unsafe.Pointer(s)))
		runtime.KeepAlive(s)
	}
	if w.names == nil {
		return
	}
	role := int32(roleStaticText)
	if d.button {
		role = rolePushButton
	}
	w.names.setNumber(uintptr(w.hwnd), &propRole, role)
	if w.role == rolePassive {
		w.names.setNumber(uintptr(w.hwnd), &propLive, liveAssertive)
	}
}

// announce tells screen readers that the window, a live region, has something new to say.
func (w *hudWindow) announce() {
	// ABI: NotifyWinEvent(DWORD event, HWND, LONG idObject, LONG idChild) returns nothing.
	call(procNotifyWinEvent, eventLiveRegionChanged, uintptr(w.hwnd), objidClient, 0)
}

// variant is VARIANT holding a number.
type variant struct {
	vt  uint16
	_   [3]uint16
	val int64
	_   uintptr
}

type accNumber struct {
	hwnd uintptr
	prop windows.GUID
}

// setNumber annotates hwnd with a number, once while it stays the same.
func (n *accNames) setNumber(hwnd uintptr, prop *windows.GUID, v int32) {
	key := accNumber{hwnd, *prop}
	if old, ok := n.numbers[key]; n.o == 0 || ok && old == v {
		return
	}
	n.numbers[key] = v
	id, val := *prop, variant{vt: vtI4, val: int64(v)}
	// ABI: SetHwndProp(HWND, DWORD idObject, DWORD idChild, MSAAPROPID, VARIANT). The GUID goes as
	// in set; the VARIANT is over 16 bytes, so both architectures take a pointer to it.
	var hr winsys.HRESULT
	if runtime.GOARCH == "arm64" {
		words := *(*[2]uint64)(unsafe.Pointer(&id))
		hr = winsys.Call(n.o, accSetHwndProp, hwnd, objidClient, 0, uintptr(words[0]), uintptr(words[1]), uintptr(unsafe.Pointer(&val)))
	} else if runtime.GOARCH == "amd64" {
		hr = winsys.Call(n.o, accSetHwndProp, hwnd, objidClient, 0, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&val)))
	}
	runtime.KeepAlive(&val)
	if err := hr.Err(); err != nil {
		slog.Debug("winhud: describe a window", "err", err)
	}
}
