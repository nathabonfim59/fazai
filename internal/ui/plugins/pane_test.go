package plugins

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/permtext"
)

// paneRig is a Pane whose UI thread is the test: posted work waits in ch, timers for ring.
type paneRig struct {
	t      *testing.T
	p      *Pane
	host   core.Plugins
	ch     chan func()
	timers []*paneTimer
}

type paneTimer struct {
	d    time.Duration
	fn   func()
	dead bool
}

func newPaneRig(t *testing.T, host core.Plugins) *paneRig {
	t.Helper()
	r := &paneRig{t: t, host: host, ch: make(chan func(), 64)}
	r.p = NewPane(host, func(fn func()) bool { r.ch <- fn; return true }, func() {})
	r.p.after = func(d time.Duration, fn func()) func() {
		w := &paneTimer{d: d, fn: fn}
		r.timers = append(r.timers, w)
		return func() { w.dead = true }
	}
	r.p.Open()
	r.settle()
	t.Cleanup(r.p.Close)
	return r
}

// settle runs what the host answers until nothing is under way.
func (r *paneRig) settle() {
	r.t.Helper()
	for r.p.reading || r.p.acting > 0 || len(r.ch) > 0 {
		select {
		case fn := <-r.ch:
			fn()
		case <-time.After(5 * time.Second):
			r.t.Fatal("the host never answered")
		}
	}
	r.p.Lines()
}

func (r *paneRig) ring(d time.Duration) {
	for _, w := range slices.Clone(r.timers) {
		if w.d == d && !w.dead {
			w.dead = true
			w.fn()
		}
	}
}

func (r *paneRig) all() (out []Control) {
	for _, l := range r.p.Lines() {
		out = append(out, l.Items...)
	}
	return out
}

func (r *paneRig) has(key string) bool {
	return slices.ContainsFunc(r.all(), func(c Control) bool { return c.Key == key })
}

func (r *paneRig) get(key string) Control {
	r.t.Helper()
	all := r.all()
	i := slices.IndexFunc(all, func(c Control) bool { return c.Key == key })
	if i < 0 {
		r.t.Fatalf("no control %q", key)
	}
	return all[i]
}

func (r *paneRig) click(key string, on bool) {
	r.t.Helper()
	r.get(key)
	r.p.Click(key, on)
	r.settle()
}

func (r *paneRig) info(id string) core.PluginInfo {
	for _, i := range r.host.List() {
		if i.ID == id {
			return i
		}
	}
	return core.PluginInfo{}
}

func (r *paneRig) value(key string) any {
	i := r.info("clips")
	return settingOf(i, key).Value
}

func TestPaneClosedRowsAreShort(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	n := map[string]int{}
	for _, l := range r.p.Lines() {
		id, _, _ := strings.Cut(l.Items[0].Key, "/")
		if l.Items[0].Kind != KindRule {
			n[id]++
		}
	}
	if n["gallery"] != 2 || n["steps"] != 2 || n["clips"] != 2 || n["timer"] != 3 {
		t.Errorf("lines of closed rows: %v, want 2 and one more for an error", n)
	}
}

func TestPaneOrderOfAnOpenRow(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("gallery/row", true)
	r.click("clips/row", true)
	var keys []string
	for _, c := range r.all() {
		keys = append(keys, c.Key)
	}
	for _, order := range [][]string{
		{"gallery/row", "gallery/folders", "gallery/folders/add", "gallery/may", "gallery/say", "gallery/version", "clips/row"},
		{"clips/row", "clips/settings", "clips/setting/sound", "clips/setting/drafts/add", "clips/may", "clips/say", "clips/version", "clips/remove"},
	} {
		last := -1
		for _, k := range order {
			i := slices.Index(keys, k)
			if i <= last {
				t.Errorf("%s is at %d, after %d", k, i, last)
			}
			last = i
		}
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if k == "" || seen[k] {
			t.Errorf("key %q is empty or twice", k)
		}
		seen[k] = true
	}
	if r.has("gallery/remove") {
		t.Error("a plugin that comes with fazai can be removed")
	}
	for _, c := range r.all() {
		if c.Kind.Takes() && c.Text == "" && c.Name == "" {
			t.Errorf("%s has no name for assistive technology", c.Key)
		}
		if c.Heir != "" && !seen[c.Heir] {
			t.Errorf("the focus of %s would go to %q, which isn't there", c.Key, c.Heir)
		}
	}
}

