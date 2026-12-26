package winhud

import (
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"github.com/nathabonfim59/fazai/internal/ui/plugins"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// winRows is the plugins window's column of native controls: rowOps on Windows.

var (
	procGetCapture            = user32.NewProc("GetCapture")
	procGetActiveWindow       = user32.NewProc("GetActiveWindow")
	procGetSysColor           = user32.NewProc("GetSysColor")
	procFillRect              = user32.NewProc("FillRect")
	procDrawFocusRect         = user32.NewProc("DrawFocusRect")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procSetBkColor            = gdi32.NewProc("SetBkColor")
)

const (
	bsOwnerDraw    = 0x000B
	ssOwnerDraw    = 0x000D
	tbsNoTicks     = 0x0010
	tbmGetPos      = 0x0400
	tbmSetPos      = 0x0405
	tbmSetRangeMin = 0x0407
	tbmSetRangeMax = 0x0408
	tbmSetPageSize = 0x0415

	odsSelected = 0x0001
	odsFocus    = 0x0010
	dtCenter    = 0x0001
	dtVCenter   = 0x0004

	colorButtonTxt = 18
	colorHotLight  = 26

	spiGetHighContrast = 0x0042
	hcfOn              = 0x0001
)

// drawItem is DRAWITEMSTRUCT.
type drawItem struct {
	ctlType, ctlID, itemID, action, state uint32
	hwnd, dc                              uintptr
	r                                     rect
	data                                  uintptr
}

type winRows struct {
	w    *pluginsWindow
	body uintptr

	ctls    map[int]uintptr
	ids     map[uintptr]int
	shown   map[int]plugins.Control
	text    map[int]string // what is drawn, without the "&&" of a caption
	names   *accNames
	syncing bool // controls are being set from the page: not the user

	sc              scale
	font, bold      uintptr
	line, item      int
	order           []int
	at              []pxRect
	content, scroll int
	sizes           map[sizeKey]extent
}

type sizeKey struct {
	bold  bool
	text  string
	width int
}

var _ rowOps = (*winRows)(nil)

func newWinRows(w *pluginsWindow, body uintptr) *winRows {
	return &winRows{w: w, body: body, ctls: map[int]uintptr{}, ids: map[uintptr]int{}, shown: map[int]plugins.Control{},
		text: map[int]string{}, names: newAccNames(), sizes: map[sizeKey]extent{}}
}

func boldKind(k plugins.Kind) bool { return k == plugins.KindTitle || k == plugins.KindRow }

func (r *winRows) fontOf(k plugins.Kind) uintptr {
	if boldKind(k) {
		return r.bold
	}
	return r.font
}

func (r *winRows) setDPI(dpi int) error {
	sc, err := newScale(min(max(dpi, minDPI), maxDPI))
	if err != nil {
		return err
	}
	font, err := settingsFont(sc, fontPointsBody, fontWeightNormal)
	if err != nil {
		return err
	}
	bold, err := settingsFont(sc, fontPointsBody, fontWeightTitle)
	if err != nil {
		call(procDeleteObject, font)
		return err
	}
	oldFont, oldBold := r.font, r.bold
	r.sc, r.font, r.bold = sc, font, bold
	for id, c := range r.ctls {
		sendMsg(c, wmSetFont, r.fontOf(r.shown[id].Kind), 1)
	}
	for _, f := range []uintptr{oldFont, oldBold} {
		if f != 0 {
			call(procDeleteObject, f)
		}
	}
	clear(r.sizes)
	r.line = drawnSize(r.body, font, "Ag", 0, dtSingleLine).h
	r.item = r.line + sc.dev(4)
	for id, c := range r.ctls {
		if r.shown[id].Kind == plugins.KindList {
			sendMsg(c, lbSetItemHeight, 0, uintptr(r.item))
		}
	}
	r.at = nil
	return nil
}

func (r *winRows) freeFonts() {
	for _, f := range []uintptr{r.font, r.bold} {
		if f != 0 {
			call(procDeleteObject, f)
		}
	}
	r.font, r.bold = 0, 0
}

// plugMarks swaps the page's small triangles for those Windows' own fonts have (WGL4); the small
// ones show as empty boxes where nothing stands in for the font.
var plugMarks = strings.NewReplacer("▸", "►", "▾", "▼")

// caption is text for a button, where "&" marks a shortcut.
func caption(s string) string { return strings.ReplaceAll(s, "&", "&&") }

func (r *winRows) add(id int, c plugins.Control) error {
	var ex uintptr
	class, style := "BUTTON", uintptr(wsChild|wsVisible|wsTabStop)
	switch c.Kind {
	case plugins.KindText, plugins.KindTitle:
		class, style = "STATIC", wsChild|wsVisible|ssEditControl|ssNoPrefix
	case plugins.KindRule:
		class, style = "STATIC", wsChild|wsVisible|ssOwnerDraw
	case plugins.KindRow, plugins.KindQuiet:
		style |= bsOwnerDraw
	case plugins.KindCheck:
		style |= bsAutoCheckBox | bsMultiline
	case plugins.KindRadio:
		style = wsChild | wsVisible | bsAutoRadio
	case plugins.KindSlider:
		class, style = "msctls_trackbar32", style|tbsNoTicks
	case plugins.KindField:
		class, ex, style = "EDIT", wsExClientEdge, style|esAutoHScroll
		if c.ReadOnly {
			style |= esReadOnly
		}
	case plugins.KindList:
		class, ex, style = "LISTBOX", wsExClientEdge, style|wsVScroll|lbsNotify|lbsHasStrings|lbsNoIntegralHgt
	}
	was := r.syncing
	r.syncing = true
	defer func() { r.syncing = was }()
	hwnd, err := createControl(ex, class, "", style, r.body, uintptr(id))
	if err != nil {
		return err
	}
	r.ctls[id], r.ids[hwnd] = hwnd, id
	r.w.skin.dress(hwnd)
	sendMsg(hwnd, wmSetFont, r.fontOf(c.Kind), 0)
	switch c.Kind {
	case plugins.KindList:
		sendMsg(hwnd, lbSetItemHeight, 0, uintptr(r.item))
	case plugins.KindSlider:
		sendMsg(hwnd, tbmSetRangeMin, 0, 0)
	}
	return nil
}

func (r *winRows) remove(id int) {
	hwnd := r.ctls[id]
	was := r.syncing
	r.syncing = true
	defer func() { r.syncing = was }()
	delete(r.ctls, id)
	delete(r.ids, hwnd)
	delete(r.shown, id)
	delete(r.text, id)
	if hwnd != 0 {
		r.names.forget(hwnd)
		call(procDestroyWindow, hwnd)
	}
}

func (r *winRows) set(id int, c plugins.Control, text string) {
	hwnd := r.ctls[id]
	if hwnd == 0 {
		return
	}
	was := r.syncing
	r.syncing = true
	defer func() { r.syncing = was }()
	old, known := r.shown[id]
	r.shown[id] = c

	switch c.Kind {
	case plugins.KindSlider:
		if !known || old.Max != c.Max {
			sendMsg(hwnd, tbmSetRangeMax, 1, uintptr(c.Max))
			sendMsg(hwnd, tbmSetPageSize, 0, uintptr(max(1, c.Max/10)))
		}
		if held, _ := call(procGetCapture); held != hwnd && int(int32(sendMsg(hwnd, tbmGetPos, 0, 0))) != c.Pos {
			sendMsg(hwnd, tbmSetPos, 1, uintptr(c.Pos))
		}
		// Its own value is the number of the step.
		r.names.set(hwnd, accValue, text)
	case plugins.KindList:
		if !known || !slices.Equal(old.Rows, c.Rows) {
			sendMsg(hwnd, lbResetContent, 0, 0)
			for _, row := range c.Rows {
				sendString(hwnd, lbAddString, 0, row)
			}
		}
		if int(int32(sendMsg(hwnd, lbGetCurSel, 0, 0))) != c.Selected {
			sendMsg(hwnd, lbSetCurSel, uintptr(c.Selected), 0)
		}
	case plugins.KindCheck, plugins.KindRadio:
		var on uintptr
		if c.On {
			on = 1
		}
		sendMsg(hwnd, bmSetCheck, on, 0)
	case plugins.KindText:
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if c.Kind == plugins.KindRow || c.Kind == plugins.KindButton || c.Kind == plugins.KindQuiet {
		text = plugMarks.Replace(text)
	}
	if had, ok := r.text[id]; c.Kind != plugins.KindSlider && c.Kind != plugins.KindList && (!ok || had != text || c.Kind == plugins.KindField) {
		r.text[id] = text
		raw := text
		if c.Kind != plugins.KindField && c.Kind != plugins.KindText && c.Kind != plugins.KindTitle {
			raw = caption(text)
		}
		if windowTextOf(hwnd) != raw {
			setText(hwnd, raw)
			call(procInvalidateRect, hwnd, 0, 1)
		}
	}
	if c.Kind.Takes() {
		name := c.Name
		if name == "" {
			name = c.Text
		}
		r.names.set(hwnd, accName, name)
		r.names.set(hwnd, accHint, c.Hint)
	}
}

// arrange also sets the order of the windows, which is that of the Tab key, and where each group
// of radios starts and ends for the arrow keys.
func (r *winRows) arrange(ids []int, at []pxRect, content int) {
	reorder := !slices.Equal(ids, r.order)
	r.order, r.at, r.content = slices.Clone(ids), slices.Clone(at), content
	group := ""
	for _, id := range ids {
		c, hwnd := r.shown[id], r.ctls[id]
		style := styleOf(hwnd)
		next := style | wsGroup
		if c.Kind == plugins.KindRadio && c.Group == group {
			next &^= wsGroup
		}
		group = c.Group
		if next != style {
			call(procSetWindowLongW, hwnd, uintptr(gwlStyleArg), uintptr(next))
		}
	}
	if reorder {
		var after uintptr // HWND_TOP
		for _, id := range ids {
			call(procSetWindowPos, r.ctls[id], after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
			after = r.ctls[id]
		}
	}
	client := clientSize(r.w.hwnd)
	move(r.body, pxRect{0, 0, client.w, client.h})
	r.scrollTo(r.scroll)
	r.radioStops()
}

// radioStops makes Tab enter a choice at its chosen option.
func (r *winRows) radioStops() {
	for _, id := range r.order {
		c := r.shown[id]
		if c.Kind != plugins.KindRadio {
			continue
		}
		style := styleOf(r.ctls[id])
		next := style &^ wsTabStop
		if c.On {
			next |= wsTabStop
		}
		if next != style {
			call(procSetWindowLongW, r.ctls[id], uintptr(gwlStyleArg), uintptr(next))
		}
	}
}

func (r *winRows) metrics() plugMetrics {
	return plugMetrics{sc: r.sc, line: r.line, item: r.item, size: func(k plugins.Kind, s string, width int) (int, int) {
		s = plugMarks.Replace(s)
		key := sizeKey{boldKind(k), s, width}
		e, ok := r.sizes[key]
		if !ok {
			flags := uintptr(dtNoPrefix | dtSingleLine)
			if width > 0 {
				flags = dtNoPrefix | dtWordBreak | dtEditControl
			}
			e = drawnSize(r.body, r.fontOf(k), s, width, flags)
			if len(r.sizes) > 4000 {
				clear(r.sizes)
			}
			r.sizes[key] = e
		}
		return e.w + 1, e.h
	}}
}

// width leaves room for the scroll bar also when there is none, so that nothing moves with it.
func (r *winRows) width() int {
	bar, _ := call(procGetSystemMetricsForDpi, smCxVScroll, uintptr(r.sc.dpi))
	return max(1, clientSize(r.w.hwnd).w-int(bar))
}

func (r *winRows) height() int { return clientSize(r.w.hwnd).h }

func (r *winRows) view() (int, int) { return r.scroll, r.height() }

func (r *winRows) scrollTo(offset int) {
	r.scroll = scrollTo(offset, r.content, r.height())
	setScrollBar(r.body, r.content, r.height(), r.scroll)
	ps := make([]placement, 0, len(r.order))
	for i, id := range r.order {
		if i < len(r.at) {
			at := r.at[i]
			at.y0, at.y1 = at.y0-r.scroll, at.y1-r.scroll
			ps = append(ps, placement{r.ctls[id], at})
		}
	}
	placeAll(r.body, ps)
}

func (r *winRows) focused() int {
	if id := r.ids[getFocus()]; id != 0 {
		return id
	}
	return r.ids[r.w.lastFocus]
}

// focus takes the keyboard only within the active window: SetFocus would bring this one forward.
func (r *winRows) focus(id int) {
	hwnd := r.ctls[id]
	r.w.lastFocus = hwnd
	if active, _ := call(procGetActiveWindow); active == r.w.hwnd {
		r.focusOn(hwnd)
	}
}

// focusOn moves the focus for the program: a radio that gets it says that it was clicked.
func (r *winRows) focusOn(hwnd uintptr) {
	was := r.syncing
	r.syncing = true
	defer func() { r.syncing = was }()
	setFocus(hwnd)
	r.w.revealed = hwnd
}

func (r *winRows) isList(hwnd uintptr) bool { return r.shown[r.ids[hwnd]].Kind == plugins.KindList }

func sysColour(i uintptr) uintptr {
	c, _ := call(procGetSysColor, i)
	return c
}

// contrast reports that the user chose a high-contrast theme, whose colours are not to be changed.
func contrast() bool {
	hc := struct {
		size, flags uint32
		scheme      uintptr
	}{}
	hc.size = uint32(unsafe.Sizeof(hc))
	// ABI: SystemParametersInfoW(UINT, UINT, PVOID, UINT) fills a HIGHCONTRASTW.
	r, _ := call(procSystemParametersInfoW, spiGetHighContrast, uintptr(hc.size), uintptr(unsafe.Pointer(&hc)), 0)
	runtime.KeepAlive(&hc)
	return r != 0 && hc.flags&hcfOn != 0
}

// ink is the colour of a text by its tone; see skin.ink.
func (r *winRows) ink(hwnd uintptr) (style.RGB, bool) {
	c := r.shown[r.ids[hwnd]]
	switch {
	case c.Kind != plugins.KindText:
	case c.Tone == plugins.ToneMuted:
		return r.w.skin.colors.muted, true
	case c.Tone == plugins.ToneWarn:
		return r.w.skin.colors.warn, true
	case c.Tone == plugins.ToneBad:
		return r.w.skin.colors.bad, true
	}
	return style.RGB{}, false
}

// draw draws a rule, or a flat button: a plugin's name, or one that reads like a link.
func (r *winRows) draw(d *drawItem) {
	id := r.ids[d.hwnd]
	c, ok := r.shown[id]
	if !ok {
		return
	}
	skin := r.w.skin
	back := skin.colors.window
	if c.Kind == plugins.KindRule {
		skin.fill(d.dc, d.r, back)
		skin.fill(d.dc, rect{d.r.left, d.r.top, d.r.right, d.r.top + 1}, skin.colors.line)
		return
	}
	if d.state&odsSelected != 0 {
		back = skin.colors.down
	}
	skin.fill(d.dc, d.r, back)
	old, _ := call(procSelectObject, d.dc, r.fontOf(c.Kind))
	defer call(procSelectObject, d.dc, old)
	call(procSetBkMode, d.dc, transparentBk)
	ink, flags := skin.colors.link, uintptr(dtCenter)
	if c.Kind == plugins.KindRow {
		ink, flags = skin.colors.text, 0
	}
	call(procSetTextColor, d.dc, colorRef(ink))
	in := d.r
	in.left += int32(r.sc.dev(2))
	drawText(d.dc, r.text[id], &in, flags|dtVCenter|dtSingleLine|dtNoPrefix)
	if c.Kind != plugins.KindRow && skin.colors.underline {
		size := drawnSize(d.hwnd, r.fontOf(c.Kind), r.text[id], int(in.right-in.left), dtSingleLine|dtNoPrefix)
		x, y := (in.left+in.right-int32(size.w))/2, (in.top+in.bottom+int32(size.h))/2
		skin.fill(d.dc, rect{max(x, in.left), y - 1, min(x+int32(size.w), in.right), y}, ink)
	}
	switch {
	case d.state&odsFocus == 0:
	case skin.look == lookDark:
		skin.outline(d.dc, d.r, skin.colors.accent)
	default:
		call(procDrawFocusRect, d.dc, uintptr(unsafe.Pointer(&d.r)))
	}
}
