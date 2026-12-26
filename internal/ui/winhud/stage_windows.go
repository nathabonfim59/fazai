//go:build windows

package winhud

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// spiGetClientAreaAnimation is "Animation effects" in Windows' accessibility settings.
const spiGetClientAreaAnimation = 0x1042

// styleBase fills a window before its first frame.
var styleBase = style.Dark.Base

// winStage is stagePlatform on Windows.
type winStage struct {
	*winPlatform
	nested func() bool
}

var _ stagePlatform = winStage{}

// startViews lets plugins' views be drawn. UI thread, once the loop started.
func (h *HUD) startViews(t *uiThread) {
	t.filter = translateViewKeys
	h.loop.startViews(h.views, winStage{h.plat, func() bool {
		if t.quitting.Load() {
			return true
		}
		h.q.drain()
		h.loop.late()
		h.loop.settle()
		return t.quitting.Load()
	}})
}

// inUse is the monitor of the window the user works in, or the pointer's.
func (winStage) inUse(ss []screen) int {
	fg := windows.GetForegroundWindow()
	at := func(m monitor, err error) int {
		if err == nil {
			for i, s := range ss {
				if s.d.Dev == m.area {
					return i
				}
			}
		}
		return -1
	}
	if fg != 0 && fg != windows.GetShellWindow() && fg != windows.GetDesktopWindow() {
		if i := at(monitorOf(fg)); i >= 0 {
			return i
		}
	}
	var p point
	// ABI: GetCursorPos(POINT*) returns BOOL; p is Go memory kept alive for the call.
	r, _ := call(procGetCursorPos, uintptr(unsafe.Pointer(&p)))
	runtime.KeepAlive(&p)
	if r != 0 {
		if i := at(monitorNear(pxRect{int(p.x), int(p.y), int(p.x) + 1, int(p.y) + 1})); i >= 0 {
			return i
		}
	}
	return 0
}

func (p winStage) newView(mode core.ViewMode, html bool, in viewSink) (viewWindow, error) {
	w, err := newWinView(mode, html, in, p.nested)
	if err != nil {
		return nil, err
	}
	return w, nil
}

func (winStage) newFaces(sc scale) (faces, error) {
	f, err := newGDIFaces(sc)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (winStage) look() viewLook {
	var l viewLook
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("AppsUseLightTheme"); err == nil {
			l.light = v != 0
		}
		k.Close()
	}
	on := int32(1)
	// ABI: SystemParametersInfoW(UINT action, UINT, PVOID, UINT) returns BOOL and stores a BOOL
	// at the pointer, Go memory kept alive for the call.
	call(procSystemParametersInfoW, spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&on)), 0)
	runtime.KeepAlive(&on)
	l.reduced = on == 0
	return l
}

// typing: the HUD's other windows here take the foreground themselves, and a view under them
// doesn't take it back.
func (winStage) typing() bool { return false }