func TestPaneTurningOnAsks(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("steps/on", true)
	if r.info("steps").Enabled {
		t.Fatal("it went on without a question")
	}
	if c := r.get("steps/granting"); !strings.Contains(c.Text, "Run fazai's own tools") || !strings.Contains(c.Text, "Remember your steps") {
		t.Errorf("the question lists %q", c.Text)
	}
	if got := r.p.TakeFocus(); got != "steps/cancel" {
		t.Errorf("the focus goes to %q", got)
	}
	if !r.get("steps/yes").Grants || r.get("steps/cancel").Grants {
		t.Error("the button that grants isn't marked, or Cancel is")
	}
	r.click("steps/cancel", false)
	if r.has("steps/yes") || r.info("steps").Enabled {
		t.Error("Cancel left the question or turned it on")
	}
	r.click("steps/on", true)
	r.p.Look(0, 10, 10)
	r.p.Look(0, 10, 10)
	r.click("steps/yes", false)
	if !r.info("steps").Enabled {
		t.Error("the answer didn't turn it on")
	}
}

func TestPaneAsksAgainWhenThePermissionsChanged(t *testing.T) {
	host := &moody{list: []core.PluginInfo{info("a", false, "Read files")}}
	r := newPaneRig(t, host)
	r.click("a/on", true)
	r.p.TakeFocus()
	r.p.Look(0, 10, 10)
	r.p.Look(0, 10, 10)
	host.list = []core.PluginInfo{info("a", false, "Read files", "Run commands")}
	r.click("a/yes", false)
	if host.enabled {
		t.Fatal("it was turned on with permissions nobody saw")
	}
	if c := r.get("a/granting"); !strings.Contains(c.Text, "Run commands") || !r.has("a/changed") {
		t.Errorf("the new question lists %q", c.Text)
	}
	if got := r.p.TakeFocus(); got != "a/cancel" {
		t.Errorf("the focus goes to %q", got)
	}
}

func TestPaneLongQuestion(t *testing.T) {
	list := permtext.List("Read files in ", "Read files in", "", []permtext.Place{{Path: "~/.config/app", Settings: true}, {Path: "~/b"}})
	r := newPaneRig(t, &moody{list: []core.PluginInfo{info("a", false, list)}})
	looks := 0
	r.p.Watch(func() { looks++ })
	r.click("a/on", true)
	first, last, _, ok := r.p.Asking()
	if !ok || first != "a/ask" || last != "a/granting/2" || !r.has(last) {
		t.Fatalf("the question goes from %q to %q", first, last)
	}
	if c := r.get("a/granting/1"); c.Tone != ToneWarn || !strings.Contains(c.Text, "Careful: ") {
		t.Errorf("the warning is %+v", c)
	}
	for _, key := range []string{"a/cancel", "a/yes"} {
		if c := r.get(key); !strings.Contains(c.Hint, "~/.config/app. Careful: ") {
			t.Errorf("%s doesn't tell a screen reader of the warning: %q", key, c.Hint)
		}
	}
	r.p.Look(0, 10, 30)
	r.p.Look(0, 10, 30)
	if c := r.get("a/yes"); c.Text != "Show the rest" {
		t.Errorf("the button says %q", c.Text)
	}
	r.ring(lookEvery)
	if r.click("a/yes", false); looks != 1 || !r.p.TakeRest() || r.p.TakeRest() || !r.has("a/yes") {
		t.Errorf("%d looks, or the button doesn't show the rest", looks)
	}
	r.p.Look(10, 30, 30)
	r.p.Look(10, 30, 30)
	if _, _, _, ok := r.p.Asking(); ok || r.get("a/yes").Text != "Turn on" {
		t.Error("it was read, and still waits")
	}
}

func TestPaneRemoveAsks(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("clips/row", true)
	r.click("clips/remove", false)
	if r.info("clips").ID == "" || r.p.TakeFocus() != "clips/cancel" {
		t.Fatal("Remove didn't ask, or the focus isn't on Cancel")
	}
	r.click("clips/yes", false)
	if r.info("clips").ID != "" || r.has("clips/row") {
		t.Error("it is still there")
	}
}

