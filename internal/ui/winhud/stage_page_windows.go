//go:build windows

package winhud

import (
	"errors"
	"runtime"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/webview"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// A plugin's page is a window of the browser's inside the view's. A window whose pixels are handed
// over whole can hold no other, so a view with a page is painted when asked in every mode.

var (
	procCreateRoundRectRgn = gdi32.NewProc("CreateRoundRectRgn")
	procSetWindowRgn       = user32.NewProc("SetWindowRgn")
	procWindowFromPoint    = user32.NewProc("WindowFromPoint")
	procGetAncestor        = user32.NewProc("GetAncestor")
)

const (
	wmMove            = 0x0003
	swpAsyncWindowPos = 0x4000
	gaRoot            = 2
)

// winPage is viewPage over WebView2.
type winPage struct {
	*webview.View
	w    *winView
	held bool // by the HUD
}

func (w *winView) openPage(o page.Options) (viewPage, error) {
	if !w.html {
		return nil, errors.New("winhud: this window can't hold a page")
	}
	v, err := webview.New(o, w.hwnd)
	if err != nil {
		return nil, err
	}
	p := &winPage{View: v, w: w}
	v.Popup = func(h windows.HWND) {
		if w.capturing && !leftOut(uintptr(h)) {
			w.syncMenus()
			return
		}
		// Whatever the page opens stays under the HUD, as its view does.
		if low := lowestHUD(); low != 0 {
			call(procSetWindowPos, uintptr(h), low, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpNoOwnerZOrder|swpAsyncWindowPos)
		}
	}
	v.Focused = func() {
		// A click can have the browser take the keyboard for a view that has none.
		if w.through || w.mode == core.ViewPanel || (w.mode == core.ViewFullscreen && !w.hold) {
			w.yield()
		}
	}
	w.web = p
	w.syncMenus()
	if w.foreground() {
		v.Focus()
	}
	return p, nil
}

func (p *winPage) Place(at pxRect) {
	p.View.Place(webview.Rect{X: at.x0, Y: at.y0, W: at.w(), H: at.h()})
}

func (p *winPage) HoldMenus(on bool) {
	p.held = on
	p.w.syncMenus()
}

func (p *winPage) Close() {
	if p.w.web == p {
		p.w.web = nil
	}
	p.View.Close()
}

// leftOut reports that Windows keeps a window of any program out of captures.
func leftOut(hwnd uintptr) bool {
	var got uint32
	// ABI: GetWindowDisplayAffinity(HWND, DWORD*); see exclude.
	r, _ := call(procGetWindowDisplayAffinity, hwnd, uintptr(unsafe.Pointer(&got)))
	runtime.KeepAlive(&got)
	return r != 0 && got == wdaExcludeFromCapture
}

// exposed reports a list of the page that a capture would show. The browser gives its windows the
// exclusion of the view, as seen with WebView2 on Windows Server 2025, but doesn't promise it.
func (w *winView) exposed() bool {
	return slices.ContainsFunc(w.web.Popups(), func(h windows.HWND) bool { return !leftOut(uintptr(h)) })
}

// holdBeside is for a capture. A list that is left out of it stays open for the user.
func (w *winView) holdBeside(on bool) {
	w.capturing = on
	w.syncMenus()
}

// syncMenus closes the page's menus with its window, for a capture, and while clicks go through it.
func (w *winView) syncMenus() {
	if w.web != nil {
		w.web.View.HoldMenus(w.web.held || w.through || !w.visible || w.capturing && w.exposed())
	}
}

// settle puts a window without a frame where its canvas goes.
func (w *winView) settle(at pxRect) error {
	if at == w.at {
		return nil
	}
	r, lastErr := call(procSetWindowPos, w.hwnd, 0, uintptr(at.x0), uintptr(at.y0), uintptr(at.w()), uintptr(at.h()),
		swpNoZOrder|swpNoActivate|swpNoOwnerZOrder)
	if r == 0 {
		return failed("place a view window", lastErr)
	}
	if w.mode == core.ViewPanel && (at.w() != w.at.w() || at.h() != w.at.h()) {
		d := uintptr(2 * int(style.RadiusCapsule) * w.dpi() / baseDPI)
		// ABI: CreateRoundRectRgn(int x1, y1, x2, y2, int w, int h), the far edges excluded.
		// SetWindowRgn(HWND, HRGN, BOOL redraw) owns the region once it succeeds.
		if rgn, _ := call(procCreateRoundRectRgn, 0, 0, uintptr(at.w()+1), uintptr(at.h()+1), d, d); rgn != 0 {
			if r, _ := call(procSetWindowRgn, w.hwnd, rgn, 1); r == 0 {
				call(procDeleteObject, rgn)
			}
		}
	}
	w.at = at
	return nil
}

// letsThrough proves that a click on the page would reach what is under the window: the page is
// another process's window, which only Windows' own test tells about.
func (w *winView) letsThrough() error {
	if w.web == nil || !w.visible {
		return nil
	}
	var rc rect
	// ABI: GetWindowRect(HWND, RECT*) returns BOOL; rc is Go memory kept alive for the call.
	r, lastErr := call(procGetWindowRect, w.hwnd, uintptr(unsafe.Pointer(&rc)))
	runtime.KeepAlive(&rc)
	if r == 0 {
		return failed("find a view window", lastErr)
	}
	mid := point{(rc.left + rc.right) / 2, (rc.top + rc.bottom) / 2}
	if h := windowAt(mid); h != 0 {
		if root, _ := call(procGetAncestor, h, gaRoot); root == w.hwnd {
			return errors.New("winhud: a page still takes clicks")
		}
	}
	return nil
}

// windowAt is the window a click at p goes to.
func windowAt(p point) uintptr {
	// ABI: WindowFromPoint takes a POINT by value: two LONGs in one 64-bit register.
	h, _ := call(procWindowFromPoint, uintptr(uint64(uint32(p.x))|uint64(uint32(p.y))<<32))
	return h
}
