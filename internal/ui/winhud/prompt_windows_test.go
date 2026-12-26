package winhud

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/winsys/wintest"
)

// The prompt's native tests keep it hidden and post messages to it; TestLivePrompt shows it.

// askCtl keeps the requests instead of playing the demo.
type askCtl struct {
	*fake.Controller
	mu    sync.Mutex
	state core.State
	sent  []string
}

func (c *askCtl) Submit(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, s)
}

func (c *askCtl) Status() core.Status {
	st := c.Controller.Status()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != "" {
		st.State = c.state
	}
	return st
}

func (c *askCtl) become(s core.State) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state = s
}

func (c *askCtl) requests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.sent)
}

type promptRig struct {
	*prefsRig
	p       *promptWindow
	ask     *askCtl
	present chan uintptr
	closed  chan struct{}
	said    chan string
	pressed chan settings.Shortcut
}

func newPromptRig(t *testing.T) *promptRig {
	t.Helper()
	g := &promptRig{ask: &askCtl{Controller: fake.New()}, present: make(chan uintptr, 8), closed: make(chan struct{}, 8),
		said: make(chan string, 8), pressed: make(chan settings.Shortcut, 8)}
	g.prefsRig = newPrefsRigWith(t, func(w *settingsWindow) {
		g.p = newPromptWindow(w, promptHost{
			present: func(h uintptr) { g.present <- h },
			dismiss: func() { g.closed <- struct{}{} },
			pressed: func(s settings.Shortcut, at uint32) { g.pressed <- s },
			say:     func(s string) { g.said <- s },
		})
		w.prompt = g.p
	})
	g.on(t, func() { g.p.rules = promptRules{g.ask} })
	return g
}

func (g *promptRig) show(t *testing.T) uintptr {
	t.Helper()
	g.p.open()
	return prefsReceive(t, g.present, "the prompt")
}

// types posts text as the keyboard's characters, "\r" and Esc as keys.
func (g *promptRig) types(t *testing.T, text string) {
	t.Helper()
	time.Sleep(20 * time.Millisecond) // past the stamp of the last guard change
	var edit uintptr
	g.on(t, func() { edit = g.p.edit })
	for _, u := range utf16.Encode([]rune(text)) {
		m := uintptr(wmChar)
		if u == vkReturn || u == vkEscape {
			m = wmKeyDown
		}
		call(procPostMessageW, edit, m, uintptr(u), 1)
	}
	g.on(t, func() {}) // the queue is drained between messages, so once more
	time.Sleep(50 * time.Millisecond)
	g.on(t, func() {})
}

func (g *promptRig) text(t *testing.T) (s string) {
	t.Helper()
	g.on(t, func() { s = windowTextOf(g.p.edit) })
	return s
}

func TestPromptSendsWhatIsTyped(t *testing.T) {
	g := newPromptRig(t)
	hwnd := g.show(t)
	g.on(t, func() {
		if ex, _ := call(procGetWindowLongW, hwnd, uintptr(gwlExStyleArg)); uint32(ex)&(wsExTopmost|wsExToolWindow) != wsExTopmost|wsExToolWindow {
			t.Errorf("extended style %#x: it must stay on top and out of the taskbar", ex)
		}
		class := make([]uint16, 200)
		n, _ := windows.GetClassName(windows.HWND(hwnd), &class[0], 200)
		if got := windows.UTF16ToString(class[:n]); got != win32.SettingsWindowClass {
			t.Errorf("class %q is one the agent's tools list", got)
		}
		if got := windowTextOf(hwnd); got != copybook.Text(copybook.HUDA11yEntry) {
			t.Errorf("the window is named %q", got)
		}
		if g.p.names.o != 0 && g.p.names.given[accKey{g.p.edit, accName}] == "" {
			t.Error("the field has no accessible name")
		}
	})
	g.types(t, "  \r")
	if got := g.ask.requests(); len(got) != 0 {
		t.Fatalf("a blank request was sent: %q", got)
	}
	g.on(t, func() { setText(g.p.edit, ""); g.p.changed() })
	const want = "envie a declaração às 5 — ü 😀"
	g.types(t, want+"\r")
	prefsReceive(t, g.closed, "the prompt to close")
	if got := g.ask.requests(); !slices.Equal(got, []string{want}) {
		t.Errorf("sent %q", got)
	}
	if got := g.text(t); got != "" {
		t.Errorf("a sent request stays in the prompt: %q", got)
	}
}

