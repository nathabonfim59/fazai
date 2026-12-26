//go:build linux

package ui

// Live proof of plugin views as the daemon hosts them: the real App with the real HUD, views
// shown through App.Stage from a goroutine of the test, real captures of the focused output and
// real keys and pointer, all inside the private compositor of live-outputs.sh (stage mode).

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/wayland"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/uitest"
)

const (
	svPlugin = "live"
	svWait   = 8 * time.Second
	svPoll   = 40 * time.Millisecond
)

type liveStage struct {
	t       *testing.T
	env     uitest.OutputEnv
	out     desktop.Output
	screen  *wayland.Screen
	in      *wayland.Input
	app     *App
	st      core.Stage
	plugins *fake.Plugins
	counted *countedPlugins // the same, as the App has it
	choose  plugins.Chooser // GTK thread only
	dir     string
	extra   bool // every scene, for looking at the design

	typed  atomic.Int32 // keys the window underneath got
	active atomic.Bool  // the window underneath has the keyboard

	mu     sync.Mutex
	events []core.ViewEvent
}

// below opens a window of the desktop's, which views cover and fazai types into.
func (l *liveStage) below() {
	coreglib.BaseObject(gtk.SettingsGetDefault()).SetObjectProperty("gtk-cursor-blink", false) // frames hold still
	win := gtk.NewWindow()
	win.NotifyProperty("is-active", func() { l.active.Store(win.IsActive()) })
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(uint, uint, gdk.ModifierType) bool { l.typed.Add(1); return true })
	win.AddController(keys)
	win.Present()
}

// TestLiveStage runs every chapter on one App, in order. FAZAI_STAGE_GALLERY=1 adds scenes that
// are only there to be looked at.
func TestLiveStage(t *testing.T) {
	uitest.Live(t)
	env := uitest.RequireLiveOutputs(t)
	l := &liveStage{
		t: t, env: env, out: env.Layout[env.Focus], screen: &wayland.Screen{}, in: wayland.NewInput(),
		dir: t.TempDir(), extra: os.Getenv("FAZAI_STAGE_GALLERY") == "1",
	}
	l.files()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), svWait)
		defer cancel()
		if err := l.in.ReleaseAll(ctx); err != nil {
			t.Errorf("release the virtual keys and buttons: %v", err)
		}
	})
	ctl := fake.New()
	l.plugins = fake.NewPlugins()
	l.counted = &countedPlugins{Plugins: l.plugins}
	l.app = NewApp(WithPlugins(l.counted))
	l.app.choosePaths = func(parent *gtk.Window, what plugins.Pick, done func([]string, error)) { l.choose(parent, what, done) }
	l.st = l.app.Stage()
	l.st.SetViewEvents(func(ev core.ViewEvent) {
		l.mu.Lock()
		l.events = append(l.events, ev)
		l.mu.Unlock()
	})
	// Before Run: buffered until activation.
	l.app.dispatch.Post(l.below)
	l.show(l.slides(1))
	stop := startTestApp(t, l.app, ctl, true)
	l.until("the view shown before Run", func(c desktop.Capture) string { return l.wantInk(c, svInk[0]) })
	l.st.CloseView(svPlugin, "main")
	// The compositor gets its first pointer with the first click, and that click may be lost.
	r := l.out.Logical
	l.off(func(ctx context.Context) error {
		return l.in.Click(ctx, desktop.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, desktop.ButtonLeft, 1)
	})
	desk := l.settled("the desktop")

	t.Run("Fullscreen", func(t *testing.T) { l.on(t).fullscreen(ctl, desk) })
	t.Run("Lists", func(t *testing.T) { l.on(t).lists() })
	t.Run("Designed", func(t *testing.T) { l.on(t).designed() })
	t.Run("Panel", func(t *testing.T) { l.on(t).panel(desk) })
	t.Run("PluginsPage", func(t *testing.T) { l.on(t).pluginsPage(ctl) })
	t.Run("Window", func(t *testing.T) { l.on(t).window(ctl, desk) })
	if err := stop(); err != nil {
		t.Fatalf("App.Run: %v", err)
	}
	l.t = t
	if err := l.st.ShowView(l.slides(1)); err == nil {
		t.Error("ShowView after shutdown gave no error")
	}
	l.st.CloseView(svPlugin, "main")
}

func (l *liveStage) on(t *testing.T) *liveStage { l.t = t; return l }

// ---- chapters ----

