package winhud

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// blockFaces draws every rune as a solid block, half as wide as the font is high.
type blockFaces struct {
	sc     scale
	widths int
	err    error
	closed bool
}

func (f *blockFaces) scale() scale { return f.sc }

func (f *blockFaces) width(s string, fc face) (int, error) {
	f.widths++
	return len([]rune(s)) * fc.size / 2, f.err
}

func (f *blockFaces) draw(m mask, s string, fc face) error {
	for i, r := range []rune(s) {
		if r == ' ' {
			continue
		}
		for y := m.h / 4; y < m.h*3/4; y++ {
			for x := f.sc.dev(i*fc.size/2) + 1; x < min(m.w, f.sc.dev((i+1)*fc.size/2)-1); x++ {
				m.cov[y*m.w+x] = 0xff
			}
		}
	}
	return f.err
}

func (f *blockFaces) close() error { f.closed = true; return nil }

// viewSurface is a view's window: the loop's fake one, with what only a view has.
type viewSurface struct {
	loopSurface
	html   bool
	page   *fakePage
	noPage error
	mode   core.ViewMode
	sink   viewSink
	at     pxRect
	title  string
	light  bool
	keys   bool
	keyLog []bool
	who    keyboardAt // who has the keyboard
	draws  []pxRect
	cv     canvas
	failAt error
}

func (s *viewSurface) open(at pxRect) error { s.at = at; return nil }

func (s *viewSurface) draw(c *canvas, x, y int, dirty pxRect) error {
	if s.failAt != nil {
		return s.failAt
	}
	if err := s.loopSurface.present(c, x, y); err != nil {
		return err
	}
	s.draws = append(s.draws, dirty)
	s.cv = canvas{pix: s.pix, w: c.w, h: c.h}
	return nil
}

func (s *viewSurface) setTitle(t string) error { s.title = t; return nil }
func (s *viewSurface) setLight(on bool)        { s.light = on }
func (s *viewSurface) holdKeys(on bool) error {
	s.keys = on
	s.keyLog = append(s.keyLog, on)
	return nil
}

func (s *viewSurface) keyboard() keyboardAt { return s.who }

func (s *viewSurface) at2(x, y int) style.RGB {
	p := s.cv.pix[(y*s.cv.w+x)*4:]
	return style.RGB{R: p[2], G: p[1], B: p[0]}
}

type stagePlatFake struct {
	*loopPlatformFake
	wins    []*viewSurface
	fonts   []*blockFaces
	current int
	appear  viewLook
	prompt  bool
	noView  error
	esc     fakeEsc
	noPage  error
}

func (p *stagePlatFake) inUse([]screen) int { return p.current }
func (p *stagePlatFake) look() viewLook     { return p.appear }
func (p *stagePlatFake) typing() bool       { return p.prompt }

func (p *stagePlatFake) watchEsc(notify func()) handWatch {
	p.esc.notify = notify
	return &p.esc
}

func (p *stagePlatFake) keysAt(uintptr) (keyboardAt, bool) { return p.esc.keys, p.esc.known }

func (p *stagePlatFake) newView(mode core.ViewMode, html bool, in viewSink) (viewWindow, error) {
	if p.noView != nil {
		return nil, p.noView
	}
	w := &viewSurface{mode: mode, html: html, noPage: p.noPage, sink: in}
	w.log = &p.log
	p.wins = append(p.wins, w)
	return w, nil
}

func (p *stagePlatFake) newFaces(sc scale) (faces, error) {
	f := &blockFaces{sc: sc}
	p.fonts = append(p.fonts, f)
	return f, nil
}

// viewOverlay is the loop's overlay fake, taking views' windows too.
type viewOverlay struct{ *loopOverlayFake }

func (o viewOverlay) register(role surfaceRole, ops surfaceOps) (intent, error) {
	if v, ok := ops.(*viewSurface); ok {
		return o.loopOverlayFake.register(role, &v.loopSurface)
	}
	return o.loopOverlayFake.register(role, ops)
}

// stageRig is the whole HUD loop with a stage, over fakes. Posted work runs when settled.
type stageRig struct {
	*loopRig
	plat   *stagePlatFake
	host   *stageHost
	web    fakeEngine
	q      *uiQueue
	events []core.ViewEvent
}

