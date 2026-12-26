package plugin

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nathabonfim59/fazai/internal/core"
)

// a folder of plugin.json exchanged for a link after the user's yes.
func TestExchangedPluginFolder(t *testing.T) {
	p := newPlace(t)
	work := filepath.Join(p.home, "Work", "x")
	os.MkdirAll(work, 0o700)
	a := accessFor(&Permissions{Read: []string{"~/Work/x"}}, p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	a.private = []string{p.private}
	os.Remove(work)
	link(t, filepath.Dir(p.secret), work)
	if b, err := a.readFile("~/Work/x/id", 100); err == nil {
		t.Errorf("permission: read %q", b)
	}
}

// the same through a whole Manager and a plugin's own Lua.
func TestLinkInPluginJSON(t *testing.T) {
	r := newRig(t).start()
	writeFile(t, filepath.Join(r.home, ".ssh", "id"), "SECRET")
	os.MkdirAll(filepath.Join(r.home, "Work"), 0o700)
	link(t, filepath.Join(r.home, ".ssh"), filepath.Join(r.home, "Work", "x"))
	r.refusesFolder(`{"write":["~/Work/x"]}`)
	r.refusesFolder(`{"read":["~/Work/x/deeper"]}`)
}

// the default of a setting of paths.
func TestLinkInDefault(t *testing.T) {
	p := newPlace(t)
	work := filepath.Join(p.home, "Work", "x")
	link(t, filepath.Dir(p.secret), work)
	mf := &Manifest{Settings: []Setting{{Key: "dirs", Type: core.SettingPaths, Access: core.PathRead, def: []string{"~/Work/x"}}}}
	a := newFileAccess(p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	a.private = []string{p.private}
	// Even when it was agreed to as it is.
	you := choices{places: []agreedPlace{{Path: work, Real: filepath.Dir(p.secret)}}}
	for _, you := range []choices{{}, you} {
		a.now.Store(accessOf(mf, p.home, you, false))
		if b, err := a.readFile("~/Work/x/id", 100); !errors.Is(err, errDenied) {
			t.Errorf("read %q %v", b, err)
		}
	}
}

// a single allowed file exchanged for a link to its neighbour between find and open.
func TestExchangedFile(t *testing.T) {
	p := newPlace(t)
	one, other := filepath.Join(p.home, "Work", "a.txt"), filepath.Join(p.home, "Work", "other.txt")
	writeFile(t, other, "NEIGHBOUR")
	f, err := checkUserPath(p.home, []string{p.private, p.state}, one, true)
	if err != nil {
		t.Fatal(err)
	}
	a := newFileAccess(p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	a.now.Store(&access{grants: []grant{{path: f.Path, real: f.Real, user: true, file: true}}})
	root, s, err := a.open(one, false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	os.Remove(one)
	link(t, "other.txt", one)
	h, err := root.OpenFile(s.rel, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := a.checkOpen(root, s, h, one); err == nil {
		b, _ := io.ReadAll(h)
		t.Errorf("read %q", b)
	}
}

// what PowerShell runs at its start.
func TestPowerShellProfile(t *testing.T) {
	p := newPlace(t)
	docs := filepath.Join(p.home, "Documents")
	os.MkdirAll(docs, 0o700)
	a := p.agree(docs)
	for _, d := range []string{"PowerShell", "WindowsPowerShell"} {
		if _, err := a.writeFile(filepath.Join(docs, d, "Microsoft.PowerShell_profile.ps1"), text("x")); err == nil {
			t.Error("wrote the profile of ", d)
		}
	}
}

// fazai's own program in a folder the plugin may write to.
func TestOwnProgram(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := newPlace(t)
	a := accessFor(&Permissions{Write: []string{filepath.Dir(exe)}}, p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	a.programs = programFolders(os.Environ(), p.home)
	if _, err := a.find(exe, true); err == nil {
		t.Error("may replace the running program")
	}
}

// the copy, or plugins.json itself, is gone.
func TestAgreedCopyGone(t *testing.T) {
	r := newRig(t).start()
	r.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	if err := r.SetEnabled("notes", false); err != nil {
		t.Fatal(err)
	}
	r.edited(func(st *diskState) { st.Plugins["notes"].Enabled = true })
	if st, err := r.disk.load(); err != nil || st.Plugins["notes"].Enabled {
		t.Fatal("control: the guard doesn't work at all ", err)
	}
	os.Remove(r.disk.sub(agreedFile))
	if st, err := r.disk.load(); err != nil || st.Plugins["notes"].Enabled {
		t.Error("without the copy the plugin is on ", err)
	}
}

func TestPluginsFileGone(t *testing.T) {
	r := newRig(t).start()
	st, err := r.disk.load()
	if err != nil {
		t.Fatal(err)
	}
	st.BuiltInOff = []string{"b"}
	st.switchFolder("b", "/o", true)
	st.setValue("b", "dirs", json.RawMessage(`[]`))
	if err := r.disk.save(st); err != nil {
		t.Fatal(err)
	}
	r.edited(func(st *diskState) { st.BuiltInOff, st.FoldersOff, st.Settings = nil, nil, nil })
	if st, _ := r.disk.load(); len(st.BuiltInOff) != 1 || len(st.FoldersOff["b"]) != 1 {
		t.Fatal("control: the guard doesn't work at all")
	}
	os.Remove(r.disk.sub(stateFile))
	st, err = r.disk.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.BuiltInOff) != 1 || len(st.FoldersOff["b"]) != 1 || st.Settings["b"]["dirs"] == nil {
		t.Errorf("without plugins.json: off %v, folders off %v, settings %v", st.BuiltInOff, st.FoldersOff, st.Settings)
	}
}

// refusesFolder checks that a plugin with these permissions can't even be installed.
func (r *rig) refusesFolder(permissions string) {
	r.t.Helper()
	if _, err := r.Install(pluginZip(r.t, "bad-one", permissions, ""), false); !errors.Is(err, errDenied) {
		r.t.Errorf("%s: %v", permissions, err)
	}
}

const usesWork = `{"write":["~/Work/x"]}`

// worker is a plugin that is on, with a tool that writes and reads in ~/Work/x.
func worker(t *testing.T) (r *rig, use func() error) {
	r = newRig(t).start()
	r.add("work", usesWork, `fazai.tool { name = "use", description = "x", run = function()
		fazai.write("~/Work/x/a.txt", "hello") return fazai.read("~/Work/x/a.txt") end }`)
	return r, func() error { _, err := r.call(t.Context(), "work_use", `{}`); return err }
}

// What the user agreed to is the folder, also for one of plugin.json.
func TestPluginFolderMoves(t *testing.T) {
	r, use := worker(t)
	work, other := filepath.Join(r.home, "Work", "x"), filepath.Join(r.home, "Other")
	if err := use(); err != nil { // it makes the folder
		t.Fatal(err)
	}
	if err := use(); err != nil {
		t.Fatal(err)
	}
	st, err := r.disk.load()
	if err != nil || len(st.Places["work"]) != 1 || !samePath(st.Places["work"][0].Real, realPath(work)) || st.Places["work"][0].ID != placeID(work, false) {
		t.Fatalf("%+v %v", st.Places, err)
	}
	// Gone, it is made again.
	os.RemoveAll(work)
	if err := use(); err != nil {
		t.Fatal(err)
	}
	refused := func(what string) {
		t.Helper()
		if err := use(); err == nil || !strings.Contains(err.Error(), "allowed") {
			t.Errorf("%s: %v", what, err)
		}
		if f := r.get("work").Folders; len(f) != 1 || f[0].On {
			t.Errorf("%s: shown as %+v", what, f)
		}
	}
	again := func() {
		t.Helper()
		if err := r.SetFolder("work", "~/Work/x", true, true); err != nil {
			t.Fatal(err)
		}
		if err := use(); err != nil {
			t.Error("agreed again: ", err)
		}
	}
	if placeID(work, false) != "" {
		if err := os.Rename(work, work+"-old"); err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(work, 0o700)
		refused("another folder")
		again()
	}
	os.RemoveAll(work)
	os.MkdirAll(other, 0o700)
	link(t, other, work)
	refused("a link")
	if _, err := os.Stat(filepath.Join(other, "a.txt")); err == nil {
		t.Error("wrote where the link leads")
	}
	again()
	// A place of keys isn't agreed to by asking again.
	os.Remove(work)
	writeFile(t, filepath.Join(r.home, ".ssh", "id"), "SECRET")
	link(t, filepath.Join(r.home, ".ssh"), work)
	refused("keys")
	if err := r.SetFolder("work", "~/Work/x", true, true); !errors.Is(err, errDenied) {
		t.Error(err)
	}
}

// The yes is for where the folder led in the question, which says so.
func TestPlaceInTheQuestion(t *testing.T) {
	r, _ := worker(t)
	work := filepath.Join(r.home, "Work", "x")
	if err := r.SetEnabled("work", false); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"One", "Two", "Work"} {
		os.MkdirAll(filepath.Join(r.home, d), 0o700)
	}
	link(t, filepath.Join(r.home, "One"), work)
	shown := func(to string) {
		t.Helper()
		if s := strings.Join(r.get("work").Permissions, "\n"); !strings.Contains(s, own("~/Work/x (which leads to ~/"+to+")")) {
			t.Error(s)
		}
	}
	shown("One")
	os.Remove(work)
	link(t, filepath.Join(r.home, "Two"), work)
	if err := r.SetEnabled("work", true); !errors.Is(err, errPlacesChanged) {
		t.Errorf("exchanged after it was shown: %v", err)
	}
	shown("Two")
	if err := r.SetEnabled("work", true); err != nil {
		t.Fatal(err)
	}
	shown("Two")
}

// Where a folder leads can't be changed in plugins.json.
func TestPlacesInPluginsFile(t *testing.T) {
	r, use := worker(t)
	if err := use(); err != nil {
		t.Fatal(err)
	}
	r.edited(func(st *diskState) { st.Places["work"][0].Real = "/elsewhere" })
	st, err := r.disk.load()
	if err != nil || !samePath(st.Places["work"][0].Real, realPath(filepath.Join(r.home, "Work", "x"))) {
		t.Errorf("%+v %v", st.Places, err)
	}
}

func TestOtherProgramsSettings(t *testing.T) {
	r := newRig(t).start()
	writeFile(t, filepath.Join(r.home, ".config", "app", "a"), "x")
	r.add("conf", `{"read":["~/.config/app"]}`, `fazai.tool { name = "t", description = "x", run = function() return fazai.read("~/.config/app/a") end }`)
	if got, err := r.call(t.Context(), "conf_t", `{}`); err != nil || got != "x" {
		t.Errorf("%q %v", got, err)
	}
	if s := strings.Join(r.get("conf").Permissions, "\n"); !strings.Contains(s, own("Other programs keep their settings in ~/.config/app, which may hold passwords")) {
		t.Error(s)
	}
	_, err := r.Install(pluginZip(t, "bad-one", `{"read":["~/.config/chromium"]}`, ""), false)
	wantErr(t, err, whyKeys)
}

// The plugins that come with fazai are on without a question: what their folders are the first time
// is what counts.
func TestBuiltInPlaces(t *testing.T) {
	mf := `{"id":"shows","name":"Shows","version":"1.0.0","api":1,"main":"main.lua",
		"settings":[{"key":"dirs","type":"paths","label":"Folders","access":"read","default":["~/Pictures","~/Keys"]}]}`
	r := newRig(t, func(o *Options) {
		o.BuiltIn = fstest.MapFS{"shows/plugin.json": {Data: []byte(mf)}, "shows/main.lua": {Data: []byte(
			`fazai.tool { name = "t", description = "x", run = function(a) return fazai.read(a.p) end, params = { p = { type = "string" } } }`)}}
	})
	pics := filepath.Join(r.home, "Pictures")
	writeFile(t, filepath.Join(pics, "a"), "x")
	writeFile(t, filepath.Join(r.home, ".ssh", "id"), "SECRET")
	link(t, filepath.Join(r.home, ".ssh"), filepath.Join(r.home, "Keys"))
	r.start()
	read := func(p string) error {
		_, err := r.call(t.Context(), "shows_t", `{"p":`+inJSON(p)+`}`)
		return err
	}
	if err := read("~/Pictures/a"); err != nil {
		t.Error(err)
	}
	if err := read("~/Keys/id"); err == nil {
		t.Error("read a key")
	}
	if err := os.Rename(pics, pics+"-old"); err != nil {
		t.Fatal(err)
	}
	link(t, pics+"-old", pics)
	if err := read("~/Pictures/a"); err == nil {
		t.Error("read where the link leads")
	}
	if err := r.agreeBuiltIns(); err != nil { // as a restart does
		t.Fatal(err)
	}
	if err := read("~/Pictures/a"); err == nil {
		t.Error("a restart agreed")
	}
	if err := errors.Join(r.SetEnabled("shows", false), r.SetEnabled("shows", true)); err != nil {
		t.Fatal(err)
	}
	if err := read("~/Pictures/a"); err != nil {
		t.Error("agreed again: ", err)
	}
}

// Some places are refused by their names alone, on every system alike.
func TestKeyPlaces(t *testing.T) {
	for _, p := range []string{"~/.ssh", "~/Work/.ssh", "~/.gnupg/x", "~/.config", "~/.CONFIG/Chromium/Default", "~/.config/google-chrome", "~/.config/gh", "~/.config/fazai",
		"~/.local", "~/.local/share", "~/.local/share/keyrings", "~/.var/app", "~/.var/app/org.mozilla.firefox/x", "~/snap", "~/snap/firefox", "~/.mozilla",
		"~/Library", "~/Library/Keychains", "~/Library/Application Support", "~/library/application support/google/chrome/Default", "~/Library/Safari", "~/Library/Application Support/fazai",
		"~/AppData", "~/AppData/Local", "~/AppData/Roaming", "~/AppData/Local/Google", "~/AppData/Local/Microsoft/Edge/User Data", "~/AppData/Roaming/Mozilla", "~/AppData/Roaming/fazai",
		"~/AppData/Roaming/Microsoft/Credentials", "/home/ana/.config/chromium", `C:\Users\ana\AppData\Local\Google\Chrome`, "/mnt/old/ana/.ssh", "~/.netrc"} {
		if checkFolder(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	for _, p := range []string{"~/.config/app", "~/.config/chromium-notes", "~/.local/share/app", "~/.var/app/org.gimp.GIMP", "~/Library/Application Support/x", "~/AppData/Roaming/x",
		`C:\Users\ana\AppData\Roaming\x`, "~/Work/config/chromium", "~/Library/Mobile Documents/x"} {
		if err := checkFolder(p); err != nil {
			t.Errorf("%q %v", p, err)
		}
	}
}

// And by what they are: a browser's profile that a link moved elsewhere is still one.
func TestMovedKeyPlace(t *testing.T) {
	p := newPlace(t)
	profile := filepath.Join(p.home, "Work", "browser", "profile")
	os.MkdirAll(filepath.Join(profile, "Default"), 0o700)
	os.MkdirAll(filepath.Join(p.home, ".config"), 0o700)
	link(t, profile, filepath.Join(p.home, ".config", "chromium"))
	lookAgain()
	for dir, why := range map[string]string{profile: whyKeys, filepath.Join(profile, "Default"): whyKeys, filepath.Dir(profile): whyHoldsKeys} {
		if _, err := findPlace(p.home, nil, nil, dir, false); !errors.Is(err, errDenied) || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", dir, err)
		}
	}
	if _, err := findPlace(p.home, nil, nil, filepath.Join(p.home, "Work", "other"), false); err != nil {
		t.Error(err)
	}
	// The same where the environment puts settings elsewhere.
	conf := filepath.Join(p.home, "conf")
	os.MkdirAll(filepath.Join(conf, "vivaldi"), 0o700)
	lookAgain()
	if _, err := findPlace(p.home, []string{conf}, nil, filepath.Join(conf, "vivaldi"), false); !errors.Is(err, errDenied) {
		t.Error(err)
	}
}

func TestStartsItself(t *testing.T) {
	p := newPlace(t)
	at := func(rel string) string { return filepath.Join(p.home, filepath.FromSlash(rel)) }
	for _, rel := range []string{".config/autostart/x.sh", ".bashrc", ".config/fish/config.fish", ".config/systemd/user/x.service", ".local/share/applications/x", "Desktop/x.desktop", "Work/X.DESKTOP",
		"Library/LaunchAgents/x.plist", "Library/Services/x", "Work/library/launchagents/x.plist", "AppData/Roaming/Microsoft/Windows/Start Menu/Programs/Startup/x.lnk",
		"Documents/PowerShell/profile.ps1", "OneDrive/Documents/PowerShell/x.ps1", "Dokumente/WindowsPowerShell/Modules/x/x.psm1", "Docs/PowerShell/Modules/x.psm1", "Docs/Microsoft.VSCode_profile.ps1"} {
		if !startsItself(p.home, nil, at(rel)) {
			t.Errorf("%s may be written", rel)
		}
	}
	for _, rel := range []string{"Work/a.txt", "Work/library/services/x.go", "Work/dotfiles/.bashrc", "Work/PowerShell/src/x.ps1", "Work/.git/hooks/post-commit", "Work/.envrc", "Desktop/x.txt", "Work/autostart/x"} {
		if startsItself(p.home, nil, at(rel)) {
			t.Errorf("%s may not be written", rel)
		}
	}
	// A folder of settings that is kept elsewhere and linked.
	dots := at("Work/dots/start")
	os.MkdirAll(dots, 0o700)
	os.MkdirAll(at(".config"), 0o700)
	link(t, dots, at(".config/autostart"))
	startSpots.of = "" // the places on disk are only looked for now and then
	if !startsItself(p.home, nil, filepath.Join(dots, "x")) {
		t.Error("the linked folder may be written to")
	}
	a := p.agree(at("Work"))
	if _, err := a.writeFile(filepath.Join(dots, "x"), text("x")); !errors.Is(err, errDenied) {
		t.Error(err)
	}
	if _, err := a.writeFile(at("Work/x.desktop"), text("x")); !errors.Is(err, errDenied) {
		t.Error(err)
	}
	if _, err := a.writeFile(at("Work/.git/hooks/x"), text("x")); err != nil {
		t.Error(err)
	}
}

func TestOwnFolders(t *testing.T) {
	base := realPath(t.TempDir())
	app := filepath.Join(base, "Fazai.app")
	exe := writeFile(t, filepath.Join(app, "Contents", "MacOS", "fazai"), "x")
	writeFile(t, filepath.Join(app, "Contents", "Resources", "extension", "manifest.json"), "{}")
	home := filepath.Join(base, "ana")
	a := &fileAccess{home: home, programs: ownFoldersOf(exe)}
	for _, rel := range []string{"Contents/MacOS/fazai", "Contents/MacOS/fazai-voice", "Contents/Resources/extension/x.js", "Contents/Info.plist"} {
		if err := a.checkTarget(filepath.Join(app, filepath.FromSlash(rel))); !errors.Is(err, errDenied) {
			t.Errorf("%s: %v", rel, err)
		}
	}
	link(t, app, filepath.Join(base, "alias"))
	if err := a.checkTarget(filepath.Join(base, "alias", "Contents", "x")); !errors.Is(err, errDenied) {
		t.Error("through a link: ", err)
	}
	if err := a.checkTarget(filepath.Join(base, "other", "x")); err != nil {
		t.Error(err)
	}
	bin := writeFile(t, filepath.Join(base, "pre", "bin", "fazai"), "x")
	writeFile(t, filepath.Join(base, "pre", "share", "fazai", "extension", "manifest.json"), "{}")
	a.programs = ownFoldersOf(bin)
	for _, rel := range []string{"bin/fazai-keeper", "lib/fazai/fazai-keeper", "share/fazai/extension/manifest.json"} {
		if err := a.checkTarget(filepath.Join(base, "pre", filepath.FromSlash(rel))); !errors.Is(err, errDenied) {
			t.Errorf("%s: %v", rel, err)
		}
	}
}

// What is changed has its folder opened first and judged by that, and then only that one is used.
func TestExchangedBeforeChange(t *testing.T) {
	p := newPlace(t)
	work := filepath.Join(p.home, "Work")
	off, sub := filepath.Join(work, "off"), filepath.Join(work, "sub")
	writeFile(t, filepath.Join(off, "a.txt"), "OFF")
	writeFile(t, filepath.Join(sub, "a.txt"), "sub")
	f, err := checkUserFolder(p.home, nil, work)
	if err != nil {
		t.Fatal(err)
	}
	f.Write = true
	a := newFileAccess(p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	a.now.Store(accessOf(&Manifest{}, p.home, choices{folders: []userFolder{f}, off: []string{off}}, false))
	path := filepath.Join(sub, "a.txt")
	root, s, err := a.open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	in, err := a.openParent(root, s, s.rel, path)
	if err != nil {
		t.Fatal(err)
	}
	in.Close()
	if err := os.Rename(sub, sub+"-old"); err != nil {
		t.Fatal(err)
	}
	link(t, "off", sub)
	if in, err := a.openParent(root, s, s.rel, path); !errors.Is(err, errDenied) {
		if err == nil {
			in.Close()
		}
		t.Errorf("the folder that is off: %v", err)
	}
	// A place that starts programs is judged the same way.
	os.Remove(sub)
	os.MkdirAll(filepath.Join(work, "Documents", "PowerShell"), 0o700)
	link(t, filepath.Join("Documents", "PowerShell"), sub)
	if in, err := a.openParent(root, s, s.rel, path); !errors.Is(err, errDenied) {
		if err == nil {
			in.Close()
		}
		t.Errorf("PowerShell's folder: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(off, "a.txt")); string(b) != "OFF" {
		t.Errorf("%q", b)
	}
}

// A single file stays allowed when a program saves it anew, but not in another folder.
func TestAllowedFileSaved(t *testing.T) {
	p := newPlace(t)
	dir := filepath.Join(p.home, "Work")
	one := filepath.Join(dir, "a.txt")
	f, err := checkUserPath(p.home, nil, one, true)
	if err != nil {
		t.Fatal(err)
	}
	a := newFileAccess(p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	a.now.Store(&access{grants: []grant{{path: f.Path, real: f.Real, id: f.ID, user: true, file: true, write: true}}})
	writeFile(t, one+".new", "saved")
	if err := os.Rename(one+".new", one); err != nil {
		t.Fatal(err)
	}
	if b, err := a.readFile(one, 100); err != nil || string(b) != "saved" {
		t.Errorf("%q %v", b, err)
	}
	if _, err := a.writeFile(one, text("ours")); err != nil {
		t.Error(err)
	}
	if b, err := a.readFile(one, 100); err != nil || string(b) != "ours" {
		t.Errorf("%q %v", b, err)
	}
	if f.ID == "" {
		return // this disk doesn't tell folders apart
	}
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, one, "OTHER")
	if b, err := a.readFile(one, 100); err == nil {
		t.Errorf("read %q", b)
	}
}

// A folder exchanged while a question about it is open isn't the one of the yes.
func TestExchangedWhileAsked(t *testing.T) {
	r, _ := worker(t)
	r.put(withSettings("p-p", "1", `{}`, `{"key":"dirs","type":"paths","label":"Folders","access":"read","default":["~/Two"]}`), "")
	r.on("p-p")
	mf := r.current("p-p").b.manifest
	work, one, two := filepath.Join(r.home, "Work", "x"), filepath.Join(r.home, "One"), filepath.Join(r.home, "Two")
	for _, d := range []string{one, two, filepath.Dir(work)} {
		os.MkdirAll(d, 0o700)
	}
	if err := errors.Join(r.SetSetting("p-p", "dirs", []string{}), r.SetEnabled("work", false)); err != nil {
		t.Fatal(err)
	}
	swap := func(to string) {
		t.Helper()
		os.Remove(work)
		link(t, to, work)
	}
	swap(one)
	at, err := r.folderPlace(mf, choices{}, work, false)
	_, list, err2 := r.addedPaths(&mf.Settings[0], "p-p", []string{work})
	found, err3 := r.disk.read(stateFile)
	if err := errors.Join(err, err2, err3); err != nil {
		t.Fatal(err)
	}
	found.Plugins["work"] = &diskEntry{Enabled: true}
	question, asked := r.outsideText(found, []string{"work"})
	if !strings.Contains(question, own("which leads to ~/One")) {
		t.Error(question)
	}
	swap(two)
	if err := r.setFolder("p-p", work, true, false, &at); !errors.Is(err, errFolderChanged) {
		t.Errorf("folder: %v", err)
	}
	if err := r.setSetting("p-p", "dirs", []string{work}, list); !errors.Is(err, errPathsChanged) {
		t.Errorf("setting: %v", err)
	}
	if err := r.adopt(found, []string{"work"}, asked); !errors.Is(err, errPlacesChanged) {
		t.Errorf("plugins.json: %v", err)
	}
	// A default that is put back is agreed to as it is then.
	_, list, err = r.addedPaths(&mf.Settings[0], "p-p", nil)
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	os.Remove(two)
	link(t, one, two)
	if err := r.setSetting("p-p", "dirs", nil, list); !errors.Is(err, errPathsChanged) {
		t.Errorf("default: %v", err)
	}
	if err := r.SetSetting("p-p", "dirs", nil); err != nil {
		t.Error(err)
	}
}