func (l *liveStage) fullscreen(ctl *fake.Controller, desk desktop.Capture) {
	l.show(l.slides(1))
	first := l.until("the first slide", func(c desktop.Capture) string { return l.wantInk(c, svInk[0]) })
	l.scene("slides", first)

	// The next slide was read ahead: it is there within a few frames, with no blank in between.
	start := time.Now()
	l.show(l.slides(2))
	var next desktop.Capture
	for {
		next = l.grab()
		one, two := l.ink(next, svInk[0]), l.ink(next, svInk[1])
		if !one && !two {
			l.scene("slides-flicker", next)
			l.t.Fatal("neither slide is on screen between the two")
		}
		if two {
			break
		}
		if time.Since(start) > svWait {
			l.t.Fatal("the second slide never came")
		}
	}
	l.t.Logf("next slide on screen after %v, captures included", time.Since(start).Round(time.Millisecond))

	// Keys go to the view, by name; a chord does not.
	l.key("right")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewKey, Key: "right"})
	l.key("space")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewKey, Key: "space"})
	l.key("n")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewKey, Key: "n"})
	l.key("ctrl", "n")
	l.key("enter")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewKey, Key: "enter"})

	// The HUD is above, and takes the keyboard for its entry; after Esc closed the entry the
	// next Esc is the view's.
	bare := l.settled("the second slide")
	l.app.Show("hud")
	hud := l.until("the HUD over the view", func(c desktop.Capture) string {
		if n := l.differs(bare, c); n < 500 {
			return fmt.Sprintf("only %d pixels changed", n)
		}
		return ""
	})
	l.scene("slides-hud", hud)
	l.key("x")
	l.quiet()
	l.wantNoEvent("a key typed into the HUD's entry")
	l.key("esc")
	l.until("the HUD gone", func(c desktop.Capture) string {
		if n := l.differs(bare, c); n > 0 {
			return fmt.Sprintf("%d pixels still differ", n)
		}
		return ""
	})
	l.wantNoEvent("the Esc that closed the HUD's entry")
	l.key("left")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewKey, Key: "left"})

	// While fazai works, keys are for the windows underneath.
	l.gtk(func() { l.app.stage.setState(core.StateActing) })
	for deadline := time.Now().Add(svWait); !l.active.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			l.t.Fatal("the window underneath didn't get the keyboard while fazai is acting")
		}
	}
	before := l.typed.Load()
	l.key("right")
	l.quiet()
	l.wantNoEvent("a key while fazai is acting")
	if l.typed.Load() != before+1 {
		l.t.Fatal("a key while fazai is acting didn't reach the window underneath")
	}
	l.gtk(func() { l.app.stage.setState(core.StateIdle) })
	l.quiet()
	l.key("right")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewKey, Key: "right"})

	// A screenshot never has the view in it, and the view comes back as it was.
	l.hidden(desk)
	l.until("the view back after the capture", func(c desktop.Capture) string {
		if n := l.differs(bare, c); n > 0 {
			return fmt.Sprintf("%d pixels differ", n)
		}
		return ""
	})
	l.key("up")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewKey, Key: "up"})

	// The arrows by the position pick the neighbors; a pass-through click reaches neither.
	r := l.out.Logical
	at := desktop.Point{X: r.X + r.W - 32 - 28 - 4 - 14 + 6, Y: r.Y + 36}
	l.off(func(ctx context.Context) error {
		return l.app.Overlay().PassThrough(ctx, func() error { return l.in.Click(ctx, at, desktop.ButtonLeft, 1) })
	})
	l.quiet()
	l.wantNoEvent("a click passed through")
	l.off(func(ctx context.Context) error { return l.in.Click(ctx, at, desktop.ButtonLeft, 1) })
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewSelect, Index: 3})

	// What can't be shown says so in plain words.
	v := l.slides(1)
	for _, bad := range []string{"broken.png", "notes.png", "missing.png"} {
		v.Items[0].Path = filepath.Join(l.dir, bad)
		l.show(v)
		l.scene("slide-"+strings.TrimSuffix(bad, ".png"), l.settled(bad))
	}

	// A huge image, a file written anew under the same name, and prose.
	v.Items[0] = core.ViewItem{Kind: core.ItemImage, Path: filepath.Join(l.dir, "huge.png"), Title: "Huge", Caption: "8192 × 8192"}
	l.show(v)
	l.until("the huge slide", func(c desktop.Capture) string { return l.wantInk(c, svInk[4]) })
	l.design("huge.png", 800, 500, 5)
	l.show(v)
	l.until("the file written anew", func(c desktop.Capture) string { return l.wantInk(c, svInk[5]) })
	for name, it := range svProse {
		v.Items[0] = it
		l.show(v)
		l.scene("slide-"+name, l.settled(name))
	}
	if l.extra {
		v = l.slides(1)
		v.Title, v.Subtitle, v.Hint = strings.Repeat("A long title for this view ", 9), strings.Repeat("and a subtitle that goes on ", 9), strings.Repeat("Say “next”, “back” or “close” ", 9)
		v.Items[0].Title, v.Items[0].Caption = strings.Repeat("An item with a long title ", 9), strings.Repeat("A caption that explains far more than fits below an image. ", 12)
		l.show(v)
		l.scene("slides-long", l.settled("long words"))
		for _, f := range []string{"logo.svg", "clear.png", "phone.png", "tiny.png"} {
			v = l.slides(1)
			v.Items[0].Path = filepath.Join(l.dir, f)
			l.show(v)
			l.scene("slide-"+strings.ReplaceAll(f, ".", "-"), l.settled(f))
		}
	}

	l.key("esc")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewClosed})
	l.until("the desktop after Esc", l.same(desk))
}

