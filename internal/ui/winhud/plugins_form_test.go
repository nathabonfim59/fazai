package winhud

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/permtext"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// fakeRows is a window whose text is 7 wide a letter and 16 high a line.
type fakeRows struct {
	t       *testing.T
	ctls    map[int]plugins.Control
	text    map[int]string
	order   []int
	at      map[int]pxRect
	content int
	w, h    int
	offset  int
	focus_  int
	focuses []int // every time the page moved the focus
	places  int
}

func newFakeRows(t *testing.T) *fakeRows {
	return &fakeRows{t: t, ctls: map[int]plugins.Control{}, text: map[int]string{}, at: map[int]pxRect{}, w: plugWidth, h: 300}
}

func (r *fakeRows) add(id int, c plugins.Control) error {
	if _, dup := r.ctls[id]; dup || id <= 0 {
		r.t.Errorf("control %d twice", id)
	}
	r.ctls[id] = c
	return nil
}

func (r *fakeRows) remove(id int) {
	if _, ok := r.ctls[id]; !ok {
		r.t.Errorf("no control %d to remove", id)
	}
	delete(r.ctls, id)
	delete(r.at, id)
	if r.focus_ == id {
		r.focus_ = 0
	}
}

func (r *fakeRows) set(id int, c plugins.Control, text string) {
	if old, ok := r.ctls[id]; !ok || old.Kind != c.Kind {
		r.t.Errorf("control %d set as another kind, or unknown", id)
	}
	r.ctls[id], r.text[id] = c, text
}

func (r *fakeRows) arrange(ids []int, at []pxRect, content int) {
	r.order, r.content = slices.Clone(ids), content
	for i, id := range ids {
		r.at[id] = at[i]
	}
	r.places++
	r.scrollTo(r.offset)
}

func (r *fakeRows) metrics() plugMetrics {
	return plugMetrics{sc: scale{dpi: baseDPI}, line: 16, item: 20, size: func(_ plugins.Kind, s string, width int) (int, int) {
		w, h := 0, 0
		for l := range strings.SplitSeq(s, "\n") {
			n := 7 * len([]rune(l))
			w = max(w, n)
			if h += 16; width > 0 && n > width {
				h += 16 * ((n - 1) / width)
			}
		}
		return w, h
	}}
}

func (r *fakeRows) width() int       { return r.w }
func (r *fakeRows) view() (int, int) { return r.offset, r.h }
func (r *fakeRows) scrollTo(y int)   { r.offset = scrollTo(y, r.content, r.h) }
func (r *fakeRows) focused() int     { return r.focus_ }
func (r *fakeRows) focus(id int) {
	if _, ok := r.ctls[id]; !ok {
		r.t.Errorf("the focus went to %d, which isn't there", id)
	}
	r.focus_ = id
	r.focuses = append(r.focuses, id)
}

// formRig is the page over a fake window and the demo's plugins, with the test as UI thread.
type formRig struct {
	t      *testing.T
	f      *pluginForm
	r      *fakeRows
	host   *fake.Plugins
	posts  chan func()
	shut   bool // a guard holds
	turn   bool
	gen    uint64
	chosen []string
	on     func() bool // longRig: the plugin is
}

func newFormRig(t *testing.T) *formRig {
	g := &formRig{t: t, r: newFakeRows(t), host: fake.NewPlugins(), posts: make(chan func(), 64)}
	pane := plugins.NewPane(g.host, func(fn func()) bool { g.posts <- fn; return true }, func() { g.f.sync() })
	g.f = newPluginForm(pane, g.r, pluginAccess{
		open: func() bool { return !g.shut }, busy: func() bool { return g.turn },
		gate: func() (uint64, bool) { return g.gen, !g.shut },
	}, func(key string, _ plugins.Pick) { g.chosen = append(g.chosen, key) })
	g.f.sync()
	pane.Open()
	t.Cleanup(pane.Close)
	g.until("the plugins", func() bool { return g.has("gallery/row") })
	return g
}

func (g *formRig) has(key string) bool { return g.f.ids[key] != 0 }

func (g *formRig) id(key string) int {
	g.t.Helper()
	if !g.has(key) {
		g.t.Fatalf("no control %q", key)
	}
	return g.f.ids[key]
}

