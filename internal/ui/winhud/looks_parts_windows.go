package winhud

import (
	"log/slog"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// What the dark look draws over a control that has no colour for it: the edge of an edit or list,
// an edit's cue, and the scroll bar. Windows' own scroll bar stays where it is, for its state and
// for assistive technology, and a window of fazai's lies over it. Light and high contrast show
// Windows' own.

var (
	procSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW   = user32.NewProc("CallWindowProcW")
	procGetWindowDC       = user32.NewProc("GetWindowDC")
	procClientToScreen    = user32.NewProc("ClientToScreen")
	procScreenToClient    = user32.NewProc("ScreenToClient")
	procWindowRect        = user32.NewProc("GetWindowRect")
	procGetScrollBarInfo  = user32.NewProc("GetScrollBarInfo")
	procSetCapture        = user32.NewProc("SetCapture")
	procReleaseCapture    = user32.NewProc("ReleaseCapture")
	procGetParent         = user32.NewProc("GetParent")
)

const (
	barClassName = settingsClassName + ".bar"

	gwlWndProc       = -4
	wsClipSiblings   = 0x04000000
	wmEnable         = 0x000A
	wmKillFocus      = 0x0008
	wmGetDlgCode     = 0x0087
	wmNCPaint        = 0x0085
	wmCaptureChanged = 0x0215
	dlgcStatic       = 0x0100
	mkLButton        = 0x0001
	objidVScroll     = 0xFFFFFFFB
	stateInvisible   = 0x8000
	lbSetTopIndex    = 0x0197
	emGetFirstLine   = 0x00CE
	emLineScroll     = 0x00B6
	emGetRect        = 0x00B2
	barLeast         = 24 // a thumb's least length, in logical pixels
)

var gwlWndProcArg = int32(gwlWndProc)

// scrollBarInfo is SCROLLBARINFO.
type scrollBarInfo struct {
	size                        uint32
	r                           rect
	button, thumbTop, thumbDown int32
	reserved                    int32
	state                       [6]uint32
}

// skinPart is one control the skin draws on. Its window procedure is called first, always.
type skinPart struct {
	s        *skin
	hwnd     uintptr
	was      uintptr // the control's own procedure
	bar      uintptr // over the scroll bar; 0 until there is one to cover
	scroll   func(pos int)
	cue      string
	busy     bool // looking at the control, which sends it messages
	empty    bool
	frozen   bool // WM_SETREDRAW is off, which also makes the control look hidden
	view     barView
	grab     int // where the thumb is held
	dragging bool
}

var (
	partsMu sync.Mutex
	// parts are the controls by handle, and the bars over them.
	parts = map[uintptr]*skinPart{}

	partProcPtr = sync.OnceValue(func() uintptr { return windows.NewCallback(partProc) })
	barProcOnce sync.Once
	barProcPtr  uintptr
)

func partOf(hwnd uintptr) *skinPart {
	partsMu.Lock()
	defer partsMu.Unlock()
	return parts[hwnd]
}

// dress takes on a control. Only an edit or a list needs it; any other may be given.
func (s *skin) dress(ctl uintptr) {
	var to func(int)
	switch classOf(ctl) {
	case "Edit":
		to = func(pos int) {
			first := int(int32(sendMsg(ctl, emGetFirstLine, 0, 0)))
			sendMsg(ctl, emLineScroll, 0, uintptr(pos-first))
		}
	case "ListBox":
		to = func(pos int) { sendMsg(ctl, lbSetTopIndex, uintptr(pos), 0) }
	default:
		return
	}
	s.scrolls(ctl, to)
}

// scrolls takes on a window with a scroll bar of its own; to scrolls it.
func (s *skin) scrolls(hwnd uintptr, to func(pos int)) {
	if s.parts[hwnd] != nil {
		return
	}
	// Its scroll bar must not paint over the bar that covers it.
	call(procSetWindowLongW, hwnd, uintptr(gwlStyleArg), uintptr(styleOf(hwnd)|wsClipSiblings))
	p := &skinPart{s: s, hwnd: hwnd, scroll: to}
	partsMu.Lock()
	parts[hwnd] = p
	partsMu.Unlock()
	// ABI: SetWindowLongPtrW(HWND, GWLP_WNDPROC, LONG_PTR) returns the procedure before.
	was, lastErr := call(procSetWindowLongPtrW, hwnd, uintptr(gwlWndProcArg), partProcPtr())
	if was == 0 {
		slog.Warn("winhud: colour a control", "err", lastErr)
		partsMu.Lock()
		delete(parts, hwnd)
		partsMu.Unlock()
		return
	}
	p.was = was
	s.parts[hwnd] = p
	p.place()
}

// cue is the text an empty edit shows. It must be dressed.
func (s *skin) cue(edit uintptr, text string) {
	cue(edit, text)
	if p := s.parts[edit]; p != nil {
		p.cue = text
		p.place()
	}
}

func partProc(hwnd, m, wp, lp uintptr) uintptr {
	p := partOf(hwnd)
	if p == nil || p.was == 0 {
		r, _ := call(procDefWindowProcW, hwnd, m, wp, lp)
		return r
	}
	was := p.was
	if m == wmNCDestroy {
		p.drop()
	}
	// ABI: CallWindowProcW(WNDPROC, HWND, UINT, WPARAM, LPARAM) returns the LRESULT.
	r, _ := call(procCallWindowProcW, was, hwnd, m, wp, lp)
	if m == wmSetRedraw {
		p.frozen = wp == 0
	}
	if m != wmNCDestroy {
		p.after(uint32(m))
	}
	return r
}

// drop lets the control go.
func (p *skinPart) drop() {
	partsMu.Lock()
	delete(parts, p.hwnd)
	partsMu.Unlock()
	delete(p.s.parts, p.hwnd)
	if windows.IsWindow(windows.HWND(p.hwnd)) {
		call(procSetWindowLongPtrW, p.hwnd, uintptr(gwlWndProcArg), p.was)
	}
	if p.bar != 0 {
		bar := p.bar
		p.bar = 0
		call(procDestroyWindow, bar)
	}
}

// after follows what a message did to the control.
func (p *skinPart) after(m uint32) {
	if p.busy || p.frozen || p.s.look != lookDark {
		return
	}
	p.busy = true
	defer func() { p.busy = false }()
	switch m {
	case wmNCPaint, wmSetFocus, wmKillFocus, wmEnable:
		p.drawEdge()
	case wmPaint:
		p.drawCue()
	}
	if p.cue != "" {
		if n, _ := call(procGetWindowTextLenSW, p.hwnd); (n == 0) != p.empty {
			p.empty = n == 0
			call(procInvalidateRect, p.hwnd, 0, 1)
		}
	}
	p.cover()
}

// place follows a change of the look.
func (p *skinPart) place() {
	if p.cue != "" {
		// Windows draws a cue in a grey too dark for a dark field.
		text := p.cue
		if p.s.look == lookDark {
			text = ""
		}
		cue(p.hwnd, text)
		n, _ := call(procGetWindowTextLenSW, p.hwnd)
		p.empty = n == 0
	}
	p.cover()
}

// drawEdge draws over the sunken edge of a control that has one.
func (p *skinPart) drawEdge() {
	r := screenRect(p.hwnd)
	var at point
	// ABI: ClientToScreen(HWND, POINT*) returns BOOL; Go memory kept alive for the call.
	call(procClientToScreen, p.hwnd, uintptr(unsafe.Pointer(&at)))
	runtime.KeepAlive(&at)
	wide := at.x - r.left
	if wide <= 0 || wide > 8 {
		return
	}
	// ABI: GetWindowDC(HWND) returns the DC of the whole window, given back with ReleaseDC.
	dc, _ := call(procGetWindowDC, p.hwnd)
	if dc == 0 {
		return
	}
	defer call(procReleaseDC, p.hwnd, dc)
	c := p.s.colors
	edge := c.edge
	if on, _ := call(procIsWindowEnabled, p.hwnd); on == 0 {
		edge = c.line
	} else if getFocus() == p.hwnd {
		edge = c.accent
	}
	in := rect{0, 0, r.right - r.left, r.bottom - r.top}
	for i := range wide {
		col := c.field
		if i == 0 || (i == 1 && edge == c.accent) {
			col = edge
		}
		p.s.outline(dc, in, col)
		in = rect{in.left + 1, in.top + 1, in.right - 1, in.bottom - 1}
	}
}

func (p *skinPart) drawCue() {
	if p.cue == "" || !p.empty {
		return
	}
	dc, _ := call(procGetDC, p.hwnd)
	if dc == 0 {
		return
	}
	defer call(procReleaseDC, p.hwnd, dc)
	if font := sendMsg(p.hwnd, wmGetFont, 0, 0); font != 0 {
		old, _ := call(procSelectObject, dc, font)
		defer call(procSelectObject, dc, old)
	}
	var in rect
	// ABI: EM_GETRECT fills a RECT with where the edit puts its text.
	call(procSendMessageW, p.hwnd, emGetRect, 0, uintptr(unsafe.Pointer(&in)))
	call(procSetBkMode, dc, transparentBk)
	call(procSetTextColor, dc, colorRef(p.s.colors.muted))
	in.left++ // clear of the caret
	drawText(dc, p.cue, &in, dtSingleLine|dtNoPrefix)
}

func screenRect(hwnd uintptr) rect {
	var r rect
	// ABI: GetWindowRect(HWND, RECT*) returns BOOL; Go memory kept alive for the call.
	call(procWindowRect, hwnd, uintptr(unsafe.Pointer(&r)))
	runtime.KeepAlive(&r)
	return r
}

// cover puts the bar over the control's scroll bar, if it shows one in the dark look.
func (p *skinPart) cover() {
	info := scrollBarInfo{}
	info.size = uint32(unsafe.Sizeof(info))
	shows := false
	if p.s.look == lookDark && styleOf(p.hwnd)&(wsVisible|wsVScroll) == wsVisible|wsVScroll {
		// ABI: GetScrollBarInfo(HWND, LONG object, SCROLLBARINFO*) returns BOOL.
		ok, _ := call(procGetScrollBarInfo, p.hwnd, objidVScroll, uintptr(unsafe.Pointer(&info)))
		runtime.KeepAlive(&info)
		shows = ok != 0 && info.state[0]&stateInvisible == 0 && info.r.right > info.r.left
	}
	if !shows {
		if p.bar != 0 && styleOf(p.bar)&wsVisible != 0 {
			call(procShowWindow, p.bar, swHide)
		}
		return
	}
	parent, _ := call(procGetParent, p.hwnd)
	if p.bar == 0 && !p.makeBar(parent) {
		return
	}
	view := scrollOf(p.hwnd)
	at := []point{{info.r.left, info.r.top}, {info.r.right, info.r.bottom}}
	for i := range at {
		call(procScreenToClient, parent, uintptr(unsafe.Pointer(&at[i])))
	}
	runtime.KeepAlive(at)
	now := screenRect(p.bar)
	above, _ := call(procGetWindow, p.hwnd, 3) // GW_HWNDPREV
	for above != 0 && above != p.bar {
		above, _ = call(procGetWindow, above, 3)
	}
	if now != info.r || above != p.bar || styleOf(p.bar)&wsVisible == 0 {
		call(procSetWindowPos, p.bar, 0 /* HWND_TOP */, uintptr(int(at[0].x)), uintptr(int(at[0].y)),
			uintptr(at[1].x-at[0].x), uintptr(at[1].y-at[0].y), swpNoActivate|swpShowWindow)
	}
	if view != p.view || now != info.r {
		p.view = view
		call(procInvalidateRect, p.bar, 0, 0)
	}
}

const swpShowWindow = 0x0040

// scrollOf is what a window's scroll bar shows.
func scrollOf(hwnd uintptr) barView {
	si := scrollInfo{mask: 0x0007} // SIF_RANGE, SIF_PAGE, SIF_POS
	si.size = uint32(unsafe.Sizeof(si))
	// ABI: GetScrollInfo(HWND, int bar, SCROLLINFO*) returns BOOL.
	call(procGetScrollInfo, hwnd, sbVert, uintptr(unsafe.Pointer(&si)))
	runtime.KeepAlive(&si)
	return barView{all: int(si.maximum-si.minimum) + 1, page: int(si.page), pos: int(si.position - si.minimum)}
}

// registerBarClass makes sure the class exists now; see registerSettingsClasses.
func registerBarClass() error {
	barProcOnce.Do(func() { barProcPtr = windows.NewCallback(barProc) })
	var h windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &h); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(barClassName)
	if err != nil {
		return err
	}
	cursor, _ := call(procLoadCursorW, 0, idcArrow)
	wc := wndClassEx{wndProc: barProcPtr, instance: uintptr(h), cursor: cursor, className: name}
	wc.size = uint32(unsafe.Sizeof(wc))
	// ABI: RegisterClassExW; see registerClass.
	atom, lastErr := call(procRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
	runtime.KeepAlive(&wc)
	runtime.KeepAlive(name)
	if atom == 0 && lastErr != errClassExists {
		return failed("register the scroll bar class", lastErr)
	}
	return nil
}

func (p *skinPart) makeBar(parent uintptr) bool {
	if err := registerBarClass(); err != nil {
		slog.Warn("winhud: make a scroll bar", "err", err)
		return false
	}
	bar, err := createControl(0, barClassName, "", wsChild|wsGroup|wsClipSiblings, parent, 0)
	if err != nil {
		slog.Warn("winhud: make a scroll bar", "err", err)
		return false
	}
	p.bar = bar
	partsMu.Lock()
	parts[bar] = p
	partsMu.Unlock()
	return true
}

func barProc(hwnd, m, wp, lp uintptr) uintptr {
	if p := partOf(hwnd); p != nil {
		if r, ok := p.barMessage(uint32(m), wp, lp); ok {
			return r
		}
	}
	if m == wmNCDestroy {
		partsMu.Lock()
		delete(parts, hwnd)
		partsMu.Unlock()
	}
	r, _ := call(procDefWindowProcW, hwnd, m, wp, lp)
	return r
}

func (p *skinPart) barMessage(m uint32, wp, lp uintptr) (uintptr, bool) {
	size := clientSize(p.bar)
	least := p.s.scaleOf(p.hwnd).dev(barLeast)
	switch m {
	case wmGetDlgCode:
		return dlgcStatic, true // no arrow key goes to it
	case wmEraseBkgnd:
		return 1, true
	case wmPaint:
		p.paintBar(size, least)
		return 0, true
	case wmLButtonDown:
		at, long := p.view.thumb(size.h, least)
		y := int(int16(uint16(lp >> 16)))
		switch {
		case y < at:
			p.to(p.view.pos - p.view.page)
		case y >= at+long:
			p.to(p.view.pos + p.view.page)
		default:
			p.grab, p.dragging = y-at, true
			call(procSetCapture, p.bar)
			call(procInvalidateRect, p.bar, 0, 0)
		}
		return 0, true
	case wmMouseMove:
		if p.dragging && wp&mkLButton != 0 {
			p.to(p.view.posAt(size.h, least, int(int16(uint16(lp>>16)))-p.grab))
		} else if p.dragging {
			call(procReleaseCapture)
		}
		return 0, true
	case wmLButtonUp, wmCancelMode:
		if p.dragging {
			call(procReleaseCapture)
		}
		return 0, true
	case wmCaptureChanged:
		p.dragging = false
		call(procInvalidateRect, p.bar, 0, 0)
		return 0, true
	}
	return 0, false
}

func (p *skinPart) to(pos int) {
	p.scroll(max(0, min(pos, p.view.all-p.view.page)))
	p.cover()
}

func (p *skinPart) paintBar(size extent, least int) {
	var ps paintStruct
	// ABI: BeginPaint and EndPaint; see winView.paint.
	dc, _ := call(procBeginPaint, p.bar, uintptr(unsafe.Pointer(&ps)))
	if dc != 0 {
		c := p.s.colors
		p.s.paint(dc, rect{0, 0, int32(size.w), int32(size.h)}, func(to *canvas) {
			to.fillRoundRect(to.bounds(), 0, opaque(c.window))
			at, long := p.view.thumb(size.h, least)
			in := size.w / 4
			ink := c.thumb
			if p.dragging {
				ink = c.muted
			}
			to.fillRoundRect(pxRect{in, at, size.w - in, at + long}, float64(size.w), opaque(ink))
		})
	}
	call(procEndPaint, p.bar, uintptr(unsafe.Pointer(&ps)))
	runtime.KeepAlive(&ps)
}