func (l *liveStage) lists() {
	v := core.View{Plugin: svPlugin, ID: "grid", Title: "Designs", Mode: core.ViewFullscreen, Layout: core.LayoutGrid,
		Hint: "Say a number, “next” or “close”", Index: 2}
	for i := range 11 {
		v.Items = append(v.Items, l.item(i))
	}
	v.Items = append(v.Items, core.ViewItem{Kind: core.ItemHeading, Text: "Notes"},
		core.ViewItem{Kind: core.ItemText, Title: "Colors", Text: "Warmer than the last round. The green reads as a brand, the orange only as an action."},
		core.ViewItem{Kind: core.ItemStat, Title: "Ideas so far", Text: "11", Tone: "accent"},
		core.ViewItem{Kind: core.ItemCode, Title: "Export", Text: "for f in *.fig; do\n  export \"$f\"\ndone"},
		core.ViewItem{Kind: core.ItemImage, Title: "Not there", Path: filepath.Join(l.dir, "missing.png")})
	l.show(v)
	l.scene("grid", l.settled("the grid"))

	// Clicking a card picks it.
	r := l.out.Logical
	l.off(func(ctx context.Context) error {
		return l.in.Click(ctx, desktop.Point{X: r.X + 80, Y: r.Y + 140}, desktop.ButtonLeft, 1)
	})
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "grid", Kind: core.ViewSelect, Index: 1, Columns: 5})
	v.Index = 14
	l.show(v)
	l.scene("grid-notes", l.settled("the grid's end"))

	// Five hundred items: open in the middle, then the next one.
	big := v
	big.Items = nil
	for i := range 500 {
		big.Items = append(big.Items, l.item(i))
	}
	big.Index = 300
	start := time.Now()
	l.show(big)
	l.gtk(func() {})
	l.t.Logf("500 cards built in %v", time.Since(start).Round(time.Millisecond))
	l.scene("grid-500", l.settled("500 cards"))
	big.Index = 301
	start = time.Now()
	l.show(big)
	l.gtk(func() {})
	l.t.Logf("one step in 500 cards took %v", time.Since(start).Round(time.Millisecond))
	l.settled("the step")

	v.Layout, v.Index = core.LayoutStack, 0
	v.Items = []core.ViewItem{
		{Kind: core.ItemHeading, Text: "What changed"},
		{Kind: core.ItemText, Text: strings.Repeat("The header is lower and the first picture has the room it needs. ", 5)},
		l.item(1),
		{Kind: core.ItemDivider},
		{Kind: core.ItemStat, Title: "Clips", Text: "12", Caption: "3 more than yesterday", Tone: "ok"},
		{Kind: core.ItemCode, Title: "Command", Text: "clips make --from \"a sentence\" --to ~/Videos/clips/one-very-long-file-name-that-does-not-fit.mp4"},
		{Kind: core.ItemText, Text: "<b>Not markup</b> & shown as written", Tone: "warn"},
		{Kind: core.ItemImage, Title: "Broken", Path: filepath.Join(l.dir, "broken.png")},
		l.item(3),
	}
	l.show(v)
	l.scene("stack", l.settled("the column"))
	l.until("the column from its start", func(c desktop.Capture) string { return l.wantInk(c, svInk[1]) })
	before := l.settled("the column")
	l.key("down")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "grid", Kind: core.ViewKey, Key: "down"})
	l.until("the column scrolled", func(c desktop.Capture) string {
		if l.differs(before, c) == 0 {
			return "nothing moved"
		}
		return ""
	})
	v.Index = 9
	l.show(v)
	l.scene("stack-end", l.settled("the column's end"))
	v.Items = nil
	l.show(v)
	l.scene("empty", l.settled("no items"))
	l.st.CloseView(svPlugin, "grid")
	l.quiet()
	l.wantNoEvent("a view its plugin closed")
}

