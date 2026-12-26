package winhud

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The prompt to type a request in: a plate with one edit control of Windows' own, so that dead
// keys, input methods and screen readers work in it as anywhere. It is a window of the settings
// thread, of the class no agent tool lists, focuses or reads, and under the guards like the
// others: nothing fazai types can end up in it. What is typed is never logged.

var (
	procSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW   = user32.NewProc("CallWindowProcW")
	procFrameRect         = user32.NewProc("FrameRect")
	procHideCaret         = user32.NewProc("HideCaret")
	procShowCaret         = user32.NewProc("ShowCaret")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
)

const (
	gwlpWndProc = -4

	wmCtlColorEdit        = 0x0133
	wmImeStartComposition = 0x010D
	wmImeEndComposition   = 0x010E
	emGetSel              = 0x00B0
	emSetSel              = 0x00B1
	emGetRect             = 0x00B2
	emLineScroll          = 0x00B6
	emScrollCaret         = 0x00B7
	emGetLineCount        = 0x00BA
	emReplaceSel          = 0x00C2
	emSetLimitText        = 0x00C5
	emSetMargins          = 0x00D3
	enMaxText             = 0x0501
	keyRepeated           = 1 << 30 // of a WM_KEYDOWN's lParam: the key was down already
	vkBack                = 0x08
	vkA                   = 'A'

	modShift = 0x0004

	colorWindow      = 5
	colorWindowFrame = 6
	colorWindowText  = 8
	colorGrayText    = 17

	// dwmCorners and dwmBorder are DWMWA_WINDOW_CORNER_PREFERENCE and DWMWA_BORDER_COLOR, of
	// Windows 11.
	dwmCorners = 33
	dwmBorder  = 34
	dwmRound   = 2

	promptInset  = 18
	promptPoints = 12
	promptLines  = 6 // it grows to this many, then scrolls
	promptLimit  = 100_000

	promptKeyID = 1
	// promptKeys is promptBinding as the user reads it.
	promptKeys = "Ctrl+Alt+Shift+Space"
)

// promptBinding opens the prompt from anywhere. The macOS chord, without Shift, is taken by other
// apps on Windows, and Ctrl+Alt is AltGr, which is typed with on many keyboards.
var promptBinding = pageBinding{chord: "ctrl+alt+shift+space", mods: modControl | modAlt | modShift | modNoRepeat, vk: vkSpace}

// promptHost is what the prompt asks of the HUD, from the settings thread. Every func returns at
// once.
type promptHost struct {
	present func(hwnd uintptr)
	dismiss func()
	// pressed is the shortcut, stamped at. The HUD calls toggle when the user pressed it.
	pressed func(at uint32)
	// say shows a line in the capsule.
	say func(text string)
}

// promptWindow is settings-thread state, but for since.
type promptWindow struct {
	on    *settingsWindow
	host  promptHost
	rules promptRules

	since atomic.Uint64 // input stamped at or before this predates the last guard change

	hwnd, edit uintptr
	names      *accNames
	up         bool    // the user wants it on screen; a guard may hide it meanwhile
	guarding   bool    // a guard is hiding it: losing the keyboard isn't the user leaving
	prior      uintptr // the window the user was in
	composing  bool    // an input method shows text the edit doesn't have yet
	blank      bool

	work        pxRect
	sc          scale
	font, brush uintptr
	line        int
	look        promptLook
	keysErr     error // why there is no shortcut
}

// promptLook is the prompt's colours, as COLORREFs.
type promptLook struct{ plate, border, text, muted uintptr }

func colourRef(c style.RGB) uintptr { return uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16 }

// promptColours are the capsule's, or the user's own with a high-contrast theme.
func promptColours() promptLook {
	if contrast() {
		return promptLook{sysColour(colorWindow), sysColour(colorWindowFrame), sysColour(colorWindowText), sysColour(colorGrayText)}
	}
	return promptLook{colourRef(style.HUDPlate), colourRef(style.HUDHairline), colourRef(style.HUDLabel), colourRef(style.HUDMuted)}
}

func newPromptWindow(on *settingsWindow, host promptHost) *promptWindow {
	return &promptWindow{on: on, host: host, blank: true}
}

// open asks for the prompt, from any goroutine.
func (p *promptWindow) open() { p.on.post("open the prompt", p.show) }

