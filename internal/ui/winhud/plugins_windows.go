package winhud

import (
	"errors"
	"log/slog"
	"runtime"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// The plugins window: a second window on the settings thread, of the class no agent tool lists,
// focuses or reads. Its controls come and go with the plugins; pluginForm says which there are.

const (
	wmHScroll        = 0x0114
	wmDrawItem       = 0x002B
	wmCtlColorStatic = 0x0138 // see skin.message
	bnDoubleClicked  = 5
	enKillFocus      = 0x0200
)

// pluginsHost is what the plugins window asks of the HUD, from the settings thread.
type pluginsHost struct {
	present func(hwnd uintptr)
	dismiss func()
	gate    func() (generation uint64, open bool)
	// guard puts a file chooser under the guards on the HUD's thread, which starts it.
	guard func(*fileChooser)
}

// pluginsWindow is settings-thread state, but for since.
type pluginsWindow struct {
	on   *settingsWindow
	host pluginsHost

	title   copybook.Key
	newPane func(post func(fn func()) bool, changed func()) formPane

	since atomic.Uint64 // input stamped at or before this predates the last guard change

	pane formPane
	form *pluginForm
	rows *winRows
	skin *skin

	hwnd                uintptr
	lastFocus, revealed uintptr
	real                bool // a click or key of the user's is being handled
	chooser             *fileChooser
}

func newPluginsWindow(on *settingsWindow, src core.Plugins, host pluginsHost) *pluginsWindow {
	return &pluginsWindow{on: on, host: host, title: copybook.PluginsWindowTitle,
		newPane: func(post func(fn func()) bool, changed func()) formPane { return plugins.NewPane(src, post, changed) }}
}

// open asks for the window, from any goroutine.
func (w *pluginsWindow) open() { w.on.post("open the plugins", w.present) }

func (w *pluginsWindow) present() {
	if err := w.create(); err != nil {
		slog.Warn("winhud: open the plugins window", "err", err)
		return
	}
	w.pane.Open()
	w.host.present(w.hwnd)
}

// activate brings the shown window forward. A guard holding it hidden leaves it alone.
func (w *pluginsWindow) activate() {
	if w.hwnd != 0 && !w.on.host.guarded() {
		bringForward(w.hwnd)
	}
}

func (w *pluginsWindow) create() (err error) {
	if w.hwnd != 0 {
		return nil
	}
	if err := registerSettingsClasses(); err != nil {
		return err
	}
	hwnd, err := createControl(0, settingsClassName, copybook.Text(w.title), wsOverlappedWindow|wsClipChildren, 0, 0)
	if err != nil {
		return err
	}
	w.hwnd = hwnd
	defer func() {
		if err != nil {
			err = errors.Join(err, w.destroy())
		}
	}()
	body, err := createControl(wsExControlParent, settingsViewClass, "", wsChild|wsVisible|wsClipChildren, hwnd, 1)
	if err != nil {
		return err
	}
	settingsByHandleMu.Lock()
	settingsByHandle[hwnd], settingsByHandle[body] = w, w
	settingsByHandleMu.Unlock()
	w.rows = newWinRows(w, body)
	w.skin = newSkin(hwnd, w.on.ctl.Settings().Theme, nil)
	w.skin.ink = w.rows.ink
	w.skin.scrolls(body, w.rows.scrollTo)
	if err := w.rows.setDPI(windowDPI(hwnd)); err != nil {
		return err
	}
	w.pane = w.newPane(func(fn func()) bool { return w.on.q.post(fn) == nil }, func() { w.form.sync() })
	w.form = newPluginForm(w.pane, w.rows, pluginAccess{
		open: func() bool { return !w.on.host.guarded() },
		busy: func() bool { return w.on.ctl.Status().State.Busy() },
		gate: w.host.gate,
	}, w.choose)
	if err := centreWindow(hwnd, w.rows.sc, plugWidth, plugHeight); err != nil {
		return err
	}
	w.form.sync()
	return nil
}

func (w *pluginsWindow) destroy() error {
	if w.hwnd == 0 {
		return nil
	}
	if w.chooser != nil {
		w.chooser.cancel()
	}
	if w.pane != nil {
		w.pane.Close()
	}
	hwnd, rows := w.hwnd, w.rows
	w.hwnd = 0
	var err error
	if rows != nil {
		rows.syncing = true
		rows.names.close()
	}
	if r, lastErr := call(procDestroyWindow, hwnd); r == 0 {
		err = failed("destroy the plugins window", lastErr)
	}
	settingsByHandleMu.Lock()
	delete(settingsByHandle, hwnd)
	if rows != nil {
		delete(settingsByHandle, rows.body)
	}
	settingsByHandleMu.Unlock()
	if rows != nil {
		rows.freeFonts()
	}
	if w.skin != nil {
		w.skin.free()
		w.skin = nil
	}
	return err
}

// close hides the window for the user. A field they were typing in sends first.
func (w *pluginsWindow) close() {
	if id := w.rows.ids[getFocus()]; id != 0 {
		w.form.send(id, w.byUser())
	}
	w.pane.Hide()
	w.host.dismiss()
}

// byUser reports that the user's own click or key is what is being handled. A message another
// program sent meanwhile, as in a window being dragged, isn't.
func (w *pluginsWindow) byUser() bool {
	// ABI: InSendMessageEx(LPVOID reserved) returns ISMEX_ flags, 0 outside a message sent by
	// another thread.
	sent, _ := call(procInSendMessageEx, 0)
	return w.real && sent == 0
}

// filter sees every message of the settings thread before it is dispatched; true consumes it.
func (w *pluginsWindow) filter(m *msg) bool {
	if w.hwnd == 0 || (m.hwnd != w.hwnd && !isChild(w.hwnd, m.hwnd)) {
		return false
	}
	if isInput(m.message) {
		if w.on.host.guarded() || stampTime(bootMillis(), m.time) <= w.since.Load() {
			return true
		}
		w.real = true
		defer func() { w.real = false }()
		switch {
		// No popup menus: a menu is a window of its own, outside every guard.
		case (m.message >= wmRDown && m.message <= wmRDbl) || (m.message >= wmNCRDown && m.message <= wmNCRDbl):
			return true
		case (m.message == wmKeyDown || m.message == wmSysKeyDown) && (m.wParam == vkApps || m.wParam == vkF10):
			return true
		case m.message == wmKeyDown && m.wParam == vkReturn:
			w.enter(m.hwnd)
			return true
		case m.message == wmKeyDown && m.wParam == vkEscape:
			if !w.form.revert(w.rows.ids[m.hwnd]) {
				w.close()
			}
			return true
		case m.message == wmKeyDown && (m.wParam == vkPrior || m.wParam == vkNext) && w.scrollsWithKeys(m.hwnd):
			by := max(w.rows.line, w.rows.height()-2*w.rows.line)
			if m.wParam == vkPrior {
				by = -by
			}
			w.rows.scrollTo(w.rows.scroll + by)
			return true
		case m.message == wmMouseWheel && !w.rows.isList(m.hwnd):
			w.rows.scrollTo(w.rows.scroll - int(int16(uint16(m.wParam>>16)))*3*w.rows.line/120)
			return true
		}
	}
	// ABI: IsDialogMessageW; see settingsWindow.filter.
	r, _ := call(procIsDialogMessageW, w.hwnd, uintptr(unsafe.Pointer(m)))
	if r == 0 {
		// Dispatched here, so that what it causes is known to be the user's.
		call(procDispatchMessageW, uintptr(unsafe.Pointer(m)))
	}
	runtime.KeepAlive(m)
	if r != 0 && m.message >= wmKeyFirst && m.message <= wmKeyLast {
		w.revealFocus()
	}
	return true
}

// scrollsWithKeys reports a control that has no use for Page Up and Page Down itself.
func (w *pluginsWindow) scrollsWithKeys(focus uintptr) bool {
	switch w.rows.shown[w.rows.ids[focus]].Kind {
	case plugins.KindList, plugins.KindSlider:
		return false
	}
	return true
}

// enter sends a field and presses a focused button. No button is the default one.
func (w *pluginsWindow) enter(focus uintptr) {
	id := w.rows.ids[focus]
	c, ok := w.form.control(id)
	if !ok {
		return
	}
	switch c.Kind {
	case plugins.KindField:
		w.form.send(id, true)
	case plugins.KindRow, plugins.KindButton, plugins.KindQuiet, plugins.KindCheck, plugins.KindRadio:
		sendMsg(focus, bmClick, 0, 0)
	}
}

// revealFocus scrolls to a control the keyboard moved to.
func (w *pluginsWindow) revealFocus() {
	f := getFocus()
	if f == w.revealed {
		return
	}
	w.revealed = f
	if id := w.rows.ids[f]; id != 0 {
		w.form.reveal(id)
	}
}

// command handles WM_COMMAND from a control.
func (w *pluginsWindow) command(code uint32, from uintptr) {
	id := w.rows.ids[from]
	if id == 0 || w.rows.syncing {
		return
	}
	switch c := w.rows.shown[id]; c.Kind {
	case plugins.KindField:
		switch code {
		case enChange:
			if !c.ReadOnly {
				w.form.typed(id, windowTextOf(from))
			}
		case enKillFocus:
			// Only once the focus went to another control: the window that is hidden for fazai's
			// input, or left for another app, keeps what was typed.
			w.on.post("send a field", func() {
				if w.hwnd != 0 && w.rows.ctls[id] == from && getFocus() != from && ownsFocus(w.hwnd) {
					w.form.send(id, true)
				}
			})
		}
	case plugins.KindList:
		if code == lbnSelChange {
			w.form.pick(id, int(int32(sendMsg(from, lbGetCurSel, 0, 0))), w.byUser())
		}
	default:
		// A quick second press of a flat button comes as a double click.
		if code == bnClicked || code == bnDoubleClicked {
			w.form.click(id, sendMsg(from, bmGetCheck, 0, 0) == 1, w.byUser())
		}
	}
}

// message handles the window's and the body's messages; ok false hands one on.
func (w *pluginsWindow) message(hwnd uintptr, m uint32, wp, lp uintptr) (uintptr, bool) {
	if m == wmNCDestroy {
		settingsByHandleMu.Lock()
		delete(settingsByHandle, hwnd)
		settingsByHandleMu.Unlock()
		return 0, false
	}
	if w.rows == nil || w.form == nil || w.hwnd == 0 {
		return 0, false
	}
	if r, ok := w.skin.message(hwnd, m, wp, lp); ok {
		return r, true
	}
	if hwnd == w.rows.body {
		switch m {
		case wmCommand:
			if lp != 0 {
				w.command(uint32(uint16(wp>>16)), lp)
			}
			return 0, true
		case wmHScroll:
			if id := w.rows.ids[lp]; id != 0 && !w.rows.syncing {
				w.form.slide(id, int(int32(sendMsg(lp, tbmGetPos, 0, 0))), w.byUser())
			}
			return 0, true
		case wmVScroll:
			w.rows.scrollTo(scrollBarTo(hwnd, uint16(wp), w.rows.scroll, w.rows.line, w.rows.height(), w.rows.content))
			return 0, true
		case wmDrawItem:
			w.rows.draw((*drawItem)(pointerOf(lp)))
			return 1, true
		}
		return 0, false
	}
	switch m {
	case wmSettingsGuard:
		w.since.Store(bootMillis())
		if guardShow(hwnd, wp == 1, &w.lastFocus) {
			return 1, true
		}
		return 0, true
	case wmClose:
		w.close()
		return 0, true
	case wmSysCommand:
		if c := wp & 0xFFF0; c == scKeyMenu || c == scMouseMenu {
			return 0, true // no system menu: see filter
		}
	case wmCommand, wmContextMenu:
		return 0, true
	case wmSize:
		w.form.sync()
		return 0, true
	case wmGetMinMaxInfo:
		smallest(hwnd, w.rows.sc, plugMinWidth, plugMinHeight, lp)
		return 0, true
	case wmDPIChanged:
		to := pxRectOf(*(*rect)(pointerOf(lp)))
		if err := w.rows.setDPI(int(uint16(wp))); err != nil {
			slog.Warn("winhud: plugins window DPI", "err", err)
		}
		move(hwnd, to)
		w.form.sync()
		return 0, true
	case wmActivate:
		if uint16(wp) == 0 {
			if ownsFocus(hwnd) {
				w.lastFocus = getFocus()
			}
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

// focusAgain puts the focus back where it was, or on the first control.
func (w *pluginsWindow) focusAgain() {
	if !windows.IsWindowVisible(windows.HWND(w.hwnd)) {
		return
	}
	if id := w.rows.ids[w.lastFocus]; id != 0 {
		w.form.focus(w.form.keys[id])
	} else if first, _ := call(procGetNextDlgTabItem, w.hwnd, 0, 0); first != 0 {
		w.rows.focusOn(first)
	}
}

// choose opens a file chooser on a thread of its own, when the agent can't act.
func (w *pluginsWindow) choose(key string, what plugins.Pick) {
	if w.chooser != nil {
		return
	}
	still, ok := w.form.access.chooser()
	if !ok {
		w.pane.Refuse(key, copybook.Text(copybook.PluginsWait))
		return
	}
	c := &fileChooser{owner: w.hwnd, what: what, ended: make(chan struct{})}
	c.answer = func(paths []string, err error) {
		w.on.post("take the chosen paths", func() {
			w.chooser = nil
			if w.hwnd != 0 {
				w.form.picked(key, paths, err, still())
			}
		})
	}
	w.chooser = c
	w.host.guard(c)
}