// designed is a screen a plugin put together itself.
func (l *liveStage) designed() {
	screen := func(n int, done float64) core.ViewItem {
		notes := core.ViewItem{Kind: core.ItemText, Text: "The header is calmer now. The picture still fights with the button."}
		return core.ViewItem{Kind: core.ItemRow, Items: []core.ViewItem{
			{Kind: core.ItemImage, Path: filepath.Join(l.dir, fmt.Sprintf("d%d.png", n)), Weight: 3},
			{Kind: core.ItemColumn, Weight: 1, Items: []core.ViewItem{
				{Kind: core.ItemCard, Title: "Render", Items: []core.ViewItem{
					{Kind: core.ItemProgress, Title: "Clips", Value: done}, {Kind: core.ItemText, Text: "2 of 5 clips"}}},
				{Kind: core.ItemHeading, Text: "Notes"}, notes,
				{Kind: core.ItemRow, Items: []core.ViewItem{
					{Kind: core.ItemButton, ID: "approve", Text: "Approve", Tone: "accent"},
					{Kind: core.ItemButton, ID: "again", Text: "Try again"}}}}}}}
	}
	press := func(id string) core.ViewEvent {
		return core.ViewEvent{Plugin: svPlugin, View: "made", Kind: core.ViewPress, Item: id}
	}
	v := core.View{Plugin: svPlugin, ID: "made", Title: "Designs", Hint: "Say “approve” or “next”", Mode: core.ViewFullscreen,
		Layout: core.LayoutSlides, Items: []core.ViewItem{screen(0, 0.4), screen(1, 0.8)}}
	l.show(v)
	first := l.settled("the designed screen")
	l.scene("designed", first)

	// Progress moves in place: the same widgets, and the picture never leaves.
	var had, has *gtk.Widget
	l.gtk(func() { had = l.find("picture", "")[0] })
	for p := 41; p <= 60; p++ {
		v.Items = []core.ViewItem{screen(0, float64(p)/100), screen(1, 0.8)}
		l.show(v)
		if c := l.grab(); !l.ink(c, svInk[0]) {
			l.scene("designed-flicker", c)
			l.t.Fatal("the picture left while the progress moved")
		}
	}
	l.gtk(func() { has = l.find("picture", "")[0] })
	if coreglib.BaseObject(had).Native() != coreglib.BaseObject(has).Native() {
		l.t.Fatal("an update built the picture anew")
	}

	// Space is the view's until Tab goes to a button; then it presses it and nothing else.
	l.key("space")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "made", Kind: core.ViewKey, Key: "space"})
	l.key("tab")
	l.quiet()
	l.scene("designed-focus", l.settled("a button in focus"))
	l.key("space")
	l.wantEvent(press("approve"))
	l.key("tab")
	l.key("enter")
	l.wantEvent(press("again"))
	l.wantNoEvent("a key that pressed a button")
	v.Index = 2
	l.show(v)
	l.until("the next screen", func(c desktop.Capture) string { return l.wantInk(c, svInk[1]) })

	// A long text beside something else keeps to its share, though its lines are kept short.
	beside := core.View{Plugin: svPlugin, ID: "made", Mode: core.ViewFullscreen, Layout: core.LayoutSlides, Items: []core.ViewItem{
		{Kind: core.ItemRow, Items: []core.ViewItem{{Kind: core.ItemText, Text: "This file can't be shown", Weight: 3},
			{Kind: core.ItemColumn, Weight: 1, Items: []core.ViewItem{{Kind: core.ItemButton, ID: "open", Text: "Open in its app"}}}}}}}
	l.show(beside)
	l.settled("a text in a row")
	l.gtk(func() {
		b := l.find("button", style.StageButton)[0]
		r, _ := b.ComputeBounds(b.Root())
		if right := float64(r.X() + r.Width()); right > l.out.Logical.W-style.Space16 {
			l.t.Errorf("the part beside a text ends at %.0f on a screen %.0f wide", right, l.out.Logical.W)
		}
	})

	// The next slide's image can be named ahead, since the slide itself isn't in the view yet.
	l.design("ahead.png", 6000, 4000, 1)
	l.design("cold.png", 6000, 4000, 4)
	one := func(name string, ahead ...string) time.Duration {
		at := time.Now()
		l.show(core.View{Plugin: svPlugin, ID: "made", Mode: core.ViewFullscreen, Layout: core.LayoutSlides, Preload: ahead,
			Items: []core.ViewItem{{Kind: core.ItemImage, Path: filepath.Join(l.dir, name)}}})
		ink := map[string]color.RGBA{"d0.png": svInk[0], "ahead.png": svInk[1], "cold.png": svInk[4]}[name]
		l.until(name, func(c desktop.Capture) string { return l.wantInk(c, ink) })
		return time.Since(at)
	}
	one("d0.png", filepath.Join(l.dir, "ahead.png"))
	time.Sleep(2 * time.Second)
	warm, cold := one("ahead.png"), one("cold.png")
	l.t.Logf("a 24-megapixel image: %v when named ahead, %v when not", warm.Round(time.Millisecond), cold.Round(time.Millisecond))
	if warm > cold/2 {
		l.t.Error("Preload made no difference")
	}

	// A gallery: pictures beside cards for files that aren't any.
	file := func(name, kind, size, text string) core.ViewItem {
		return core.ViewItem{Kind: core.ItemCard, ID: "file:" + name, Title: name, Caption: kind + " · " + size,
			Items: []core.ViewItem{{Kind: core.ItemCode, Text: text}}}
	}
	g := core.View{Plugin: svPlugin, ID: "made", Title: "Designs", Subtitle: "~/Designs/roastery", Mode: core.ViewFullscreen, Layout: core.LayoutGrid, Index: 2,
		Items: []core.ViewItem{l.item(0), file("brief.md", "Markdown", "2 KB", "# Roastery\n\nCalm, a lot of paper,\none strong color."), l.item(1),
			file("colors.json", "JSON", "412 bytes", "{\n  \"paper\": \"#f6f1e4\",\n  \"forest\": \"#123b2a\",\n  \"clay\": \"#d86f3c\"\n}"), l.item(2), l.item(3),
			{Kind: core.ItemCard, ID: "file:a", Title: "a-file-with-a-very-long-name-that-goes-on-and-on-final-final-2.fig", Caption: "Figma · 48 MB"},
			{Kind: core.ItemProgress, Title: "Exporting", Value: 0.35, Caption: "3 of 9"},
			{Kind: core.ItemButton, ID: "more", Text: "Show more"}}}
	l.show(g)
	l.scene("gallery", l.settled("the gallery"))
	var at desktop.Point
	l.gtk(func() {
		b := l.find("", style.ClassCard)[1]
		r, _ := b.ComputeBounds(b.Root())
		at = desktop.Point{X: l.out.Logical.X + float64(r.X()+r.Width()/2), Y: l.out.Logical.Y + float64(r.Y()+r.Height()/2)}
	})
	l.off(func(ctx context.Context) error { return l.in.Click(ctx, at, desktop.ButtonLeft, 1) })
	l.wantEvent(press("file:brief.md"))
	l.quiet()
	l.wantNoEvent("a press")

	v.Mode, v.Index = core.ViewWindow, 1
	l.show(v)
	l.scene("designed-window", l.settled("the designed screen in a window"))
	v.Mode = core.ViewPanel
	l.show(v)
	l.scene("designed-panel", l.settled("the designed screen in a panel"))
	v.Mode, v.Layout = core.ViewFullscreen, core.LayoutStack
	l.show(v)
	l.scene("designed-stack", l.settled("designed screens in a column"))
	l.st.CloseView(svPlugin, "made")
	l.quiet()
}

