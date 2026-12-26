//go:build linux

package ui

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
)

// spyStage records what the host asks of the real stage.
type spyStage struct {
	log  []string
	fail error
}

func (s *spyStage) add(f string, a ...any) { s.log = append(s.log, fmt.Sprintf(f, a...)) }

func (s *spyStage) Show(v core.View) error {
	s.add("show %s %d %s", v.ID, v.Index, v.HTML)
	return s.fail
}
func (s *spyStage) CloseView(_, id string)  { s.add("close %s", id) }
func (s *spyStage) Post(_, id, data string) { s.add("post %s %s", id, data) }
func (s *spyStage) ClosePages()             { s.add("close pages") }
func (s *spyStage) SetLight(bool)           {}
func (s *spyStage) SetReduced(bool)         {}
func (s *spyStage) SetEdge(core.HUDEdge)    {}
func (s *spyStage) SetHUDKeys(on bool)      { s.add("hud keys %v", on) }
func (s *spyStage) SetBusy(on bool)         { s.add("busy %v", on) }
func (s *spyStage) Close()                  { s.add("shutdown") }
func (s *spyStage) took() []string          { l := s.log; s.log = nil; return l }

type hostRig struct {
	*stageHost
	spy    *spyStage
	queue  []func()
	down   bool
	events []core.ViewEvent
	ctl    *fake.Controller
}

func newHostRig() *hostRig {
	r := &hostRig{spy: &spyStage{}, ctl: fake.New()}
	r.stageHost = newStageHost(func(fn func()) bool {
		if r.down {
			return false
		}
		r.queue = append(r.queue, fn)
		return true
	}, nil)
	r.loadPages = func() error { return nil }
	r.build = func(func(core.ViewEvent)) (viewStage, error) { return r.spy, nil }
	r.SetViewEvents(func(ev core.ViewEvent) { r.events = append(r.events, ev) })
	return r
}

func (r *hostRig) run() {
	for len(r.queue) > 0 {
		fn := r.queue[0]
		r.queue = r.queue[1:]
		fn()
	}
}

func view(id string, index int) core.View { return core.View{Plugin: "p", ID: id, Index: index} }

func TestStageHostDrawsOnlyTheLatest(t *testing.T) {
	r := newHostRig()
	for i := range 100 {
		if err := r.ShowView(view("a", i)); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.queue) != 1 {
		t.Fatalf("%d calls are waiting, want 1", len(r.queue))
	}
	r.PostToView("p", "a", "1")
	r.CloseView("p", "a")
	if err := r.ShowView(view("a", 7)); err != nil {
		t.Fatal(err)
	}
	r.start(r.ctl, core.StateActing)
	r.run()
	want := []string{"hud keys false", "busy true", "show a 99 ", "post a 1", "close a", "show a 7 "}
	if got := r.spy.took(); !slices.Equal(got, want) {
		t.Errorf("the stage saw %q, want %q", got, want)
	}
}

func TestStageHostKeepsItsOwnCopy(t *testing.T) {
	r := newHostRig()
	r.start(r.ctl, core.StateIdle)
	var drawn core.View
	r.build = func(func(core.ViewEvent)) (viewStage, error) { return &copyStage{spyStage: r.spy, got: &drawn}, nil }
	v := core.View{Plugin: "p", ID: "a", Items: []core.ViewItem{{Text: "before"}}}
	if err := r.ShowView(v); err != nil {
		t.Fatal(err)
	}
	v.Items[0].Text = "after"
	r.run()
	if drawn.Items[0].Text != "before" {
		t.Error("the caller changed a view that was already shown")
	}
}

type copyStage struct {
	*spyStage
	got *core.View
}

func (s *copyStage) Show(v core.View) error { *s.got = v; return nil }

func TestStageHostReportsWhatItCantDraw(t *testing.T) {
	r := newHostRig()
	r.start(r.ctl, core.StateIdle)
	r.spy.fail = errors.New("no")
	if err := r.ShowView(view("a", 1)); err != nil {
		t.Fatal(err)
	}
	r.run()
	want := core.ViewEvent{Plugin: "p", View: "a", Kind: core.ViewClosed, Columns: 1}
	if len(r.events) != 1 || r.events[0] != want {
		t.Errorf("events %+v, want %+v", r.events, want)
	}
}

func TestStageHostAfterShutdown(t *testing.T) {
	r := newHostRig()
	r.start(r.ctl, core.StateIdle)
	if err := r.ShowView(view("a", 1)); err != nil {
		t.Fatal(err)
	}
	r.run()
	r.close()
	r.spy.took()
	r.CloseView("p", "a")
	r.PostToView("p", "a", "1")
	r.run()
	r.down = true
	if err := r.ShowView(view("a", 1)); !errors.Is(err, errShuttingDown) {
		t.Errorf("ShowView after shutdown: %v", err)
	}
	if got := r.spy.took(); len(got) != 0 {
		t.Errorf("a closed stage was asked for %q", got)
	}
}

func TestStageHostPages(t *testing.T) {
	r := newHostRig()
	page := core.View{Plugin: "p", ID: "a", HTML: "<p>"}
	if r.ShowView(page) == nil {
		t.Error("a page was taken before fazai runs")
	}
	r.start(r.ctl, core.StateIdle)
	if err := r.ShowView(page); !errors.Is(err, errPagesOff) {
		t.Errorf("with the setting off: %v", err)
	}
	allow := func(on bool) core.Settings {
		s := r.ctl.Settings()
		s.AllowHTML = on
		if err := r.ctl.UpdateSettings(s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	allow(true)
	missing := errors.New("not installed")
	r.loadPages = func() error { return missing }
	if err := r.ShowView(page); !errors.Is(err, missing) {
		t.Errorf("without WebKitGTK: %v", err)
	}
	r.loadPages = func() error { return nil }
	if err := r.ShowView(page); err != nil {
		t.Fatal(err)
	}
	r.run()
	r.spy.took()
	r.applySettings(allow(false))
	if got := r.spy.took(); !slices.Equal(got, []string{"close pages"}) {
		t.Errorf("turning the setting off did %q", got)
	}
	// Turned off between the call and the drawing.
	allow(true)
	if err := r.ShowView(page); err != nil {
		t.Fatal(err)
	}
	allow(false)
	r.run()
	if got := r.spy.took(); len(got) != 0 || len(r.events) != 1 || r.events[0].Kind != core.ViewClosed {
		t.Errorf("a page turned off on its way: %q, events %+v", got, r.events)
	}
}