func newStageRig(t testing.TB) *stageRig {
	t.Helper()
	r := &stageRig{loopRig: newLoopRig(t, core.Status{State: core.StateIdle}), q: newUIQueue()}
	r.l.ov = viewOverlay{r.ov}
	r.plat = &stagePlatFake{loopPlatformFake: r.loopRig.plat}
	r.host = newStageHost(r.q.post, nil, &r.web)
	r.host.SetViewEvents(func(ev core.ViewEvent) { r.events = append(r.events, ev) })
	r.l.startViews(r.host, r.plat)
	return r
}

func (r *stageRig) settle() {
	r.q.drain()
	r.l.settle()
}

func (r *stageRig) show(t testing.TB, v core.View) *viewSurface {
	t.Helper()
	if err := r.host.ShowView(v); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.noFailures(t)
	if len(r.plat.wins) == 0 {
		t.Fatal("no window was made")
	}
	return r.plat.wins[len(r.plat.wins)-1]
}

func (r *stageRig) view(i int) *nativeView { return r.host.views.open[i] }

// until settles until ok, for work on the image workers.
func (r *stageRig) until(t testing.TB, what string, ok func() bool) {
	t.Helper()
	// Long: a large picture under the race detector took a slow Mac over six seconds.
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); {
		r.settle()
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

func (r *stageRig) key(w *viewSurface, name string, repeat bool) {
	w.sink(viewInput{kind: viewKey, key: name, repeat: repeat, at: r.plat.stamp()})
	r.settle()
}

func (r *stageRig) mouse(w *viewSurface, k viewInputKind, x, y int) {
	w.sink(viewInput{kind: k, x: x, y: y, at: r.plat.stamp()})
	r.settle()
}

func (r *stageRig) clickAt(w *viewSurface, x, y int) {
	r.mouse(w, viewDown, x, y)
	r.mouse(w, viewUp, x, y)
}

// middle is the centre of a body rectangle in device pixels.
func middle(n *nativeView, b layout.Rect) (x, y int) {
	return n.sc.dev(b.X + b.W/2), n.sc.dev(b.Y+b.H/2) + n.sc.dev(n.port.Y) - n.off
}

func (r *stageRig) take() []core.ViewEvent {
	out := r.events
	r.events = nil
	return out
}

func writePNG(t testing.TB, name string, w, h int, c color.Color) string {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, c)
		}
	}
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, m); err != nil {
		t.Fatal(err)
	}
	return p
}

func cardsOf(n int) []core.ViewItem {
	out := make([]core.ViewItem, n)
	for i := range out {
		out[i] = core.ViewItem{Kind: core.ItemText, Title: fmt.Sprintf("Card %d", i+1), Text: "Some words"}
	}
	return out
}

func gridView(mode core.ViewMode, n int) core.View {
	return core.View{Plugin: "p", ID: "v", Title: "Cards", Mode: mode, Layout: core.LayoutGrid, Items: cardsOf(n), Index: 1}
}

func TestStageEveryBlockEverywhere(t *testing.T) {
	pic := writePNG(t, "a.png", 300, 200, color.NRGBA{R: 200, A: 255})
	inner := []core.ViewItem{
		{Kind: core.ItemButton, Text: "Go", ID: "go"}, {Kind: core.ItemButton, Text: "Off"},
		{Kind: core.ItemProgress, Title: "Copying", Value: 0.4, Caption: "slowly"}, {Kind: core.ItemProgress, Value: -1},
		{Kind: core.ItemCode, Text: "a\tb\n\nc"}, {Kind: core.ItemDivider}, {Kind: core.ItemImage, Path: pic},
	}
	all := []core.ViewItem{
		{Kind: core.ItemHeading, Text: "Heading", Tone: "ok"}, {Kind: core.ItemText, Text: strings.Repeat("words ", 60), Caption: "c", Tone: "warn"},
		{Kind: core.ItemCode, Title: "t", Text: "x := 1"}, {Kind: core.ItemStat, Title: "Speed", Text: "42", Tone: "accent"},
		{Kind: core.ItemDivider}, {Kind: core.ItemImage, Path: pic, Title: "A", Caption: "B"},
		{Kind: core.ItemButton, Text: "Do it", ID: "do", Tone: "accent"}, {Kind: core.ItemProgress, Title: "P", Value: 1},
		{Kind: core.ItemRow, Items: inner}, {Kind: core.ItemColumn, Items: inner},
		{Kind: core.ItemCard, ID: "card", Title: "Card", Caption: "under", Items: []core.ViewItem{{Kind: core.ItemRow, Items: inner}}},
	}
	for _, dpi := range []int{96, 144, 192} {
		for _, mode := range []core.ViewMode{core.ViewFullscreen, core.ViewWindow, core.ViewPanel} {
			for _, lay := range []core.ViewLayout{core.LayoutSlides, core.LayoutGrid, core.LayoutStack} {
				r := newStageRig(t)
				r.plat.ss = []screen{loopScreen(t, dpi)}
				v := core.View{Plugin: "p", ID: "v", Title: "T", Subtitle: "s", Hint: "Say next", Mode: mode, Layout: lay, Items: all}
				for i := range all {
					v.Index = i + 1
					w := r.show(t, v)
					n := r.view(0)
					if !w.visible || w.cv.w != n.dw || w.cv.h != n.dh {
						t.Fatalf("%v %v %v item %d: visible %v, %d×%d of %d×%d", dpi, mode, lay, i, w.visible, w.cv.w, w.cv.h, n.dw, n.dh)
					}
					// Nothing of the body lies outside the width, and every mark has a size.
					for _, k := range n.body.inks {
						if k.box.X < 0 || k.box.X+k.box.W > n.w || k.box.W <= 0 || k.box.H <= 0 {
							t.Fatalf("%v %v %v item %d: a mark at %+v in %d", dpi, mode, lay, i, k.box, n.w)
						}
					}
					if len(r.plat.wins) != 1 {
						t.Fatalf("an update made another window")
					}
				}
				if len(r.events) > 0 {
					t.Fatalf("events without a user: %+v", r.events)
				}
			}
		}
	}
}