func (l *liveStage) panel(desk desktop.Capture) {
	v := core.View{Plugin: svPlugin, ID: "p", Title: "Making a clip", Subtitle: "a cat on a skateboard", Mode: core.ViewPanel, Layout: core.LayoutStack,
		Hint: "Say “stop the clip”", Items: []core.ViewItem{
			{Kind: core.ItemStat, Title: "done", Text: "40%"},
			{Kind: core.ItemText, Text: "Drawing the frames. About a minute left."},
		}}
	l.show(v)
	l.scene("panel", l.settled("the panel"))
	// It never takes a key.
	l.key("right")
	l.quiet()
	l.wantNoEvent("a key with only a panel open")
	l.hidden(desk)
	small := l.settled("the panel again")
	v.Items = append(v.Items, l.item(2), core.ViewItem{Kind: core.ItemText, Text: strings.Repeat("Longer than the panel may be. ", 40)})
	l.show(v)
	l.scene("panel-long", l.settled("the long panel"))
	v.Items = v.Items[:2]
	l.show(v)
	l.until("the panel small again", l.same(small))
	if l.extra {
		other := v
		other.Plugin, other.Title, other.Subtitle, other.Hint = "timer", "Tea", "", ""
		other.Items = []core.ViewItem{{Kind: core.ItemStat, Text: "2:41", Tone: "accent"}}
		l.show(other)
		l.scene("panels", l.settled("two panels"))
		l.st.CloseView("timer", "p")
		s := v
		s.Layout, s.Items = core.LayoutSlides, []core.ViewItem{l.item(0), l.item(1)}
		l.show(s)
		l.scene("panel-slides", l.settled("slides in a panel"))
		s.Layout = core.LayoutGrid
		l.show(s)
		l.scene("panel-grid", l.settled("a grid in a panel"))
	}
	l.st.CloseView(svPlugin, "p")
	l.until("the desktop after the panel", l.same(desk))
}

func (l *liveStage) window(ctl *fake.Controller, desk desktop.Capture) {
	for _, theme := range []core.Theme{core.ThemeDark, core.ThemeLight} {
		s := ctl.Settings()
		s.Theme = theme
		if err := ctl.UpdateSettings(s); err != nil {
			l.t.Fatal(err)
		}
		v := l.slides(2)
		v.Mode = core.ViewWindow
		l.show(v)
		l.scene("window-slides-"+string(theme), l.settled("a window"))
		v.Layout, v.Items = core.LayoutGrid, append(v.Items, core.ViewItem{Kind: core.ItemText, Title: "Colors", Text: "Warmer than the last round.", Tone: "accent"})
		l.show(v)
		l.scene("window-grid-"+string(theme), l.settled("a grid in a window"))
		v.Layout, v.Index, v.Items = core.LayoutStack, 0, []core.ViewItem{
			{Kind: core.ItemHeading, Text: "What changed"}, {Kind: core.ItemText, Text: "The header is lower."},
			{Kind: core.ItemCode, Text: "make check"}, {Kind: core.ItemText, Tone: "ok", Text: "All of it passes."}, l.item(4)}
		l.show(v)
		l.scene("window-stack-"+string(theme), l.settled("a column in a window"))
	}
	// Narrower than a row needs: its parts go below each other, and nothing is cut off.
	l.gtk(func() {
		for _, t := range gtk.WindowListToplevels() {
			if w, ok := t.(*gtk.Window); ok && w.HasCSSClass(style.StageClass) {
				w.SetDefaultSize(420, 640)
			}
		}
	})
	v := l.slides(1)
	v.Mode, v.Layout, v.Hint = core.ViewWindow, core.LayoutStack, ""
	v.Items = []core.ViewItem{{Kind: core.ItemRow, Items: []core.ViewItem{l.item(0), {Kind: core.ItemText, Text: "Beside the picture when there is room, and under it when there is not."}}}}
	l.show(v)
	l.scene("window-narrow", l.settled("a narrow window"))
	s := ctl.Settings()
	s.HUDEdge = core.HUDBottom
	if err := ctl.UpdateSettings(s); err != nil {
		l.t.Fatal(err)
	}
	if l.extra {
		p := l.slides(2)
		p.Plugin, p.Mode = "other", core.ViewFullscreen
		l.show(p)
		l.app.Show("hud")
		l.scene("slides-hud-bottom", l.settled("the HUD at the bottom"))
		l.key("esc")
		p.Mode = core.ViewPanel
		l.show(p)
		l.scene("panel-top", l.settled("a panel across from the HUD"))
		l.st.CloseView("other", "main")
	}
	l.hidden(desk)
	l.settled("the window back")
	l.key("esc")
	l.wantEvent(core.ViewEvent{Plugin: svPlugin, View: "main", Kind: core.ViewClosed})
	l.until("the desktop after the window", l.same(desk))
}

