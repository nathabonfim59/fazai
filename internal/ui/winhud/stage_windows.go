//go:build windows

package winhud

import (
	"runtime"
	"unsafe"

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

func (p winStage) newView(mode core.ViewMode, in viewSink) (viewWindow, error) {
	w, err := newWinView(mode, in, p.nested)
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
	l.reduced = animationsOff()
	return l
}

// animationsOff reads "Animation effects" in Windows' accessibility settings.
func animationsOff() bool {
	on := int32(1)
	// ABI: SystemParametersInfoW(UINT action, UINT, PVOID, UINT) returns BOOL and stores a BOOL
	// at the pointer, Go memory kept alive for the call.
	call(procSystemParametersInfoW, spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&on)), 0)
	runtime.KeepAlive(&on)
	return on == 0
}

// typing: the HUD's other windows here take the foreground themselves, and a view under them
// doesn't take it back.
func (winStage) typing() bool { return false }