func TestStagePlacesEachMode(t *testing.T) {
	r := newStageRig(t)
	full := r.show(t, gridView(core.ViewFullscreen, 3))
	if full.x != 0 || full.y != 0 || full.w != 1920 || full.h != 1080 {
		t.Errorf("the full screen is %d×%d at %d,%d", full.w, full.h, full.x, full.y)
	}
	if !full.keys {
		t.Error("a full screen does not hold the keyboard")
	}
	v := gridView(core.ViewPanel, 2)
	v.Plugin = "q"
	panel := r.show(t, v)
	// The HUD is at the top, so a panel hangs in the lower right corner of the work area.
	if panel.w != kit.PanelW || panel.x != 1920-16-kit.PanelW || panel.y+panel.h != 1040-16 {
		t.Errorf("the panel is %d×%d at %d,%d", panel.w, panel.h, panel.x, panel.y)
	}
	if len(panel.keyLog) > 0 {
		t.Error("a panel was told about the keyboard")
	}
	if a := panel.cv.pix[3]; a != 0 {
		t.Errorf("the panel's corner has alpha %d", a)
	}
	v.Plugin = "r"
	second := r.show(t, v)
	if second.y+second.h != panel.y-12 {
		t.Errorf("the second panel ends at %d, the first starts at %d", second.y+second.h, panel.y)
	}
	s := r.ctl.settings
	s.HUDEdge = core.HUDBottom
	r.ctl.settings = s
	r.event(core.Event{Kind: core.EvSettings})
	if panel.y != 16 || second.y != 16+panel.h+12 {
		t.Errorf("with the HUD below, panels are at %d and %d", panel.y, second.y)
	}
	r.host.CloseView("q", "v")
	r.settle()
	if second.y != 16 || !panel.destroyed || panel.visible && !panel.destroyed {
		t.Errorf("after the first closed the second is at %d", second.y)
	}
	if len(r.events) > 0 {
		t.Errorf("a plugin's own close told it %+v", r.events)
	}
	v.Plugin, v.Mode = "s", core.ViewWindow
	win := r.show(t, v)
	if win.at.w() != kit.WindowW || win.at.h() != kit.WindowH || win.title != "Cards" || !win.keys {
		t.Errorf("the window opens at %v titled %q, keys %v", win.at, win.title, win.keys)
	}
}

func TestStageFollowsTheMonitorInUse(t *testing.T) {
	r := newStageRig(t)
	two := screen{d: display{Dev: pxRect{1920, 0, 5760, 2160}, Sc: mustScale(t, 192)}, work: pxRect{1920, 0, 5760, 2080}}
	two.d.Out.Name = "two"
	r.plat.ss = append(r.plat.ss, two)
	r.plat.current = 1
	w := r.show(t, gridView(core.ViewFullscreen, 3))
	if w.x != 1920 || w.w != 3840 || w.h != 2160 || r.view(0).w != 1920 {
		t.Fatalf("it is %d×%d at %d, %d logical", w.w, w.h, w.x, r.view(0).w)
	}
	r.plat.ss = r.plat.ss[:1]
	r.plat.current = 0
	r.l.displaysChanged()
	r.settle()
	if w.x != 0 || w.w != 1920 || len(r.plat.wins) != 1 {
		t.Errorf("without its monitor it is %d wide at %d, in %d windows", w.w, w.x, len(r.plat.wins))
	}
}