// pluginsPage goes through the main window's page with the pointer.
func (l *liveStage) pluginsPage(ctl *fake.Controller) {
	at := func(name string, w *gtk.Widget) desktop.Point {
		l.t.Helper()
		var tree swayNode
		l.off(func(ctx context.Context) error {
			cmd := exec.CommandContext(ctx, "swaymsg", "-s", l.env.SwaySock, "-r", "-t", "get_tree")
			b, err := cmd.Output()
			if err != nil {
				return err
			}
			return json.Unmarshal(b, &tree)
		})
		win := tree.floating()
		if win == nil {
			l.t.Fatal("the main window isn't mapped")
		}
		var p desktop.Point
		l.gtk(func() {
			r, _ := w.ComputeBounds(w.Root())
			p = desktop.Point{X: win.Rect.X + float64(r.X()+r.Width()/2), Y: win.Rect.Y + float64(r.Y()+r.Height()/2)}
		})
		return p
	}
	click := func(name string, pick func(w *gtk.Widget) bool, n int) {
		l.t.Helper()
		var found []*gtk.Widget
		l.gtk(func() { found = l.mainWidgets(pick) })
		if len(found) <= n {
			l.t.Fatalf("%s: %d found, want more than %d", name, len(found), n)
		}
		p := at(name, found[n])
		l.off(func(ctx context.Context) error { return l.in.Click(ctx, p, desktop.ButtonLeft, 1) })
	}
	text := func(s string) func(*gtk.Widget) bool {
		return func(w *gtk.Widget) bool {
			lb, ok := w.Cast().(*gtk.Label)
			return ok && lb.Text() == s
		}
	}
	toggles := func(w *gtk.Widget) bool { return w.CSSName() == "switch" }

	sight := func(title string) {
		l.gtk(func() {
			row := l.mainWidgets(text(title))[0]
			for _, w := range l.mainWidgets(func(w *gtk.Widget) bool { return w.CSSName() == "scrolledwindow" }) {
				sc := w.Cast().(*gtk.ScrolledWindow)
				if r, ok := row.ComputeBounds(sc); ok {
					sc.VAdjustment().SetValue(sc.VAdjustment().Value() + float64(r.Y()) - 200)
				}
			}
		})
	}

	// The switch for plugins' own pages, off until someone wants them.
	htmlSwitch := func() {
		click("Settings", text("Settings"), 0)
		l.settled("the settings")
		title := copybook.Text(copybook.SettingsHTML)
		sight(title)
		l.settled("the switch in sight")
		click(title, func(w *gtk.Widget) bool {
			return toggles(w) && besides(w, title)
		}, 0)
		l.scene("settings-html", l.settled("the switch on"))
		click("Save", text("Save"), 0)
		l.settled("saved")
		if !ctl.Settings().AllowHTML {
			l.t.Error("Save didn't keep the switch")
		}
		l.allow(ctl, false)
	}

	for _, theme := range []core.Theme{core.ThemeLight, core.ThemeDark} {
		s := ctl.Settings()
		s.Theme = theme
		if err := ctl.UpdateSettings(s); err != nil {
			l.t.Fatal(err)
		}
		l.app.Show("window")
		l.settled("the window")
		click("the page's button", text("Plugins"), 0)
		l.scene("plugins-"+string(theme), l.settled("the page"))
		if theme == core.ThemeLight {
			click("Clip maker", text("Clip maker"), 0)
			l.scene("plugins-settings-light", l.settled("its settings"))
			// The menu of choices with a long label chosen, closed and open.
			if err := l.plugins.SetSetting("clips", "style", "pixels"); err != nil {
				l.t.Fatal(err)
			}
			time.Sleep(2500 * time.Millisecond)
			sight("Style")
			l.scene("plugins-menu-light", l.settled("the menu closed"))
			click("Style", func(w *gtk.Widget) bool { return w.CSSName() == "dropdown" }, 0)
			l.scene("plugins-menu-open-light", l.settled("the menu open"))
			l.key("esc")
			if err := l.plugins.SetSetting("clips", "style", nil); err != nil {
				l.t.Fatal(err)
			}
			sight("Clip maker")
			l.settled("the menu closed again")
			click("Clip maker again", text("Clip maker"), 0)
			htmlSwitch()
			continue
		}
		l.pluginOptions(at)
		l.longQuestion(click, text, toggles)
		time.Sleep(2500 * time.Millisecond)
		l.settled("the page without it")
		// Steps asks before it is on.
		click("the switch of Steps", toggles, 1)
		l.scene("plugins-ask", l.settled("the question"))
		if l.plugins.List()[1].Enabled {
			l.t.Fatal("a plugin with permissions was turned on without a question")
		}
		click("Turn on", text("Turn on"), 0)
		l.settled("Steps on")
		if !l.plugins.List()[1].Enabled {
			l.t.Fatal("Turn on didn't turn it on")
		}
		l.gtk(func() {
			for _, w := range l.mainWidgets(func(w *gtk.Widget) bool { return w.CSSName() == "scrolledwindow" }) {
				a := w.Cast().(*gtk.ScrolledWindow).VAdjustment()
				a.SetValue(a.Upper())
			}
		})
		l.scene("plugins-end", l.settled("the end of the page"))
		click("Timer", text("Timer"), 0)
		l.scene("plugins-timer", l.settled("its details"))
		click("Remove", text("Remove"), 0)
		l.scene("plugins-remove", l.settled("the question about Remove"))
		click("Cancel", text("Cancel"), 0)
		l.settled("nothing removed")
		if len(l.plugins.List()) != 4 {
			l.t.Fatal("Cancel removed a plugin")
		}
	}
	l.gtk(func() { l.mainWindow().Close() })
	l.settled("the window closed")
}

// besides reports a control in the row that title names.
func besides(w *gtk.Widget, title string) bool {
	for _, d := range winDescendants(w.Parent()) {
		if lb, ok := d.(*gtk.Label); ok && lb.Text() == title {
			return true
		}
	}
	return false
}

type swayNode struct {
	Type  string
	PID   int
	Rect  struct{ X, Y, Width, Height float64 }
	Nodes []swayNode
	Float []swayNode `json:"floating_nodes"`
}

func (n *swayNode) floating() *swayNode {
	if n.Type == "floating_con" && n.PID != 0 {
		return n
	}
	for _, list := range [][]swayNode{n.Nodes, n.Float} {
		for i := range list {
			if f := list[i].floating(); f != nil {
				return f
			}
		}
	}
	return nil
}

func (l *liveStage) mainWindow() *gtk.Window {
	for _, t := range gtk.WindowListToplevels() {
		if w, ok := t.(*gtk.Window); ok && w.HasCSSClass(style.WindowClass) {
			return w
		}
		if w, ok := t.(*gtk.ApplicationWindow); ok && w.HasCSSClass(style.WindowClass) {
			return &w.Window
		}
	}
	l.t.Error("no main window")
	return nil
}