// follow closes the prompt when a turn starts, from any goroutine.
func (p *promptWindow) follow(ev core.Event) {
	if promptEnds(ev) {
		p.on.post("close the prompt", func() { p.close(true) })
	}
}

// start makes the window, hidden, and takes the shortcut, which needs it. Without either fazai
// works the same.
func (p *promptWindow) start() {
	p.rules = promptRules{p.on.ctl}
	if err := p.create(); err != nil {
		p.keysErr = err
		slog.Warn("winhud: no prompt to type a request in", "err", err)
		return
	}
	p.takeShortcut()
	if p.keysErr != nil {
		slog.Warn("winhud: no shortcut to type a request", "keys", promptBinding.chord, "err", p.keysErr)
		text, _ := p.shortcut()
		p.host.say(text)
	}
}

// takeShortcut registers the shortcut unless fazai has it. Windows gives a chord to the first app
// that asks, so a later try may work.
func (p *promptWindow) takeShortcut() {
	if p.hwnd == 0 {
		return
	}
	// ABI: UnregisterHotKey(HWND, int id) and RegisterHotKey(HWND, int id, UINT fsModifiers, UINT
	// vk) return BOOL. Destroying the window releases it too.
	call(procUnregisterHotKey, p.hwnd, promptKeyID)
	p.keysErr = nil
	if r, lastErr := call(procRegisterHotKey, p.hwnd, promptKeyID, uintptr(promptBinding.mods), uintptr(promptBinding.vk)); r == 0 {
		p.keysErr = failed("register "+promptBinding.chord, lastErr)
	}
}

// shortcut says what the shortcut does, or why it does nothing.
func (p *promptWindow) shortcut() (text string, failed bool) {
	switch {
	case p.keysErr == nil:
		return copybook.PromptShortcut(promptKeys), false
	case errors.Is(p.keysErr, windows.ERROR_HOTKEY_ALREADY_REGISTERED):
		return copybook.PromptShortcutTaken(promptKeys), true
	}
	return copybook.PromptShortcutFailed(promptKeys), true
}

// promptEdits are the live edits by handle, with the procedure Windows gave them.
type promptEdit struct {
	p   *promptWindow
	was uintptr
}

var (
	promptEditsMu sync.Mutex
	promptEdits   = map[uintptr]promptEdit{}
	// One callback for the process, as for settingsProc.
	promptEditProc = sync.OnceValue(func() uintptr { return windows.NewCallback(promptEditWndProc) })
)

func (p *promptWindow) create() (err error) {
	if err := registerSettingsClasses(); err != nil {
		return err
	}
	hwnd, err := createControl(wsExTopmost|wsExToolWindow, settingsClassName, copybook.Text(copybook.HUDA11yEntry), wsPopup|wsClipChildren, 0, 0)
	if err != nil {
		return err
	}
	p.hwnd = hwnd
	settingsByHandleMu.Lock()
	settingsByHandle[hwnd] = p
	settingsByHandleMu.Unlock()
	defer func() {
		if err != nil {
			err = errors.Join(err, p.destroy())
		}
	}()
	if p.edit, err = createControl(0, "EDIT", "", wsChild|wsVisible|esMultiline|esAutoVScroll, hwnd, 1); err != nil {
		return err
	}
	sendMsg(p.edit, emSetLimitText, promptLimit, 0)
	sendMsg(p.edit, emSetMargins, 3, 0)
	promptEditsMu.Lock()
	defer promptEditsMu.Unlock()
	// ABI: SetWindowLongPtrW(HWND, int, LONG_PTR) returns the value before, 0 on failure.
	index := int32(gwlpWndProc)
	was, lastErr := call(procSetWindowLongPtrW, p.edit, uintptr(index), promptEditProc())
	if was == 0 {
		return failed("follow the prompt's field", lastErr)
	}
	promptEdits[p.edit] = promptEdit{p, was}
	p.names = newAccNames()
	p.names.set(p.edit, accName, copybook.Text(copybook.HUDA11yEntry))
	return nil
}

