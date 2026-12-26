package winhud

import (
	"errors"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The conversations window: another window on the settings thread, of the class no agent tool lists,
// focuses or reads. convForm says what its controls show; this is its convOps, under the rules of
// pluginsWindow.

const (
	lbsOwnerDraw    = 0x0010
	lbDeleteString  = 0x0182
	lbInsertString  = 0x0181
	lbGetTopIndex   = 0x018E
	lbItemFromPoint = 0x01A9
	wmChangeUIState = 0x0127
	uisClear        = 2
	uisfHideFocus   = 1
	vkDelete        = 0x2E
	dtRight         = 0x0002
	dtEndEllipsis   = 0x8000
	idcHand         = 32649
)

var procSetCursor = user32.NewProc("SetCursor")

// convsHost is what the window asks of the HUD, from the settings thread.
type convsHost struct {
	present func(hwnd uintptr)
	dismiss func()
}

// convsWindow is settings-thread state, but for since and made.
type convsWindow struct {
	on   *settingsWindow
	host convsHost

	since atomic.Uint64 // input stamped at or before this predates the last guard change
	made  atomic.Bool   // there is a page to hand events to

	pane *conversations.Pane
	form *convForm

	hwnd uintptr
	skin *skin
	ctls [conversations.PartCount]uintptr
	ids  map[uintptr]convPart
	text [conversations.PartCount]string // what each was last given
	*winStory
	names   *accNames
	entries []conversations.Entry

	sc         scale
	font, bold uintptr
	line, item int
	sizes      map[sizeKey]extent
	lastFocus  uintptr
	real       bool // a click or key of the user's is being handled
	moved      bool // the caret did, and a turn of the thread for it is asked for
	syncing    bool // controls are being set from the page: not the user
}

var _ convOps = (*convsWindow)(nil)

func newConvsWindow(on *settingsWindow, host convsHost) *convsWindow {
	return &convsWindow{on: on, host: host}
}

// open asks for the window, from any goroutine.
func (w *convsWindow) open() { w.on.post("open the conversations", w.present) }

func (w *convsWindow) present() {
	if err := w.create(); err != nil {
		slog.Warn("winhud: open the conversations window", "err", err)
		return
	}
	w.pane.Open()
	w.host.present(w.hwnd)
}

// activate brings the shown window forward. A guard holding it hidden leaves it alone.
func (w *convsWindow) activate() {
	if w.hwnd != 0 && !w.on.host.guarded() {
		bringForward(w.hwnd)
	}
}

// event hands the page an event that may change the history, from any goroutine.
func (w *convsWindow) event(ev core.Event) {
	if !w.made.Load() || !conversations.Follows(ev) {
		return
	}
	w.on.post(string(ev.Kind), func() {
		if w.hwnd != 0 {
			w.pane.Apply(ev)
		}
	})
}

func (w *convsWindow) create() (err error) {
	if w.hwnd != 0 {
		return nil
	}
	if err := registerSettingsClasses(); err != nil {
		return err
	}
	hwnd, err := createControl(0, settingsClassName, copybook.Text(copybook.ConversationsWindowTitle), wsOverlappedWindow|wsClipChildren, 0, 0)
	if err != nil {
		return err
	}
	w.hwnd, w.ids, w.sizes, w.names = hwnd, map[uintptr]convPart{}, map[sizeKey]extent{}, newAccNames()
	w.ctls, w.text, w.entries = [conversations.PartCount]uintptr{}, [conversations.PartCount]string{}, nil
	defer func() {
		if err != nil {
			err = errors.Join(err, w.destroy())
		}
	}()
	settingsByHandleMu.Lock()
	settingsByHandle[hwnd] = w
	settingsByHandleMu.Unlock()
	w.skin = newSkin(hwnd, w.on.ctl.Settings().Theme, w.recolour)
	w.skin.ink = w.ink
	// In order: the Tab key follows the order the controls were made in.
	for i, s := range convSpecs {
		c, id := convPart(i), uintptr(i+1)
		var h uintptr
		switch s.kind {
		case convText, convTitle:
			h, err = createControl(0, "STATIC", "", wsChild|ssEditControl|ssNoPrefix, hwnd, id)
		case convMessage:
			h, err = createControl(0, "EDIT", "", wsChild|wsTabStop|esMultiline|esReadOnly|esAutoVScroll, hwnd, id)
		case convButton:
			h, err = createControl(0, "BUTTON", "", wsChild|wsTabStop, hwnd, id)
		case convCheck:
			h, err = createControl(0, "BUTTON", "", wsChild|wsTabStop|bsAutoCheckBox|bsMultiline, hwnd, id)
		case convList:
			h, err = createControl(wsExClientEdge, "LISTBOX", "", wsChild|wsTabStop|wsVScroll|lbsNotify|lbsHasStrings|lbsNoIntegralHgt|lbsOwnerDraw, hwnd, id)
		case convStory:
			if w.winStory, err = newWinStory(hwnd, id, w.skin); err == nil {
				h = w.winStory.hwnd
			}
		}
		if err != nil {
			return err
		}
		w.ctls[c], w.ids[h] = h, c
		w.skin.dress(h)
	}
	if err := w.setDPI(windowDPI(hwnd)); err != nil {
		return err
	}
	w.pane = conversations.NewPane(w.on.ctl, func(fn func()) bool { return w.on.q.post(fn) == nil }, func() {
		if w.form != nil {
			w.form.sync()
		}
	})
	w.form = newConvForm(w.pane, w, pluginAccess{
		open: func() bool { return !w.on.host.guarded() },
		busy: func() bool { return w.on.ctl.Status().State.Busy() },
	})
	w.made.Store(true)
	if err := centreWindow(hwnd, w.sc, convWidth, convHeight); err != nil {
		return err
	}
	w.form.sync()
	return nil
}

func (w *convsWindow) destroy() error {
	if w.hwnd == 0 {
		return nil
	}
	w.made.Store(false)
	if w.pane != nil {
		w.pane.Close()
	}
	hwnd := w.hwnd
	w.hwnd, w.form, w.syncing = 0, nil, true
	w.names.close()
	var err error
	if r, lastErr := call(procDestroyWindow, hwnd); r == 0 {
		err = failed("destroy the conversations window", lastErr)
	}
	w.syncing = false
	settingsByHandleMu.Lock()
	delete(settingsByHandle, hwnd)
	settingsByHandleMu.Unlock()
	if w.skin != nil {
		w.skin.free()
		w.skin = nil
	}
	for _, f := range []uintptr{w.font, w.bold} {
		if f != 0 {
			call(procDeleteObject, f)
		}
	}
	w.font, w.bold = 0, 0
	return err
}

// close hides the window for the user.
func (w *convsWindow) close() {
	w.pane.Hide()
	w.host.dismiss()
}

// byUser is pluginsWindow.byUser for this window.
func (w *convsWindow) byUser() bool {
	sent, _ := call(procInSendMessageEx, 0)
	return w.real && sent == 0
}

// filter sees every message of the settings thread before it is dispatched; true consumes it.
func (w *convsWindow) filter(m *msg) bool {
	if w.hwnd == 0 || w.form == nil || (m.hwnd != w.hwnd && !isChild(w.hwnd, m.hwnd)) {
		return false
	}
	part, known := w.ids[m.hwnd]
	if isInput(m.message) {
		if w.on.host.guarded() || stampTime(bootMillis(), m.time) <= w.since.Load() {
			return true
		}
		w.real = true
		defer func() { w.real = false }()
		key := m.message == wmKeyDown && !keyHeld(vkControl)
		switch {
		// No popup menus: a menu is a window of its own, outside every guard.
		case (m.message >= wmRDown && m.message <= wmRDbl) || (m.message >= wmNCRDown && m.message <= wmNCRDbl):
			return true
		case (m.message == wmKeyDown || m.message == wmSysKeyDown) && (m.wParam == vkApps || m.wParam == vkF10):
			return true
		case key && m.wParam == vkEscape:
			if !w.form.escape() {
				w.close()
			}
			return true
		case key && known && m.wParam == vkReturn:
			w.enter(part)
			return true
		case key && known && part == conversations.PartList && m.wParam == vkSpace:
			w.form.open(true)
			return true
		case key && known && part == conversations.PartList && m.wParam == vkDelete:
			w.form.remove(true)
			return true
		// A text control would keep the Tab key, and IsDialogMessage selects all of one it goes to.
		case key && m.wParam == vkTab:
			w.tab(keyHeld(vkShift))
			return true
		case m.message == wmMouseWheel:
			// To what is under the pointer, wherever the keyboard is.
			at := point{int32(int16(uint16(m.lParam))), int32(int16(uint16(m.lParam >> 16)))}
			for _, c := range []convPart{conversations.PartList, conversations.PartTranscript} {
				if r := screenRect(w.ctls[c]); !w.form.page.Parts[c].Hidden && at.x >= r.left && at.x < r.right && at.y >= r.top && at.y < r.bottom {
					m.hwnd = w.ctls[c]
				}
			}
		}
	}
	onText := known && part == conversations.PartTranscript
	if onText && (m.message == wmLButtonDown || m.message == wmLButtonDblClk) {
		w.press(m.lParam)
	}
	// ABI: IsDialogMessageW; see settingsWindow.filter.
	r, _ := call(procIsDialogMessageW, w.hwnd, uintptr(unsafe.Pointer(m)))
	if r == 0 {
		// Dispatched here, so that what it causes is known to be the user's.
		call(procDispatchMessageW, uintptr(unsafe.Pointer(m)))
	}
	if m.message == wmLButtonUp && known && part == conversations.PartList && w.hwnd != 0 {
		// A press on the selected row changes nothing, but opens it where there is one pane.
		row := sendMsg(w.ctls[part], lbItemFromPoint, 0, m.lParam)
		if row>>16&0xFFFF == 0 && int(row&0xFFFF) == w.form.page.Selected {
			w.form.open(true)
		}
	}
	if onText && m.message == wmMouseMove && w.hwnd != 0 && w.pane.IsLink(w.at(m.lParam)) {
		// After the control has put its own there, which knows no link in most looks.
		hand, _ := call(procLoadCursorW, 0, idcHand)
		call(procSetCursor, hand)
	}
	if onText && m.message == wmLButtonUp && w.hwnd != 0 {
		w.release(m.lParam)
	}
	runtime.KeepAlive(m)
	return true
}

// release is the end of a press on the transcript. Only one that began and ended at about the same
// place of a link opens it. What is selected then says nothing: the control takes a click soon after
// another one there for a double click, and selects the word.
func (w *convsWindow) release(lp uintptr) {
	from, at := w.pressed, w.at(lp)
	w.pressed.char = -1
	if from.char < 0 || at < 0 {
		return
	}
	// ABI: GetSystemMetricsForDpi(int, UINT) returns the metric, or 0.
	dx, _ := call(procGetSystemMetricsForDpi, smCxDrag, uintptr(w.sc.dpi))
	dy, _ := call(procGetSystemMetricsForDpi, smCyDrag, uintptr(w.sc.dpi))
	if p := pointIn(lp); max(p.x-from.x, from.x-p.x) > int32(dx) || max(p.y-from.y, from.y-p.y) > int32(dy) {
		return // some of the text was selected
	}
	for c := min(from.char, at); c <= max(from.char, at); c++ {
		if !w.pane.IsLink(c) {
			return
		}
	}
	w.form.link(at, w.byUser())
}

// enter is the Enter key. No button is the default one.
func (w *convsWindow) enter(c convPart) {
	switch convSpecs[c].kind {
	case convButton, convCheck:
		sendMsg(w.ctls[c], bmClick, 0, 0)
	case convList:
		w.form.open(true)
	case convStory:
		w.form.link(w.Caret(), true)
	}
}

func (w *convsWindow) tab(back bool) {
	var b uintptr
	if back {
		b = 1
	}
	if next, _ := call(procGetNextDlgTabItem, w.hwnd, getFocus(), b); next != 0 {
		sendMsg(w.hwnd, wmChangeUIState, uisClear|uisfHideFocus<<16, 0) // show where the keyboard is
		setFocus(next)
	}
}

// command handles WM_COMMAND from a control.
func (w *convsWindow) command(code uint32, from uintptr) {
	c, ok := w.ids[from]
	if !ok || w.syncing {
		return
	}
	switch convSpecs[c].kind {
	case convButton, convCheck:
		if code == bnClicked {
			w.form.click(c, sendMsg(from, bmGetCheck, 0, 0) == 1, w.byUser())
		}
	case convList:
		if code == lbnSelChange {
			w.form.pick(int(int32(sendMsg(from, lbGetCurSel, 0, 0))), w.byUser())
		}
	}
}

// message handles the window's messages; ok false hands one on.
func (w *convsWindow) message(hwnd uintptr, m uint32, wp, lp uintptr) (uintptr, bool) {
	if m == wmNCDestroy {
		settingsByHandleMu.Lock()
		delete(settingsByHandle, hwnd)
		settingsByHandleMu.Unlock()
		return 0, false
	}
	if w.form == nil || w.hwnd == 0 {
		return 0, false
	}
	if r, ok := w.skin.message(hwnd, m, wp, lp); ok {
		return r, true
	}
	switch m {
	case wmSettingsGuard:
		w.since.Store(bootMillis())
		if guardShow(hwnd, wp == 1, &w.lastFocus) {
			return 1, true
		}
		return 0, true
	case wmCommand:
		if lp != 0 {
			w.command(uint32(uint16(wp>>16)), lp)
		}
		return 0, true
	case wmNotify:
		if n := (*notice)(pointerOf(lp)); n.from == w.winStory.hwnd && n.code == enSelChange && !w.busy && !w.moved {
			// Later: the control is still inside its own message.
			w.moved = true
			w.on.post("follow the caret", func() {
				w.moved = false
				if w.form != nil {
					w.pane.CaretMoved(w.Caret())
				}
			})
		}
		return 0, true
	case wmDrawItem:
		w.draw((*drawItem)(pointerOf(lp)))
		return 1, true
	case wmClose:
		w.close()
		return 0, true
	case wmSysCommand:
		if c := wp & 0xFFF0; c == scKeyMenu || c == scMouseMenu {
			return 0, true // no system menu: see filter
		}
	case wmContextMenu:
		return 0, true
	case wmSize:
		w.form.sync()
		return 0, true
	case wmGetMinMaxInfo:
		smallest(hwnd, w.sc, convMinWidth, convMinHeight, lp)
		return 0, true
	case wmDPIChanged:
		to := pxRectOf(*(*rect)(pointerOf(lp)))
		if err := w.setDPI(int(uint16(wp))); err != nil {
			slog.Warn("winhud: conversations window DPI", "err", err)
		}
		move(hwnd, to)
		w.form.sync()
		return 0, true
	case wmActivate:
		if uint16(wp) == 0 {
			rememberFocus(hwnd, &w.lastFocus)
		} else {
			w.focusAgain()
		}
		return 0, true
	case wmSetFocus:
		w.focusAgain()
		return 0, true
	}
	return 0, false
}

// focusAgain puts the focus back where it was, or on the list.
func (w *convsWindow) focusAgain() {
	if !windows.IsWindowVisible(windows.HWND(w.hwnd)) {
		return
	}
	to := w.lastFocus
	if _, ok := w.ids[to]; !ok || !usable(to) {
		if to = w.ctls[conversations.PartList]; !usable(to) {
			to, _ = call(procGetNextDlgTabItem, w.hwnd, 0, 0)
		}
	}
	if to != 0 {
		setFocus(to)
	}
}

func (w *convsWindow) setDPI(dpi int) error {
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
	old := []uintptr{w.font, w.bold}
	w.sc, w.font, w.bold = sc, font, bold
	for i, c := range w.ctls {
		if convSpecs[i].kind != convStory {
			sendMsg(c, wmSetFont, w.fontOf(convPart(i)), 1)
		}
	}
	for _, f := range old {
		if f != 0 {
			call(procDeleteObject, f)
		}
	}
	clear(w.sizes)
	w.line = drawnSize(w.hwnd, font, "Ag", 0, dtSingleLine).h
	w.item = 2*w.line + sc.dev(convRowPad)
	sendMsg(w.ctls[conversations.PartList], lbSetItemHeight, 0, uintptr(w.item))
	w.winStory.setDPI(sc, w.line)
	return nil
}

func (w *convsWindow) fontOf(c convPart) uintptr {
	if convSpecs[c].kind == convTitle {
		return w.bold
	}
	return w.font
}

func (w *convsWindow) metrics() convMetrics {
	return convMetrics{sc: w.sc, line: w.line, size: func(c convPart, s string, width int) (int, int) {
		kind := convSpecs[c].kind
		if kind == convMessage && width > 0 {
			width = max(1, width-w.sc.dev(8)) // the edit's own margins
		}
		key := sizeKey{kind == convTitle, s, width}
		e, ok := w.sizes[key]
		if !ok {
			flags := uintptr(dtNoPrefix | dtSingleLine)
			if width > 0 {
				flags = dtNoPrefix | dtWordBreak | dtEditControl
			}
			e = drawnSize(w.hwnd, w.fontOf(c), s, width, flags)
			if len(w.sizes) > 1000 {
				clear(w.sizes)
			}
			w.sizes[key] = e
		}
		return e.w + 1, e.h
	}}
}

func (w *convsWindow) size() (int, int) { c := clientSize(w.hwnd); return c.w, c.h }

func (w *convsWindow) quietly(fn func()) {
	was := w.syncing
	w.syncing = true
	defer func() { w.syncing = was }()
	fn()
}

func (w *convsWindow) set(c convPart, s conversations.PartState) {
	w.quietly(func() {
		h, kind := w.ctls[c], convSpecs[c].kind
		text := s.Text
		switch kind {
		case convList, convStory:
			w.names.set(h, accName, text)
			w.names.set(h, accHint, s.Hint)
			text = ""
		case convButton, convCheck:
			text = caption(text)
			if s.Name != "" {
				w.names.set(h, accName, s.Name) // before the text, whose change is what gets announced
			}
		default:
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		if w.text[c] != text {
			w.text[c] = text
			setText(h, text)
			call(procInvalidateRect, h, 0, 1)
		}
		if kind == convCheck {
			var on uintptr
			if s.On {
				on = 1
			}
			sendMsg(h, bmSetCheck, on, 0)
		}
		show, enable := uintptr(swShowNA), uintptr(1)
		if s.Hidden {
			show = swHide
		}
		if s.Off {
			enable = 0
		}
		call(procShowWindow, h, show)
		call(procEnableWindow, h, enable)
	})
}

func (w *convsWindow) fill(rows []conversations.Entry, selected int) {
	w.quietly(func() {
		h := w.ctls[conversations.PartList]
		shown := styleOf(h)&wsVisible != 0
		if rows == nil && int(int32(sendMsg(h, lbGetCurSel, 0, 0))) == selected {
			return
		}
		if shown {
			sendMsg(h, wmSetRedraw, 0, 0)
		}
		top := sendMsg(h, lbGetTopIndex, 0, 0)
		if rows != nil && len(rows) == len(w.entries) {
			for i, e := range rows {
				if e != w.entries[i] {
					sendMsg(h, lbDeleteString, uintptr(i), 0)
					sendString(h, lbInsertString, uintptr(i), e.Spoken())
				}
			}
		} else if rows != nil {
			sendMsg(h, lbResetContent, 0, 0)
			for _, e := range rows {
				sendString(h, lbAddString, 0, e.Spoken())
			}
		}
		if rows != nil {
			w.entries = slices.Clone(rows)
		}
		sendMsg(h, lbSetCurSel, uintptr(selected), 0)
		sendMsg(h, lbSetTopIndex, top, 0) // selecting scrolls to the row
		if shown {
			sendMsg(h, wmSetRedraw, 1, 0)
			call(procInvalidateRect, h, 0, 1)
		}
	})
}

func (w *convsWindow) place(at convRects, page conversations.Sheet) {
	var ps []placement
	for i, r := range at {
		if r == (pxRect{}) {
			continue
		}
		h := w.ctls[i]
		if convSpecs[i].kind == convMessage {
			_, th := w.metrics().size(convPart(i), page.Parts[i].Text, r.w())
			var on uintptr
			if th > r.h() {
				on = 1
			}
			call(procShowScrollBar, h, sbVert, on)
		}
		ps = append(ps, placement{h, r})
	}
	w.still(func() (int, int, int) { placeAll(w.hwnd, ps); return 0, 0, 0 })
}

func (w *convsWindow) focused() convPart {
	if c, ok := w.ids[getFocus()]; ok {
		return c
	}
	if c, ok := w.ids[w.lastFocus]; ok {
		return c
	}
	return -1
}

// focus takes the keyboard only within the active window: SetFocus would bring this one forward.
func (w *convsWindow) focus(c convPart) {
	h := w.ctls[c]
	w.lastFocus = h
	w.quietly(func() {
		if c == conversations.PartList {
			sendMsg(h, lbSetCurSel, sendMsg(h, lbGetCurSel, 0, 0), 0)
		}
		if active, _ := call(procGetActiveWindow); active == w.hwnd {
			setFocus(h)
		}
	})
}

// ink is the colour of a text by its tone; see skin.ink.
func (w *convsWindow) ink(hwnd uintptr) (style.RGB, bool) {
	if c, ok := w.ids[hwnd]; ok {
		switch convSpecs[c].tone {
		case convMuted:
			return w.skin.colors.muted, true
		case convBad:
			return w.skin.colors.bad, true
		}
	}
	return style.RGB{}, false
}

// recolour follows a change of the look where the skin can't: the transcript has its colours in it.
func (w *convsWindow) recolour() {
	if w.form == nil {
		return
	}
	w.winStory.behind()
	w.pane.Recolour()
}

// draw draws a row of the list: its title and how long ago, then how it ended.
func (w *convsWindow) draw(d *drawItem) {
	if d.hwnd != w.ctls[conversations.PartList] || int(d.itemID) >= len(w.entries) {
		return
	}
	e := w.entries[d.itemID]
	c := w.skin.colors
	back, ink, muted := c.field, c.fieldText, c.muted
	if w.skin.look == lookContrast {
		muted = ink // its muted goes with another background
	}
	switch selected := d.state&odsSelected != 0; {
	case selected && (getFocus() == d.hwnd || w.skin.look == lookContrast):
		back, ink, muted = c.accent, c.onAccent, c.onAccent
	case selected:
		back, ink = c.down, c.text
	}
	if e.Off {
		ink, muted = c.disabled, c.disabled
	}
	w.skin.fill(d.dc, d.r, back)
	old, _ := call(procSelectObject, d.dc, w.font)
	defer call(procSelectObject, d.dc, old)
	call(procSetBkMode, d.dc, transparentBk)
	pad := int32(w.sc.dev(convGap))
	in := rect{d.r.left + pad, d.r.top + int32(w.sc.dev(convRowPad)/2), d.r.right - pad, 0}
	in.bottom = in.top + int32(w.line)
	const flags = dtSingleLine | dtNoPrefix | dtEndEllipsis
	call(procSetTextColor, d.dc, colorRef(muted))
	when := in
	drawText(d.dc, e.When, &when, flags|dtRight)
	title := in
	title.right -= int32(drawnSize(w.hwnd, w.font, e.When, 0, dtSingleLine|dtNoPrefix).w) + pad
	call(procSetTextColor, d.dc, colorRef(ink))
	drawText(d.dc, e.Title, &title, flags)
	in.top, in.bottom = in.bottom, in.bottom+int32(w.line)
	call(procSetTextColor, d.dc, colorRef(muted))
	drawText(d.dc, e.Meta, &in, flags)
	switch {
	case d.state&odsFocus == 0:
	case w.skin.look == lookDark:
		w.skin.outline(d.dc, d.r, c.text)
	default:
		call(procDrawFocusRect, d.dc, uintptr(unsafe.Pointer(&d.r)))
	}
}
