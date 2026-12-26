//go:build linux

package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/permtext"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// countedPlugins counts the settings that were sent.
type countedPlugins struct {
	*fake.Plugins
	sets    atomic.Int32
	refuses atomic.Bool // to remove a plugin
	long    atomic.Bool // there is a plugin that asks for ninety folders, some four views of the page
	longOn  atomic.Bool
}

func (p *countedPlugins) List() []core.PluginInfo {
	list := p.Plugins.List()
	if !p.long.Load() {
		return list
	}
	var places []permtext.Place
	for i := range 90 {
		places = append(places, permtext.Place{Path: fmt.Sprintf("~/Work/clients/client number %02d", i), Settings: i%13 == 1})
	}
	may := []string{permtext.List("Read files in ", "Read files in", "", places), "Show its own screens"}
	return append([]core.PluginInfo{{ID: "long", Name: "Long list", Version: "1.0.0", Permissions: may, Enabled: p.longOn.Load()}}, list...)
}

func (p *countedPlugins) SetEnabled(id string, on bool) error {
	if id == "long" {
		p.longOn.Store(on)
		return nil
	}
	return p.Plugins.SetEnabled(id, on)
}

// longQuestion turns on a plugin whose question is far longer than the page, with real keys.
func (l *liveStage) longQuestion(click func(string, func(*gtk.Widget) bool, int), text func(string) func(*gtk.Widget) bool, toggles func(*gtk.Widget) bool) {
	const rest = "Show the rest"
	l.counted.long.Store(true)
	defer l.counted.long.Store(false)
	time.Sleep(2500 * time.Millisecond) // the page reads the list again
	l.settled("the plugin with the long list")
	click("the switch of the long list", toggles, 0)
	l.scene("plugins-long-start", l.settled("the start of the long question"))
	page := func() (at, seen float64) {
		l.gtk(func() {
			for _, w := range l.mainWidgets(func(w *gtk.Widget) bool { return w.CSSName() == "scrolledwindow" }) {
				if a := w.Cast().(*gtk.ScrolledWindow).VAdjustment(); w.Height() > 300 && a.Upper() > a.PageSize() {
					at, seen = a.Value(), a.PageSize()
				}
			}
		})
		return at, seen
	}
	if at, _ := page(); at > 200 {
		l.t.Errorf("the question starts scrolled to %v", at)
	}
	l.gtk(func() {
		f := gtk.BaseWidget(l.mainWindow().Focus())
		if b, ok := f.Cast().(*gtk.Button); !ok || b.Label() != "Cancel" {
			l.t.Error("the focus isn't on Cancel")
		}
	})
	if len(l.mainLabels(rest)) != 1 {
		l.t.Fatal("the button doesn't say that there is more")
	}
	// Tab goes to that button and the end of the page, past what wasn't on screen.
	l.key("tab")
	l.scene("plugins-long-tab", l.settled("the end"))
	presses := 0
	for ; len(l.mainLabels(rest)) == 1; presses++ {
		if presses == 20 {
			l.t.Fatal("the rest never ends")
		}
		l.key("enter")
		l.settled("a page further")
		if l.counted.longOn.Load() {
			l.t.Fatalf("turned on after %d presses, before all of it was on screen", presses+1)
		}
		if presses == 0 {
			l.scene("plugins-long-middle", l.settled("the middle"))
		}
	}
	if presses < 2 {
		l.t.Errorf("read after %d presses", presses)
	}
	l.scene("plugins-long-end", l.settled("the end of the long question"))
	time.Sleep(600 * time.Millisecond)
	l.key("enter")
	l.settled("the long one on")
	if !l.counted.longOn.Load() {
		l.t.Error("Enter on Turn on does nothing")
	}
}

func (p *countedPlugins) Remove(id string) error {
	if p.refuses.Load() {
		return errors.New("the disk is full")
	}
	return p.Plugins.Remove(id)
}