func (l *liveStage) mainWidgets(pick func(*gtk.Widget) bool) []*gtk.Widget {
	var out []*gtk.Widget
	for _, d := range winDescendants(l.mainWindow()) {
		if w := gtk.BaseWidget(d); w.Mapped() && pick(w) {
			out = append(out, w)
		}
	}
	return out
}

// mainLabels lists the main window's labels on screen with the text s.
func (l *liveStage) mainLabels(s string) (found []*gtk.Widget) {
	l.gtk(func() {
		found = l.mainWidgets(func(w *gtk.Widget) bool { lb, ok := w.Cast().(*gtk.Label); return ok && lb.Text() == s })
	})
	return found
}

// ---- what is shown ----

// svInk are the designs' page colors: no two alike, and none a color of fazai's.
var svInk = []color.RGBA{
	{0xf6, 0xf1, 0xe4, 0xff}, {0x12, 0x3b, 0x2a, 0xff}, {0xd9, 0xe8, 0xf7, 0xff},
	{0x2c, 0x1f, 0x4d, 0xff}, {0xf7, 0xd9, 0x5b, 0xff}, {0x8e, 0x1f, 0x3a, 0xff},
}

var svProse = map[string]core.ViewItem{
	"text": {Kind: core.ItemText, Title: "The brief", Text: "A landing page for a small roastery. Calm, a lot of paper, one strong color.\n\nIt has to work on a phone in bright light.", Caption: "From the call on Tuesday"},
	"stat": {Kind: core.ItemStat, Title: "ideas so far", Text: "128"},
	"code": {Kind: core.ItemCode, Title: "Export", Text: "for f in *.fig; do\n\texport \"$f\" --scale 2\ndone"},
}

func (l *liveStage) item(i int) core.ViewItem {
	names := []string{"Paper", "Forest", "Sky", "Night"}
	n := i % len(names)
	return core.ViewItem{Kind: core.ItemImage, Path: filepath.Join(l.dir, fmt.Sprintf("d%d.png", n)),
		Title: names[n], Caption: "Idea " + fmt.Sprint(i+1)}
}

func (l *liveStage) slides(index int) core.View {
	v := core.View{Plugin: svPlugin, ID: "main", Title: "Designs", Subtitle: "Roastery, second round", Hint: "Say “next”, “back” or “close”",
		Mode: core.ViewFullscreen, Layout: core.LayoutSlides, Index: index}
	for i := range 4 {
		v.Items = append(v.Items, l.item(i))
	}
	return v
}

// design draws a page in the ink's color with a few shapes on it.
func (l *liveStage) design(name string, w, h, ink int) {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	fill := func(r image.Rectangle, c color.Color) { draw.Draw(im, r, image.NewUniform(c), image.Point{}, draw.Src) }
	fill(im.Bounds(), svInk[ink])
	u := w / 40
	fg, ac := color.RGBA{0x1b, 0x1b, 0x1b, 0xff}, color.RGBA{0xd8, 0x6f, 0x3c, 0xff}
	if ink == 1 || ink == 3 || ink == 5 {
		fg = color.RGBA{0xf2, 0xef, 0xe6, 0xff}
	}
	fill(image.Rect(2*u, u, 6*u, 2*u), fg)
	for i := range 3 {
		fill(image.Rect((28+4*i)*u, u+u/4, (30+4*i)*u, u+3*u/4), fg)
	}
	fill(image.Rect(2*u, 5*u, 18*u, 7*u), fg)
	fill(image.Rect(2*u, 8*u, 14*u, 10*u), fg)
	fill(image.Rect(2*u, 12*u, 8*u, 14*u), ac)
	fill(image.Rect(22*u, 5*u, 38*u, 14*u), ac)
	for y := 16 * u; y+5*u < h; y += 6 * u {
		for i := range 4 {
			fill(image.Rect((2+9*i)*u, y, (10+9*i)*u, y+5*u), fg)
		}
	}
	l.write(name, im)
}

func (l *liveStage) write(name string, im image.Image) {
	f, err := os.Create(filepath.Join(l.dir, name))
	if err != nil {
		l.t.Fatal(err)
	}
	defer f.Close()
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, im); err != nil {
		l.t.Fatal(err)
	}
}

func (l *liveStage) files() {
	for i := range 4 {
		l.design(fmt.Sprintf("d%d.png", i), 1600, 1000, i)
	}
	l.design("huge.png", 8192, 8192, 4)
	l.design("phone.png", 900, 1950, 2)
	l.design("tiny.png", 48, 30, 0)
	whole, err := os.ReadFile(filepath.Join(l.dir, "d0.png"))
	if err != nil {
		l.t.Fatal(err)
	}
	clearIm := image.NewRGBA(image.Rect(0, 0, 900, 600))
	draw.Draw(clearIm, image.Rect(200, 150, 700, 450), image.NewUniform(color.Black), image.Point{}, draw.Src)
	l.write("clear.png", clearIm)
	for name, b := range map[string][]byte{
		"broken.png": whole[:len(whole)/3],
		"notes.png":  []byte("not an image"),
		"logo.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="40"><rect width="64" height="40" rx="8" fill="#3b6cff"/>` +
			`<circle cx="20" cy="20" r="9" fill="#fff"/><path d="M36 12h18M36 20h14M36 28h18" stroke="#fff" stroke-width="3"/></svg>`),
	} {
		if err := os.WriteFile(filepath.Join(l.dir, name), b, 0o600); err != nil {
			l.t.Fatal(err)
		}
	}
}

// ---- doing and looking ----