func TestStageKeys(t *testing.T) {
	r := newStageRig(t)
	w := r.show(t, gridView(core.ViewFullscreen, 30))
	cols := r.view(0).cols
	if cols < 3 {
		t.Fatalf("%d columns on a wide screen", cols)
	}
	for _, k := range []string{"left", "down", "space", "enter", "a", "?"} {
		r.key(w, k, false)
	}
	var got []string
	for _, ev := range r.take() {
		if ev.Kind != core.ViewKey || ev.Columns != cols || ev.Plugin != "p" || ev.View != "v" {
			t.Errorf("event %+v", ev)
		}
		got = append(got, ev.Key)
	}
	if want := []string{"left", "down", "space", "enter", "a", "?"}; !slices.Equal(got, want) {
		t.Errorf("keys %q, want %q", got, want)
	}
	r.key(w, "right", true)
	r.key(w, "a", true)
	r.key(w, "space", true)
	if evs := r.take(); len(evs) != 1 || evs[0].Key != "right" {
		t.Errorf("held keys sent %+v", evs)
	}
	r.key(w, keyEscape, true)
	if evs := r.take(); len(evs) != 0 || w.destroyed {
		t.Errorf("a held Esc sent %+v", evs)
	}
	r.key(w, keyEscape, false)
	if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewClosed || !w.destroyed || evs[0].Columns != cols {
		t.Errorf("Esc sent %+v, destroyed %v", evs, w.destroyed)
	}
	if !r.plat.fonts[0].closed {
		t.Error("the last view left its fonts behind")
	}
}

func TestStageMouse(t *testing.T) {
	r := newStageRig(t)
	v := gridView(core.ViewWindow, 5)
	v.Items[1] = core.ViewItem{Kind: core.ItemCard, ID: "card", Items: []core.ViewItem{{Kind: core.ItemButton, ID: "in", Text: "Inside"}}}
	w := r.show(t, v)
	n := r.view(0)
	find := func(ok func(h hit) bool) (x, y int) {
		for _, h := range n.body.hits {
			if ok(h) {
				return middle(n, h.box)
			}
		}
		t.Fatal("no such place")
		return 0, 0
	}
	r.clickAt(w, 0, 0)
	if evs := r.take(); len(evs) > 0 {
		t.Errorf("a click beside everything sent %+v", evs)
	}
	x, y := find(func(h hit) bool { return h.kind == hitPick && h.index == 3 })
	r.clickAt(w, x, y)
	if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewSelect || evs[0].Index != 3 {
		t.Errorf("a click on a card sent %+v", evs)
	}
	bx, by := find(func(h hit) bool { return h.id == "in" })
	r.clickAt(w, bx, by)
	if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewPress || evs[0].Item != "in" {
		t.Errorf("a click on a button in a card sent %+v", evs)
	}
	r.mouse(w, viewDown, bx, by)
	r.mouse(w, viewUp, x, y)
	if evs := r.take(); len(evs) > 0 {
		t.Errorf("a press let go elsewhere sent %+v", evs)
	}
	// Hovering draws the card again and nothing else.
	r.mouse(w, viewLeave, 0, 0)
	w.draws = nil
	r.mouse(w, viewMove, x, y)
	if len(w.draws) != 1 || w.draws[0].w() > n.sc.dev(n.body.hits[0].box.W+20) {
		t.Errorf("a hover drew %v", w.draws)
	}
	r.key(w, keyTab, false)
	r.key(w, "enter", false)
	r.key(w, keyTab, false)
	r.key(w, "space", false)
	if evs := r.take(); len(evs) != 2 || evs[0].Item != "card" || evs[1].Item != "in" {
		t.Errorf("Tab and Enter sent %+v", evs)
	}
	w.sink(viewInput{kind: viewCloseAsked, at: r.plat.stamp()})
	r.settle()
	if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewClosed {
		t.Errorf("the title bar's cross sent %+v", evs)
	}
}