func TestPaneSettings(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("clips/row", true)
	r.click("clips/setting/sound", false)
	r.click("clips/setting/shape/pick/tall", true)
	if r.value("sound") != false || r.value("shape") != "tall" {
		t.Errorf("sound %v, shape %v", r.value("sound"), r.value("shape"))
	}
	r.click("clips/setting/sound/reset", false)
	if r.value("sound") != true || r.has("clips/setting/sound/reset") {
		t.Error("Reset did nothing or stayed")
	}

	if r.has("clips/setting/style") {
		t.Error("the long choice starts open")
	}
	r.click("clips/setting/style/open", false)
	if c := r.get("clips/setting/style"); len(c.Rows) != 5 || c.Selected != 0 {
		t.Errorf("the list is %+v", c)
	}
	r.p.Choose("clips/setting/style", 3)
	r.settle()
	if r.value("style") != "clay" || r.get("clips/setting/style").Selected != 3 || !strings.HasPrefix(r.get("clips/setting/style/open").Text, "Made of clay") {
		t.Errorf("style %v", r.value("style"))
	}
}

func TestPaneFieldsWaitForTheUser(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("clips/row", true)
	const at = "clips/setting/seconds"
	r.p.Type(at, "12")
	r.ring(pollEvery)
	r.settle()
	if r.get(at).Text != "12" || r.value("seconds") != 8.0 {
		t.Fatal("reading the list again took what was typed, or sent it")
	}
	r.p.Send(at)
	r.settle()
	if r.value("seconds") != 12.0 {
		t.Errorf("sent %v", r.value("seconds"))
	}
	r.p.Type(at, "600")
	r.p.Send(at)
	r.settle()
	if c := r.get(at + "/failure"); !strings.Contains(c.Text, "can't be more than 60") || r.get(at).Text != "12" {
		t.Errorf("a refusal shows %q and the field %q", c.Text, r.get(at).Text)
	}
	r.p.Type(at, "soon")
	r.p.Send(at)
	r.settle()
	if !strings.Contains(r.get(at+"/failure").Text, "isn't a number") || r.get(at).Text != "12" {
		t.Error("a word passed for a number")
	}
	r.p.Type(at, "30")
	if !r.p.Revert(at) || r.p.Revert(at) || r.get(at).Text != "12" {
		t.Error("Revert kept what was typed")
	}
	// Closing the row takes the field away, not what was typed in it.
	r.p.Type(at, "15")
	r.click("clips/row", false)
	if r.value("seconds") != 15.0 {
		t.Errorf("closing the row left %v", r.value("seconds"))
	}
}

func TestPaneSliderSendsWhenItRests(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("clips/row", true)
	const at = "clips/setting/quality"
	c := r.get(at)
	if c.Max != 18 || c.Pos != 15 || c.Text != "85%" {
		t.Fatalf("the slider is %+v", c)
	}
	r.p.Slide(at, 3)
	r.p.Slide(at, 4)
	r.ring(pollEvery)
	r.settle()
	if r.value("quality") != 85.0 || r.get(at).Pos != 4 || r.get(at+"/value").Text != "30%" {
		t.Fatalf("while it moves: %v at %+v", r.value("quality"), r.get(at))
	}
	r.ring(restFor)
	r.settle()
	if r.value("quality") != 30.0 || r.get(at).Pos != 4 {
		t.Errorf("at rest: %v", r.value("quality"))
	}
}

