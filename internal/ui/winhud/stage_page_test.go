package winhud

import (
	"errors"
	"slices"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

type fakeEngine struct {
	why   string
	err   error
	loads int
}

func (e *fakeEngine) Status() string { return e.why }
func (e *fakeEngine) Load() error    { e.loads++; return e.err }

// fakePage is a page as its window keeps it.
type fakePage struct {
	o                        page.Options
	state                    page.State
	at                       pxRect
	shown, light, held, gone bool
	loads                    int
	posts                    []string
}

func (s *viewSurface) openPage(o page.Options) (viewPage, error) {
	if s.noPage != nil {
		return nil, s.noPage
	}
	s.page = &fakePage{o: o, light: o.Light}
	return s.page, nil
}

func (p *fakePage) Shows(html, assets string) bool { return p.o.HTML == html && p.o.Assets == assets }
func (p *fakePage) Load(html, assets string)       { p.o.HTML, p.o.Assets = html, assets; p.loads++ }
func (p *fakePage) Post(data string)               { p.posts = append(p.posts, data) }
func (p *fakePage) State() page.State              { return p.state }
func (p *fakePage) Place(at pxRect)                { p.at = at }
func (p *fakePage) Show(on bool)                   { p.shown = on }
func (p *fakePage) SetLight(on bool)               { p.light = on }
func (p *fakePage) HoldMenus(on bool)              { p.held = on }
func (p *fakePage) Close()                         { p.gone = true }

func (p *fakePage) became(s page.State) { p.state = s; p.o.State(s) }

func pageView(mode core.ViewMode) core.View {
	return core.View{Plugin: "p", ID: "v", Title: "Board", Mode: mode, HTML: "<p>hello", Assets: "/files"}
}

func (r *stageRig) allowPages(on bool) {
	s := r.ctl.Settings()
	s.AllowHTML = on
	r.ctl.settings = s
	r.l.applySettings(s)
	r.settle()
}

func TestPagesNeedTheSettingAndAnEngine(t *testing.T) {
	r := newStageRig(t)
	r.allowPages(false)
	v := pageView(core.ViewWindow)
	if err := r.host.ShowView(v); !errors.Is(err, errPagesOff) || r.web.loads != 0 {
		t.Errorf("with pages off: %v, %d loads", err, r.web.loads)
	}
	if err := newStageHost(r.q.post, nil, &r.web).ShowView(v); !errors.Is(err, errStarting) {
		t.Errorf("before the start: %v", err)
	}
	r.allowPages(true)
	r.web.why, r.web.err = "it isn't installed", errors.New("it isn't installed")
	if err := r.host.ShowView(v); err == nil || r.host.HTMLStatus() != "it isn't installed" {
		t.Errorf("without an engine: %v, status %q", err, r.host.HTMLStatus())
	}
	r.web = fakeEngine{}
	// Turned off after the view was taken and before it is drawn.
	if err := r.host.ShowView(v); err != nil {
		t.Fatal(err)
	}
	r.ctl.settings.AllowHTML = false
	r.settle()
	if evs := r.take(); len(r.plat.wins) != 0 || len(evs) != 1 || evs[0].Kind != core.ViewClosed {
		t.Errorf("a page turned off meanwhile made %d windows and sent %+v", len(r.plat.wins), evs)
	}
}

func TestPageInItsView(t *testing.T) {
	for _, mode := range []core.ViewMode{core.ViewFullscreen, core.ViewWindow, core.ViewPanel} {
		r := newStageRig(t)
		r.allowPages(true)
		w := r.show(t, pageView(mode))
		n, p := r.view(0), w.page
		if !w.html || p == nil || p.o.HTML != "<p>hello" || p.o.Assets != "/files" || p.o.Keys != (mode != core.ViewPanel) {
			t.Fatalf("%s: window %+v, page %+v", mode, w.html, p)
		}
		// The bar stays out of the page's reach, and the page has the rest.
		if !p.shown || p.at.y0 != n.sc.dev(n.bar) || p.at.y0 < 8 || p.at.x0 != 0 || p.at.x1 != n.dw || p.at.y1 != n.dh {
			t.Errorf("%s: the page is at %+v of %d×%d, shown %t", mode, p.at, n.dw, n.dh, p.shown)
		}
		if mode == core.ViewPanel && n.port.H != kit.PanelPageH {
			t.Errorf("a panel's page is %d high", n.port.H)
		}
		// Keys typed in the bar are nobody's, except Esc.
		for _, k := range []string{"left", "a", keyTab, keyPageDown} {
			r.key(w, k, false)
		}
		if evs := r.take(); len(evs) != 0 {
			t.Errorf("%s: keys sent %+v", mode, evs)
		}
		p.o.Message(`{"a":1}`)
		r.host.PostToView("p", "v", `[1]`)
		r.host.PostToView("q", "v", `[2]`)
		r.host.PostToView("p", "w", `[3]`)
		r.settle()
		if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewMessage || evs[0].Data != `{"a":1}` || evs[0].Columns != 1 {
			t.Errorf("%s: a message sent %+v", mode, evs)
		}
		if !slices.Equal(p.posts, []string{`[1]`}) {
			t.Errorf("%s: the page was handed %q", mode, p.posts)
		}
		r.clock.advance(1)
		p.o.Escape(true)
		r.settle()
		if evs := r.take(); len(evs) != 0 || p.gone {
			t.Errorf("%s: an Esc still held from before sent %+v", mode, evs)
		}
		p.o.Escape(false)
		r.settle()
		if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewClosed || !p.gone {
			t.Errorf("%s: Esc in the page sent %+v, page ended %t", mode, evs, p.gone)
		}
		p.o.Message("1")
		if evs := r.take(); len(evs) != 0 {
			t.Errorf("%s: a closed page sent %+v", mode, evs)
		}
	}
}

func TestPageStaysWhenOnlyTheTitleChanges(t *testing.T) {
	r := newStageRig(t)
	r.allowPages(true)
	v := pageView(core.ViewWindow)
	w := r.show(t, v)
	v.Title = "Another"
	r.show(t, v)
	if w.page.loads != 0 || w.title != "Another" {
		t.Errorf("a new title loaded the page %d times", w.page.loads)
	}
	v.HTML = "<p>other"
	r.show(t, v)
	if w.page.loads != 1 || w.page.o.HTML != "<p>other" || len(r.plat.wins) != 1 {
		t.Errorf("a new page: %d loads, %d windows", w.page.loads, len(r.plat.wins))
	}
	// Blocks need a window of the other kind, and a page again one of its own.
	if b := r.show(t, gridView(core.ViewWindow, 2)); b == w || b.html || !w.page.gone || len(r.host.views.open) != 1 {
		t.Error("blocks took the place of a page in its window")
	}
	if b := r.show(t, v); !b.html || len(r.host.views.open) != 1 {
		t.Error("a page took the place of blocks in their window")
	}
	if evs := r.take(); len(evs) != 0 {
		t.Errorf("replacing sent %+v", evs)
	}
}

func TestPageThatStops(t *testing.T) {
	r := newStageRig(t)
	r.allowPages(true)
	w := r.show(t, pageView(core.ViewFullscreen))
	words := func() int { return len(r.view(0).body.inks) }
	if words() != 0 {
		t.Error("something is written where the page is")
	}
	for _, s := range []page.State{page.Hung, page.Failed, page.Flooded} {
		w.page.became(s)
		r.settle()
		if w.page.shown || words() == 0 {
			t.Errorf("state %d: page shown %t, %d words", s, w.page.shown, words())
		}
	}
	w.page.became(page.Working)
	r.settle()
	if !w.page.shown || words() != 0 {
		t.Error("a page that answers again stays hidden")
	}
	r.plat.noPage = errors.New("no page")
	broken := pageView(core.ViewWindow)
	r.show(t, broken)
	if words() == 0 || len(r.take()) != 0 {
		t.Error("a page that can't start isn't said")
	}
}

func TestPagesCloseWhenTurnedOff(t *testing.T) {
	r := newStageRig(t)
	r.allowPages(true)
	w := r.show(t, pageView(core.ViewWindow))
	blocks := gridView(core.ViewPanel, 2)
	blocks.Plugin = "q"
	r.show(t, blocks)
	r.allowPages(false)
	if evs := r.take(); !w.page.gone || len(evs) != 1 || evs[0].Kind != core.ViewClosed || evs[0].Plugin != "p" || len(r.host.views.open) != 1 {
		t.Errorf("turned off: page ended %t, sent %+v, %d views left", w.page.gone, evs, len(r.host.views.open))
	}
}

func TestPageMenusGiveWayToTheHUD(t *testing.T) {
	r := newStageRig(t)
	r.allowPages(true)
	w := r.show(t, pageView(core.ViewWindow))
	r.plat.prompt = true
	r.settle()
	if !w.page.held {
		t.Error("a menu may lie over the prompt")
	}
	other := pageView(core.ViewWindow)
	other.Plugin = "q"
	if n := r.show(t, other); !n.page.held {
		t.Error("a new page may open a menu over the prompt")
	}
	r.plat.prompt = false
	r.settle()
	if w.page.held {
		t.Error("menus stay closed")
	}
	r.l.apply(core.Event{Kind: core.EvState, State: core.StateWaiting})
	r.settle()
	if !w.page.held {
		t.Error("a menu may lie over a question")
	}
}