func TestStageSlidesHaveTheirButtons(t *testing.T) {
	r := newStageRig(t)
	v := core.View{Plugin: "p", ID: "v", Title: "Trip", Mode: core.ViewFullscreen, Layout: core.LayoutSlides, Items: cardsOf(3), Index: 2}
	w := r.show(t, v)
	n := r.view(0)
	for _, c := range []struct {
		k    hitKind
		want core.ViewEvent
	}{
		{hitPrev, core.ViewEvent{Kind: core.ViewSelect, Index: 1}}, {hitNext, core.ViewEvent{Kind: core.ViewSelect, Index: 3}},
		{hitClose, core.ViewEvent{Kind: core.ViewClosed}},
	} {
		i := slices.IndexFunc(n.chrome.hits, func(h hit) bool { return h.kind == c.k })
		if i < 0 {
			t.Fatalf("no button %d", c.k)
		}
		b := n.chrome.hits[i].box
		r.clickAt(w, b.X+b.W/2, b.Y+b.H/2)
		evs := r.take()
		if len(evs) != 1 || evs[0].Kind != c.want.Kind || evs[0].Index != c.want.Index {
			t.Errorf("button %d sent %+v", c.k, evs)
		}
	}
	// The capsule hangs in the middle of the top edge: no word is drawn there.
	for _, k := range n.chrome.inks {
		if from := (n.w - kit.HUDRoom) / 2; k.box.X < from+kit.HUDRoom && k.box.X+k.box.W > from && k.box.Y < n.bar {
			t.Errorf("%+v is under the capsule", k)
		}
	}
}

// Nothing fazai injects reaches a view: a guard drops what comes during it and what was queued
// before it, and a press never spans one.
func TestStageDropsInputAroundGuards(t *testing.T) {
	r := newStageRig(t)
	w := r.show(t, gridView(core.ViewFullscreen, 3))
	n := r.view(0)
	x, y := middle(n, n.body.hits[1].box)
	r.ov.guard(true)
	r.key(w, "a", false)
	r.key(w, keyEscape, false)
	r.clickAt(w, x, y)
	if evs := r.take(); len(evs) > 0 {
		t.Fatalf("under a guard: %+v", evs)
	}
	old := r.plat.stamp()
	r.ov.guard(false)
	r.settle()
	w.sink(viewInput{kind: viewKey, key: "b", at: old})
	r.settle()
	if evs := r.take(); len(evs) > 0 {
		t.Fatalf("a key from before the guard ended: %+v", evs)
	}
	r.mouse(w, viewDown, x, y)
	r.ov.guard(true)
	r.settle()
	r.ov.guard(false)
	r.settle()
	r.mouse(w, viewUp, x, y)
	if evs := r.take(); len(evs) > 0 {
		t.Fatalf("a press across a guard: %+v", evs)
	}
	r.clickAt(w, x, y)
	if evs := r.take(); len(evs) != 1 {
		t.Fatalf("after the guard: %+v", evs)
	}
}

// While fazai types into the windows underneath, or a question waits, the keyboard is not the
// full screen's.
func TestStageGivesTheKeyboardUp(t *testing.T) {
	r := newStageRig(t)
	w := r.show(t, gridView(core.ViewFullscreen, 3))
	state := func(s core.State) {
		r.l.apply(core.Event{Kind: core.EvState, State: s})
		r.settle()
	}
	for _, s := range []core.State{core.StateThinking, core.StateActing, core.StateWaiting} {
		state(s)
		if w.keys {
			t.Errorf("%v: the view holds the keyboard", s)
		}
		r.key(w, "a", false)
		r.key(w, keyEscape, false)
		if evs := r.take(); len(evs) > 0 {
			t.Errorf("%v: keys sent %+v", s, evs)
		}
		state(core.StateIdle)
		if !w.keys {
			t.Errorf("after %v the view has no keyboard", s)
		}
	}
	r.plat.prompt = true
	r.settle()
	if w.keys {
		t.Error("the view holds the keyboard while the prompt is open")
	}
	r.plat.prompt = false
	r.settle()
	v := gridView(core.ViewFullscreen, 1)
	v.Plugin = "q"
	top := r.show(t, v)
	if w.keys || !top.keys {
		t.Errorf("two full screens: %v and %v", w.keys, top.keys)
	}
	r.key(top, keyEscape, false)
	if !w.keys {
		t.Error("the one below did not get the keyboard back")
	}
}