func (p *countedPlugins) SetSetting(id, key string, value any) error {
	p.sets.Add(1)
	return p.Plugins.SetSetting(id, key, value)
}

// pluginOptions uses every kind of setting and the folders of opened rows, with the pointer and
// the keyboard. at is where a widget of the main window is on the desktop.
func (l *liveStage) pluginOptions(at func(string, *gtk.Widget) desktop.Point) {
	reveal := func(w *gtk.Widget) {
		l.gtk(func() {
			for _, sw := range l.mainWidgets(func(w *gtk.Widget) bool { return w.CSSName() == "scrolledwindow" }) {
				sc := sw.Cast().(*gtk.ScrolledWindow)
				if r, ok := w.ComputeBounds(sc); ok && w.IsAncestor(sc) && sc.Height() > 300 {
					sc.VAdjustment().SetValue(sc.VAdjustment().Value() + float64(r.Y()) - 200)
				}
			}
		})
		l.settled("the widget in sight")
	}
	press := func(name string, w *gtk.Widget) {
		l.t.Helper()
		reveal(w)
		p := at(name, w)
		l.off(func(ctx context.Context) error { return l.in.Click(ctx, p, desktop.ButtonLeft, 1) })
	}
	labelled := func(s string) *gtk.Widget {
		l.t.Helper()
		found := l.mainLabels(s)
		if len(found) == 0 {
			l.t.Fatalf("%q isn't on the page", s)
		}
		return found[0]
	}
	// in lists what a setting's row holds; up is how far its label is below the row.
	in := func(title string, up int, pick func(*gtk.Widget) bool) []*gtk.Widget {
		l.t.Helper()
		lb := labelled(title)
		var out []*gtk.Widget
		l.gtk(func() {
			row := gtk.Widgetter(lb)
			for range up {
				row = gtk.BaseWidget(row).Parent()
			}
			for _, d := range winDescendants(row) {
				if w := gtk.BaseWidget(d); w.Mapped() && pick(w) {
					out = append(out, w)
				}
			}
		})
		return out
	}
	const settingRow, pathRow, folderPart = 3, 2, 1
	named := func(css string) func(*gtk.Widget) bool {
		return func(w *gtk.Widget) bool { return w.CSSName() == css }
	}
	button := func(s string) func(*gtk.Widget) bool {
		return func(w *gtk.Widget) bool { b, ok := w.Cast().(*gtk.Button); return ok && b.Label() == s }
	}
	one := func(what string, list []*gtk.Widget) *gtk.Widget {
		l.t.Helper()
		if len(list) == 0 {
			l.t.Fatalf("%s isn't there", what)
		}
		return list[0]
	}
	says := func(title string, up int, part string) bool {
		return len(in(title, up, func(w *gtk.Widget) bool {
			lb, ok := w.Cast().(*gtk.Label)
			return ok && strings.Contains(lb.Text(), part)
		})) > 0
	}
	eventually := func(what string, ok func() bool) {
		l.t.Helper()
		for end := time.Now().Add(svWait); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				l.scene("stuck-"+strings.ReplaceAll(what, " ", "-"), l.grab())
				l.t.Fatalf("%s didn't happen", what)
			}
		}
	}
	value := func(key string) any {
		for _, s := range l.plugins.List()[2].Settings {
			if s.Key == key {
				return s.Value
			}
		}
		return nil
	}
	is := func(key string, want any) func() bool { return func() bool { return value(key) == want } }
	paths := func(key string) []string { p, _ := value(key).([]string); return p }
	set := func(key string, v any) {
		l.t.Helper()
		if err := l.plugins.SetSetting("clips", key, v); err != nil {
			l.t.Fatal(err)
		}
	}
	typeIn := func(s string) { l.off(func(ctx context.Context) error { return l.in.Type(ctx, s) }) }
	entryText := func(w *gtk.Widget) (s string) {
		l.gtk(func() { s = w.Cast().(*gtk.Entry).Text() })
		return s
	}

	// A key acts on the control it was pressed on, and the next key too.
	focusOn := func(w *gtk.Widget) (on bool) {
		l.gtk(func() {
			f := l.mainWindow().Focus()
			on = f != nil && (gtk.BaseWidget(f).Eq(w) || gtk.BaseWidget(f).IsAncestor(w))
		})
		return on
	}
	keeps := func(what string, w *gtk.Widget) {
		l.t.Helper()
		time.Sleep(300 * time.Millisecond)
		if !focusOn(w) {
			l.t.Errorf("%s lost the focus", what)
			l.gtk(func() { w.GrabFocus() })
		}
	}
	grab := func(w *gtk.Widget) { l.gtk(func() { w.GrabFocus() }) }
	pageSwitch := func(n int) (w *gtk.Widget) {
		l.gtk(func() { w = l.mainWidgets(named("switch"))[n] })
		return w
	}
	enabled := func(n int, want bool) func() bool {
		return func() bool { return l.plugins.List()[n].Enabled == want }
	}
	gallery := pageSwitch(0)
	grab(gallery)
	l.key("space")
	eventually("Gallery off", enabled(0, false))
	keeps("the switch turned off", gallery)
	l.key("space")
	eventually("the question", func() bool {
		return len(l.mainLabels(copybook.PluginsAskTurnOn("Gallery"))) > 0
	})
	time.Sleep(200 * time.Millisecond) // it counts once it was on screen
	l.key("tab")                       // from Cancel to Turn on
	l.key("enter")
	eventually("Gallery on", enabled(0, true))
	keeps("the switch turned on", gallery)

	timer := len(l.plugins.List()) - 1
	press("Timer", labelled("Timer"))
	l.settled("Timer open")
	var removeTimer *gtk.Widget
	l.gtk(func() {
		found := l.mainWidgets(button(copybook.Text(copybook.PluginsRemove)))
		removeTimer = found[len(found)-1]
	})
	l.counted.refuses.Store(true)
	grab(removeTimer)
	l.key("enter")
	l.settled("the question about Timer")
	l.key("tab")
	l.key("enter")
	eventually("the refusal to remove", func() bool { return len(l.mainLabels("the disk is full")) > 0 })
	keeps("Remove", removeTimer)
	l.counted.refuses.Store(false)
	if len(l.plugins.List()) != timer+1 {
		l.t.Fatal("Timer is gone")
	}
	press("Timer", labelled("Timer"))
	l.settled("Timer closed")

	// write types s over what the entry has, and sees that it arrived before the next key goes out.
	write := func(w *gtk.Widget, s string) {
		l.t.Helper()
		l.gtk(func() { w.Cast().(*gtk.Entry).SelectRegion(0, -1) })
		typeIn(s)
		for end := time.Now().Add(svWait); entryText(w) != s; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				l.t.Fatalf("typed %q, the entry has %q", s, entryText(w))
			}
		}
	}

	press("Clip maker", labelled("Clip maker"))
	l.scene("plugins-settings", l.settled("its settings"))

	sound := one("the switch", in("Sound", settingRow, named("switch")))
	press("Sound", sound)
	eventually("sound off", is("sound", false))
	grab(sound)
	l.key("space")
	eventually("sound on", is("sound", true))
	keeps("the switch of a setting", sound)

	// A number out of range: the host's words, and the true value again.
	seconds := one("the entry", in("Length", settingRow, named("entry")))
	press("Length", seconds)
	write(seconds, "99")
	l.key("enter")
	eventually("the refusal", func() bool { return says("Length", settingRow, "can't be more than 60") })
	if s := entryText(seconds); s != "8" {
		l.t.Errorf("after a refusal the entry has %q", s)
	}
	l.scene("plugins-refused", l.settled("the refusal"))
	write(seconds, "ten")
	l.key("enter")
	eventually("no number", func() bool { return says("Length", settingRow, copybook.Text(copybook.PluginsNotNumber)) })
	write(seconds, "12")
	l.key("tab")
	eventually("12 seconds", is("seconds", 12.0))

	// The list is read again every two seconds, which must not touch what is being typed.
	sign := one("the entry", in("Signature", settingRow, named("entry")))
	press("Signature", sign)
	typeIn("Ana ")
	set("sign", "someone else")
	time.Sleep(2500 * time.Millisecond)
	typeIn("Souza")
	if s := entryText(sign); s != "Ana Souza" {
		l.t.Errorf("a new list changed the text being typed to %q", s)
	}
	l.key("enter")
	eventually("the signature", is("sign", "Ana Souza"))

	// One change for a whole drag.
	scale := one("the slider", in("Quality", settingRow, named("scale")))
	reveal(scale)
	var r desktop.Rect
	l.gtk(func() { r = desktop.Rect{W: float64(scale.Width()), H: float64(scale.Height())} })
	mid := at("the slider", scale)
	knob := desktop.Point{X: mid.X - r.W/2 + 8 + (r.W-16)*75/90, Y: mid.Y} // 85 of 10 to 100
	before := l.counted.sets.Load()
	held, stop := make(chan bool), make(chan struct{})
	go func() {
		seen := false
		for {
			select {
			case <-stop:
				held <- seen
				return
			case <-time.After(5 * time.Millisecond):
				got := make(chan bool, 1)
				l.app.dispatch.Post(func() { got <- scale.HasCSSClass("dragging") })
				seen = <-got || seen
			}
		}
	}()
	l.off(func(ctx context.Context) error {
		return l.in.Drag(ctx, knob, desktop.Point{X: mid.X - r.W/4, Y: mid.Y})
	})
	close(stop)
	if !<-held {
		l.t.Error("GTK doesn't mark a held slider the way the page expects")
	}
	eventually("the drag sent", func() bool { v, _ := value("quality").(float64); return v < 60 })
	l.settled("the slider at rest")
	if n := l.counted.sets.Load() - before; n < 1 || n > 3 {
		l.t.Errorf("a drag sent %d changes", n)
	}
	// Held while the list is read again, with another value in it.
	shown := func() (v float64) {
		l.gtk(func() { v = scale.Cast().(*gtk.Scale).Value() })
		return v
	}
	was := shown()
	l.gtk(func() { scale.AddCSSClass("dragging") })
	set("quality", 95.0)
	time.Sleep(2500 * time.Millisecond)
	if got := shown(); got != was {
		l.t.Errorf("a new list moved a held slider from %v to %v", was, got)
	}
	l.gtk(func() { scale.RemoveCSSClass("dragging") })
	eventually("the slider follows once let go", func() bool { return shown() == 95 })
	press("Reset", one("Reset", in("Quality", settingRow, button("Reset"))))
	eventually("the default", is("quality", 70.0))
	eventually("Reset gone", func() bool { return len(in("Quality", settingRow, button("Reset"))) == 0 })
	var focused bool
	l.gtk(func() { focused = scale.IsFocus() })
	if !focused {
		l.t.Error("Reset took the focus with it")
	}
	l.key("right")
	eventually("a step with the keyboard", is("quality", 75.0))

	press("Tall", labelled("Tall"))
	eventually("tall", is("shape", "tall"))

	// More choices than fit are a menu. An outside change waits until it closes.
	drop := one("the menu", in("Style", settingRow, named("dropdown")))
	menuState := func() (open bool, chosen uint, height int) {
		l.gtk(func() {
			d := drop.Cast().(*gtk.DropDown)
			for w := d.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
				if p, ok := w.(*gtk.Popover); ok {
					open = p.Visible()
				}
			}
			chosen, height = d.Selected(), d.Height()
		})
		return open, chosen, height
	}
	opens := func(want bool) func() bool {
		return func() bool { open, _, _ := menuState(); return open == want }
	}
	shows := func(want uint) func() bool {
		return func() bool { _, chosen, _ := menuState(); return chosen == want }
	}
	if _, _, h := menuState(); h > 32 {
		l.t.Errorf("a closed menu is %d px high", h)
	}
	press("Style", drop)
	eventually("the menu open", opens(true))
	l.scene("plugins-menu-open", l.settled("the menu"))
	l.key("down") // from "Like a film" to "Cut out of paper"
	sent := l.counted.sets.Load()
	set("style", "pixels")
	time.Sleep(2500 * time.Millisecond)
	if open, chosen, _ := menuState(); !open || chosen != 0 {
		l.t.Errorf("a new list left the menu open=%v on line %d", open, chosen)
	}
	l.key("down") // the line the keyboard was on is kept: now "Drawn with a pencil"
	l.key("enter")
	eventually("the picked line", is("style", "pencil"))
	eventually("the menu closed", opens(false))
	eventually("the picked line shown", shows(2))
	if n := l.counted.sets.Load() - sent; n != 1 {
		l.t.Errorf("one pick sent %d changes", n)
	}
	l.gtk(func() {
		focused = false
		for _, d := range winDescendants(drop) {
			focused = focused || gtk.BaseWidget(d).IsFocus()
		}
	})
	if !focused {
		l.t.Error("a pick took the focus with it")
	}
	l.key("space")
	eventually("the menu open with the keyboard", opens(true))
	set("style", "clay")
	time.Sleep(2500 * time.Millisecond)
	if open, chosen, _ := menuState(); !open || chosen != 2 {
		l.t.Errorf("a new list left the menu open=%v on line %d", open, chosen)
	}
	sent = l.counted.sets.Load()
	l.key("esc")
	eventually("the outside change once closed", shows(3))
	if n := l.counted.sets.Load() - sent; n != 0 || value("style") != "clay" {
		l.t.Errorf("closing the menu sent %d changes, style is %v", n, value("style"))
	}
	l.scene("plugins-choices", l.settled("the choices"))

	// Paths.
	remove, add := copybook.Text(copybook.PluginsRemove), copybook.Text(copybook.PluginsAddFolder)
	var asked plugins.Pick
	picks := func(list []string, err error) {
		l.gtk(func() {
			l.choose = func(_ *gtk.Window, what plugins.Pick, done func([]string, error)) { asked = what; done(list, err) }
		})
	}
	press("Remove", one("Remove", in("~/Pictures/Photos", pathRow, button(remove))))
	eventually("a path less", func() bool { return len(paths("photos")) == 1 })
	picks([]string{"~/Pictures/A", "~/Pictures/B"}, nil)
	press(add, one(add, in("Photos to use", settingRow, button(add))))
	eventually("two paths more", func() bool { return len(paths("photos")) == 3 })
	if asked.Write || asked.Files {
		l.t.Errorf("the chooser was opened for %+v", asked)
	}
	picks([]string{"~/.ssh"}, nil)
	addPhoto := one(add, in("Photos to use", settingRow, button(add)))
	reveal(addPhoto)
	grab(addPhoto)
	l.key("enter")
	eventually("the refusal of a path", func() bool { return says("Photos to use", settingRow, "keeps keys") })
	if len(paths("photos")) != 3 {
		l.t.Errorf("after a refusal: %q", paths("photos"))
	}
	keeps("Add folder", addPhoto)
	l.scene("plugins-paths", l.settled("the paths"))

	// A long list folds, and so do the paths that aren't on this computer.
	const music = "Music to use"
	count := func(n int) func() bool {
		return func() bool { return len(in(music, settingRow, button(remove))) == n }
	}
	whole := paths("music")
	gone := copybook.PluginsMissing(4, true)
	if !count(5)() || !says(music, settingRow, gone) {
		l.t.Error("a long list isn't folded")
	}
	reveal(labelled(music))
	l.scene("plugins-folded", l.settled("the folded list"))
	all := one("the fold", in(music, settingRow, button(copybook.PluginsShowAll(8))))
	press("Show all", all)
	eventually("all eight", count(8))
	press("the missing", labelled(gone))
	eventually("the missing too", count(12))
	reveal(labelled(music))
	l.scene("plugins-unfolded", l.settled("the whole list"))
	time.Sleep(2500 * time.Millisecond)
	if !count(12)() {
		l.t.Error("a new list folded what the user opened")
	}
	press("Remove", one("Remove", in("~/Musik", pathRow, button(remove))))
	without := slices.DeleteFunc(slices.Clone(whole), func(p string) bool { return p == "~/Musik" })
	eventually("a missing path less", func() bool { return slices.Equal(paths("music"), without) })
	eventually("its line gone", count(11))
	reveal(all)
	grab(all)
	l.key("enter")
	eventually("fewer", count(8))
	keeps("Show fewer", all)
	picks([]string{"~/Musik"}, nil)
	press(add, one(add, in(music, settingRow, button(add))))
	eventually("the path at the end", func() bool { return slices.Equal(paths("music"), append(slices.Clone(without), "~/Musik")) })
	press("the missing", labelled(copybook.PluginsMissing(3, true)))
	eventually("the path just added stays", count(6))
	set("music", []string{"~/Musique", "~/Música"})
	eventually("only the line", func() bool { return count(0)() && says(music, settingRow, copybook.PluginsMissing(2, false)) })
	reveal(labelled(music))
	l.scene("plugins-all-missing", l.settled("only missing paths"))

	// Without a chooser the path is typed.
	picks(nil, errors.New("no portal"))
	file := copybook.Text(copybook.PluginsAddFile)
	press(file, one(file, in("Draft lists", settingRow, button(file))))
	l.settled("the entry in its place")
	if !asked.Write || !asked.Files {
		l.t.Errorf("the chooser was opened for %+v", asked)
	}
	typeIn("~/drafts.txt") // the entry has the focus
	l.scene("plugins-typed-path", l.settled("the path"))
	l.key("enter")
	eventually("the typed path", func() bool { return slices.Equal(paths("drafts"), []string{"~/drafts.txt"}) })
	press("Clip maker", labelled("Clip maker"))
	l.settled("closed again")

	press("Gallery", labelled("Gallery"))
	l.scene("plugins-open", l.settled("its folders"))
	folders := func() []core.PluginFolder { return l.plugins.List()[0].Folders }
	press("the switch of a folder", one("the switch", in("~/Designs", pathRow, named("switch"))))
	eventually("the folder off", func() bool { return !folders()[0].On })
	picks([]string{"~/.ssh", "/srv/art"}, nil)
	heading := copybook.Text(copybook.PluginsFolders)
	press(add, one(add, in(heading, folderPart, button(add))))
	eventually("the folder added", func() bool { return len(folders()) == 4 && says(heading, folderPart, "keeps keys") })
	press("Remove", one("Remove", in("~/Pictures/Photos", pathRow, button(remove))))
	eventually("the folder removed", func() bool { return len(folders()) == 3 })
	l.scene("plugins-folders", l.settled("the folders changed"))

	// The desktop's own dialog, or the entry where there is none.
	l.gtk(func() { l.choose = plugins.DesktopChooser })
	press(add, one(add, in(heading, folderPart, button(add))))
	time.Sleep(time.Second)
	l.scene("plugins-chooser", l.settled("the chooser"))
	l.key("esc")
	l.settled("the chooser closed")
	if len(folders()) != 3 {
		l.t.Error("a dismissed chooser added a folder")
	}
	press("Gallery", labelled("Gallery"))
	l.gtk(func() {
		for _, w := range l.mainWidgets(named("scrolledwindow")) {
			w.Cast().(*gtk.ScrolledWindow).VAdjustment().SetValue(0)
		}
	})
	l.settled("closed again")
}
