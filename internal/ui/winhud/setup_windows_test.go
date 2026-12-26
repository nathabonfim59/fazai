package winhud

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

type setupRig struct {
	*prefsRig
	s       *setupWindow
	present chan uintptr
	closed  chan struct{}
	links   chan string
}

func newSetupRig(t *testing.T) *setupRig {
	t.Helper()
	g := &setupRig{present: make(chan uintptr, 8), closed: make(chan struct{}, 8), links: make(chan string, 8)}
	g.prefsRig = newPrefsRigWith(t, func(w *settingsWindow) {
		g.s = newSetupWindow(w, pluginsHost{
			present: func(h uintptr) { g.present <- h },
			dismiss: func() { g.closed <- struct{}{} },
			gate:    func() (uint64, bool) { return 1, !g.guarded.Load() },
			guard:   func(c *fileChooser) { t.Error("the setup opened a file chooser"); c.drop() },
		}, func(url string) { g.links <- url })
		w.setup = g.s
	})
	return g
}

func (g *setupRig) shows(key string) string {
	return windowTextOf(g.s.rows.ctls[g.s.form.ids[key]])
}

// press is the user's click, on the settings thread.
func (g *setupRig) click(t *testing.T, key string) {
	t.Helper()
	g.on(t, func() {
		h := g.s.rows.ctls[g.s.form.ids[key]]
		if h == 0 {
			t.Fatalf("no control %q", key)
		}
		g.s.real = true
		sendMsg(h, bmClick, 0, 0)
		g.s.real = false
	})
}

func TestSetupOpensFromTheSettings(t *testing.T) {
	g := newSetupRig(t)
	g.on(t, func() {
		if h := g.w.view.ctls[ctlSetup]; styleOf(h)&wsVisible == 0 || windowTextOf(h) != copybook.Text(copybook.SetupOpen) {
			t.Error("the settings window has no way to Setup")
		}
	})
	g.prefsRig.press(t, ctlSetup)
	hwnd := prefsReceive(t, g.present, "the Setup window")
	g.on(t, func() {
		if got := windowTextOf(hwnd); got != copybook.Text(copybook.SetupWindowTitle) {
			t.Errorf("title %q", got)
		}
		for key, want := range map[string]string{
			"agent": "Claude Code", "hex/state": "Working", "a11y": "UI Automation", "start/hint": copybook.Text(copybook.SetupWinStartHint),
		} {
			if got := g.shows(key); got != want {
				t.Errorf("%s shows %q, want %q", key, got, want)
			}
		}
	})
}

func TestSetupFollowsTheChecks(t *testing.T) {
	g := newSetupRig(t)
	g.s.open()
	prefsReceive(t, g.present, "the Setup window")
	why := "Claude Code isn't logged in. Run claude."
	g.w.event(core.Event{Kind: core.EvHealth, Health: &core.Health{Claude: why, Browser: "Browser extension is not connected"}})
	g.eventually(t, "the failed check", func() bool { return g.shows("agent/detail") == why })
	g.click(t, "browser/link")
	if got := prefsReceive(t, g.links, "the guide"); got != copybook.Text(copybook.SetupBrowserGuide) {
		t.Errorf("opened %q", got)
	}
	g.guarded.Store(true)
	g.click(t, "guide")
	g.guarded.Store(false)
	if len(g.links) != 0 {
		t.Error("fazai's own click opened a page")
	}
	g.w.event(core.Event{Kind: core.EvHealth, Health: &core.Health{}})
	g.eventually(t, "the fix", func() bool {
		return g.shows("summary") == copybook.Text(copybook.SetupHealthy) && g.s.form.ids["browser/link"] == 0
	})
	// Check again reaches the controller, which reports back.
	events, stop := g.ctl.Subscribe()
	defer stop()
	g.click(t, "recheck")
	for ev := range events {
		if ev.Kind == core.EvHealth {
			break
		}
	}
	if len(g.applied) != 0 {
		t.Error("the setup saved settings")
	}
}

func TestSetupWindowFollowsTheTheme(t *testing.T) {
	pretend(t, systemLook{light: true})
	g := newSetupRig(t)
	g.s.open()
	prefsReceive(t, g.present, "the Setup window")
	g.w.event(core.Event{Kind: core.EvHealth, Health: &core.Health{Claude: "Claude Code isn't logged in."}})
	g.eventually(t, "the failed check", func() bool { return g.shows("agent/detail") != "" })
	dressed := func(want look) {
		t.Helper()
		if g.s.skin.look != want {
			t.Fatalf("the look is %d, want %d", g.s.skin.look, want)
		}
		c := rolesOf(want)
		for key, ink := range map[string]style.RGB{"agent": c.text, "agent/state": c.bad} {
			if text, back := colours(t, g.s.rows.body, g.s.rows.ctls[g.s.form.ids[key]], wmCtlColorStatic); text != ink || back != c.window {
				t.Errorf("look %d: %s is %v on %v, want %v on %v", want, key, text, back, ink, c.window)
			}
		}
	}
	g.on(t, func() { dressed(lookLight) })
	// Saved while it is open.
	s := g.ctl.Settings()
	s.Theme = core.ThemeDark
	if err := g.ctl.UpdateSettings(s); err != nil {
		t.Fatal(err)
	}
	g.eventually(t, "the dark look", func() bool { return g.s.skin.look == lookDark })
	g.on(t, func() {
		dressed(lookDark)
		change := func(l systemLook) {
			systemLookNow = func() systemLook { return l }
			sendMsg(g.s.hwnd, wmSettingChange, 0, 0)
		}
		change(systemLook{light: true, contrast: true}) // over the chosen theme
		if g.s.skin.look != lookContrast || g.s.skin.colors != systemRoles() {
			t.Error("high contrast was recoloured")
		}
		change(systemLook{light: true})
		dressed(lookDark)
	})
}