// One plugin has one view; a failing one closes and leaves the HUD alone.
func TestStageViewsOfPlugins(t *testing.T) {
	r := newStageRig(t)
	w := r.show(t, gridView(core.ViewWindow, 3))
	v := gridView(core.ViewWindow, 2)
	v.ID = "other"
	if r.show(t, v) != w || len(r.host.views.open) != 1 {
		t.Error("another id of a plugin opened another window")
	}
	v.Mode = core.ViewPanel
	if r.show(t, v) == w || !w.destroyed || len(r.host.views.open) != 1 {
		t.Error("another mode kept the window")
	}
	r.host.CloseView("p", "v")
	r.settle()
	if len(r.host.views.open) != 1 {
		t.Error("closing an id that is gone closed the view")
	}
	p := r.plat.wins[1]
	p.failAt = errors.New("no pixels")
	v.Title = "Changed"
	if err := r.host.ShowView(v); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.noFailures(t)
	if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewClosed || !p.destroyed {
		t.Errorf("a view that failed sent %+v", evs)
	}
	r.plat.noView = errors.New("no window")
	if err := r.host.ShowView(v); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.noFailures(t)
	if evs := r.take(); len(evs) != 1 || evs[0].Kind != core.ViewClosed || evs[0].View != "other" {
		t.Errorf("a view that never opened sent %+v", evs)
	}
}

func TestStageTakesNothingWhenItCannotDraw(t *testing.T) {
	r := newStageRig(t)
	broken := newStageHost(r.q.post, errors.New("no overlay"), &r.web)
	for _, v := range []core.View{gridView(core.ViewPanel, 1), {Plugin: "p", ID: "v", HTML: "<p>"}} {
		if err := broken.ShowView(v); err == nil || broken.HTMLStatus() != "no overlay" {
			t.Errorf("without an overlay: %v", err)
		}
	}
	r.q.stop()
	if err := r.host.ShowView(gridView(core.ViewPanel, 1)); err == nil {
		t.Error("a view was taken after the end")
	}
}

func TestStageSameViewDrawsNothing(t *testing.T) {
	r := newStageRig(t)
	v := gridView(core.ViewWindow, 40)
	w := r.show(t, v)
	n, f := len(w.draws), r.plat.fonts[0]
	measured := f.widths
	r.show(t, v)
	if len(w.draws) != n {
		t.Errorf("the same view drew %d more times", len(w.draws)-n)
	}
	v.Items[3].Title = "New name"
	r.show(t, v)
	if len(w.draws) != n+1 || f.widths-measured > 20 {
		t.Errorf("one title: %d draws, %d measurements", len(w.draws)-n, f.widths-measured)
	}
}

func TestStageScrollsToTheItem(t *testing.T) {
	r := newStageRig(t)
	v := gridView(core.ViewWindow, 60)
	v.Index = 40
	r.show(t, v)
	n := r.view(0)
	inSight := func(i int) bool {
		s := n.spans[i-1]
		return n.sc.dev(s[0]) >= n.off && n.sc.dev(s[1]) <= n.off+n.sc.dev(n.port.H)
	}
	if !inSight(40) || n.off == 0 {
		t.Fatalf("it opens at %d", n.off)
	}
	v.Index = 1
	r.show(t, v)
	if inSight(1) || !r.plat.timerOn {
		t.Fatal("it jumped instead of gliding")
	}
	for range 30 {
		r.clock.advance(16 * time.Millisecond)
		r.l.timer()
		r.settle()
	}
	if !inSight(1) || n.glide.on {
		t.Fatalf("it ended at %d", n.off)
	}
	r.plat.appear.reduced = true
	r.plat.wins[0].sink(viewInput{kind: viewLooks})
	v.Index = 60
	r.show(t, v)
	if !inSight(60) {
		t.Error("with reduced motion it still glides")
	}
	// The user's own scrolling is kept while other things change.
	r.plat.wins[0].sink(viewInput{kind: viewWheel, wheel: 100, at: r.plat.stamp()})
	r.settle()
	v.Items[0].Title = "x"
	r.show(t, v)
	if n.off != 0 {
		t.Errorf("an update scrolled the user to %d", n.off)
	}
}

func TestStageLightWindows(t *testing.T) {
	r := newStageRig(t)
	r.plat.appear.light = true
	w := r.show(t, gridView(core.ViewWindow, 1))
	if got := w.at2(0, 0); got != style.Light.Base || !w.light {
		t.Errorf("a window on a light desktop is %v", got)
	}
	v := gridView(core.ViewFullscreen, 1)
	v.Plugin = "q"
	if got := r.show(t, v).at2(0, 0); got != style.Dark.Base {
		t.Errorf("a full screen is %v", got)
	}
	r.ctl.settings.Theme = core.ThemeDark
	r.event(core.Event{Kind: core.EvSettings})
	if got := w.at2(0, 0); got != style.Dark.Base || w.light {
		t.Errorf("a window with the dark theme is %v", got)
	}
}

