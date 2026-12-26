package winhud

import (
	"log/slog"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// skin gives one native window its look: the light or dark one, or the system's own colours in
// high contrast. Windows has no documented dark mode for its controls, so in the dark look fazai
// answers the colour messages and draws what has no colour to set: buttons, checks, radios and
// sliders through NM_CUSTOMDRAW, and the edge and scroll bar of edits and lists (looks_parts).
//
// How a window uses it, all on the window's own thread:
//
//	s := newSkin(hwnd, ctl.Settings().Theme, changed) // once the window exists
//	s.dress(control)                                  // each edit and list, once made
//	s.cue(edit, "text")                               // instead of EM_SETCUEBANNER
//	s.scrolls(body, func(pos int) { … })              // a window that scrolls itself
//	if r, ok := s.message(hwnd, m, wp, lp); ok {…}    // first, for the window and for its body
//	s.choose(theme)                                   // on core.EvSettings
//	s.free()                                          // once the window is destroyed
//
// What a window draws itself uses s.colors, by role, and is drawn again when changed runs.
type skin struct {
	hwnd    uintptr
	theme   core.Theme
	look    look
	colors  roles
	changed func()
	// ink is a control's text colour when it isn't the plain one; nil for none.
	ink func(ctl uintptr) (style.RGB, bool)

	brushes map[style.RGB]uintptr
	parts   map[uintptr]*skinPart
}

var procGetClassNameW = user32.NewProc("GetClassNameW")

const (
	wmNotify         = 0x004E
	wmNCActivate     = 0x0086
	wmGetFont        = 0x0031
	wmQueryUIState   = 0x0129
	wmCtlColorEdit   = 0x0133
	wmCtlColorList   = 0x0134
	wmCtlColorButton = 0x0135
	wmSysColorChange = 0x0015
	wmThemeChanged   = 0x031A

	nmCustomDraw      = ^uint32(11) // NM_CUSTOMDRAW, -12
	cddsPrePaint      = 0x00001
	cddsPreErase      = 0x00003
	cddsItemPrePaint  = 0x10001
	cdrfDefault       = 0
	cdrfSkipDefault   = 0x04
	cdrfNotifyItem    = 0x20
	cdisSelected      = 0x01
	cdisHot           = 0x40
	tbcdThumb         = 2
	tbcdChannel       = 3
	uisHideFocus      = 1
	uisHideAccel      = 2
	dtHidePrefix      = 0x00100000
	bsTypeMask        = 0x0F
	gwChild           = 5
	rdwFrame          = 0x0400
	colorWindow       = 5
	colorWindowFrame  = 6
	colorWindowText   = 8
	colorHighlight    = 13
	colorHighlightTxt = 14
	colorGrayText     = 17
)

// notice is NMHDR. It is a struct of its own for the padding at its end, before what follows it.
type notice struct {
	from, id uintptr
	code     uint32
}

// customDraw is NMCUSTOMDRAW.
type customDraw struct {
	notice
	stage uint32
	dc    uintptr
	r     rect
	item  uintptr
	state uint32
	data  uintptr
}

// systemLookNow is what the user chose in Windows. A test puts its own in place.
var systemLookNow = readSystemLook

// readSystemLook takes a Windows that says nothing as light.
func readSystemLook() systemLook {
	l := systemLook{light: true, contrast: contrast()}
	if l.contrast {
		l.light = bright(sysRGB(colorWindow))
		return l
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return l
	}
	defer k.Close()
	if v, _, err := k.GetIntegerValue("AppsUseLightTheme"); err == nil {
		l.light = v != 0
	}
	return l
}

func bright(c style.RGB) bool { return 299*int(c.R)+587*int(c.G)+114*int(c.B) >= 128_000 }

// colorRef is a colour as GDI takes it, 0x00BBGGRR.
func colorRef(c style.RGB) uintptr {
	return uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16
}

func sysRGB(i uintptr) style.RGB {
	c := sysColour(i)
	return style.RGB{R: uint8(c), G: uint8(c >> 8), B: uint8(c >> 16)}
}

// systemRoles are the roles in the user's high contrast colours, which come in pairs.
func systemRoles() roles {
	face, text := sysRGB(colorButtonFace), sysRGB(colorButtonTxt)
	return roles{
		window: face, field: sysRGB(colorWindow), face: face, hover: face, down: face,
		text: text, fieldText: sysRGB(colorWindowText), muted: text, disabled: sysRGB(colorGrayText),
		link: sysRGB(colorHotLight), warn: text, bad: text,
		line: text, edge: sysRGB(colorWindowFrame),
		accent: sysRGB(colorHighlight), onAccent: sysRGB(colorHighlightTxt), thumb: text,
	}.readableLinks()
}

func rolesOf(l look) roles {
	switch l {
	case lookDark:
		return darkRoles
	case lookContrast:
		return systemRoles()
	}
	return lightRoles
}

// newSkin dresses the window hwnd in a saved theme. changed may be nil; it runs after the look or
// its colours changed.
func newSkin(hwnd uintptr, t core.Theme, changed func()) *skin {
	s := &skin{hwnd: hwnd, theme: t, changed: changed, brushes: map[style.RGB]uintptr{}, parts: map[uintptr]*skinPart{}}
	s.look = lookFor(t, systemLookNow())
	s.colors = rolesOf(s.look)
	frameLook(hwnd, s.look == lookDark)
	return s
}

// choose applies a saved theme.
func (s *skin) choose(t core.Theme) {
	s.theme = t
	s.follow()
}

// follow applies the theme to the system's look as it is now.
func (s *skin) follow() {
	l := lookFor(s.theme, systemLookNow())
	c := rolesOf(l)
	if l == s.look && c == s.colors {
		return
	}
	s.look, s.colors = l, c
	frameLook(s.hwnd, l == lookDark)
	s.freeBrushes()
	eachChild(s.hwnd, func(c uintptr) {
		if classOf(c) == "msctls_trackbar32" {
			sendMsg(c, wmSysColorChange, 0, 0) // it keeps a picture of its background
		}
	})
	for _, p := range s.parts {
		p.place()
	}
	if s.changed != nil {
		s.changed()
	}
	// ABI: RedrawWindow; see placeAll. The frame is where edges and scroll bars are.
	call(procRedrawWindow, s.hwnd, 0, 0, rdwInvalidate|rdwErase|rdwFrame|rdwAllChildren)
}

// free gives everything back. The window is destroyed, or about to be.
func (s *skin) free() {
	for _, p := range s.parts {
		p.drop()
	}
	s.freeBrushes()
}

func (s *skin) freeBrushes() {
	for c, b := range s.brushes {
		call(procDeleteObject, b)
		delete(s.brushes, c)
	}
}

// brush is a brush of c, the skin's own.
func (s *skin) brush(c style.RGB) uintptr {
	b := s.brushes[c]
	if b == 0 {
		// ABI: CreateSolidBrush(COLORREF) returns an HBRUSH, NULL on failure.
		if b, _ = call(procCreateSolidBrush, colorRef(c)); b != 0 {
			s.brushes[c] = b
		}
	}
	return b
}

func (s *skin) fill(dc uintptr, r rect, c style.RGB) {
	if r.right > r.left && r.bottom > r.top {
		call(procFillRect, dc, uintptr(unsafe.Pointer(&r)), s.brush(c))
		runtime.KeepAlive(&r)
	}
}

// message answers the messages that are about colours, for the window and for one inside it that
// holds controls; ok false hands one on.
func (s *skin) message(hwnd uintptr, m uint32, wp, lp uintptr) (r uintptr, ok bool) {
	switch m {
	case wmSettingChange, wmThemeChanged, wmSysColorChange:
		if hwnd == s.hwnd {
			s.follow()
		}
		return 0, false
	case wmNotify:
		if s.look == lookDark {
			return s.customDraw((*customDraw)(pointerOf(lp)))
		}
		return 0, false
	}
	if s.look == lookContrast {
		return 0, false
	}
	back, ink := s.colors.window, s.colors.text
	switch m {
	case wmEraseBkgnd:
		size := clientSize(hwnd)
		s.fill(wp, rect{0, 0, int32(size.w), int32(size.h)}, back)
		return 1, true
	case wmCtlColorEdit, wmCtlColorList:
		back, ink = s.colors.field, s.colors.fieldText
	case wmCtlColorStatic, wmCtlColorButton:
		if s.ink != nil {
			if c, own := s.ink(lp); own {
				ink = c
			}
		}
	default:
		return 0, false
	}
	brush := s.brush(back)
	if brush == 0 {
		return 0, false
	}
	call(procSetTextColor, wp, colorRef(ink))
	call(procSetBkColor, wp, colorRef(back))
	return brush, true
}

// frameLook has Windows draw a title bar dark or light. One older than 10 2004 keeps it light.
func frameLook(hwnd uintptr, dark bool) {
	on := int32(0)
	if dark {
		on = 1
	}
	// ABI: DwmSetWindowAttribute(HWND, DWORD, const void*, DWORD size) returns an HRESULT.
	if hr, _ := call(procDwmSetWindowAttribute, hwnd, dwmDarkFrame, uintptr(unsafe.Pointer(&on)), 4); int32(hr) < 0 {
		slog.Debug("winhud: colour a title bar", "result", uint32(hr))
	}
	runtime.KeepAlive(&on)
	if !windows.IsWindowVisible(windows.HWND(hwnd)) {
		return
	}
	// Windows 10 paints it only when the window next becomes active or not: say that it did.
	active := uintptr(0)
	if uintptr(windows.GetForegroundWindow()) == hwnd {
		active = 1
	}
	sendMsg(hwnd, wmNCActivate, 1-active, 0)
	sendMsg(hwnd, wmNCActivate, active, 0)
}

// customDraw draws a button or a slider in the dark look.
func (s *skin) customDraw(d *customDraw) (uintptr, bool) {
	if d.code != nmCustomDraw {
		return 0, false
	}
	switch classOf(d.from) {
	case "Button":
		if d.stage == cddsPreErase || d.stage == cddsPrePaint {
			s.drawButton(d)
			return cdrfSkipDefault, true
		}
	case "msctls_trackbar32":
		switch {
		case d.stage == cddsPrePaint:
			return cdrfNotifyItem, true
		case d.stage == cddsItemPrePaint && (d.item == tbcdThumb || d.item == tbcdChannel):
			s.drawSlider(d)
			return cdrfSkipDefault, true
		}
	}
	return cdrfDefault, true
}

func (s *skin) scaleOf(hwnd uintptr) scale {
	sc, err := newScale(min(max(windowDPI(hwnd), minDPI), maxDPI))
	if err != nil {
		return scale{dpi: baseDPI}
	}
	return sc
}

func (s *skin) drawButton(d *customDraw) {
	style, sc := styleOf(d.from), s.scaleOf(d.from)
	ui := sendMsg(d.from, wmQueryUIState, 0, 0)
	enabled, _ := call(procIsWindowEnabled, d.from)
	st := buttonState{
		hot: d.state&cdisHot != 0, down: d.state&cdisSelected != 0, disabled: enabled == 0,
		focus: getFocus() == d.from && ui&uisHideFocus == 0, main: style&bsTypeMask == bsDefPushButton,
	}
	flags := uintptr(0)
	if ui&uisHideAccel != 0 {
		flags = dtHidePrefix
	}
	ink := s.colors.text
	if st.disabled {
		ink = s.colors.disabled
	}
	font := sendMsg(d.from, wmGetFont, 0, 0)
	if font != 0 {
		old, _ := call(procSelectObject, d.dc, font)
		defer call(procSelectObject, d.dc, old)
	}
	call(procSetBkMode, d.dc, transparentBk)
	call(procSetTextColor, d.dc, colorRef(ink))
	text := windowTextOf(d.from)
	kind := style & bsTypeMask
	if kind != bsAutoCheckBox && kind != bsAutoRadio {
		s.paint(d.dc, d.r, func(c *canvas) { s.colors.paintButton(c, sc, st) })
		in := d.r
		drawText(d.dc, text, &in, flags|dtCenter|dtVCenter|dtSingleLine)
		return
	}
	s.fill(d.dc, d.r, s.colors.window)
	side := int32(sc.dev(checkSide))
	box := rect{left: d.r.left, top: d.r.top + (d.r.bottom-d.r.top-side)/2}
	box.right, box.bottom = box.left+side, box.top+side
	on := sendMsg(d.from, bmGetCheck, 0, 0) == 1
	s.paint(d.dc, box, func(c *canvas) { s.colors.paintMark(c, sc, kind == bsAutoRadio, on, st) })
	in := d.r
	in.left = box.right + int32(sc.dev(checkGap))
	flags |= dtSingleLine
	if style&bsMultiline != 0 {
		flags = flags&^dtSingleLine | dtWordBreak
	}
	used := drawnSize(d.from, font, text, int(in.right-in.left), flags)
	in.top += (d.r.bottom - d.r.top - int32(used.h)) / 2
	drawText(d.dc, text, &in, flags)
	if st.focus && text != "" {
		ring := rect{in.left - 2, in.top - 1, min(in.left+int32(used.w)+2, d.r.right), min(in.top+int32(used.h)+1, d.r.bottom)}
		s.outline(d.dc, ring, s.colors.accent)
	}
}

// The box of a check or radio and the room before its text, in logical pixels: inside setMarkW.
const (
	checkSide = 14
	checkGap  = 6
)

func (s *skin) drawSlider(d *customDraw) {
	sc := s.scaleOf(d.from)
	if d.item == tbcdChannel {
		mid, half := (d.r.top+d.r.bottom)/2, int32(max(1, sc.dev(3)/2))
		s.fill(d.dc, rect{d.r.left, mid - half, d.r.right, mid + half}, s.colors.edge)
		return
	}
	s.paint(d.dc, d.r, func(c *canvas) {
		c.fillRoundRect(c.bounds(), 0, opaque(s.colors.window))
		c.fillRoundRect(c.bounds(), float64(sc.dev(3)), opaque(s.colors.accent))
	})
}

// outline draws a line one pixel wide just inside r.
func (s *skin) outline(dc uintptr, r rect, c style.RGB) {
	s.fill(dc, rect{r.left, r.top, r.right, r.top + 1}, c)
	s.fill(dc, rect{r.left, r.bottom - 1, r.right, r.bottom}, c)
	s.fill(dc, rect{r.left, r.top + 1, r.left + 1, r.bottom - 1}, c)
	s.fill(dc, rect{r.right - 1, r.top + 1, r.right, r.bottom - 1}, c)
}

// paint has draw paint a picture of r's size, all of it, and copies it to r.
func (s *skin) paint(dc uintptr, r rect, draw func(*canvas)) {
	var c canvas
	w, h := int(r.right-r.left), int(r.bottom-r.top)
	if err := c.resize(w, h); err != nil {
		return // nothing to see
	}
	draw(&c)
	bi := bitmapInfo{size: bitmapInfoSize - 4, width: int32(w), height: -int32(h), planes: 1, bits: 32, compression: biRGB}
	// ABI: StretchDIBits; see winView.paint. Go memory, kept alive for the call.
	call(procStretchDIBits, dc, uintptr(int(r.left)), uintptr(int(r.top)), uintptr(w), uintptr(h), 0, 0, uintptr(w), uintptr(h),
		uintptr(unsafe.Pointer(&c.pix[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors, srcCopy)
	runtime.KeepAlive(&c)
	runtime.KeepAlive(&bi)
}

// classOf is a window's class, as Windows spells its own.
func classOf(hwnd uintptr) string {
	var buf [64]uint16
	// ABI: GetClassNameW(HWND, LPWSTR, int) returns the length, 0 on failure.
	n, _ := call(procGetClassNameW, hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	runtime.KeepAlive(&buf)
	name := windows.UTF16ToString(buf[:min(int(n), len(buf))])
	for _, known := range []string{"Button", "Edit", "ListBox"} {
		if strings.EqualFold(name, known) {
			return known
		}
	}
	return name
}

// eachChild visits every window inside hwnd.
func eachChild(hwnd uintptr, visit func(uintptr)) {
	for c, _ := call(procGetWindow, hwnd, gwChild); c != 0; c, _ = call(procGetWindow, c, gwHwndNext) {
		visit(c)
		eachChild(c, visit)
	}
}
