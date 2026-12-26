package winhud

import (
	"context"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// showPage has a plugin show a page of its own. The engine's readiness is the host's business,
// so the view goes in behind it.
func (r *macRig) showPage(mode core.ViewMode) (v *fakeView) {
	r.t.Helper()
	r.main(func() {
		if err := r.h.views.views.show(pageView(mode)); err != nil {
			r.t.Error(err)
		}
	})
	r.until("the page", func() bool {
		if len(r.m.views) > 0 {
			v = r.m.views[len(r.m.views)-1]
		}
		return v != nil && v.visible && v.web != nil && v.web.shown
	})
	return v
}

func TestMacPage(t *testing.T) {
	r := newMacRig(t)
	events := r.viewEvents()
	v := r.showPage(core.ViewFullscreen)
	w := v.web
	r.main(func() {
		if w.at.X != 0 || w.at.Y <= 0 || w.at.W != v.at.W || w.at.Y+w.at.H > v.at.H {
			t.Errorf("the page is at %+v of a view at %+v", w.at, v.at)
		}
		if !w.focused || w.held || w.radius != 0 {
			t.Errorf("focused %t, menus held %t, corners %v", w.focused, w.held, w.radius)
		}
	})
	if err := r.h.Overlay().PassThrough(context.Background(), func() error {
		r.main(func() {
			if !w.held || !w.muted {
				t.Errorf("while fazai clicks: menus held %t, no pointer %t", w.held, w.muted)
			}
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.h.Overlay().HideForCapture(context.Background(), func() error {
		r.main(func() {
			if w.shown || !w.held || v.visible {
				t.Errorf("in a capture: page %t, view %t, menus held %t", w.shown, v.visible, w.held)
			}
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.until("the page back", func() bool { return w.shown && !w.held && !w.muted })
	if r.viewKey(v, cocoa.ViewEvent{Code: 0x35, Own: true}) {
		t.Error("fazai's own Esc reached a page's view")
	}
	r.viewKey(v, cocoa.ViewEvent{Code: 0x35})
	r.until("the page closed", func() bool { return w.closed && v.closed })
	if e := <-events; e.Kind != core.ViewClosed {
		t.Errorf("Esc sent %+v", e)
	}
}

func TestMacPageInAPanel(t *testing.T) {
	r := newMacRig(t)
	v := r.showPage(core.ViewPanel)
	r.main(func() {
		if v.web.focused || v.web.radius == 0 {
			t.Errorf("a panel's page: keyboard %t, corners %v", v.web.focused, v.web.radius)
		}
	})
}

func TestMacPageThatStops(t *testing.T) {
	r := newMacRig(t)
	v := r.showPage(core.ViewWindow)
	r.main(func() { v.web.ev.Gone() })
	r.main(func() {
		if n := r.h.views.views.open[0]; !v.web.closed || n.web.State() != page.Failed || n.pageNote() == "" {
			t.Errorf("closed %t, state %v", v.web.closed, n.web.State())
		}
	})
	if !v.visible {
		t.Error("the view went with its page")
	}
}