// until runs posted work until ok.
func (g *formRig) until(what string, ok func() bool) {
	g.t.Helper()
	deadline := time.After(5 * time.Second)
	for !ok() {
		select {
		case fn := <-g.posts:
			fn()
		case <-deadline:
			g.t.Fatalf("never happened: %s", what)
		}
	}
}

// quiet runs posted work for a moment, for what must not happen.
func (g *formRig) quiet() {
	end := time.After(30 * time.Millisecond)
	for {
		select {
		case fn := <-g.posts:
			fn()
		case <-end:
			return
		}
	}
}

func (g *formRig) press(key string, on bool) { g.f.click(g.id(key), on, true) }

func (g *formRig) info(id string) core.PluginInfo {
	for _, i := range g.host.List() {
		if i.ID == id {
			return i
		}
	}
	return core.PluginInfo{}
}

func (g *formRig) key(id int) string { return g.f.keys[id] }

func TestPluginFormFollowsThePage(t *testing.T) {
	g := newFormRig(t)
	closed := len(g.r.ctls)
	g.press("clips/row", true)
	if len(g.r.ctls) <= closed || g.r.text[g.id("clips/row")] != "▾ Clip maker" {
		t.Fatalf("the open row shows %q", g.r.text[g.id("clips/row")])
	}
	var last int
	for i, id := range g.r.order {
		if g.f.now[i].Key != g.key(id) {
			t.Fatal("the Tab order isn't the page's")
		}
		at := g.r.at[id]
		if at.x0 < 0 || at.x1 > g.r.w || at.y0 < 0 || at.y1 > g.r.content {
			t.Errorf("%s is outside the page at %+v", g.key(id), at)
		}
		last = max(last, at.y0)
	}
	overlapping(t, g)
	g.press("clips/row", false)
	if len(g.r.ctls) != closed || len(g.f.ids) != closed || len(g.f.keys) != closed {
		t.Errorf("%d controls are left of %d", len(g.r.ctls), closed)
	}
}

func overlapping(t *testing.T, g *formRig) {
	t.Helper()
	for i, a := range g.f.at {
		for j, b := range g.f.at[:i] {
			if a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1 {
				t.Errorf("%s at %+v is on %s at %+v", g.f.now[i].Key, a, g.f.now[j].Key, b)
			}
		}
	}
}

func TestPluginFormFitsAnyWidth(t *testing.T) {
	g := newFormRig(t)
	for _, id := range []string{"gallery", "steps", "clips", "timer"} {
		g.press(id+"/row", true)
	}
	g.press("clips/setting/style/open", true)
	g.press("steps/on", true)
	for _, w := range []int{plugMinWidth, 420, 520, 900} {
		g.r.w = w
		g.f.sync()
		overlapping(t, g)
		for i, at := range g.f.at {
			if at.x1 > w-plugMargin || at.w() <= 0 {
				t.Errorf("at %d %s is at %+v", w, g.f.now[i].Key, at)
			}
		}
	}
}

func TestPluginFormQuestionNeverFocusesWhatGrants(t *testing.T) {
	g := newFormRig(t)
	on := g.id("steps/on")
	g.r.focus_ = on
	g.press("steps/on", true)
	if got := g.key(g.r.focus_); got != "steps/cancel" {
		t.Fatalf("the focus is on %q", got)
	}
	g.press("steps/cancel", false)
	if g.r.focus_ != on {
		t.Errorf("after Cancel the focus is on %q", g.key(g.r.focus_))
	}
	for _, id := range g.r.focuses {
		if strings.HasSuffix(g.key(id), "/yes") {
			t.Error("the button that grants got the focus")
		}
	}

	// Nor when what had the focus goes and that button is the nearest.
	old := []plugins.Control{{Key: "gone", Kind: plugins.KindButton}, {Key: "yes", Kind: plugins.KindButton, Grants: true}, {Key: "far", Kind: plugins.KindButton}}
	next := old[1:]
	if got := heir(old, "gone", next, map[string]int{"yes": 0, "far": 1}); got != "far" {
		t.Errorf("the focus went to %q", got)
	}
}