func TestPanePaths(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("clips/row", true)
	if c := r.get("clips/setting/drafts/allows"); c.Tone != ToneWarn || !strings.Contains(c.Text, "change and delete") {
		t.Errorf("a list for writing says %+v", c)
	}
	if k, ok := r.p.Picks("clips/setting/drafts/add"); !ok || !k.Files || !k.Write || !strings.Contains(k.Title(), "delete") {
		t.Errorf("its chooser is for %+v", k)
	}
	if k, ok := r.p.Picks("clips/setting/photos/add"); !ok || k.Files || k.Write {
		t.Errorf("the chooser for photos is for %+v", k)
	}
	if _, ok := r.p.Picks("clips/remove"); ok {
		t.Error("Remove opens a chooser")
	}

	// The four that aren't on this computer are one line, until it is opened.
	if r.has("clips/setting/music/path/~/Musik") || !strings.Contains(r.get("clips/setting/music/missing").Text, "4 more") {
		t.Error("the missing paths aren't folded into one line")
	}
	r.click("clips/setting/music/missing", false)
	r.click("clips/setting/music/path/~/Musik", false)
	if list := r.value("music").([]string); slices.Contains(list, "~/Musik") || len(list) != 11 {
		t.Errorf("music is %v", list)
	}
	r.p.Add("clips/setting/photos/add", []string{"~/New"})
	r.settle()
	if !slices.Contains(r.value("photos").([]string), "~/New") {
		t.Error("the path wasn't added")
	}
	r.p.Add("clips/setting/photos/add", []string{"~/.ssh/x"})
	r.settle()
	if c := r.get("clips/setting/photos/failure"); !strings.Contains(c.Text, "keeps keys") {
		t.Errorf("the refusal is %q", c.Text)
	}
	r.p.Refuse("clips/setting/photos/add", "not now")
	if r.get("clips/setting/photos/failure").Text != "not now" {
		t.Error("a chooser's failure isn't shown")
	}
}

func TestPaneFolders(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	r.click("gallery/row", true)
	if !strings.Contains(r.get("gallery/folders/path/asked/~/Exports/note").Text, "change and delete") {
		t.Error("a folder it can write in has no warning")
	}
	r.click("gallery/folders/path/asked/~/Designs", false)
	r.click("gallery/folders/path/added/~/Pictures/Photos", false)
	f := r.info("gallery").Folders
	if len(f) != 2 || f[0].On {
		t.Errorf("folders are %+v", f)
	}
	r.p.Add("gallery/folders/add", []string{"~/A", "~/.ssh/b"})
	r.settle()
	if f = r.info("gallery").Folders; len(f) != 3 || f[2].Write {
		t.Errorf("folders are %+v", f)
	}
	if !strings.Contains(r.get("gallery/folders/refused").Text, "keeps keys") {
		t.Error("the refused folder isn't said")
	}
}

// Whatever lets a plugin do more is marked, since a window treats those apart.
func TestPaneMarksWhatGrants(t *testing.T) {
	r := newPaneRig(t, fake.NewPlugins())
	if err := r.host.SetSetting("clips", "music", []string{}); err != nil {
		t.Fatal(err)
	}
	r.p.Open()
	r.settle()
	r.click("gallery/row", true)
	r.click("clips/row", true)
	r.click("steps/on", true)
	var got []string
	for _, c := range r.all() {
		if c.Grants {
			got = append(got, c.Key)
		}
	}
	want := []string{"gallery/folders/path/asked/~/Designs", "gallery/folders/path/asked/~/Exports", "gallery/folders/add", "steps/yes",
		"clips/setting/photos/reset", "clips/setting/photos/add", "clips/setting/music/reset", "clips/setting/music/add", "clips/setting/drafts/add"}
	if !slices.Equal(got, want) {
		t.Errorf("marked are\n%q, want\n%q", got, want)
	}
}

func TestPaneKeepsFailuresAndStopsWhenClosed(t *testing.T) {
	list := []core.PluginInfo{info("a", true)}
	r := newPaneRig(t, &moody{list: list, err: errors.New("disk full")})
	r.click("a/on", false)
	if c := r.get("a/problem"); c.Text != "disk full" || c.Tone != ToneBad || !r.get("a/on").On {
		t.Errorf("a failure shows as %+v", c)
	}
	r.p.Hide()
	r.timers = nil
	r.ring(pollEvery)
	if r.p.reading {
		t.Error("a hidden page reads")
	}
	r.p.Close()
	r.p.Click("a/on", false)
	if r.p.acting != 0 {
		t.Error("a closed page acts")
	}
}

func TestShorten(t *testing.T) {
	for _, c := range [][4]string{
		{"/home/a", "/home/a/Pictures", "/", "~/Pictures"}, {"/home/a", "/home/ab/x", "/", "/home/ab/x"},
		{"/", "/srv/x", "/", "/srv/x"}, {`C:\Users\a`, `C:\Users\a\Music`, `\`, `~\Music`}, {`C:\Users\a`, `D:\x`, `\`, `D:\x`},
	} {
		if got := shortenIn(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%s in %s is %s, want %s", c[1], c[0], got, c[3])
		}
	}
}
