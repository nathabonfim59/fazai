package winhud

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

type macPlugsRig struct {
	*macRig
	host *fake.Plugins
	f    *fakeForm
}

func newMacPlugsRig(t *testing.T) *macPlugsRig {
	t.Helper()
	m, host := newFakeMac(), fake.NewPlugins()
	h := newHUD(m, Options{})
	h.SetPlugins(host)
	r := &macPlugsRig{macRig: startMacRig(t, m, h, newMacCtl()), host: host}
	r.main(func() { h.plugs.present() })
	r.until("the plugins", func() bool { return len(m.forms) == 1 && m.forms[0].visible && h.plugs.form.ids["gallery/row"] != 0 })
	r.f = m.forms[0]
	return r
}

func (r *macPlugsRig) id(key string) ctlID { return ctlID(r.h.plugs.form.ids[key]) }

// tap uses a control in the way by says, and lets the HUD act on it.
func (r *macPlugsRig) tap(key string, by func() cocoa.Action) {
	r.t.Helper()
	time.Sleep(3 * time.Millisecond)
	r.main(func() {
		if !r.f.use(r.id(key), by()) {
			r.t.Errorf("%q can't be used", key)
		}
	})
	r.idle()
}

func (r *macPlugsRig) press(key string) { r.t.Helper(); r.tap(key, r.real) }

func (r *macPlugsRig) info(id string) core.PluginInfo {
	list := r.host.List()
	return list[slices.IndexFunc(list, func(p core.PluginInfo) bool { return p.ID == id })]
}

func (r *macPlugsRig) has(key string) (ok bool) {
	r.main(func() { ok = r.id(key) != 0 })
	return ok
}

func TestMacPluginsPage(t *testing.T) {
	r := newMacPlugsRig(t)
	r.press("clips/row")
	r.main(func() {
		form := r.h.plugs.form
		if len(r.f.ctls) != len(form.now) {
			t.Errorf("%d controls for %d", len(r.f.ctls), len(form.now))
		}
		var tab []int
		for _, c := range form.now {
			id := form.ids[c.Key]
			if _, ok := r.f.at[id]; !ok {
				t.Errorf("%s was never placed", c.Key)
			}
			if c.Kind.Takes() {
				tab = append(tab, id)
				if n := r.f.names[id]; n == "" || strings.ContainsAny(n, "▸▾") {
					t.Errorf("%s is called %q", c.Key, n)
				}
			}
		}
		if !slices.Equal(tab, r.f.order) {
			t.Error("Tab doesn't follow the page")
		}
		if r.f.pos[int(r.id("clips/setting/quality"))] != 15 {
			t.Error("the slider isn't at its value")
		}
	})
	r.main(func() { r.f.ev.Pick(int(r.id("clips/setting/quality")), 4, r.real()) })
	r.until("the slider's value", func() bool { return r.info("clips").Settings[2].Value == 30.0 })
	field := ctlID(0)
	r.main(func() { field = r.id("clips/setting/seconds"); r.f.types(field, "12", r.real()) })
	r.idle()
	r.main(func() {
		r.h.plugs.form.sync()
		if r.f.states[int(field)].Text != "12" {
			t.Error("an update put the old text back")
		}
	})
	if r.info("clips").Settings[1].Value != 8.0 {
		t.Error("typing alone changed the setting")
	}
	r.main(func() { r.f.ev.Left(int(field), r.real()) })
	r.until("the field left", func() bool { return r.info("clips").Settings[1].Value == 12.0 })
	// Esc drops what was typed first, then closes.
	r.main(func() { r.f.types(field, "40", r.real()); r.f.ev.Key(int(field), true, r.real()) })
	r.idle()
	r.main(func() {
		if r.f.states[int(field)].Text != "12" || !r.f.visible {
			t.Errorf("after Esc the field shows %q, visible %t", r.f.states[int(field)].Text, r.f.visible)
		}
		r.f.ev.Key(int(field), true, r.real())
	})
	r.until("the window closed", func() bool { return !r.f.visible })
}