func TestPluginFormOnlyTheUserGrants(t *testing.T) {
	g := newFormRig(t)
	g.press("steps/on", true)
	yes := g.id("steps/yes")
	refused := func(why string) {
		t.Helper()
		g.quiet()
		if g.info("steps").Enabled {
			t.Fatalf("it was turned on %s", why)
		}
	}
	g.f.click(yes, true, false)
	refused("without a click or key")
	g.shut = true
	g.f.click(yes, true, true)
	refused("while a guard held")
	g.shut = false

	g.press("gallery/row", true)
	add, folder := g.id("gallery/folders/add"), g.id("gallery/folders/path/asked/~/Designs")
	g.f.click(add, true, false)
	if len(g.chosen) != 0 {
		t.Error("a program opened the chooser")
	}
	// Taking a folder away is no grant, giving it back is.
	g.f.click(folder, false, false)
	g.until("the folder off", func() bool { return !g.info("gallery").Folders[0].On })
	g.quiet()
	g.f.click(folder, true, false)
	g.quiet()
	if g.info("gallery").Folders[0].On || g.r.ctls[folder].On {
		t.Error("a program gave a folder back, or its checkbox says so")
	}
	g.f.click(yes, true, true)
	g.until("the user's yes", func() bool { return g.info("steps").Enabled })
}

func TestPluginFormDuringATurn(t *testing.T) {
	g := newFormRig(t)
	g.press("clips/row", true)
	g.turn = true
	g.f.click(g.id("clips/setting/sound"), false, false)
	g.f.slide(g.id("clips/setting/quality"), 2, false)
	g.f.typed(g.id("clips/setting/sign"), "x")
	g.f.send(g.id("clips/setting/sign"), false)
	g.quiet()
	s := g.info("clips").Settings
	if s[0].Value != true || s[2].Value != 85.0 || s[3].Value != "" || !g.r.ctls[g.id("clips/setting/sound")].On {
		t.Errorf("a program changed settings during a turn: %v %v %q", s[0].Value, s[2].Value, s[3].Value)
	}
	g.f.click(g.id("clips/setting/sound"), false, true)
	g.until("the user's own click", func() bool { return g.info("clips").Settings[0].Value == false })
}

func TestPluginAccessOfTheChooser(t *testing.T) {
	gen, open, busy := uint64(1), true, false
	a := pluginAccess{open: func() bool { return open }, busy: func() bool { return busy }, gate: func() (uint64, bool) { return gen, open }}
	still, ok := a.chooser()
	if !ok || !still() {
		t.Fatal("a chooser can't open with nothing going on")
	}
	gen++
	if still() {
		t.Error("an answer counts though a guard came in between")
	}
	still, _ = a.chooser()
	busy = true
	if still() {
		t.Error("an answer counts though a turn began")
	}
	if _, ok := a.chooser(); ok {
		t.Error("a chooser opens during a turn")
	}
	busy, open = false, false
	if _, ok := a.chooser(); ok {
		t.Error("a chooser opens under a guard")
	}
}

func TestPluginFormChooser(t *testing.T) {
	g := newFormRig(t)
	g.press("clips/row", true)
	const add = "clips/setting/photos/add"
	g.press(add, true)
	if !slices.Equal(g.chosen, []string{add}) {
		t.Fatalf("choosers opened for %q", g.chosen)
	}
	g.f.picked(add, []string{"/srv/no"}, nil, false)
	g.quiet()
	photos := func() []string { return g.info("clips").Settings[6].Value.([]string) }
	if len(photos()) != 2 {
		t.Error("an answer that doesn't count was taken")
	}
	g.f.picked(add, []string{"/srv/yes"}, nil, true)
	g.until("the new path", func() bool { return slices.Contains(photos(), "/srv/yes") })
	g.quiet()
	g.f.picked(add, nil, errors.New("no chooser"), true)
	if !strings.Contains(g.r.text[g.id("clips/setting/photos/failure")], "didn't open") {
		t.Error("a chooser that didn't open isn't said")
	}
}