func (p *promptWindow) destroy() error {
	hwnd := p.hwnd
	if hwnd == 0 {
		return nil
	}
	p.hwnd, p.up = 0, false
	if p.names != nil {
		p.names.close()
	}
	var err error
	if r, lastErr := call(procDestroyWindow, hwnd); r == 0 {
		err = failed("destroy the prompt", lastErr)
	}
	settingsByHandleMu.Lock()
	delete(settingsByHandle, hwnd)
	settingsByHandleMu.Unlock()
	for _, o := range []uintptr{p.font, p.brush} {
		if o != 0 {
			call(procDeleteObject, o)
		}
	}
	p.edit, p.font, p.brush = 0, 0, 0
	return err
}

// toggle is the shortcut: it opens the prompt or closes one that has the keyboard.
func (p *promptWindow) toggle() {
	if p.up && p.front() {
		p.close(true)
		return
	}
	p.show()
}

// front reports the prompt with the keyboard.
func (p *promptWindow) front() bool {
	return p.hwnd != 0 && uintptr(windows.GetForegroundWindow()) == p.hwnd
}

func (p *promptWindow) show() {
	if p.hwnd == 0 {
		return
	}
	if !p.rules.mayOpen() {
		p.host.say(copybook.Text(copybook.PromptBusy))
		return
	}
	if err := p.place(); err != nil {
		slog.Warn("winhud: open the prompt", "err", err)
		return
	}
	p.up = true
	p.host.present(p.hwnd)
}

// place puts the prompt on the monitor the capsule hangs on.
func (p *promptWindow) place() error {
	ss, err := (&winPlatform{}).screens()
	if err != nil {
		return err
	}
	s, err := hudScreen(ss)
	if err != nil {
		return err
	}
	p.work = s.work
	if p.font == 0 || p.sc != s.d.Sc {
		font, err := settingsFont(s.d.Sc, promptPoints, fontWeightNormal)
		if err != nil {
			return err
		}
		sendMsg(p.edit, wmSetFont, font, 0)
		if p.font != 0 {
			call(procDeleteObject, p.font)
		}
		p.font, p.sc = font, s.d.Sc
		p.line = max(1, drawnSize(p.edit, font, "Ag", 0, dtSingleLine).h)
	}
	if err := p.dress(); err != nil {
		return err
	}
	return p.fit()
}

// dress gives the window its colours, which follow the user's contrast setting at each opening.
func (p *promptWindow) dress() error {
	look := promptColours()
	if p.brush != 0 && look == p.look {
		return nil
	}
	brush, lastErr := call(procCreateSolidBrush, look.plate)
	if brush == 0 {
		return failed("make the prompt's brush", lastErr)
	}
	if p.brush != 0 {
		call(procDeleteObject, p.brush)
	}
	p.brush, p.look = brush, look
	for attr, v := range map[uintptr]uint32{dwmCorners: dwmRound, dwmBorder: uint32(look.border)} {
		// ABI: DwmSetWindowAttribute(HWND, DWORD, LPCVOID, DWORD) returns an HRESULT. Before
		// Windows 11 it knows neither, and the window has the square border drawn in paint.
		call(procDwmSetWindowAttribute, p.hwnd, attr, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v))
		runtime.KeepAlive(&v)
	}
	call(procInvalidateRect, p.hwnd, 0, 1)
	return nil
}

// fit makes the window as high as its text, up to promptLines.
func (p *promptWindow) fit() error {
	unit, inset := p.sc.devf(1), p.sc.dev(promptInset)
	for range 2 { // the width decides how many lines there are
		lines := min(max(int(sendMsg(p.edit, emGetLineCount, 0, 0)), 1), promptLines)
		base := max(p.sc.dev(promptHeight), p.line)
		high := base + (lines-1)*p.line
		at, ok := placePrompt(promptBox{float64(p.work.x0), float64(p.work.y0), float64(p.work.w()), float64(p.work.h())}, float64(high), unit)
		if !ok {
			return fmt.Errorf("winhud: no room for the prompt in %d×%d pixels", p.work.w(), p.work.h())
		}
		// Only when it changes, and never the z-order: this runs for every key, and a window that is
		// moved or restacked can lose the keyboard.
		box := pxRect{int(at.x), int(at.y), int(at.x) + int(at.w), int(at.y) + high}
		var r rect
		call(procGetWindowRect, p.hwnd, uintptr(unsafe.Pointer(&r)))
		if box != (pxRect{int(r.left), int(r.top), int(r.right), int(r.bottom)}) {
			if r, lastErr := call(procSetWindowPos, p.hwnd, 0, uintptr(box.x0), uintptr(box.y0), uintptr(box.w()), uintptr(box.h()), swpNoActivate|swpNoZOrder); r == 0 {
				return failed("place the prompt", lastErr)
			}
			call(procInvalidateRect, p.hwnd, 0, 1) // the border was elsewhere
		}
		move(p.edit, pxRect{inset, (base - p.line) / 2, max(inset+1, int(at.w)-inset), (base-p.line)/2 + lines*p.line})
		if lines < promptLines {
			sendMsg(p.edit, emLineScroll, 0, ^uintptr(promptLines)) // back up: there is room for all
		}
	}
	sendMsg(p.edit, emScrollCaret, 0, 0)
	return nil
}

