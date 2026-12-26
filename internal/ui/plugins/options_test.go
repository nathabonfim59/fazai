package plugins

import (
	"slices"
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

func opened(t *testing.T) (*fake.Plugins, *model) {
	t.Helper()
	p := fake.NewPlugins()
	m := &model{}
	m.setInfos(p.List())
	return p, m
}

func viewOf(t *testing.T, m *model, key string) settingView {
	t.Helper()
	for _, v := range m.find("clips").optionsView().settings {
		if v.key == key {
			return v
		}
	}
	t.Fatalf("no setting %s", key)
	return settingView{}
}

func TestASettingShowsWhatWasChosenUntilItSettles(t *testing.T) {
	p, m := opened(t)
	if !m.set("clips", "seconds", 12.0) || m.set("clips", "seconds", 12.0) {
		t.Fatal("a change isn't made exactly once")
	}
	m.setInfos(p.List()) // the page reads the list while the change is under way
	if v := viewOf(t, m, "seconds"); v.value != 12.0 || !v.changed {
		t.Errorf("under way: %+v", v)
	}
	m.settled("clips", settingID("seconds"), apply(p, func(p core.Plugins) error { return p.SetSetting("clips", "seconds", 12.0) }))
	if v := viewOf(t, m, "seconds"); v.value != 12.0 || v.failure != "" {
		t.Errorf("settled: %+v", v)
	}
	if !m.set("clips", "seconds", 99.0) {
		t.Fatal("no change")
	}
	m.settled("clips", settingID("seconds"), apply(p, func(p core.Plugins) error { return p.SetSetting("clips", "seconds", 99.0) }))
	if v := viewOf(t, m, "seconds"); v.value != 12.0 || !strings.Contains(v.failure, "60") {
		t.Errorf("refused: %+v", v)
	}
	m.setInfos(p.List())
	if viewOf(t, m, "seconds").failure == "" || viewOf(t, m, "quality").failure != "" {
		t.Error("the refusal went away by itself, or is on another setting")
	}
	if !m.set("clips", "seconds", nil) || viewOf(t, m, "seconds").value != 8.0 || viewOf(t, m, "seconds").changed {
		t.Error("Reset doesn't go back to the default")
	}
}

// The failure of a value that a newer one replaced is about nothing on screen.
func TestOnlyTheLastValueCanFail(t *testing.T) {
	p, m := opened(t)
	m.set("clips", "seconds", 99.0)
	m.set("clips", "seconds", 20.0)
	m.settled("clips", settingID("seconds"), result{infos: p.List(), failure: "too long"})
	if v := viewOf(t, m, "seconds"); v.value != 20.0 || v.failure != "" {
		t.Errorf("after the first: %+v", v)
	}
	_ = p.SetSetting("clips", "seconds", 20.0)
	m.settled("clips", settingID("seconds"), result{infos: p.List()})
	if v := viewOf(t, m, "seconds"); v.value != 20.0 || v.failure != "" {
		t.Errorf("after both: %+v", v)
	}
}

func TestQuickPathChangesKeepEachOther(t *testing.T) {
	p, m := opened(t)
	paths := func() []string { return viewOf(t, m, "photos").value.(pathList).paths() }
	long := paths()[1]
	edits := []pathEdit{{add: []string{"~/.ssh"}}, {add: []string{"/a", "/b"}}, {remove: long}}
	for _, c := range edits {
		if !m.edit("clips", "photos", c) {
			t.Fatalf("%+v is no change", c)
		}
	}
	if got := paths(); !slices.Equal(got, []string{"~/Pictures/Photos", "~/.ssh", "/a", "/b"}) {
		t.Errorf("under way: %q", got)
	}
	for _, c := range edits {
		m.settled("clips", settingID("photos"), apply(p, func(p core.Plugins) error { return editPaths(p, "clips", "photos", c) }))
	}
	v := viewOf(t, m, "photos")
	if got := paths(); !slices.Equal(got, []string{"~/Pictures/Photos", "/a", "/b"}) || !strings.Contains(v.failure, "keeps keys") {
		t.Errorf("settled: %q, %q", got, v.failure)
	}
	if m.edit("clips", "photos", pathEdit{add: []string{"/a"}}) {
		t.Error("a path that is there was added again")
	}
	if !m.set("clips", "photos", nil) || len(paths()) != 0 || viewOf(t, m, "photos").changed {
		t.Error("Reset left paths")
	}
}

func TestWhatAListAllowsIsSaid(t *testing.T) {
	_, m := opened(t)
	read, write := viewOf(t, m, "photos").pathsView(), viewOf(t, m, "drafts").pathsView()
	if read.about != copybook.Text(copybook.PluginsCanRead) || read.warn || read.write || read.files {
		t.Errorf("read: %+v", read)
	}
	if write.about != copybook.Text(copybook.PluginsCanWrite) || !write.warn || !write.write || !write.files {
		t.Errorf("write: %+v", write)
	}
	if v := (settingView{shape: shape{access: core.PathNone}, value: pathList("")}).pathsView(); v.about != "" || v.warn {
		t.Errorf("none: %+v", v)
	}
}

func TestFolders(t *testing.T) {
	p, m := opened(t)
	view := func() pathsView { return m.find("gallery").optionsView().folders }
	folders := m.find("gallery").info.Folders
	if v := view(); len(v.lines) != 3 || !v.lines[0].asked || v.lines[1].note == "" || v.lines[2].asked || !v.adds {
		t.Fatalf("folders: %+v", v)
	}
	if !m.folder("gallery", folders[0], false) || view().lines[0].on {
		t.Error("the switch isn't off at once")
	}
	m.settled("gallery", folderID(folders[0]), result{infos: p.List(), failure: "disk full"})
	if l := view().lines[0]; !l.on || l.failure != "disk full" {
		t.Errorf("refused: %+v", l)
	}
	if !m.folder("gallery", folders[2], false) || len(view().lines) != 2 {
		t.Error("a removed folder stays")
	}
	paths := []string{"~/.ssh", "/srv/art"}
	if !m.addFolders("gallery", paths) || m.addFolders("gallery", nil) {
		t.Error("adding")
	}
	m.settled("gallery", addFolderID, apply(p, func(p core.Plugins) error { return addFolders(p, "gallery", paths) }))
	v := view()
	if !strings.Contains(v.failure, "keeps keys") || !slices.ContainsFunc(v.lines, func(l pathLine) bool { return l.path == "/srv/art" }) {
		t.Errorf("one refused, one added: %+v", v)
	}
	if m.find("steps").optionsView().hasFolders {
		t.Error("a plugin without folders shows them")
	}
}

func TestLongListsFold(t *testing.T) {
	p, m := opened(t)
	view := func() pathsView { return viewOf(t, m, "music").pathsView() }
	names := func(lines []pathLine) (out []string) {
		for _, l := range lines {
			out = append(out, l.path)
		}
		return out
	}
	stored := func() []string {
		i := slices.IndexFunc(p.List()[2].Settings, func(s core.PluginSetting) bool { return s.Key == "music" })
		return p.List()[2].Settings[i].Value.([]string)
	}
	edit := func(c pathEdit) {
		t.Helper()
		if !m.edit("clips", "music", c) {
			t.Fatalf("%+v is no change", c)
		}
		m.settled("clips", settingID("music"), apply(p, func(p core.Plugins) error { return editPaths(p, "clips", "music", c) }))
	}
	whole := stored()
	v := view()
	if len(v.lines) != foldTo || v.total != 8 || v.all || len(v.gone) != 4 || v.opened {
		t.Fatalf("at first: %+v", v)
	}
	m.unfold("clips", settingID("music"), false)
	m.unfold("clips", settingID("music"), true)
	if v = view(); len(v.lines) != 8 || !v.all || v.total != 8 || !v.opened {
		t.Errorf("unfolded: %+v", v)
	}
	m.unfold("clips", settingID("music"), false)
	m.unfold("clips", settingID("music"), true)

	// Folding is only about the screen: a change is made to the whole list, in its order.
	edit(pathEdit{add: []string{"/new"}})
	if got := stored(); !slices.Equal(got, append(slices.Clone(whole), "/new")) {
		t.Errorf("stored %q", got)
	}
	if v = view(); len(v.lines) != foldTo+1 || v.lines[foldTo].path != "/new" || v.total != 9 {
		t.Errorf("a path just added: %+v", v)
	}
	// One that isn't on this computer, or that the host writes in another way, shows too.
	edit(pathEdit{remove: "~/Musik"})
	edit(pathEdit{add: []string{"~/Musik"}})
	if v = view(); !slices.Contains(names(v.lines), "~/Musik") || len(v.gone) != 3 {
		t.Errorf("a missing path just added: %+v", v)
	}
	m.edit("clips", "music", pathEdit{add: []string{"/srv/x/"}})
	_ = p.SetSetting("clips", "music", append(stored(), "/srv/x"))
	m.settled("clips", settingID("music"), result{infos: p.List()})
	if v = view(); !slices.Contains(names(v.lines), "/srv/x") {
		t.Errorf("a path the host wrote in another way: %+v", v)
	}

	_ = p.SetSetting("clips", "music", []string{"~/Musique", "~/Música"})
	m.setInfos(p.List())
	if v = view(); len(v.lines) != 0 || len(v.gone) != 2 || v.total != 0 {
		t.Errorf("all missing: %+v", v)
	}
	// Reset brings the defaults back folded: nobody added them.
	m.set("clips", "music", nil)
	m.settled("clips", settingID("music"), apply(p, func(p core.Plugins) error { return p.SetSetting("clips", "music", nil) }))
	if v = view(); v.total != 8 || len(v.lines) > foldTo+1 {
		t.Errorf("after Reset: %+v", v)
	}

	six := make([]pathLine, foldOver)
	var w pathsView
	if w.fill(six, false, false); len(w.lines) != foldOver || w.total != 0 {
		t.Error("six paths fold")
	}
	warned := make([]pathLine, 9)
	warned[7].note, warned[8].failure = "It can also change", "no"
	w = pathsView{}
	if w.fill(warned, false, false); len(w.lines) != foldTo+2 || w.total != 9 {
		t.Errorf("a warning was folded away: %+v", w)
	}
}

func TestNumbers(t *testing.T) {
	for in, want := range map[string]float64{" 12 ": 12, "1,5": 1.5, "-0.25": -0.25} {
		if got, ok := parseNumber(in); !ok || got != want {
			t.Errorf("%q is %v, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "ten", "NaN", "inf", "1,000.5", "1,2,3"} {
		if got, ok := parseNumber(in); ok {
			t.Errorf("%q is %v", in, got)
		}
	}
	s := shape{min: 0.1, max: 1, step: 0.1}
	if got := formatNumber(s.snap(0.31)); got != "0.3" {
		t.Errorf("snapped to %s", got)
	}
	if s.snap(7) != 1 || s.snap(-7) != 0.1 {
		t.Error("a slider leaves its range")
	}
	if withUnit(5, "%") != "5%" || withUnit(1.5, "s") != "1.5 s" || withUnit(2, "") != "2" {
		t.Error("units")
	}
}

func TestChoicesThatFitAreSegments(t *testing.T) {
	_, m := opened(t)
	_, few := viewOf(t, m, "shape").shape.choices()
	_, many := viewOf(t, m, "style").shape.choices()
	if len(few) != 3 || !segmented(few) || len(many) != 5 || segmented(many) {
		t.Errorf("%q %v, %q %v", few, segmented(few), many, segmented(many))
	}
}

func TestOptionTextCantLie(t *testing.T) {
	e := &entry{info: core.PluginInfo{Settings: []core.PluginSetting{{
		Key: "a", Type: core.SettingPaths, Label: "Safe\u202eelif", Value: []string{"/a\nb\u202e"}, Default: []string{}}}}}
	v := e.optionsView().settings[0]
	if l := v.pathsView().lines[0].path; strings.ContainsAny(v.shape.label+l, "\u202e\n") {
		t.Errorf("label %q, path %q", v.shape.label, l)
	}
	e.info.Settings[0] = core.PluginSetting{Key: "a", Type: core.SettingChoice, Value: "x\u202e", Choices: []core.PluginChoice{
		{Value: "x\u202e"}, {Value: "y", Label: "No\nYes\u202e"}}}
	_, captions := e.optionsView().settings[0].shape.choices()
	if len(captions) != 2 || strings.ContainsAny(strings.Join(captions, ""), "\u202e\n") {
		t.Errorf("choices %q", captions)
	}
}

func TestAGoneSettingIsSaid(t *testing.T) {
	p, m := opened(t)
	if m.set("clips", "none", 1.0) || m.edit("none", "x", pathEdit{}) || m.set("none", "x", true) {
		t.Error("something unknown was changed")
	}
	if err := editPaths(p, "clips", "none", pathEdit{add: []string{"/a"}}); err == nil {
		t.Error("no error")
	}
}