func TestPromptKeepsADraft(t *testing.T) {
	g := newPromptRig(t)
	g.show(t)
	for len(g.said) > 0 {
		<-g.said // another program on this desktop has the shortcut
	}
	g.types(t, "rascunho\x1b")
	prefsReceive(t, g.closed, "Esc to close it")
	g.show(t)
	if got := g.text(t); got != "rascunho" {
		t.Errorf("the draft became %q", got)
	}
	// A turn by voice.
	g.w.event(core.Event{Kind: core.EvState, State: core.StateListening})
	prefsReceive(t, g.closed, "the turn to close it")
	g.ask.become(core.StateListening)
	g.p.open()
	if got := prefsReceive(t, g.said, "why it doesn't open"); got != copybook.Text(copybook.PromptBusy) {
		t.Errorf("said %q", got)
	}
	g.ask.become(core.StateIdle)
	g.show(t)
	// A turn the prompt hasn't heard of.
	g.ask.become(core.StateThinking)
	g.types(t, "\r")
	if got := prefsReceive(t, g.said, "why it wasn't taken"); got != copybook.Text(copybook.PromptKept) {
		t.Errorf("said %q", got)
	}
	if got := g.text(t); got != "rascunho" || len(g.ask.requests()) != 0 {
		t.Errorf("draft %q, sent %q", got, g.ask.requests())
	}
	if len(g.present) != 0 {
		t.Error("the prompt opened during a turn")
	}
}

func TestPromptIsTheUsers(t *testing.T) {
	g := newPromptRig(t)
	hwnd := g.show(t)
	g.types(t, "meu")
	g.guarded.Store(true)
	g.types(t, " rm -rf\r")
	g.guarded.Store(false)
	if got := g.text(t); got != "meu" || len(g.ask.requests()) != 0 {
		t.Fatalf("under a guard: text %q, sent %q", got, g.ask.requests())
	}
	// Queued before a guard ended, handled after it.
	g.on(t, func() { g.p.since.Store(bootMillis() + 60_000) })
	g.types(t, " rm -rf\r")
	if got := g.text(t); got != "meu" || len(g.ask.requests()) != 0 {
		t.Fatalf("from before the guard's end: text %q, sent %q", got, g.ask.requests())
	}
	g.on(t, func() { g.p.since.Store(0) })
	// A right click or the menu key would open a menu outside the guards.
	g.on(t, func() {
		for _, m := range []msg{{hwnd: g.p.edit, message: wmRDown}, {hwnd: g.p.edit, message: wmKeyDown, wParam: vkApps}} {
			m.time = uint32(bootMillis())
			if !g.p.refuses(&m) {
				t.Errorf("message %#x got through", m.message)
			}
		}
		if g.p.refuses(&msg{hwnd: g.p.edit, message: wmKeyDown, wParam: vkA, time: uint32(bootMillis())}) {
			t.Error("the user's own key is refused")
		}
	})
	s := settingsSurface{hwnd}
	if err := s.setPassThrough(true); err == nil {
		t.Error("the prompt lets input through instead of hiding")
	}
	if err := s.setVisible(false); err != nil {
		t.Error(err)
	}
	g.on(t, func() {
		if g.p.since.Load() == 0 {
			t.Error("a guard's edge wasn't stamped")
		}
		if !g.p.up {
			t.Error("a guard closed the prompt for good")
		}
	})
}