// activate gives the shown prompt the keyboard and remembers who had it. Only the user opening it
// gets here.
func (p *promptWindow) activate() {
	if !p.up || p.on.host.guarded() || !windows.IsWindowVisible(windows.HWND(p.hwnd)) {
		return
	}
	if fg := uintptr(windows.GetForegroundWindow()); fg != p.hwnd {
		p.prior = workedIn(factsOf(fg), windowsBelow(p.hwnd))
		p.takeFront(fg)
	}
	if !p.front() {
		slog.Debug("winhud: Windows kept the keyboard with another window; the prompt needs a click")
		return
	}
	setFocus(p.edit)
}

// takeFront makes the prompt the foreground window. Windows refuses that to a process the user is
// not working in, which fazai is when asked by "fazai ctl"; see winView.take.
func (p *promptWindow) takeFront(fg uintptr) {
	call(procSetForegroundWindow, p.hwnd)
	if p.front() || fg == 0 {
		return
	}
	if hung, _ := call(procIsHungAppWindow, fg); hung != 0 {
		return
	}
	other, _ := windows.GetWindowThreadProcessId(windows.HWND(fg), nil)
	me := windows.GetCurrentThreadId()
	if r, _ := call(procAttachThreadInput, uintptr(me), uintptr(other), 1); r != 0 {
		call(procSetForegroundWindow, p.hwnd)
		call(procAttachThreadInput, uintptr(me), uintptr(other), 0)
	}
}

// giveBack returns the keyboard to the window the user was in.
func (p *promptWindow) giveBack() {
	if !p.front() {
		return
	}
	if to := workedIn(factsOf(p.prior), windowsBelow(p.hwnd)); to != 0 {
		call(procSetForegroundWindow, to)
	}
}

// close hides the prompt and keeps its text. back is false when the user went elsewhere.
func (p *promptWindow) close(back bool) {
	if !p.up {
		return
	}
	p.up = false
	if back {
		p.giveBack()
	}
	p.host.dismiss()
}

// send hands the request to the controller. One it doesn't take stays as a draft.
func (p *promptWindow) send() {
	request := promptRequest(strings.ReplaceAll(windowTextOf(p.edit), "\r\n", "\n"))
	if !p.up || request == "" {
		return
	}
	p.close(true)
	if !p.rules.send(request) {
		p.host.say(copybook.Text(copybook.PromptKept))
		return
	}
	setText(p.edit, "")
	p.changed()
}

// changed follows the text.
func (p *promptWindow) changed() {
	n, _ := call(procGetWindowTextLenSW, p.edit)
	if blank := n == 0; blank != p.blank {
		p.blank = blank
		call(procInvalidateRect, p.edit, 0, 1)
	}
	if p.up {
		if err := p.fit(); err != nil {
			slog.Debug("winhud: fit the prompt", "err", err)
		}
	}
}

func keyDown(vk uintptr) bool {
	// ABI: GetKeyState(int) returns a SHORT, negative while the key is down as of the message
	// being handled.
	r, _ := call(procGetKeyState, vk)
	return int16(uint16(r)) < 0
}

// filter sees every message of the settings thread before it is dispatched; true consumes it.
func (p *promptWindow) filter(m *msg) bool {
	if p.hwnd == 0 || (m.hwnd != p.hwnd && m.hwnd != p.edit) {
		return false
	}
	if isInput(m.message) && (p.refuses(m) || m.message == wmKeyDown && p.key(m.wParam, m.lParam&keyRepeated != 0)) {
		return true
	}
	// ABI: TranslateMessage(const MSG*) queues the characters a key types, dead keys included.
	call(procTranslateMessage, uintptr(unsafe.Pointer(m)))
	call(procDispatchMessageW, uintptr(unsafe.Pointer(m)))
	runtime.KeepAlive(m)
	return true
}