func TestPluginFormReadingAgainDisturbsNothing(t *testing.T) {
	g := newFormRig(t)
	g.press("clips/row", true)
	sign := g.id("clips/setting/sign")
	g.r.focus(sign)
	g.r.scrollTo(200)
	g.f.typed(sign, "half a na")
	focuses, places, top := len(g.r.focuses), g.r.places, g.r.offset
	kept := g.f.at[slices.Index(g.r.order, sign)].y0 - g.r.offset

	g.f.pane.Open()
	g.quiet()
	if g.r.text[sign] != "half a na" || len(g.r.focuses) != focuses || g.r.places != places || g.r.offset != top {
		t.Errorf("text %q, %d focuses, %d layouts, offset %d", g.r.text[sign], len(g.r.focuses)-focuses, g.r.places-places, g.r.offset)
	}

	// Something above it goes: what the user looks at stays where it is.
	if err := g.host.SetFolder("gallery", "~/Designs", false, false); err != nil {
		t.Fatal(err)
	}
	if err := g.host.SetEnabled("timer", false); err != nil {
		t.Fatal(err)
	}
	g.press("gallery/row", true)
	g.quiet()
	if now := g.f.at[slices.Index(g.r.order, sign)].y0 - g.r.offset; now != kept || g.r.focus_ != sign {
		t.Errorf("the field moved from %d to %d, the focus is on %q", kept, now, g.key(g.r.focus_))
	}
}

func TestPluginFormFocusOfWhatGoesAway(t *testing.T) {
	g := newFormRig(t)
	g.press("clips/row", true)
	path := "clips/setting/photos/path/~/Pictures/Photos"
	g.r.focus_ = g.id(path)
	g.press(path, true)
	g.until("the path gone", func() bool { return !g.has(path) })
	if got := g.key(g.r.focus_); got != "clips/setting/photos/add" {
		t.Errorf("the focus went to %q", got)
	}
	g.r.focus_ = g.id("clips/setting/quality/reset")
	g.press("clips/setting/quality/reset", true)
	if got := g.key(g.r.focus_); got != "clips/setting/quality" {
		t.Errorf("after Reset the focus is on %q", got)
	}
	// Of a choice, the option chosen gets it.
	g.press("clips/setting/shape/pick/tall", true)
	g.f.focus("clips/setting/shape/pick/wide")
	if got := g.key(g.r.focus_); got != "clips/setting/shape/pick/tall" {
		t.Errorf("the focus is on the option %q", got)
	}
}

func TestPluginTextIsCut(t *testing.T) {
	m := newFakeRows(t).metrics()
	if got := m.cut(plugins.KindButton, "Large pixels, like a game", markMenu, 100); got != "Large pixel… ▾" || len([]rune(got))*7 > 100 {
		t.Errorf("cut to %q", got)
	}
	if got := m.cut(plugins.KindText, "short", "", 100); got != "short" {
		t.Errorf("cut to %q", got)
	}
}

// Choices side by side are never cut, however long the label and hint beside them are.
func TestPluginLayoutNeverSqueezesChoices(t *testing.T) {
	long := strings.Repeat("a rather long label ", 6)
	m := (&fakeRows{}).metrics()
	for w := plugMinWidth; w <= 900; w += 20 {
		items := []plugins.Control{{Key: "l", Text: long, Fill: true}, {Key: "reset", Kind: plugins.KindQuiet, Text: "Reset"}}
		for _, c := range []string{"Landscape", "Portrait", "Square one"} {
			items = append(items, plugins.Control{Key: c, Kind: plugins.KindRadio, Text: c, Group: "g"})
		}
		out, _ := layoutLines([]plugins.Line{{Inside: true, Items: items}, {Inside: true, Items: []plugins.Control{{Key: "hint", Text: long, Fill: true}}}}, w, m)
		for i, c := range items[2:] {
			got := out[i+2]
			if need, _ := m.size(c.Kind, c.Text, 0); got.r.w() < need+m.sc.dev(plugMark) || got.text != c.Text || got.r.x1 > w {
				t.Errorf("window %d: %q got %v", w, c.Text, got)
			}
		}
	}
}