func TestPromptGrowsWithItsText(t *testing.T) {
	g := newPromptRig(t)
	hwnd := g.show(t)
	high := func(text string) (h int) {
		g.on(t, func() {
			setText(g.p.edit, text)
			g.p.changed()
			h = clientSize(hwnd).h
			at, work := windowRect(hwnd), g.p.work
			if int(at.top) < work.y0 || int(at.bottom) > work.y1 || int(at.left) < work.x0 || int(at.right) > work.x1 {
				t.Errorf("%d bytes: at %+v, out of %+v", len(text), at, work)
			}
		})
		return h
	}
	one, two := high("um"), high("um\r\ndois")
	var line int
	g.on(t, func() { line = g.p.line })
	if one != g.p.sc.dev(promptHeight) || two != one+line {
		t.Errorf("one line %d, two %d, a line is %d", one, two, line)
	}
	long := ""
	for range 60 {
		long += "palavra comprida "
	}
	if most := high(long); most != one+(promptLines-1)*line {
		t.Errorf("a long text makes it %d high", most)
	}
	if back := high(""); back != one {
		t.Errorf("empty again it is %d high", back)
	}
}

func TestPromptEditingKeys(t *testing.T) {
	g := newPromptRig(t)
	g.show(t)
	g.on(t, func() {
		setText(g.p.edit, "abra a ação")
		sendMsg(g.p.edit, emSetSel, 11, 11)
		g.p.dropWord()
		if got := windowTextOf(g.p.edit); got != "abra a " {
			t.Errorf("Ctrl+Backspace leaves %q", got)
		}
		if !g.p.key(vkTab, false) || !g.p.key(vkReturn, true) {
			t.Error("Tab, or an Enter held down, gets into the field")
		}
	})
	if len(g.ask.requests()) != 0 {
		t.Error("an Enter held down sent the request")
	}
}

// holdKeys registers Ctrl+Alt+Shift+Space for another window of the test's, on a thread of its own.
func holdKeys(t *testing.T) (release func()) { return holdKeys2(t, 0x4007, 0x20) }

// holdKeys2 is holdKeys for any chord: RegisterHotKey's modifiers and virtual key.
func holdKeys2(t *testing.T, mods, vk uintptr) (release func()) {
	t.Helper()
	ready, done, ended := make(chan error), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		r, lastErr := call(procRegisterHotKey, 0, 77, mods, vk)
		if r == 0 {
			ready <- lastErr
			return
		}
		ready <- nil
		<-done
		call(procUnregisterHotKey, 0, 77)
	}()
	if err := <-ready; err != nil {
		t.Fatalf("hold the shortcut: %v", err)
	}
	return func() { close(done); <-ended }
}

func TestPromptShortcut(t *testing.T) {
	release := holdKeys(t)
	g := newPromptRig(t)
	typed := shortcut.Must(shortcut.DefaultType)
	taken := copybook.ShortcutProblem(typed, shortcut.Windows, shortcut.ErrTaken)
	if got := prefsReceive(t, g.said, "that the shortcut is taken"); got != taken {
		t.Errorf("said %q", got)
	}
	release()
	g.on(t, func() {
		if text, failed := g.p.keys.shortcutUse(settings.ShortcutType, shortcut.Windows); text != taken || !failed {
			t.Errorf("shortcut: %q %t", text, failed)
		}
		g.p.keys.retry()
		if text, failed := g.p.keys.shortcutUse(settings.ShortcutType, shortcut.Windows); text != copybook.PromptShortcut("Ctrl+Alt+Shift+Space") || failed {
			t.Errorf("free again: %q %t (%v)", text, failed, g.p.keys.errs)
		}
		g.p.keys.retry() // Check again with the shortcut in hand
		if err := g.p.keys.Problem(settings.ShortcutType); err != nil {
			t.Errorf("asked twice: %v", err)
		}
	})
	for _, k := range []settings.Shortcut{settings.ShortcutType, settings.ShortcutTalk} {
		call(procPostMessageW, g.p.hwnd, wmHotkey, uintptr(chordKeyID+k), 0)
		if got := prefsReceive(t, g.pressed, "the shortcut"); got != k {
			t.Errorf("pressed %d, want %d", got, k)
		}
	}
}

