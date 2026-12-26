//go:build windows

package winhud

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Plugins' views as windows of the HUD's thread. The full screen and the panel are layered and
// topmost like the HUD's own windows, and always below the lowest of them; a window has a frame of
// Windows' and is painted when asked. Each is made and driven by nativeStage, which decides
// everything: these report input and show pixels.

var (
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procBeginPaint                 = user32.NewProc("BeginPaint")
	procEndPaint                   = user32.NewProc("EndPaint")
	procUpdateWindow               = user32.NewProc("UpdateWindow")
	procGetTopWindow               = user32.NewProc("GetTopWindow")
	procGetWindow                  = user32.NewProc("GetWindow")
	procGetCursorPos               = user32.NewProc("GetCursorPos")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procIsHungAppWindow            = user32.NewProc("IsHungAppWindow")
	procAttachThreadInput          = user32.NewProc("AttachThreadInput")
	procStretchDIBits              = gdi32.NewProc("StretchDIBits")
	procCreateSolidBrush           = gdi32.NewProc("CreateSolidBrush")
	procDwmSetWindowAttribute      = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	viewClassName = "fazai.view"

	wmEraseBkgnd        = 0x0014
	wmPaint             = 0x000F
	wmWindowPosChanging = 0x0046
	wmNCLButtonDown     = 0x00A1
	wmChar              = 0x0102

	wsMinimizeBox = 0x00020000
	lwaAlpha      = 0x00000002
	gwHwndNext    = 2
	maActivate    = 1
	srcCopy       = 0x00CC0020
	sizeMinimized = 1

	// dwmDarkFrame is DWMWA_USE_IMMERSIVE_DARK_MODE (Windows 10 2004 and later).
	dwmDarkFrame = 20

	vkControl  = 0x11
	vkMenu     = 0x12
	vkSpace    = 0x20
	vkPrior    = 0x21
	vkNext     = 0x22
	vkEnd      = 0x23
	vkHome     = 0x24
	vkLeft     = 0x25
	vkUp       = 0x26
	vkRight    = 0x27
	vkDown     = 0x28
	vkLeftWin  = 0x5B
	vkRightWin = 0x5C

	// holdTimer runs the HUD while the user drags a window or holds a button of its frame:
	// Windows does not return from handling that press before it is let go.
	holdTimer = 1
	holdEvery = 15 * time.Millisecond

	viewMinW = 360
	viewMinH = 240
)

// windowPos is WINDOWPOS.
type windowPos struct {
	hwnd, after  uintptr
	x, y, cx, cy int32
	flags        uint32
}

// paintStruct is PAINTSTRUCT.
type paintStruct struct {
	hdc       uintptr
	erase     int32
	paint     rect
	restore   int32
	incUpdate int32
	reserved  [32]byte
}

// minMaxInfo is MINMAXINFO: five POINTs.
type viewMinMax struct{ reserved, maxSize, maxPosition, minTrack, maxTrack point }

var (
	viewClassOnce sync.Once
	viewClassErr  error
	viewClass     *uint16
	viewInstance  uintptr

	// Under windowsMu, as byHandle.
	viewsByHandle = map[uintptr]*winView{}
)