// longRig asks about a plugin with forty folders, in a small window.
func longRig(t *testing.T) *formRig {
	g := newFormRig(t)
	var places []permtext.Place
	for i := range 40 {
		places = append(places, permtext.Place{Path: fmt.Sprintf("~/Folder number %02d/with/a/long/way/down", i), Settings: i%13 == 1})
	}
	g.f.pane.Close()
	host := &oneMore{Plugins: g.host, info: core.PluginInfo{ID: "long", Name: "Long", Permissions: []string{permtext.List("Read files in ", "Read files in", "", places)}}}
	pane := plugins.NewPane(host, func(fn func()) bool { g.posts <- fn; return true }, func() { g.f.sync() })
	g.r.w, g.r.h = plugMinWidth, 200
	g.r.ctls, g.r.at, g.r.text, g.r.order = map[int]plugins.Control{}, map[int]pxRect{}, map[int]string{}, nil
	g.f = newPluginForm(pane, g.r, g.f.access, g.f.choose)
	g.f.sync()
	pane.Open()
	t.Cleanup(pane.Close)
	g.until("the plugins", func() bool { return g.has("long/on") })
	g.press("long/on", true)
	g.on = host.on.Load
	return g
}

type oneMore struct {
	*fake.Plugins
	info core.PluginInfo
	on   atomic.Bool
}

func (p *oneMore) List() []core.PluginInfo {
	i := p.info
	i.Enabled = p.on.Load()
	return append(p.Plugins.List(), i)
}

func (p *oneMore) SetEnabled(_ string, on bool) error { p.on.Store(on); return nil }

func TestPluginFormLongQuestion(t *testing.T) {
	g := longRig(t)
	yes := func() plugins.Control { return g.r.ctls[g.id("long/yes")] }
	top, end := g.r.at[g.id("long/ask")], g.r.at[g.id("long/yes")]
	if g.key(g.r.focus_) != "long/cancel" || top.y0 < g.r.offset || end.y1 <= g.r.offset+g.r.h {
		t.Fatalf("the focus is on %q, the question at %+v to %+v, the view at %d", g.key(g.r.focus_), top, end, g.r.offset)
	}
	if yes().Text != "Show the rest" {
		t.Fatalf("the button says %q", yes().Text)
	}
	// Tab brings the button into view, and what is between was not on screen.
	g.r.focus_ = g.id("long/yes")
	g.f.reveal(g.r.focus_)
	g.f.look()
	seen := g.r.offset
	for i := 0; yes().Text != "Turn on"; i++ {
		was := g.r.offset
		g.press("long/yes", true)
		// It counts once the page has been still for a moment, which is longer on a busy machine.
		g.until("what is on screen counts as read", func() bool {
			r, read, ok := g.f.asking()
			return !ok || r.y0+read >= min(g.r.offset+g.r.h, r.y1)
		})
		if g.on() || i > 40 {
			t.Fatalf("on %v after %d presses, before all of it was on screen", g.on(), i)
		}
		if i > 0 && g.r.offset <= was {
			t.Fatalf("press %d shows nothing new", i)
		}
	}
	if g.r.offset < seen-g.r.h {
		t.Errorf("read to the end at %d, which was at %d", g.r.offset, seen)
	}
	g.press("long/yes", true)
	if g.quiet(); g.on() {
		t.Error("the press right after the last page said yes")
	}
	time.Sleep(hudmodel.AllowDelay)
	g.press("long/yes", true)
	g.until("the yes", g.on)
}

// Scrolling with the wheel tells nobody: the page looks by itself.
func TestPluginFormSeesScrolling(t *testing.T) {
	g := longRig(t)
	for g.r.offset+g.r.h < g.r.content {
		g.r.offset += 150
		at := g.r.offset
		end := time.Now().Add(350 * time.Millisecond)
		for time.Now().Before(end) {
			g.quiet()
		}
		g.r.offset = at
	}
	if s := g.r.ctls[g.id("long/yes")].Text; s != "Turn on" {
		t.Errorf("scrolled through, the button says %q", s)
	}

	g = longRig(t)
	g.shut = true
	g.r.h = 100000
	for range 6 {
		g.quiet()
	}
	if s := g.r.ctls[g.id("long/yes")].Text; s != "Show the rest" {
		t.Errorf("behind a guard it counts as read: %q", s)
	}
}
