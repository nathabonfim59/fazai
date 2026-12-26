package winhud

import (
	"context"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
)

// showView has a plugin show a view and waits for its window.
func (r *macRig) showView(mode core.ViewMode) *fakeView {
	r.t.Helper()
	before := 0
	r.main(func() { before = len(r.m.views) })
	r.h.Stage().ShowView(gridView(mode, 6))
	var out *fakeView
	r.until("the view", func() bool {
		if len(r.m.views) == before {
			return false
		}
		out = r.m.views[len(r.m.views)-1]
		return out.visible
	})
	return out
}

// viewKey sends a key to a view as AppKit would, and reports whether the window let it in.
func (r *macRig) viewKey(v *fakeView, ev cocoa.ViewEvent) (in bool) {
	r.t.Helper()
	time.Sleep(3 * time.Millisecond)
	r.main(func() {
		ev.At = r.m.uptime()
		if in = v.key && v.ev.Allow(cocoa.Input{At: ev.At, Own: ev.Own}); in {
			v.ev.Tell(ev)
		}
	})
	r.idle()
	return in
}

func (r *macRig) viewEvents() <-chan core.ViewEvent {
	ch := make(chan core.ViewEvent, 16)
	r.h.Stage().SetViewEvents(func(e core.ViewEvent) { ch <- e })
	return ch
}

func TestMacViewUnderTheHUD(t *testing.T) {
	r := newMacRig(t)
	events := r.viewEvents()
	v := r.showView(core.ViewFullscreen)
	r.main(func() {
		if v.at != (cocoa.Rect{W: 1440, H: 900}) || v.pw != 2880 || v.ph != 1800 || !v.key {
			t.Errorf("a full screen is at %+v with %d×%d pixels, keyboard %t", v.at, v.pw, v.ph, v.key)
		}
		for _, p := range r.m.panels {
			if p.level() <= v.level() {
				t.Errorf("a panel of the HUD is at level %d, a view at %d", p.level(), v.level())
			}
		}
	})
	if r.viewKey(v, cocoa.ViewEvent{Code: 0x35, Own: true}) || len(events) != 0 {
		t.Error("fazai's own Esc reached a view")
	}
	r.main(func() {
		if v.ev.Allow(cocoa.Input{Secondary: true}) {
			t.Error("a secondary click reached a view")
		}
	})
	r.viewKey(v, cocoa.ViewEvent{Code: 0x35})
	select {
	case e := <-events:
		if e.Kind != core.ViewClosed || !v.closed {
			t.Errorf("Esc sent %+v, window closed %t", e, v.closed)
		}
	case <-time.After(testWait):
		t.Fatal("Esc did not close the view")
	}
}

func TestMacViewGivesTheKeyboardUp(t *testing.T) {
	r := newMacRig(t)
	v := r.showView(core.ViewFullscreen)
	r.ctl.state(core.StateActing)
	r.until("the keyboard given back", func() bool { return !v.key && v.visible })
	err := r.h.Overlay().PassThrough(context.Background(), func() error {
		r.main(func() {
			if !v.ignores || !v.visible || v.key {
				t.Errorf("under a click: through %t, visible %t, keyboard %t", v.ignores, v.visible, v.key)
			}
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.until("clicks taken again", func() bool { return !v.ignores })
	r.ctl.state(core.StateIdle)
	r.until("the keyboard back", func() bool { return v.key })
	r.openPrompt()
	r.until("the prompt has it", func() bool { return !v.key })
}

func TestMacViewWindowAndGuards(t *testing.T) {
	r := newMacRig(t)
	v := r.showView(core.ViewWindow)
	r.until("the keyboard", func() bool { return v.key })
	if err := r.h.Overlay().HideForCapture(context.Background(), func() error {
		if left := r.m.onServer(); len(left) != 0 {
			t.Errorf("windows %v are in the capture", left)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.until("the window back with the keyboard", func() bool { return v.visible && v.key })
	if err := r.h.Overlay().PassThrough(context.Background(), func() error {
		r.main(func() {
			if v.visible || v.key {
				t.Errorf("fazai types with a view visible %t, keyboard %t", v.visible, v.key)
			}
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.until("the window back", func() bool { return v.visible })
	r.main(func() {
		if v.key {
			t.Error("a view took the keyboard back from the app fazai worked in")
		}
	})
}

func TestMacViewKeys(t *testing.T) {
	for _, c := range []struct {
		ev   cocoa.ViewEvent
		want string
	}{
		{cocoa.ViewEvent{Code: 0x7B, Text: "\uf702"}, "left"},
		{cocoa.ViewEvent{Code: 0x31, Text: " "}, "space"},
		{cocoa.ViewEvent{Code: 0x4C, Text: "\x03"}, "enter"},
		{cocoa.ViewEvent{Code: 0x30, Mods: cocoa.HeldShift}, keyBackTab},
		{cocoa.ViewEvent{Code: 0x0E, Text: "é", Mods: cocoa.HeldOption}, "é"},
		{cocoa.ViewEvent{Code: 0x0D, Text: "w", Mods: cocoa.HeldCommand}, ""},
		{cocoa.ViewEvent{Code: 0x0E}, ""}, // a dead key
		{cocoa.ViewEvent{Code: 0x7A, Text: "\uf704"}, ""},
	} {
		if got := macViewKey(c.ev); got != c.want {
			t.Errorf("%+v is %q, want %q", c.ev, got, c.want)
		}
	}
}