func TestStagePictures(t *testing.T) {
	red := writePNG(t, "red.png", 1600, 1000, color.NRGBA{R: 255, A: 255})
	tiny := writePNG(t, "tiny.png", 10, 10, color.NRGBA{B: 255, A: 255})
	clear := writePNG(t, "clear.png", 1600, 1000, color.NRGBA{})
	v := core.View{Plugin: "p", ID: "v", Mode: core.ViewFullscreen, Layout: core.LayoutSlides, Items: []core.ViewItem{
		{Kind: core.ItemImage, Path: red}, {Kind: core.ItemImage, Path: tiny}, {Kind: core.ItemImage, Path: clear},
		{Kind: core.ItemImage, Path: filepath.Join(t.TempDir(), "none.png")},
	}}
	r := newStageRig(t)
	w := r.show(t, v)
	mid := func() style.RGB { return w.at2(w.cv.w/2, w.cv.h/2) }
	r.until(t, "the red picture", func() bool { return mid() == style.RGB{R: 255} })
	n := r.view(0)
	// Contained in its room, whole and centred.
	room := n.sc.rect(n.port)
	h := room.h()
	wide := h * 16 / 10
	if w.at2(960-wide/2+2, 540) != (style.RGB{R: 255}) || w.at2(960-wide/2-3, 540) != style.Dark.Base {
		t.Error("the picture does not end where it should")
	}
	v.Index = 2
	r.show(t, v)
	r.until(t, "the tiny one", func() bool { return n.pics[slideSlot].done })
	y := room.y0 + h/2
	if w.at2(960, y) != (style.RGB{B: 255}) || w.at2(960+18, y) != (style.RGB{B: 255}) || w.at2(960+22, y) != style.Dark.Base {
		t.Error("a tiny picture is not four times its size")
	}
	v.Index = 3
	r.show(t, v)
	r.until(t, "the see-through one", func() bool { return n.pics[slideSlot].done })
	if g := mid(); g.R != 0x76 && g.R != 0x82 {
		t.Errorf("a see-through picture shows %v", g)
	}
	v.Index = 4
	r.show(t, v)
	r.until(t, "the missing one", func() bool { return n.pics[slideSlot].done })
	if n.pics[slideSlot].pic.Err == nil || w.at2(3, 3) != style.Dark.Base {
		t.Error("a missing picture is not said to be missing")
	}
	if pix := slices.IndexFunc(n.t.sortedMasks(), func(s string) bool { return strings.Contains(s, "This image isn't there") }); pix < 0 {
		t.Error("nothing says the picture is missing")
	}
}

func (t *typesetter) sortedMasks() []string {
	var out []string
	for k := range t.masks {
		out = append(out, k.s)
	}
	slices.Sort(out)
	return out
}

// The picture before stays for a moment, never for long: then a word says one is being opened.
func TestStageSlowPicture(t *testing.T) {
	red := writePNG(t, "red.png", 400, 400, color.NRGBA{R: 255, A: 255})
	r := newStageRig(t)
	v := core.View{Plugin: "p", ID: "v", Mode: core.ViewWindow, Layout: core.LayoutSlides, Items: []core.ViewItem{{Kind: core.ItemImage, Path: red}}}
	w := r.show(t, v)
	n := r.view(0)
	r.until(t, "the picture", func() bool { return n.pics[slideSlot].done })
	// Nothing decoded comes back from here on.
	r.host.views.images.Close()
	v.Items[0].Path += "2"
	r.show(t, v)
	room := n.sc.rect(n.port)
	x, y := (room.x0+room.x1)/2, (room.y0+room.y1)/2
	if w.at2(x, y) != (style.RGB{R: 255}) || !r.plat.timerOn {
		t.Fatal("the picture before went at once")
	}
	r.clock.advance(slowImage)
	r.l.timer()
	r.settle()
	if !n.pics[slideSlot].slow || w.at2(room.x0+room.w()/2, room.y0+10) != style.Dark.Base {
		t.Error("an old picture still stands for the new one")
	}
}

func TestStageMeterMoves(t *testing.T) {
	r := newStageRig(t)
	v := core.View{Plugin: "p", ID: "v", Mode: core.ViewPanel, Layout: core.LayoutStack, Items: []core.ViewItem{{Kind: core.ItemProgress, Title: "Working", Value: -1}}}
	w := r.show(t, v)
	w.draws = nil
	for range 5 {
		r.clock.advance(meterFrame)
		r.l.timer()
		r.settle()
	}
	if len(w.draws) != 5 || w.draws[0].h() > 24 || !r.plat.timerOn {
		t.Errorf("an unknown amount drew %v", w.draws)
	}
	v.Items[0].Value = 0.5
	r.show(t, v)
	w.draws = nil
	r.clock.advance(time.Second)
	r.settle()
	if len(w.draws) != 0 {
		t.Error("a known amount keeps drawing")
	}
}