// refuses reports input that must not reach the field: any that may not be the user's, and what
// would open a popup menu, which is a window of its own, outside every guard.
func (p *promptWindow) refuses(m *msg) bool {
	if !p.up || p.on.host.guarded() || stampTime(bootMillis(), m.time) <= p.since.Load() {
		return true
	}
	return (m.message >= wmRDown && m.message <= wmRDbl) || (m.message >= wmNCRDown && m.message <= wmNCRDbl) ||
		(m.message == wmKeyDown || m.message == wmSysKeyDown) && (m.wParam == vkApps || m.wParam == vkF10)
}

// key handles the keys that aren't text. An input method gets its Enter and Esc first: those come
// as VK_PROCESSKEY.
func (p *promptWindow) key(vk uintptr, repeated bool) bool {
	ctrl := keyDown(vkControl) && !keyDown(vkMenu) // both are AltGr
	switch {
	case vk == vkReturn && !keyDown(vkShift):
		if !repeated {
			p.send()
		}
	case vk == vkEscape:
		p.close(true)
	case vk == vkTab:
	case vk == vkA && ctrl:
		sendMsg(p.edit, emSetSel, 0, ^uintptr(0))
	case vk == vkBack && ctrl:
		p.dropWord()
	default:
		return false
	}
	return true
}

// dropWord is Ctrl+Backspace, for which the edit would type a control character.
func (p *promptWindow) dropWord() {
	var from, to uint32
	sendMsg(p.edit, emGetSel, uintptr(unsafe.Pointer(&from)), uintptr(unsafe.Pointer(&to)))
	if from == to {
		from = uint32(wordStart(utf16.Encode([]rune(windowTextOf(p.edit))), int(to)))
		sendMsg(p.edit, emSetSel, uintptr(from), uintptr(to))
	}
	sendString(p.edit, emReplaceSel, 1, "")
}

func (p *promptWindow) message(hwnd uintptr, m uint32, wp, lp uintptr) (uintptr, bool) {
	if m == wmNCDestroy {
		settingsByHandleMu.Lock()
		delete(settingsByHandle, hwnd)
		settingsByHandleMu.Unlock()
		return 0, false
	}
	if p.hwnd == 0 {
		return 0, false
	}
	switch m {
	case wmSettingsGuard:
		if p.guardVisible(wp == 1) {
			return 1, true
		}
		return 0, true
	case wmHotkey:
		if wp == promptKeyID {
			p.host.pressed(messageTime())
		}
		return 0, true
	case wmCommand:
		if lp == p.edit && lp != 0 {
			switch uint16(wp >> 16) {
			case enChange:
				p.changed()
			case enMaxText:
				p.host.say(copybook.Text(copybook.PromptFull))
			}
		}
		return 0, true
	case wmCtlColorEdit:
		call(procSetTextColor, wp, p.look.text)
		call(procSetBkColor, wp, p.look.plate)
		return p.brush, true
	case wmEraseBkgnd:
		r := rect{}
		call(procGetClientRect, hwnd, uintptr(unsafe.Pointer(&r)))
		call(procFillRect, wp, uintptr(unsafe.Pointer(&r)), p.brush)
		if border, _ := call(procCreateSolidBrush, p.look.border); border != 0 {
			call(procFrameRect, wp, uintptr(unsafe.Pointer(&r)), border)
			call(procDeleteObject, border)
		}
		runtime.KeepAlive(&r)
		return 1, true
	case wmActivate:
		switch {
		case uint16(wp) != 0:
			setFocus(p.edit)
		case !p.guarding && windows.IsWindowVisible(windows.HWND(hwnd)):
			p.close(false)
		}
		return 0, true
	case wmSetFocus:
		setFocus(p.edit)
		return 0, true
	case wmClose:
		p.close(true)
		return 0, true
	case wmDisplayChange:
		p.close(true) // its place is the old display's
		return 0, true
	case wmDPIChanged:
		return 0, true // it is placed anew at each opening
	case wmSysCommand:
		if c := wp & 0xFFF0; c == scKeyMenu || c == scMouseMenu {
			return 0, true // no system menu: see filter
		}
	case wmContextMenu:
		return 0, true
	}
	return 0, false
}