func (l *liveStage) show(v core.View) {
	l.t.Helper()
	if err := l.st.ShowView(v); err != nil {
		l.t.Fatalf("ShowView: %v", err)
	}
}

// gtk runs fn on the GTK thread, behind everything queued before it.
func (l *liveStage) gtk(fn func()) {
	l.t.Helper()
	done := make(chan struct{})
	l.app.dispatch.Post(func() { fn(); close(done) })
	select {
	case <-done:
	case <-time.After(svWait):
		l.t.Fatal("the GTK thread is stuck")
	}
}

// find lists the open view's widgets with a CSS name or class, in order. GTK thread only.
func (l *liveStage) find(name, class string) []*gtk.Widget {
	var out []*gtk.Widget
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if (name == "" || w.CSSName() == name) && (class == "" || w.HasCSSClass(class)) && w.Mapped() {
			out = append(out, w)
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	for _, t := range gtk.WindowListToplevels() {
		if w := gtk.BaseWidget(t); w.HasCSSClass(style.StageClass) {
			walk(w)
		}
	}
	return out
}

func (l *liveStage) off(fn func(ctx context.Context) error) {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(l.t.Context(), svWait)
	defer cancel()
	if err := fn(ctx); err != nil {
		l.t.Fatal(err)
	}
}

func (l *liveStage) key(chord ...string) {
	l.t.Helper()
	l.off(func(ctx context.Context) error { return l.in.Keys(ctx, chord) })
}

func (l *liveStage) quiet() { time.Sleep(200 * time.Millisecond) }

func (l *liveStage) grab() desktop.Capture {
	l.t.Helper()
	var c desktop.Capture
	l.off(func(ctx context.Context) (err error) { c, err = l.screen.Capture(ctx, l.env.Focus); return err })
	return c
}

// until polls captures until check has nothing to say about one.
func (l *liveStage) until(what string, check func(desktop.Capture) string) desktop.Capture {
	l.t.Helper()
	deadline := time.Now().Add(svWait)
	for {
		c := l.grab()
		bad := check(c)
		if bad == "" {
			return c
		}
		if time.Now().After(deadline) {
			l.scene("stuck-"+strings.ReplaceAll(what, " ", "-"), c)
			l.t.Fatalf("%s: %s", what, bad)
		}
		time.Sleep(svPoll)
	}
}

// settled is a frame that stayed the same for a while, longer than a slow image takes to say so.
func (l *liveStage) settled(what string) desktop.Capture {
	l.t.Helper()
	time.Sleep(250 * time.Millisecond)
	prev, same := l.grab(), 0
	return l.until(what, func(c desktop.Capture) string {
		n := l.differs(prev, c)
		if prev = c; n > 0 {
			same = 0
			return fmt.Sprintf("%d pixels still change", n)
		}
		if same++; same < 8 {
			return "waiting for it to hold still"
		}
		return ""
	})
}

func (l *liveStage) differs(a, b desktop.Capture) int {
	l.t.Helper()
	n, err := uitest.DiffPixels(a.Image, b.Image, a.Image.Bounds(), 0)
	if err != nil {
		l.t.Fatal(err)
	}
	return n
}

func (l *liveStage) same(ref desktop.Capture) func(desktop.Capture) string {
	return func(c desktop.Capture) string {
		if n := l.differs(ref, c); n > 0 {
			return fmt.Sprintf("%d pixels differ", n)
		}
		return ""
	}
}

// ink reports whether a design's page color fills a good part of the screen.
func (l *liveStage) ink(c desktop.Capture, want color.RGBA) bool {
	b, n := c.Image.Bounds(), 0
	for y := b.Min.Y; y < b.Max.Y; y += 8 {
		for x := b.Min.X; x < b.Max.X; x += 8 {
			if uitest.Near(c.Image.RGBAAt(x, y), want, 3) {
				n++
			}
		}
	}
	return n > b.Dx()*b.Dy()/64/20
}

func (l *liveStage) wantInk(c desktop.Capture, want color.RGBA) string {
	if !l.ink(c, want) {
		return fmt.Sprintf("no design in %v on screen", want)
	}
	return ""
}

// hidden proves a capture through the overlay sees the desktop alone.
func (l *liveStage) hidden(desk desktop.Capture) {
	l.t.Helper()
	var c desktop.Capture
	l.off(func(ctx context.Context) error {
		return l.app.Overlay().HideForCapture(ctx, func() (err error) { c, err = l.screen.Capture(ctx, l.env.Focus); return err })
	})
	if n := l.differs(desk, c); n > 0 {
		l.scene("leak", c)
		l.t.Fatalf("a capture shows %d pixels of fazai", n)
	}
}

func (l *liveStage) scene(name string, c desktop.Capture) {
	l.t.Helper()
	if err := uitest.WriteCapture(l.env.Dir, "stage-"+name, c); err != nil {
		l.t.Fatal(err)
	}
}

// wantEvent waits for exactly want as the next event.
func (l *liveStage) wantEvent(want core.ViewEvent) {
	l.t.Helper()
	deadline := time.Now().Add(svWait)
	for {
		l.mu.Lock()
		if len(l.events) > 0 {
			got := l.events[0]
			l.events = l.events[1:]
			l.mu.Unlock()
			if want.Columns == 0 {
				got.Columns = 0
			}
			if got != want {
				l.t.Fatalf("event %+v, want %+v", got, want)
			}
			return
		}
		l.mu.Unlock()
		if time.Now().After(deadline) {
			l.t.Fatalf("no event, want %+v", want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (l *liveStage) wantNoEvent(after string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) > 0 {
		l.t.Fatalf("%s: events %+v, want none", after, l.events)
	}
}
