package winhud

import (
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// The plugins window's native tests keep it hidden, like the settings window's.

type plugsRig struct {
	*prefsRig
	p       *pluginsWindow
	host    *fake.Plugins
	present chan uintptr
	closed  chan struct{}
	chosen  chan *fileChooser
}

func newPlugsRig(t *testing.T) *plugsRig {
	t.Helper()
	g := &plugsRig{host: fake.NewPlugins(), present: make(chan uintptr, 8), closed: make(chan struct{}, 8), chosen: make(chan *fileChooser, 8)}
	g.prefsRig = newPrefsRigWith(t, func(w *settingsWindow) {
		g.p = newPluginsWindow(w, g.host, pluginsHost{
			present: func(h uintptr) { g.present <- h },
			dismiss: func() { g.closed <- struct{}{} },
			gate:    func() (uint64, bool) { return 1, !g.guarded.Load() },
			guard:   func(c *fileChooser) { g.chosen <- c },
		})
		w.plugs = g.p
	})
	g.p.open()
	prefsReceive(t, g.present, "the plugins window to be made")
	g.eventually(t, "the plugins", func() bool { return g.p.form.ids["gallery/row"] != 0 })
	return g
}

func (g *plugsRig) at(t *testing.T, key string) uintptr {
	t.Helper()
	h := g.p.rows.ctls[g.p.form.ids[key]]
	if h == 0 {
		t.Fatalf("no control %q", key)
	}
	return h
}

// press is the user's click, on the settings thread.
func (g *plugsRig) press(t *testing.T, key string) {
	t.Helper()
	g.on(t, func() {
		g.p.real = true
		sendMsg(g.at(t, key), bmClick, 0, 0)
		g.p.real = false
	})
}

func (g *plugsRig) info(id string) core.PluginInfo {
	for _, i := range g.host.List() {
		if i.ID == id {
			return i
		}
	}
	return core.PluginInfo{}
}

func TestPluginsWindowIsBuiltHiddenWithStandardControls(t *testing.T) {
	g := newPlugsRig(t)
	for _, id := range []string{"gallery", "clips", "timer"} {
		g.press(t, id+"/row")
	}
	g.on(t, func() {
		if windows.IsWindowVisible(windows.HWND(g.p.hwnd)) {
			t.Error("the window showed itself; only the overlay may")
		}
		class := make([]uint16, 64)
		n, err := windows.GetClassName(windows.HWND(g.p.hwnd), &class[0], int32(len(class)))
		if err != nil || windows.UTF16ToString(class[:n]) != win32.SettingsWindowClass {
			t.Errorf("class %q, %v: the agent's tools would see it", windows.UTF16ToString(class[:n]), err)
		}
		var want, got []string
		for _, c := range g.p.form.now {
			if !windows.IsWindow(windows.HWND(g.at(t, c.Key))) {
				t.Errorf("%s has no window", c.Key)
			}
			// Tab stops once in a choice, at the option chosen.
			if c.Kind.Takes() && (c.Kind != plugins.KindRadio || c.On) {
				want = append(want, c.Key)
			}
		}
		first, _ := call(procGetNextDlgTabItem, g.p.hwnd, 0, 0)
		for c := first; c != 0; {
			got = append(got, g.p.form.keys[g.p.rows.ids[c]])
			if c, _ = call(procGetNextDlgTabItem, g.p.hwnd, c, 0); c == first || len(got) > 200 {
				break
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("tab order\n%q, want\n%q", got, want)
		}
		if got := sendMsg(g.at(t, "clips/setting/quality"), tbmGetPos, 0, 0); got != 15 {
			t.Errorf("the slider is at %d", got)
		}
		if got := windowTextOf(g.at(t, "clips/setting/seconds")); got != "8" {
			t.Errorf("the number shows %q", got)
		}
	})
}

func TestPluginsWindowSettings(t *testing.T) {
	g := newPlugsRig(t)
	g.press(t, "clips/row")
	setting := func(i int) any { return g.info("clips").Settings[i].Value }
	g.press(t, "clips/setting/sound")
	g.eventually(t, "the toggle", func() bool { return setting(0) == false })
	g.on(t, func() {
		slider := g.at(t, "clips/setting/quality")
		g.p.real = true
		sendMsg(slider, tbmSetPos, 1, 4)
		sendMsg(g.p.rows.body, wmHScroll, 5, slider)
		g.p.real = false
		if got := windowTextOf(g.at(t, "clips/setting/quality/value")); got != "30%" {
			t.Errorf("the value beside the slider is %q", got)
		}
	})
	g.eventually(t, "the slider at rest", func() bool { return setting(2) == 30.0 })

	var field uintptr
	g.on(t, func() { field = g.at(t, "clips/setting/seconds"); setText(field, "99") })
	time.Sleep(50 * time.Millisecond)
	if setting(1) != 8.0 {
		t.Error("typing alone changed the setting")
	}
	call(procPostMessageW, field, wmKeyDown, vkReturn, 0)
	g.eventually(t, "the refusal", func() bool { return g.p.form.ids["clips/setting/seconds/failure"] != 0 })
	g.on(t, func() {
		if got := windowTextOf(field); got != "8" {
			t.Errorf("after a refusal the field shows %q", got)
		}
	})
	g.press(t, "clips/setting/style/open")
	g.on(t, func() {
		list := g.at(t, "clips/setting/style")
		sendMsg(list, lbSetCurSel, 2, 0)
		g.p.real = true
		sendMsg(g.p.rows.body, wmCommand, lbnSelChange<<16, list)
		g.p.real = false
	})
	g.eventually(t, "the choice", func() bool { return setting(5) == "pencil" })
}

// Messages from another thread stand for programs that press buttons, posted keys for fazai's
// injected ones.
func TestPluginsWindowOnlyTheUserGrants(t *testing.T) {
	g := newPlugsRig(t)
	g.press(t, "steps/on")
	var yes, cancel uintptr
	g.on(t, func() {
		yes, cancel = g.at(t, "steps/yes"), g.at(t, "steps/cancel")
		if g.p.lastFocus != cancel {
			t.Error("the focus isn't on Cancel")
		}
		if styleOf(yes)&0xF == bsDefPushButton {
			t.Error("the button that grants is the default one")
		}
		if text := windowTextOf(g.at(t, "steps/granting")); !strings.Contains(text, "Run fazai's own tools") || !strings.Contains(text, "Remember your steps") {
			t.Errorf("the question lists %q", text)
		}
	})
	still := func(why string) {
		t.Helper()
		time.Sleep(50 * time.Millisecond)
		if g.info("steps").Enabled {
			t.Fatalf("it was turned on %s", why)
		}
	}
	sendMsg(yes, bmClick, 0, 0)
	still("by a message from another thread")
	call(procPostMessageW, yes, bmClick, 0, 0)
	still("by a posted message")
	g.guarded.Store(true)
	call(procPostMessageW, yes, wmKeyDown, vkReturn, 0)
	still("by a key under a guard")
	g.press(t, "steps/yes")
	still("under a guard")
	g.guarded.Store(false)
	// Pressed before the last guard ended, handled after it.
	g.p.since.Store(bootMillis() + 60_000)
	call(procPostMessageW, yes, wmKeyDown, vkReturn, 0)
	still("by a key from before a guard's end")
	g.p.since.Store(0)
	call(procPostMessageW, yes, wmKeyDown, vkReturn, 0)
	g.eventually(t, "the user's Enter", func() bool { return g.info("steps").Enabled })
}

func TestPluginsWindowEscKeepsNothingTyped(t *testing.T) {
	g := newPlugsRig(t)
	g.press(t, "clips/row")
	var field uintptr
	g.on(t, func() { field = g.at(t, "clips/setting/sign"); setText(field, "half") })
	call(procPostMessageW, field, wmKeyDown, vkEscape, 0)
	g.eventually(t, "the text gone", func() bool { return windowTextOf(field) == "" })
	if len(g.closed) != 0 {
		t.Error("Esc in a field being typed in closed the window")
	}
	call(procPostMessageW, field, wmKeyDown, vkEscape, 0)
	prefsReceive(t, g.closed, "Esc")
	if g.info("clips").Settings[3].Value != "" {
		t.Error("what Esc dropped was sent")
	}
}

func TestPluginsWindowChooser(t *testing.T) {
	g := newPlugsRig(t)
	g.press(t, "clips/row")
	const add = "clips/setting/photos/add"
	g.press(t, add)
	c := prefsReceive(t, g.chosen, "a chooser")
	if c.what.Files || c.what.Write {
		t.Errorf("it is for %+v", c.what)
	}
	g.press(t, add)
	if len(g.chosen) != 0 {
		t.Error("two choosers at once")
	}
	photos := func() []string { return g.info("clips").Settings[6].Value.([]string) }
	c.answer([]string{`C:\Shared\new`}, nil)
	g.eventually(t, "the answer", func() bool { return g.p.chooser == nil })
	g.eventually(t, "the folder", func() bool { return slices.Contains(photos(), `C:\Shared\new`) })

	// A chooser that never opened gives no paths and can't be started any more.
	g.press(t, add)
	c = prefsReceive(t, g.chosen, "a second chooser")
	c.drop()
	g.eventually(t, "the chooser gone", func() bool { return g.p.chooser == nil })
	c.begin()
	if c.started || c.setVisible(false) != nil {
		t.Error("a dropped chooser started")
	}
	g.ctl.Submit("x")
	defer g.ctl.Cancel()
	g.eventually(t, "a turn", func() bool { return g.ctl.Status().State.Busy() })
	g.press(t, add)
	g.on(t, func() {
		if got := windowTextOf(g.at(t, "clips/setting/photos/failure")); got != copybook.Text(copybook.PluginsWait) {
			t.Errorf("during a turn it says %q", got)
		}
	})
	if len(g.chosen) != 0 {
		t.Error("a chooser opened during a turn")
	}
}

func TestSettingsWindowOpensThePlugins(t *testing.T) {
	g := newPlugsRig(t)
	g.on(t, func() {
		if !shown(g.w.view.ctls[ctlPlugins]) {
			t.Error("the settings window has no way to the plugins")
		}
	})
	g.prefsRig.press(t, ctlPlugins)
	prefsReceive(t, g.present, "the plugins window")
	r := newPrefsRig(t)
	r.on(t, func() {
		if shown(r.w.view.ctls[ctlPlugins]) {
			t.Error("without plugins there is a button for them")
		}
	})
}