func TestMacPluginsOnlyTheUserGrants(t *testing.T) {
	r := newMacPlugsRig(t)
	own := func() cocoa.Action { a := r.real(); a.Own = true; return a }
	r.tap("steps/on", own)
	r.main(func() {
		if r.f.states[int(r.id("steps/on"))].On || r.id("steps/yes") != 0 {
			t.Error("fazai's own click on the box asked, or left it changed")
		}
	})
	r.press("steps/on")
	r.main(func() {
		if ctlID(r.f.focus) != r.id("steps/cancel") {
			t.Error("the focus isn't on Cancel")
		}
		if r.f.states[int(r.id("steps/on"))].On {
			t.Error("the box is on before the user said yes")
		}
	})
	refused := func(why string) {
		t.Helper()
		if r.info("steps").Enabled {
			t.Fatalf("turned on %s", why)
		}
		if !r.has("steps/yes") {
			t.Fatalf("the question went away %s", why)
		}
	}
	none := func() cocoa.Action { return cocoa.Action{} }
	r.tap("steps/yes", none)
	refused("with no click or key behind it")
	r.tap("steps/yes", own)
	refused("by fazai's own input")
	old := r.real()
	if err := r.h.Overlay().PassThrough(t.Context(), func() error {
		r.main(func() {
			if r.f.visible {
				t.Error("the window stays up for fazai's input")
			}
			r.f.use(r.id("steps/yes"), r.real())
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.idle()
	refused("under a guard")
	r.tap("steps/yes", func() cocoa.Action { return old })
	refused("by a click from before a guard")
	// A guard that came and went between the click and its turn.
	time.Sleep(3 * time.Millisecond)
	r.main(func() {
		r.f.use(r.id("steps/yes"), r.real())
		r.h.ov.mu.Lock()
		r.h.ov.inputGen++
		r.h.ov.mu.Unlock()
	})
	r.idle()
	refused("although a guard came in between")
	// The page changed between the click and its turn: it isn't what the user said yes to.
	time.Sleep(3 * time.Millisecond)
	r.main(func() { r.f.use(r.id("steps/yes"), r.real()); r.h.plugs.form.version++ })
	r.idle()
	refused("for a page that changed")
	r.press("steps/yes")
	r.until("the user's yes", func() bool { return r.info("steps").Enabled })

	// Assistive technology may do the rest, but not while the agent can act.
	r.ctl.state(core.StateThinking)
	r.idle()
	r.tap("steps/on", none)
	if !r.info("steps").Enabled {
		t.Error("turned off by nobody during a turn")
	}
	r.main(func() {
		if !r.f.states[int(r.id("steps/on"))].On {
			t.Error("a refused box stays changed")
		}
	})
	r.ctl.state(core.StateIdle)
	r.idle()
	r.tap("steps/on", none)
	r.until("assistive technology", func() bool { return !r.info("steps").Enabled })
}

func TestMacPluginsChooser(t *testing.T) {
	r := newMacPlugsRig(t)
	r.press("clips/row")
	const add = "clips/setting/photos/add"
	photos := func() []string { return r.info("clips").Settings[6].Value.([]string) }
	r.press(add)
	r.press(add)
	var c *fakeOpen
	r.main(func() {
		if len(r.m.choosers) != 1 {
			t.Fatalf("%d choosers", len(r.m.choosers))
		}
		c = r.m.choosers[0]
		if !c.visible || c.files || c.message == "" {
			t.Errorf("the chooser is %+v", c)
		}
	})
	// A guard closes it for good.
	if err := r.h.Overlay().PassThrough(t.Context(), func() error {
		r.main(func() {
			if c.visible {
				t.Error("the chooser stays up for fazai's input")
			}
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Nor does the end of a guard bring one back that was cancelled a moment ago.
	r.main(func() {
		w := r.m.choosers[0]
		again := &macChooser{begun: true, macWindow: &macWindow{name: "file chooser", shown: r.h.plat.shown, show: func(bool) (bool, int, error) { return w.Show() }}}
		if err := again.setVisible(true); err != nil || w.visible {
			t.Errorf("a chooser opened twice: %v", err)
		}
	})
	r.until("the chooser freed", func() bool { return c.closed && r.h.plugs.open == nil })
	if len(photos()) != 2 {
		t.Errorf("photos are %q", photos())
	}
	r.press(add)
	r.main(func() { r.m.choosers[1].answer("/Volumes/Photos") })
	r.until("the folder", func() bool { return slices.Contains(photos(), "/Volumes/Photos") })

	// What was picked before a turn began doesn't count.
	r.press(add)
	r.main(func() { c = r.m.choosers[2] })
	r.ctl.state(core.StateThinking)
	r.main(func() { c.answer("/Volumes/Late") })
	r.idle()
	if slices.Contains(photos(), "/Volumes/Late") {
		t.Error("a folder was added during a turn")
	}
	r.press(add)
	r.main(func() {
		id := r.h.plugs.form.ids["clips/setting/photos/failure"]
		if len(r.m.choosers) != 3 || r.f.states[id].Text != copybook.Text(copybook.PluginsWait) {
			t.Errorf("during a turn: %d choosers, %q", len(r.m.choosers), r.f.states[id].Text)
		}
	})
}

func TestMacPluginsAreReached(t *testing.T) {
	m := newFakeMac()
	h := newHUD(m, Options{})
	h.SetPlugins(fake.NewPlugins())
	r := startMacRig(t, m, h, newMacCtl())
	h.Show("window")
	r.until("the settings window", func() bool { return len(m.forms) == 1 && m.forms[0].visible })
	r.use(m.forms[0], ctlPlugins)
	r.until("the plugins window", func() bool { return len(m.forms) == 2 && m.forms[1].visible })

	r2, f := newSettingsRig(t)
	r2.main(func() {
		if !f.states[int(ctlPlugins)].Hidden {
			t.Error("without plugins there is a button for them")
		}
	})
}