// guardVisible shows or hides the prompt for the overlay and reports that it is confirmed. Hiding
// it gives the keyboard back first, so that nothing fazai types lands on the desktop.
func (p *promptWindow) guardVisible(on bool) bool {
	p.since.Store(bootMillis())
	p.guarding = true
	defer func() { p.guarding = false }()
	if !on {
		p.giveBack()
	}
	var focus uintptr
	return guardShow(p.hwnd, on, &focus)
}

func promptEditWndProc(hwnd, m, wp, lp uintptr) uintptr {
	promptEditsMu.Lock()
	e := promptEdits[hwnd]
	if m == wmNCDestroy {
		delete(promptEdits, hwnd)
	}
	promptEditsMu.Unlock()
	if e.p == nil {
		r, _ := call(procDefWindowProcW, hwnd, m, wp, lp)
		return r
	}
	switch m {
	case wmContextMenu:
		return 0
	case wmImeStartComposition, wmImeEndComposition:
		e.p.composing = m == wmImeStartComposition
		call(procInvalidateRect, hwnd, 0, 1)
	}
	// ABI: CallWindowProcW(WNDPROC, HWND, UINT, WPARAM, LPARAM) returns the message's LRESULT.
	r, _ := call(procCallWindowProcW, e.was, hwnd, m, wp, lp)
	if m == wmPaint {
		e.p.hint()
	}
	return r
}

// hint draws what the field is for while it is empty. Windows' own cue banner is only for fields
// of one line.
func (p *promptWindow) hint() {
	if p.composing || p.font == 0 {
		return
	}
	if n, _ := call(procGetWindowTextLenSW, p.edit); n != 0 {
		return
	}
	// ABI: HideCaret(HWND) and ShowCaret(HWND) nest; the caret inverts what is under it.
	call(procHideCaret, p.edit)
	defer call(procShowCaret, p.edit)
	dc, _ := call(procGetDC, p.edit)
	if dc == 0 {
		return
	}
	defer call(procReleaseDC, p.edit, dc)
	old, _ := call(procSelectObject, dc, p.font)
	defer call(procSelectObject, dc, old)
	call(procSetBkMode, dc, transparentBk)
	call(procSetTextColor, dc, p.look.muted)
	var r rect
	sendMsg(p.edit, emGetRect, 0, uintptr(unsafe.Pointer(&r)))
	drawText(dc, copybook.Text(copybook.HUDEntryPrompt), &r, dtSingleLine|dtNoPrefix)
}

// factsOf reads what workedIn needs of a window.
func factsOf(h uintptr) windowFacts {
	hw := windows.HWND(h)
	if h == 0 || !windows.IsWindow(hw) {
		return windowFacts{}
	}
	f := windowFacts{id: h, visible: windows.IsWindowVisible(hw)}
	iconic, _ := call(procIsIconic, h)
	f.minimized = iconic != 0
	ex, _ := call(procGetWindowLongW, h, uintptr(gwlExStyleArg))
	f.aside = uint32(ex)&(wsExToolWindow|wsExNoActivate) != 0
	windowsMu.Lock()
	f.hud = byHandle[h] != nil
	windowsMu.Unlock()
	class := make([]uint16, 257)
	if n, err := windows.GetClassName(hw, &class[0], int32(len(class))); err == nil {
		switch windows.UTF16ToString(class[:n]) {
		case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "NotifyIconOverflowWindow", "TopLevelWindowForOverflowXamlIsland", "#32768", trayClassName:
			f.shell = true
		}
	}
	var cloaked uint32
	call(procDwmGetWindowAttribute, h, dwmCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
	runtime.KeepAlive(&cloaked)
	f.cloaked = cloaked != 0
	return f
}

// windowsBelow are the windows under one, from the top.
func windowsBelow(hwnd uintptr) []windowFacts {
	var out []windowFacts
	h, _ := call(procGetTopWindow, 0)
	for range 1000 {
		if h == 0 {
			break
		}
		if h != hwnd {
			out = append(out, factsOf(h))
		}
		h, _ = call(procGetWindow, h, gwHwndNext)
	}
	return out
}

var procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")

const dwmCloaked = 14 // DWMWA_CLOAKED