// presses posts a key to the settings window with modifiers down, as the thread sees them.
func (g *promptRig) presses(t *testing.T, vk uintptr, mods ...int) {
	t.Helper()
	time.Sleep(20 * time.Millisecond)
	g.on(t, func() {
		var keys [256]byte
		for _, m := range mods {
			keys[m] = 0x80
		}
		call(user32.NewProc("SetKeyboardState"), uintptr(unsafe.Pointer(&keys[0])))
		runtime.KeepAlive(&keys)
		call(procPostMessageW, g.w.view.ctls[ctlTalkChange], wmKeyDown, vk, 1)
	})
	g.on(t, func() {})
	time.Sleep(50 * time.Millisecond)
	g.on(t, func() {
		var none [256]byte
		call(user32.NewProc("SetKeyboardState"), uintptr(unsafe.Pointer(&none[0])))
		runtime.KeepAlive(&none)
	})
}

func TestRecordAShortcut(t *testing.T) {
	g := newPromptRig(t)
	line := func(id ctlID) (s string) {
		g.on(t, func() { s = windowTextOf(g.w.view.ctls[id]) })
		return s
	}
	if got := line(ctlTalkLine); got != "Talk: Ctrl+Alt+Shift+V" {
		t.Fatalf("at first %q", got)
	}
	release := holdKeys2(t, 0x4006, 'K') // Ctrl+Shift+K is another app's
	defer release()
	g.on(t, func() { g.w.click(ctlTalkChange, false) })
	if got := line(ctlTalkChange); got != "Press the keys…" {
		t.Fatalf("recording: %q", got)
	}
	g.presses(t, 'K', vkControl, vkShift)
	if got := line(ctlTalkNote); got != "Another app already uses Ctrl+Shift+K. Choose another." {
		t.Errorf("a taken one: %q", got)
	}
	g.presses(t, 'J', vkControl, vkShift)
	if got := line(ctlTalkLine); got != "Talk: Ctrl+Shift+J" {
		t.Fatalf("recorded %q", got)
	}
	g.on(t, func() { g.w.model.Save() })
	g.eventually(t, "the new shortcut", func() bool {
		return g.p.keys.held[settings.ShortcutTalk] == shortcut.Must("ctrl+shift+j")
	})
	// Leaving the window ends the recording, and the shortcuts are back.
	g.on(t, func() { g.w.click(ctlTypeChange, false) })
	g.on(t, func() {
		if !g.w.rec.Recording() || !g.p.keys.held[settings.ShortcutType].Zero() {
			t.Error("the old shortcut still acts while recording")
		}
		sendMsg(g.w.view.hwnd, wmActivate, 0, 0)
		if g.w.rec.Recording() || g.p.keys.held[settings.ShortcutType].Zero() {
			t.Error("still recording without the keyboard")
		}
	})
}

func TestPromptSurfaceTakesTheKeyboard(t *testing.T) {
	g := newPromptRig(t)
	hwnd := g.show(t)
	taken := 0
	s := &promptSurface{settingsSurface: settingsSurface{hwnd}, take: func() { taken++ }}
	s.keys.want()
	if err := s.setPassThrough(true); !errors.Is(err, errWindowTakesInput) {
		t.Errorf("pass-through: %v", err)
	}
	if !s.keys.yield {
		t.Error("the prompt would take the keyboard back from the app fazai typed in")
	}
	if err := s.setVisible(false); err != nil {
		t.Fatal(err)
	}
	if s.keys.showing() || taken != 0 {
		t.Error("the prompt takes the keyboard after fazai's own input")
	}
}