// Text a plugin sends is drawn as it is, with what would draw nothing made visible.
func TestStageTextIsPlain(t *testing.T) {
	r := newStageRig(t)
	v := core.View{Plugin: "p", ID: "v", Title: "a\u202eb", Mode: core.ViewFullscreen, Layout: core.LayoutStack, Items: []core.ViewItem{
		{Kind: core.ItemText, Text: "<b>bold</b> zero\u200bwidth"}, {Kind: core.ItemButton, ID: "x", Text: "O\u2066K"},
	}}
	r.show(t, v)
	n := r.view(0)
	drawn := strings.Join(n.t.sortedMasks(), "\n")
	if !strings.Contains(drawn, "<b>bold</b> zero\ufffdwidth") || !strings.Contains(drawn, "a\ufffdb") || !strings.Contains(drawn, "O\ufffdK") {
		t.Errorf("drawn:\n%s", drawn)
	}
}

// The colors are resolved the way the GTK stylesheet's are.
func TestViewColorsAreTheStylesheets(t *testing.T) {
	css := style.StageCSS()
	hex := func(c style.RGB) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	for _, light := range []bool{false, true} {
		c := colorsFor(light)
		for _, col := range []style.RGB{c.base, c.card, c.hover, c.hairline, c.edge, c.text, c.muted, c.accent, c.accentText, c.primary, c.primaryHover, c.primaryInk, c.ok, c.warn} {
			if !strings.Contains(strings.ToLower(css), hex(col)) {
				t.Errorf("light %v: %s is not in the stylesheet", light, hex(col))
			}
		}
	}
}

func TestWrapKeepsEveryWord(t *testing.T) {
	ts := newTypesetter(&blockFaces{sc: mustScale(t, 96)})
	f := face{size: 20, weight: 400}
	for _, s := range []string{"one two three four five", "a\n\nb", "supercalifragilistic", "tab\there"} {
		for w := 30; w < 300; w += 7 {
			got := strings.Join(ts.wrap(s, f, w, 0), "")
			flat := func(s string) string { return strings.NewReplacer(" ", "", "\n", "", "\t", "").Replace(s) }
			if flat(got) != flat(s) {
				t.Fatalf("%q in %d: %q", s, w, got)
			}
			for _, l := range ts.wrap(s, f, w, 2) {
				if ts.width(l, f) > w {
					t.Fatalf("%q is wider than %d", l, w)
				}
			}
		}
	}
	if got := ts.wrap("one two three", f, 60, 1); len(got) != 1 || !strings.HasSuffix(got[0], "…") {
		t.Errorf("cut to one line: %q", got)
	}
	if got := ts.wrap("one two", f, 70, 1); len(got) != 1 || strings.Contains(got[0], "…") {
		t.Errorf("what fits was cut: %q", got)
	}
}

// viewsFake is a stage that wants its next step at a set time.
type viewsFake struct {
	next   time.Time
	steps  int
	closed bool
}

func (v *viewsFake) step(time.Time) time.Time { v.steps++; return v.next }
func (v *viewsFake) settings(core.Settings)   {}
func (v *viewsFake) displaysChanged()         {}
func (v *viewsFake) turned(core.Event)        {}
func (v *viewsFake) close()                   { v.closed = true }

func TestLoopTimerServesViews(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateIdle})
	v := &viewsFake{next: r.clock.now().Add(400 * time.Millisecond)}
	r.l.views = v
	r.l.dirty = true
	r.l.settle()
	if v.steps == 0 || r.l.armed.After(v.next) || r.l.armed.IsZero() {
		t.Fatalf("%d steps, armed for %v, the views want %v", v.steps, r.l.armed, v.next)
	}
	steps := v.steps
	r.clock.advance(100 * time.Millisecond)
	if r.l.armed.After(r.clock.now()) {
		r.l.late()
		if v.steps != steps {
			t.Error("a deadline ran before its time")
		}
	}
	r.clock.advance(time.Second)
	v.next = time.Time{}
	r.l.late()
	r.l.settle()
	if v.steps == steps {
		t.Error("a late deadline did not run")
	}
	if err := r.l.close(); err != nil || !v.closed {
		t.Errorf("closing the loop: %v, views closed %t", err, v.closed)
	}
}