func registerViewClass() error {
	viewClassOnce.Do(func() {
		var h windows.Handle
		if viewClassErr = windows.GetModuleHandleEx(0, nil, &h); viewClassErr != nil {
			return
		}
		name, err := windows.UTF16PtrFromString(viewClassName)
		if err != nil {
			viewClassErr = err
			return
		}
		cursor, _ := call(procLoadCursorW, 0, idcArrow)
		wc := wndClassEx{wndProc: windows.NewCallback(viewProc), instance: uintptr(h), cursor: cursor, className: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		// ABI: RegisterClassExW; see registerClass.
		atom, lastErr := call(procRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
		runtime.KeepAlive(&wc)
		runtime.KeepAlive(name)
		if atom == 0 {
			viewClassErr = failed("register the view window class", lastErr)
			return
		}
		viewClass, viewInstance = name, uintptr(h)
	})
	return viewClassErr
}

// winView is one view's window, on the HUD's thread.
type winView struct {
	hwnd uintptr
	mode core.ViewMode
	html bool // it holds a plugin's page
	web  *winPage
	at   pxRect // where a painted window without a frame is
	in   viewSink
	// nested runs the HUD's work from inside a frame press; it asks for the press to end when
	// the HUD is quitting.
	nested func() (quit bool)

	surf  layered
	frame *canvas // what a painted window shows; the stage's own
	base  style.RGB

	through, tracking bool
	visible           bool
	hold              bool // it should have the keyboard while it is on screen
	prior             uintptr
	keys              fullKeys
	escAsked          bool // Windows sends Esc here without the keyboard
	pressed           bool // the user holds a button of the frame
	keyAt             uint32
	high              uint16 // the first half of a character typed in two
}

var _ viewWindow = (*winView)(nil)

func newWinView(mode core.ViewMode, html bool, in viewSink, nested func() bool) (*winView, error) {
	if err := registerViewClass(); err != nil {
		return nil, err
	}
	title, err := windows.UTF16PtrFromString(hudWindowTitle)
	if err != nil {
		return nil, err
	}
	style, ex := uintptr(wsPopup), uintptr(wsExLayered)
	switch mode {
	case core.ViewFullscreen:
		ex |= wsExTopmost | wsExToolWindow
	case core.ViewPanel:
		ex |= wsExTopmost | wsExToolWindow | wsExNoActivate
	default:
		// No minimize button: a view out of sight would keep its plugin working for nothing.
		style = wsOverlappedWindow &^ wsMinimizeBox
	}
	if html {
		style |= wsClipChildren
	}
	w := &winView{mode: mode, html: html, in: in, nested: nested, surf: layered{large: true}, base: styleBase}
	// ABI: CreateWindowExW; see newHUDWindow. Hidden and without a size yet.
	hwnd, lastErr := call(procCreateWindowExW, ex, uintptr(unsafe.Pointer(viewClass)), uintptr(unsafe.Pointer(title)),
		style, 0, 0, 0, 0, 0, 0, viewInstance, 0)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		return nil, failed("create a view window", lastErr)
	}
	w.hwnd = hwnd
	windowsMu.Lock()
	viewsByHandle[hwnd] = w
	windowsMu.Unlock()
	if w.painted() {
		// Layered for the pointer guard alone, which needs it to let clicks through to other
		// processes; fully opaque.
		// ABI: SetLayeredWindowAttributes(HWND, COLORREF, BYTE alpha, DWORD flags) returns BOOL.
		if r, lastErr := call(procSetLayeredWindowAttributes, hwnd, 0, 0xff, lwaAlpha); r == 0 {
			return nil, errors.Join(failed("prepare a view window", lastErr), w.destroy())
		}
	}
	return w, nil
}

func (w *winView) framed() bool    { return w.mode == core.ViewWindow }
func (w *winView) handle() uintptr { return w.hwnd }

// painted reports a window that is painted when asked, instead of handing its pixels over.
func (w *winView) painted() bool { return w.framed() || w.html }

var errViewGone = errors.New("winhud: view window is destroyed")

// open sizes a framed window around its content.
func (w *winView) open(at pxRect) error {
	m, err := monitorNear(at)
	if err != nil {
		return err
	}
	rc := rect{int32(at.x0), int32(at.y0), int32(at.x1), int32(at.y1)}
	// ABI: AdjustWindowRectExForDpi(RECT*, DWORD style, BOOL menu, DWORD ex, UINT dpi) returns
	// BOOL; rc is Go memory kept alive for the call.
	r, lastErr := call(procAdjustWindowRectExDpi, uintptr(unsafe.Pointer(&rc)), uintptr(styleOf(w.hwnd)), 0, wsExLayered, uintptr(m.sc.dpi))
	runtime.KeepAlive(&rc)
	if r == 0 {
		return failed("size a view window", lastErr)
	}
	y := max(int(rc.top), m.work.y0) // its title bar stays reachable
	// Twice: the first may move it to a monitor of another scale, which changes its frame.
	for range 2 {
		if r, lastErr := call(procSetWindowPos, w.hwnd, 0, uintptr(int(rc.left)), uintptr(y), uintptr(rc.right-rc.left), uintptr(rc.bottom-rc.top),
			swpNoZOrder|swpNoActivate|swpNoOwnerZOrder); r == 0 {
			return failed("place a view window", lastErr)
		}
	}
	return nil
}

func (w *winView) draw(c *canvas, x, y int, dirty pxRect) error {
	if w.hwnd == 0 {
		return errViewGone
	}
	if !w.painted() {
		return w.surf.present(windows.HWND(w.hwnd), c, x, y)
	}
	if !w.framed() {
		if err := w.settle(pxRect{x, y, x + c.w, y + c.h}); err != nil {
			return err
		}
	}
	w.frame = c
	if len(c.pix) >= 4 {
		w.base = style.RGB{R: c.pix[2], G: c.pix[1], B: c.pix[0]}
	}
	rc := rect{int32(dirty.x0), int32(dirty.y0), int32(dirty.x1), int32(dirty.y1)}
	// ABI: InvalidateRect(HWND, const RECT*, BOOL erase) and UpdateWindow(HWND) return BOOL.
	r, lastErr := call(procInvalidateRect, w.hwnd, uintptr(unsafe.Pointer(&rc)), 0)
	runtime.KeepAlive(&rc)
	if r == 0 {
		return failed("draw a view", lastErr)
	}
	call(procUpdateWindow, w.hwnd)
	return nil
}

func (w *winView) present(*canvas, int, int) error {
	return errors.New("winhud: a view is drawn with draw")
}

// paint answers WM_PAINT: Windows clips it to what needs drawing.
func (w *winView) paint() {
	var ps paintStruct
	// ABI: BeginPaint(HWND, PAINTSTRUCT*) returns an HDC valid until EndPaint; ps is Go memory
	// kept alive for both calls.
	dc, _ := call(procBeginPaint, w.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer func() {
		call(procEndPaint, w.hwnd, uintptr(unsafe.Pointer(&ps)))
		runtime.KeepAlive(&ps)
	}()
	var cw, ch int32
	if c := w.frame; c != nil && len(c.pix) > 0 {
		cw, ch = int32(c.w), int32(c.h)
		bi := bitmapInfo{size: bitmapInfoSize - 4, width: cw, height: -ch, planes: 1, bits: 32, compression: biRGB}
		// ABI: StretchDIBits(HDC, int xd, yd, wd, hd, xs, ys, ws, hs, const void* bits, const
		// BITMAPINFO*, UINT usage, DWORD rop) returns the rows drawn. Go memory, kept alive.
		call(procStretchDIBits, dc, 0, 0, uintptr(cw), uintptr(ch), 0, 0, uintptr(cw), uintptr(ch),
			uintptr(unsafe.Pointer(&c.pix[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors, srcCopy)
		runtime.KeepAlive(c)
		runtime.KeepAlive(&bi)
	}
	// What a growing window shows before its next frame is the background, not what was under it.
	brush, _ := call(procCreateSolidBrush, uintptr(w.base.R)|uintptr(w.base.G)<<8|uintptr(w.base.B)<<16)
	if brush == 0 {
		return
	}
	defer call(procDeleteObject, brush)
	for _, rc := range []rect{{max(cw, ps.paint.left), ps.paint.top, ps.paint.right, ps.paint.bottom}, {ps.paint.left, max(ch, ps.paint.top), min(cw, ps.paint.right), ps.paint.bottom}} {
		if rc.right > rc.left && rc.bottom > rc.top {
			call(procFillRect, dc, uintptr(unsafe.Pointer(&rc)), brush)
			runtime.KeepAlive(&rc)
		}
	}
}

func (w *winView) setTitle(s string) error {
	if w.hwnd == 0 {
		return errViewGone
	}
	setText(w.hwnd, s)
	return nil
}

// setLight colors the frame. An older Windows keeps its light one.
func (w *winView) setLight(on bool) {
	if !w.framed() || w.hwnd == 0 {
		return
	}
	frameLook(w.hwnd, !on && !contrast())
}

func (w *winView) setVisible(on bool) error {
	if w.hwnd == 0 {
		return errViewGone
	}
	if !on {
		w.letGo()
		w.yield()
		call(procShowWindow, w.hwnd, swHide)
		if windows.IsWindowVisible(windows.HWND(w.hwnd)) {
			return errors.New("winhud: a view window did not hide")
		}
		w.visible = false
		w.syncMenus()
		return nil
	}
	// SW_SHOWNA shows it as it was, maximized too, and takes nothing from another window.
	call(procShowWindow, w.hwnd, swShowNA)
	if !w.framed() {
		if r, lastErr := call(procSetWindowPos, w.hwnd, hwndTopmost, 0, 0, 0, 0,
			swpNoMove|swpNoSize|swpNoActivate|swpNoOwnerZOrder); r == 0 {
			return failed("place a view below the HUD", lastErr)
		}
	}
	if !windows.IsWindowVisible(windows.HWND(w.hwnd)) {
		return errors.New("winhud: a view window did not show")
	}
	w.visible = true
	w.syncMenus()
	if w.hold {
		if err := w.take(); err != nil {
			slog.Info("winhud: a view has no keyboard", "err", err)
		}
	}
	return nil
}

// setPassThrough lets clicks through to other processes and takes them again. A window with the
// keyboard gives it up as well, since fazai may be about to type; one that can't is hidden by the
// guard.
func (w *winView) setPassThrough(on bool) error {
	if w.hwnd == 0 {
		return errViewGone
	}
	ex, _ := call(procGetWindowLongW, w.hwnd, uintptr(gwlExStyleArg))
	want := uint32(ex) &^ wsExTransparent
	if on {
		want |= wsExTransparent
	}
	if want != uint32(ex) {
		call(procSetWindowLongW, w.hwnd, uintptr(gwlExStyleArg), uintptr(want))
		if r, lastErr := call(procSetWindowPos, w.hwnd, 0, 0, 0, 0, 0,
			swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged); r == 0 {
			return failed("apply a view's pass-through", lastErr)
		}
		if got, _ := call(procGetWindowLongW, w.hwnd, uintptr(gwlExStyleArg)); uint32(got)&wsExTransparent != want&wsExTransparent {
			return fmt.Errorf("winhud: a view's pass-through did not change to %t", on)
		}
	}
	w.through = on
	if on {
		w.tracking = false
		w.letGo()
		w.yield()
		if w.foreground() {
			return errors.New("winhud: a view keeps the keyboard")
		}
		w.syncMenus()
		return w.letsThrough()
	}
	w.syncMenus()
	if w.hold && w.visible {
		if err := w.take(); err != nil {
			slog.Debug("winhud: a view has no keyboard", "err", err)
		}
	}
	return nil
}

func (w *winView) foreground() bool { return uintptr(windows.GetForegroundWindow()) == w.hwnd }

func (w *winView) holdKeys(on bool) error {
	if w.hwnd == 0 {
		return errViewGone
	}
	w.hold = on
	switch {
	case !on:
		w.yield()
		if w.foreground() {
			return errors.New("winhud: a view keeps the keyboard")
		}
	case w.visible && !w.through:
		return w.take()
	}
	return nil
}

// take makes the window the foreground one. A full screen goes on trying for a moment, and has Esc
// without the keyboard until it has it.
func (w *winView) take() error {
	if w.framed() {
		w.hold = false // once: after that it is a window like any other
	}
	if fg := uintptr(windows.GetForegroundWindow()); fg != 0 && fg != w.hwnd {
		w.prior = fg
	}
	w.reach()
	if !w.framed() {
		w.keys.begin(time.Now())
		w.watchKeys()
	}
	if !w.foreground() {
		return errors.New("winhud: Windows kept the keyboard with another window")
	}
	return nil
}

// reach asks for the foreground and reports having it. Windows refuses that to a process the user
// is not working in, which fazai is when it was asked by voice; sharing the input of the thread
// that has the foreground for the moment of the call is what allows it.
func (w *winView) reach() bool {
	fg := uintptr(windows.GetForegroundWindow())
	if fg == w.hwnd {
		return true
	}
	call(procSetForegroundWindow, w.hwnd)
	if !w.foreground() && fg != 0 {
		// A hung window would hang this thread with it.
		if hung, _ := call(procIsHungAppWindow, fg); hung == 0 {
			other, _ := windows.GetWindowThreadProcessId(windows.HWND(fg), nil)
			me := windows.GetCurrentThreadId()
			// ABI: AttachThreadInput(DWORD from, DWORD to, BOOL attach) returns BOOL.
			if r, _ := call(procAttachThreadInput, uintptr(me), uintptr(other), 1); r != 0 {
				call(procSetForegroundWindow, w.hwnd)
				call(procAttachThreadInput, uintptr(me), uintptr(other), 0)
			}
		}
	}
	if !w.foreground() {
		return false
	}
	setFocus(w.hwnd)
	return true
}

// yield gives the foreground back to the window that had it, or to the next one below.
func (w *winView) yield() {
	w.dropKeys()
	if w.web != nil {
		w.web.Blur()
	}
	if !w.foreground() {
		return
	}
	if !w.framed() {
		w.keys.begin(time.Now())
		w.lookIn(lookSoon)
	}
	next := w.prior
	if !w.usable(next) {
		next = 0
		for h, _ := call(procGetWindow, w.hwnd, gwHwndNext); h != 0; h, _ = call(procGetWindow, h, gwHwndNext) {
			if w.usable(h) {
				next = h
				break
			}
		}
	}
	if next != 0 {
		call(procSetForegroundWindow, next)
	}
	if w.foreground() {
		call(procSetForegroundWindow, uintptr(windows.GetShellWindow()))
	}
}

// usable reports a window that can have the keyboard: on screen, and none of the HUD's or of
// another view.
func (w *winView) usable(h uintptr) bool {
	if h == 0 || h == w.hwnd || !windows.IsWindowVisible(windows.HWND(h)) {
		return false
	}
	windowsMu.Lock()
	ours := byHandle[h] != nil || viewsByHandle[h] != nil
	windowsMu.Unlock()
	ex, _ := call(procGetWindowLongW, h, uintptr(gwlExStyleArg))
	return !ours && uint32(ex)&wsExNoActivate == 0
}

// letGo ends a drag of the window or a press on its frame.
func (w *winView) letGo() {
	if w.pressed {
		sendMsg(w.hwnd, wmCancelMode, 0, 0)
	}
}

func (w *winView) destroy() error {
	var errs []error
	if w.hwnd != 0 {
		w.letGo()
		w.yield()
		h := w.hwnd
		w.hwnd, w.in, w.frame = 0, nil, nil
		if r, lastErr := call(procDestroyWindow, h); r == 0 {
			errs = append(errs, failed("destroy a view window", lastErr))
		}
		windowsMu.Lock()
		delete(viewsByHandle, h)
		windowsMu.Unlock()
	}
	return errors.Join(append(errs, w.surf.close())...)
}

// lowestHUD is the HUD's window furthest down the stack, 0 with none on screen.
func lowestHUD() uintptr {
	var low uintptr
	// ABI: GetTopWindow(NULL) is the top window of the desktop, GetWindow(HWND, GW_HWNDNEXT)
	// the one below; NULL at the end.
	h, _ := call(procGetTopWindow, 0)
	for n := 0; h != 0 && n < 4096; n++ {
		windowsMu.Lock()
		ours := byHandle[h] != nil
		windowsMu.Unlock()
		if ours && windows.IsWindowVisible(windows.HWND(h)) {
			low = h
		}
		h, _ = call(procGetWindow, h, gwHwndNext)
	}
	return low
}

func viewProc(hwnd, m, wp, lp uintptr) uintptr {
	windowsMu.Lock()
	w := viewsByHandle[hwnd]
	windowsMu.Unlock()
	if w != nil && w.hwnd != 0 {
		if r, ok := w.message(uint32(m), wp, lp); ok {
			return r
		}
	}
	r, _ := call(procDefWindowProcW, hwnd, m, wp, lp)
	return r
}

func (w *winView) tell(ev viewInput) {
	if w.in != nil {
		w.in(ev)
	}
}

func (w *winView) message(m uint32, wp, lp uintptr) (uintptr, bool) {
	switch m {
	case wmWindowPosChanging:
		if !w.framed() {
			// ABI: lParam is a WINDOWPOS* the window may change before Windows acts on it.
			// Whatever asked for it, a click included, a view stays below the HUD.
			p := (*windowPos)(ptr(lp))
			if low := lowestHUD(); low != 0 && p.flags&swpNoZOrder == 0 {
				p.after = low
			}
		}
	case wmMouseActivate:
		switch {
		case w.framed():
			return 0, false
		case w.mode == core.ViewFullscreen && w.hold:
			return maActivate, true
		}
		return maNoActivate, true
	case wmNCHitTest:
		if w.through {
			return htTransparent, true
		}
		if !w.framed() {
			return htClient, true
		}
	case wmMouseMove, wmLButtonDown, wmLButtonUp:
		if w.through {
			return 0, true
		}
		if !w.tracking && !w.trackLeave() {
			w.tell(viewInput{kind: viewLeave})
			return 0, true
		}
		k := viewMove
		switch m {
		case wmLButtonDown:
			k = viewDown
		case wmLButtonUp:
			k = viewUp
		}
		w.tell(viewInput{kind: k, x: lowX(lp), y: lowY(lp), at: messageTime()})
		return 0, true
	case wmMouseLeave:
		w.tracking = false
		w.tell(viewInput{kind: viewLeave})
		return 0, true
	case wmMouseWheel:
		if !w.through {
			w.tell(viewInput{kind: viewWheel, wheel: float64(int16(uint16(wp>>16))) / wheelNotch, at: messageTime()})
		}
		return 0, true
	case wmKeyDown:
		w.key(wp, lp)
		return 0, true
	case wmChar:
		w.char(uint16(wp), lp)
		return 0, true
	case wmNCRDown, wmNCRDown + 1, wmNCRDbl, wmContextMenu:
		return 0, true // their menus belong to no guard
	case wmSysCommand:
		if c := wp & 0xFFF0; c == scKeyMenu || c == scMouseMenu {
			return 0, true
		}
	case wmNCLButtonDown:
		return w.framePress(m, wp, lp), true
	case wmTimer:
		if wp == holdTimer {
			if w.nested != nil && w.nested() {
				w.letGo()
			}
			return 0, true
		}
		if wp == keysTimer {
			w.watchKeys()
			return 0, true
		}
	case wmHotkey:
		// The look may be a moment old: the user can be in another window since.
		if w.escAsked && w.keyboard() != keysElsewhere {
			w.tell(viewInput{kind: viewKey, key: keyEscape, at: messageTime()})
		}
		return 0, true
	case wmActivate:
		if !w.framed() {
			w.lookIn(10 * time.Millisecond) // Windows is still in the middle of the change
		}
	case wmClose:
		w.tell(viewInput{kind: viewCloseAsked, at: messageTime()})
		return 0, true
	case wmEraseBkgnd:
		return 1, true
	case wmPaint:
		if w.painted() {
			w.paint()
			return 0, true
		}
	case wmMove:
		if w.web != nil {
			w.web.Moved()
		}
	case wmSetFocus:
		if w.web != nil && !w.through {
			w.web.Focus()
			return 0, true
		}
	case wmSize:
		if w.framed() && wp != sizeMinimized {
			w.resized(int(uint16(lp)), int(uint16(lp>>16)))
		}
	case wmDPIChanged:
		if w.framed() {
			// ABI: lParam is a RECT* with the place Windows suggests at the new scale.
			r := *(*rect)(ptr(lp))
			call(procSetWindowPos, w.hwnd, 0, uintptr(int(r.left)), uintptr(int(r.top)), uintptr(r.right-r.left), uintptr(r.bottom-r.top),
				swpNoZOrder|swpNoActivate|swpNoOwnerZOrder)
			var rc rect
			call(procGetClientRect, w.hwnd, uintptr(unsafe.Pointer(&rc)))
			runtime.KeepAlive(&rc)
			w.resized(int(rc.right), int(rc.bottom))
		}
		return 0, true
	case wmGetMinMaxInfo:
		if w.framed() {
			dpi := w.dpi()
			mm := (*viewMinMax)(ptr(lp))
			mm.minTrack = point{int32(viewMinW * dpi / baseDPI), int32(viewMinH * dpi / baseDPI)}
			return 0, true
		}
	case wmSettingChange, wmSysColorChange:
		w.tell(viewInput{kind: viewLooks})
	case wmNCDestroy:
		windowsMu.Lock()
		delete(viewsByHandle, w.hwnd)
		windowsMu.Unlock()
	}
	return 0, false
}

// framePress lets Windows handle a press on the frame, which returns once it is over, with the
// HUD going on meanwhile.
func (w *winView) framePress(m uint32, wp, lp uintptr) uintptr {
	hwnd := w.hwnd
	w.pressed = true
	// ABI: SetTimer(HWND, UINT_PTR id, UINT ms, TIMERPROC NULL) posts WM_TIMER to the window.
	call(procSetTimer, hwnd, holdTimer, uintptr(holdEvery/time.Millisecond), 0)
	r, _ := call(procDefWindowProcW, hwnd, uintptr(m), wp, lp)
	call(procKillTimer, hwnd, holdTimer)
	w.pressed = false
	return r
}

func (w *winView) dpi() int {
	d, _ := call(procGetDpiForWindow, w.hwnd)
	return min(max(int(d), minDPI), maxDPI)
}

func (w *winView) resized(cw, ch int) {
	w.tell(viewInput{kind: viewResized, w: cw, h: ch, sc: scale{dpi: w.dpi()}})
}

func (w *winView) trackLeave() bool {
	tme := trackMouseEvent{flags: tmeLeave, hwndTrack: w.hwnd}
	tme.size = uint32(unsafe.Sizeof(tme))
	r, _ := call(procTrackMouseEvent, uintptr(unsafe.Pointer(&tme)))
	runtime.KeepAlive(&tme)
	w.tracking = r != 0
	return w.tracking
}

func keyHeld(vk uintptr) bool {
	// ABI: GetKeyState(int) returns a SHORT whose high bit is set while the key is down.
	r, _ := call(procGetKeyState, vk)
	return uint16(r)&0x8000 != 0
}

var viewKeys = map[uintptr]string{
	vkEscape: keyEscape, vkTab: keyTab, vkPrior: keyPageUp, vkNext: keyPageDown, vkHome: keyHome, vkEnd: keyEnd,
	vkLeft: "left", vkUp: "up", vkRight: "right", vkDown: "down", vkSpace: "space", vkReturn: "enter",
}

// key takes the keys with a name. What a key types comes as a character of its own.
func (w *winView) key(vk, lp uintptr) {
	w.keyAt, w.high = messageTime(), 0
	name := viewKeys[vk]
	if name == "" || keyHeld(vkControl) || keyHeld(vkMenu) || keyHeld(vkLeftWin) || keyHeld(vkRightWin) {
		return
	}
	if name == keyTab && keyHeld(vkShift) {
		name = keyBackTab
	}
	w.tell(viewInput{kind: viewKey, key: name, repeat: lp&(1<<30) != 0, at: w.keyAt})
}

// char takes a typed character, stamped as the key that typed it: Windows makes the message anew,
// so its own time could be after a guard the key was pressed before.
func (w *winView) char(u uint16, lp uintptr) {
	if keyHeld(vkControl) != keyHeld(vkMenu) { // both are AltGr, which types
		return
	}
	r := rune(u)
	switch {
	case u >= 0xD800 && u < 0xDC00:
		w.high = u
		return
	case utf16.IsSurrogate(r):
		r = utf16.DecodeRune(rune(w.high), r)
	}
	w.high = 0
	if name := kit.Printable(r); name != "" {
		w.tell(viewInput{kind: viewKey, key: name, repeat: lp&(1<<30) != 0, at: w.keyAt})
	}
}

// ptr is a pointer Windows passed in a message's lParam, valid while the message is handled.
func ptr(lp uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&lp)) }

// translateViewKeys turns the keys sent to a view into characters. The HUD's other windows take
// no keys. It never keeps the message.
func translateViewKeys(m *msg) bool {
	if m.message == wmKeyDown {
		windowsMu.Lock()
		w := viewsByHandle[m.hwnd]
		windowsMu.Unlock()
		if w != nil {
			// ABI: TranslateMessage(const MSG*) posts WM_CHAR for a key that types.
			call(procTranslateMessage, uintptr(unsafe.Pointer(m)))
			runtime.KeepAlive(m)
		}
	}
	return false
}