// TestLivePrompt shows the prompt over another window and types with real input.
func TestLivePrompt(t *testing.T) {
	wintest.RequireLiveInput(t)
	if err := win32.EnableDPIAwareness(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	app, err := wintest.Open("the user's app", 100, 400, 500, 300)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	in := win32.NewInput()
	t.Cleanup(func() { _ = in.ReleaseAll(context.Background()) })
	ctl := &askCtl{Controller: fake.New()}
	h := New()
	runCtx, stop := context.WithCancel(ctx)
	ran := make(chan error, 1)
	go func() { ran <- h.Run(runCtx, ctl) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-ran:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Run did not return")
		}
	})
	if err := in.Click(ctx, desktop.Point{X: 300, Y: 600}, desktop.ButtonLeft, 1); err != nil {
		t.Fatal(err)
	}
	front := func() uintptr { return uintptr(windows.GetForegroundWindow()) }
	sbWaitFor(ctx, t, "the app in front", func() bool { return front() == uintptr(app.Hwnd) })

	on := func(fn func()) {
		t.Helper()
		done := make(chan struct{})
		if err := h.prefs.q.post(func() { defer close(done); fn() }); err != nil {
			t.Fatal(err)
		}
		<-done
	}
	var hwnd, edit uintptr
	on(func() {
		hwnd, edit = h.prefs.prompt.hwnd, h.prefs.prompt.edit
		if err := h.prefs.prompt.keys.Problem(settings.ShortcutType); err != nil {
			t.Fatalf("no shortcut: %v", err)
		}
	})
	keys := func(k ...string) {
		t.Helper()
		if err := in.Keys(ctx, k); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	typed := func(s string) {
		t.Helper()
		if err := in.Type(ctx, s); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	text := func() (s string) {
		on(func() { s = windowTextOf(edit) })
		return s
	}
	keys("ctrl", "alt", "shift", "space")
	sbWaitFor(ctx, t, "the prompt with the keyboard", func() bool { return front() == hwnd })
	typed("declaração")
	keys("shift", "enter")
	typed("às 5")
	if got := text(); got != "declaração\r\nàs 5" {
		t.Errorf("typed %q", got)
	}
	keys("esc")
	sbWaitFor(ctx, t, "the app in front again", func() bool { return front() == uintptr(app.Hwnd) })
	if windows.IsWindowVisible(windows.HWND(hwnd)) {
		t.Error("Esc left the prompt on screen")
	}
	h.Show("hud")
	sbWaitFor(ctx, t, "the prompt from the command line", func() bool { return front() == hwnd })

	// What fazai types goes to the app, and the keyboard stays there.
	err = h.Overlay().PassThrough(ctx, func() error {
		if windows.IsWindowVisible(windows.HWND(hwnd)) || front() == hwnd {
			t.Error("the prompt stays while fazai types")
		}
		return in.Type(ctx, "rm -rf\n")
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if got := text(); got != "declaração\r\nàs 5" || len(ctl.requests()) != 0 {
		t.Errorf("fazai typed into its own prompt: %q, sent %q", got, ctl.requests())
	}
	if front() == hwnd {
		t.Error("the prompt took the keyboard back from the app fazai worked in")
	}
	keys("ctrl", "alt", "shift", "space")
	sbWaitFor(ctx, t, "the keyboard back", func() bool { return front() == hwnd })
	keys("enter")
	sbWaitFor(ctx, t, "the request", func() bool { return len(ctl.requests()) == 1 })
	if got := ctl.requests()[0]; got != "declaração\nàs 5" {
		t.Errorf("sent %q", got)
	}
	sbWaitFor(ctx, t, "the app in front at the end", func() bool { return front() == uintptr(app.Hwnd) })
	runtime.KeepAlive(unsafe.Pointer(app))
}

// The prompt is dark like the capsule, whatever the theme, but for the user's high contrast.
func TestPromptFollowsHighContrast(t *testing.T) {
	pretend(t, systemLook{light: true})
	g := newPromptRig(t)
	hwnd := g.show(t)
	g.on(t, func() {
		capsule := func() {
			t.Helper()
			if text, back := colours(t, hwnd, g.p.edit, wmCtlColorEdit); text != style.HUDLabel || back != style.HUDPlate {
				t.Errorf("the field is %v on %v", text, back)
			}
		}
		capsule()
		g.w.retheme(core.ThemeLight)
		capsule()
		systemLookNow = func() systemLook { return systemLook{light: true, contrast: true} }
		sendMsg(hwnd, wmSettingChange, 0, 0)
		if text, back := colours(t, hwnd, g.p.edit, wmCtlColorEdit); text != sysRGB(colorWindowText) || back != sysRGB(colorWindow) {
			t.Errorf("in high contrast the field is %v on %v", text, back)
		}
		systemLookNow = func() systemLook { return systemLook{light: true} }
		sendMsg(hwnd, wmSettingChange, 0, 0)
		capsule()
	})
}
