package plugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

// edited changes plugins.json the way a text editor or a command would.
func (r *rig) edited(change func(*diskState)) {
	r.t.Helper()
	st, err := r.disk.read(stateFile)
	if err != nil || st == nil {
		r.t.Fatal("plugins.json: ", err)
	}
	change(st)
	data, err := json.Marshal(st)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.disk.sub(stateFile), data, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func TestGuardOfPluginsFile(t *testing.T) {
	list := func(s string) map[string]map[string]json.RawMessage {
		return map[string]map[string]json.RawMessage{"a": {"dirs": json.RawMessage(s)}}
	}
	one := `[{"path":"/w/one","real":"/w/one","access":"read"}]`
	agreed := func() *diskState {
		return &diskState{BuiltInOff: []string{"b"},
			Plugins: map[string]*diskEntry{
				"a":   {Enabled: true, Hash: "h", Granted: []string{"x", "y"}},
				"off": {},
			},
			Folders:    map[string][]userFolder{"a": {{Path: "/f", Real: "/f", ID: "1"}}},
			FoldersOff: map[string][]string{"a": {"/o"}},
			Settings:   list(one),
		}
	}
	for name, tc := range map[string]struct {
		change func(*diskState)
		more   bool
	}{
		"nothing":              {func(*diskState) {}, false},
		"turned off":           {func(s *diskState) { s.Plugins["a"].Enabled = false }, false},
		"removed":              {func(s *diskState) { delete(s.Plugins, "a") }, false},
		"the file gone":        {func(s *diskState) { *s = diskState{Plugins: map[string]*diskEntry{}} }, true},
		"fewer permissions":    {func(s *diskState) { s.Plugins["a"].Granted = []string{"x"} }, false},
		"a folder less":        {func(s *diskState) { s.Folders = nil }, false},
		"a folder more off":    {func(s *diskState) { s.FoldersOff["a"] = append(s.FoldersOff["a"], "/p") }, false},
		"another setting":      {func(s *diskState) { s.Settings["a"]["speed"] = json.RawMessage("3") }, false},
		"an empty list":        {func(s *diskState) { s.Settings = list("[]") }, false},
		"a built-in one off":   {func(s *diskState) { s.BuiltInOff = append(s.BuiltInOff, "c") }, false},
		"turned on":            {func(s *diskState) { s.Plugins["off"].Enabled = true }, true},
		"a new one, on":        {func(s *diskState) { s.Plugins["new"] = &diskEntry{Enabled: true} }, true},
		"a new one, off":       {func(s *diskState) { s.Plugins["new"] = &diskEntry{} }, false},
		"more permissions":     {func(s *diskState) { s.Plugins["a"].Granted = append(s.Plugins["a"].Granted, "z") }, true},
		"other files":          {func(s *diskState) { s.Plugins["a"].Hash = "i" }, true},
		"another folder of it": {func(s *diskState) { s.Plugins["a"].Link = "/dev" }, true},
		"any folder there":     {func(s *diskState) { s.Folders["a"] = []userFolder{{Path: "/f", Real: "/f"}} }, true},
		"a folder":             {func(s *diskState) { s.Folders["a"] = append(s.Folders["a"], userFolder{Path: "/g", Real: "/g"}) }, true},
		"writing in a folder":  {func(s *diskState) { s.Folders["a"][0].Write = true }, true},
		"a folder elsewhere":   {func(s *diskState) { s.Folders["a"][0].Real = "/g" }, true},
		"a folder back on":     {func(s *diskState) { s.FoldersOff = nil }, true},
		"a built-in one on":    {func(s *diskState) { s.BuiltInOff = nil }, true},
		"a longer list":        {func(s *diskState) { s.Settings = list(strings.Replace(one, "/w/one", "/w/two", 2)) }, true},
		"a list with more":     {func(s *diskState) { s.Settings = list(strings.Replace(one, `"read"`, `"write"`, 1)) }, true},
		"a list gone":          {func(s *diskState) { s.Settings = nil }, true},
	} {
		found := agreed()
		tc.change(found)
		st, more := guard(found, agreed())
		if (len(more) > 0) != tc.more {
			t.Errorf("%s: more = %v, want %v", name, more, tc.more)
		}
		// What is used gives nothing beyond what was agreed to, so it passes itself.
		if _, again := guard(st, agreed()); len(again) > 0 {
			t.Errorf("%s: what is left still adds something for %v", name, again)
		}
		if !tc.more {
			if a, b := mustJSON(t, st), mustJSON(t, found); a != b {
				t.Errorf("%s: became %s, want %s", name, a, b)
			}
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestChangedPluginsFileIsAsked(t *testing.T) {
	asked := make(chan Outside, 4)
	r := newRig(t, func(o *Options) { o.Outside = func(c Outside) { asked <- c } })
	r.start()
	r.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	r.add("other", `{}`, `fazai.phrase { match = "other", run = function() return "other" end }`)
	if err := r.SetEnabled("notes", false); err != nil {
		t.Fatal(err)
	}
	on := func(id string) bool { i, _ := r.Info(id); return i.Enabled }
	next := func() Outside {
		t.Helper()
		select {
		case o := <-asked:
			return o
		case <-time.After(5 * time.Second):
			t.Fatal("nothing was asked")
			return Outside{}
		}
	}
	i, err := r.Info("notes")
	if err != nil {
		t.Fatal(err)
	}
	enable := func(st *diskState) { st.Plugins["notes"] = &diskEntry{Enabled: true, Hash: i.Hash} }

	r.edited(enable)
	if err := r.SetEnabled("other", false); err != nil { // reads the file again, and writes it
		t.Fatal(err)
	}
	o := next()
	if on("notes") || !strings.Contains(o.Detail, "id notes, on") || !strings.Contains(o.Detail, "not by fazai") {
		t.Errorf("on %v, asked %q", on("notes"), o.Detail)
	}
	if st, err := r.disk.load(); err != nil || st.Plugins["notes"].Enabled {
		t.Error("saving another change took the plugin over ", err)
	}
	if err := o.Run(t.Context()); err != nil || !on("notes") {
		t.Errorf("after a yes: %v, on %v", err, on("notes"))
	}

	if err := r.SetEnabled("notes", false); err != nil {
		t.Fatal(err)
	}
	r.edited(enable)
	if err := r.SetEnabled("other", true); err != nil {
		t.Fatal(err)
	}
	if err := next().Drop(); err != nil || on("notes") {
		t.Errorf("after a no: %v, on %v", err, on("notes"))
	}
	if len(asked) != 0 {
		t.Error("it was asked more than once")
	}
}

// The command line works on the folder only while no fazai runs: a command could otherwise point
// it away from the daemon and change the files itself.
func TestCommandLineKeepsOutOfARunningDaemon(t *testing.T) {
	r := newRig(t)
	r.start()
	r.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	if _, err := os.Stat(filepath.Join(r.state, "plugins", agreedFile)); err != nil {
		t.Fatal(err)
	}
	cli, err := New(Options{StateDir: r.state, ConfigDir: filepath.Join(r.state, "c"), Home: r.home})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if err := cli.SetEnabled("notes", false); err == nil || !strings.Contains(err.Error(), "fazai is running") {
		t.Errorf("while fazai runs: %v", err)
	}
	if all := cli.List(); !slices.ContainsFunc(all, func(p core.PluginInfo) bool { return p.ID == "notes" && p.Enabled }) {
		t.Errorf("the list = %+v", all)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cli.SetEnabled("notes", false); err != nil {
		t.Errorf("after fazai: %v", err)
	}
}

// What the user took from a plugin that comes with fazai stays taken when the files are deleted,
// emptied or damaged.
func TestGoneFilesGiveNothing(t *testing.T) {
	r := newRig(t)
	want := func(name string, st *diskState, err error) {
		t.Helper()
		if err != nil || len(st.BuiltInOff) != 1 || len(st.FoldersOff["plug-b"]) != 1 || string(st.Settings["plug-b"]["dirs"]) != "[]" {
			t.Errorf("%s: %+v, %v", name, st, err)
		}
	}
	put := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(r.disk.sub(name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	agreed := &diskState{Version: stateVersion, BuiltInOff: []string{"plug-b"}, FoldersOff: map[string][]string{"plug-a": {"/o"}, "plug-b": {"/o"}},
		Plugins: map[string]*diskEntry{"plug-a": {Enabled: true}}, Settings: map[string]map[string]json.RawMessage{"plug-b": {"dirs": json.RawMessage("[]")}}}
	r.disk.daemon.Store(true)
	if err := r.disk.save(agreed); err != nil {
		t.Fatal(err)
	}
	put(stateFile, "\n")
	st, err := r.disk.load()
	want("emptied", st, err)
	put(stateFile, "{")
	if _, err := r.disk.load(); err == nil {
		t.Error("a damaged file is taken")
	}
	want("damaged", r.disk.sure(), nil)
	if err := os.Remove(r.disk.sub(stateFile)); err != nil {
		t.Fatal(err)
	}
	st, err = r.disk.load()
	want("deleted", st, err)
	if h, _ := r.disk.compare(); !slices.Equal(h.more, []string{"plug-b"}) || len(h.never) > 0 {
		t.Errorf("asked about %v", h.more) // a, which is gone, has nothing to ask
	}
	if err := os.Remove(r.disk.sub(agreedFile)); err != nil {
		t.Fatal(err)
	}
	if h, err := r.disk.compare(); err != nil || len(h.more) > 0 {
		t.Errorf("a new install: asked about %v, %v", h.more, err)
	}
}

// Without a copy what gives plugins something is off until the user answers, and the question says
// why. Without an answer it is asked the same way at the next start, whatever was changed between.
func TestPluginsWithoutACopy(t *testing.T) {
	for name, broken := range map[string]string{"no copy": "", "a damaged one": "{", "another version's": `{"version":9}`} {
		for _, yes := range []bool{true, false} {
			asked := make(chan Outside, 4)
			next := func() Outside {
				t.Helper()
				select {
				case o := <-asked:
					return o
				case <-time.After(5 * time.Second):
					t.Fatal(name, ": nothing was asked")
					return Outside{}
				}
			}
			first := newRig(t).start()
			for _, id := range []string{"notes", "other"} {
				first.add(id, `{}`, `fazai.phrase { match = "`+id+`", run = function() return "done" end }`)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(first.disk.sub(agreedFile)); err != nil {
				t.Fatal(err)
			}
			if broken != "" {
				if err := os.WriteFile(first.disk.sub(agreedFile), []byte(broken), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			at := func(o *Options) {
				o.StateDir, o.Home = first.state, first.home
				o.Outside = func(c Outside) { asked <- c }
			}
			is := func(r *rig, id string, want bool, when string) {
				t.Helper()
				if i, _ := r.Info(id); i.Enabled != want {
					t.Errorf("%s, %s: %s on %v", name, when, id, i.Enabled)
				}
			}
			r := newRig(t, at).start()
			o := next()
			if strings.Contains(o.Detail, "not by fazai") || !strings.Contains(o.Detail, "id notes, on") || !strings.Contains(o.Detail, "id other, on") || !strings.Contains(o.Detail, "Keep it?") {
				t.Errorf("%s: asked %q", name, o.Detail)
			}
			is(r, "notes", false, "before the answer")
			// The user turns one on again and quits.
			if err := r.SetEnabled("other", true); err != nil {
				t.Fatal(err)
			}
			is(r, "other", true, "turned on")
			is(r, "notes", false, "after another change")
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			// The command line can't ask either, and loses nothing.
			for len(asked) > 0 {
				<-asked
			}
			cli := newRig(t, at, func(o *Options) { o.Outside = nil })
			if err := cli.SetEnabled("other", false); err != nil {
				t.Fatal(err)
			}
			r = newRig(t, at).start()
			o = next()
			if !strings.Contains(o.Detail, "id notes, on") || strings.Contains(o.Detail, "id other") || !strings.Contains(o.Detail, "Keep it?") {
				t.Errorf("%s: at the next start %q", name, o.Detail)
			}
			answer := o.Drop
			if yes {
				answer = func() error { return o.Run(t.Context()) }
			}
			if err := answer(); err != nil {
				t.Errorf("%s: after %v: %v", name, yes, err)
			}
			is(r, "notes", yes, "after the answer")
			is(r, "other", false, "after the answer")
			if h, err := r.disk.compare(); err != nil || len(h.more) > 0 {
				t.Errorf("%s: after %v it would be asked again: %v %v", name, yes, h.more, err)
			}
			if len(asked) > 0 {
				t.Errorf("%s: it was asked more than once", name)
			}
		}
	}
}

// A change by the user keeps what waits for an answer, of the same plugin too, and nothing else.
func TestSavingKeepsWhatWaits(t *testing.T) {
	r := newRig(t)
	r.disk.daemon.Store(true)
	f := func(p string) userFolder { return userFolder{Path: p, Real: p} }
	list := func(p string) json.RawMessage {
		return json.RawMessage(`[{"path":"` + p + `","real":"` + p + `","access":"read"}]`)
	}
	old := func() *diskState {
		return &diskState{Version: stateVersion, BuiltInOff: []string{"plug-b"}, Plugins: map[string]*diskEntry{"plug-a": {}, "plug-c": {Enabled: true, Hash: "h"}},
			Folders: map[string][]userFolder{"plug-a": {f("/one"), f("/two")}}, FoldersOff: map[string][]string{"plug-a": {"/off"}},
			Settings: map[string]map[string]json.RawMessage{"plug-a": {"dirs": list("/w"), "speed": json.RawMessage("3")}}}
	}
	if err := r.disk.save(old()); err != nil {
		t.Fatal(err)
	}
	r.edited(func(st *diskState) {
		st.Plugins["plug-a"], st.BuiltInOff = &diskEntry{Enabled: true, Hash: "x"}, nil
		st.Folders["plug-a"], st.FoldersOff = append(st.Folders["plug-a"], f("/more")), nil
		st.Settings["plug-a"]["dirs"] = list("/wide")
		st.Places = map[string][]agreedPlace{"plug-b": {{Path: "/p", Real: "/q"}}}
	})
	st, err := r.disk.load()
	if err != nil {
		t.Fatal(err)
	}
	if st.view("plug-a") != old().view("plug-a") || st.view("plug-b") != old().view("plug-b") {
		t.Fatalf("the change counts: %s", mustJSON(t, st))
	}
	st.dropFolder("plug-a", "/one")
	if err := st.addFolder("plug-a", f("/three")); err != nil {
		t.Fatal(err)
	}
	st.setValue("plug-a", "speed", json.RawMessage("4"))
	st.Plugins["plug-c"].Enabled = false
	if err := r.disk.save(st, "plug-c"); err != nil {
		t.Fatal(err)
	}
	h, err := r.disk.compare()
	if err != nil || h.st.view("plug-a") != st.view("plug-a") || h.st.view("plug-b") != st.view("plug-b") || h.st.Plugins["plug-c"].Enabled {
		t.Errorf("counts now: %s, %v", mustJSON(t, h.st), err)
	}
	want := &diskState{Plugins: map[string]*diskEntry{"plug-a": {Enabled: true, Hash: "x"}}, Places: map[string][]agreedPlace{"plug-b": {{Path: "/p", Real: "/q"}}},
		Folders:  map[string][]userFolder{"plug-a": {f("/two"), f("/more"), f("/three")}},
		Settings: map[string]map[string]json.RawMessage{"plug-a": {"dirs": list("/wide"), "speed": json.RawMessage("4")}}}
	if !slices.Equal(h.more, []string{"plug-a", "plug-b"}) || h.found.view("plug-a") != want.view("plug-a") || h.found.view("plug-b") != want.view("plug-b") {
		t.Errorf("waiting for %v: %s", h.more, mustJSON(t, h.found))
	}
	// Turning a off is an answer about a being on, not about b.
	if err := r.disk.save(h.st, "plug-a"); err != nil {
		t.Fatal(err)
	}
	if h, _ = r.disk.compare(); h.found.Plugins["plug-a"].Enabled || !slices.Contains(h.more, "plug-b") {
		t.Errorf("after deciding: %s", mustJSON(t, h.found))
	}
	// Removing a plugin leaves nothing of it.
	st = h.st
	delete(st.Plugins, "plug-a")
	st.forget("plug-a")
	if err := r.disk.settle(st, nil, []string{"plug-a"}); err != nil {
		t.Fatal(err)
	}
	if h, _ = r.disk.compare(); h.found.view("plug-a") != (&diskState{}).view("plug-a") || !slices.Equal(h.more, []string{"plug-b"}) {
		t.Errorf("after removing: %s, waiting for %v", mustJSON(t, h.found), h.more)
	}
}

// A yes is to what was shown: what changed since is asked about again.
func TestYesToSomethingElse(t *testing.T) {
	asked := make(chan Outside, 4)
	r := newRig(t, func(o *Options) { o.Outside = func(c Outside) { asked <- c } }).start()
	r.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	folder := func(p string) {
		r.edited(func(st *diskState) { st.Folders = map[string][]userFolder{"notes": {{Path: p, Real: p}}} })
	}
	folder("/one")
	if _, err := r.disk.load(); err != nil {
		t.Fatal(err)
	}
	o := <-asked
	folder("/two")
	if err := o.Run(t.Context()); err == nil {
		t.Error("the yes counted for another folder")
	}
	select {
	case o = <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("it wasn't asked again")
	}
	if err := o.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st, err := r.disk.load(); err != nil || len(st.Folders["notes"]) != 1 || st.Folders["notes"][0].Path != "/two" {
		t.Errorf("after the second yes: %+v, %v", st, err)
	}
}

// A list of folders isn't sure without a copy; the plugin's default can be longer, so none counts.
func TestBare(t *testing.T) {
	found := &diskState{BuiltInOff: []string{"b"}, Folders: map[string][]userFolder{"a": {{Path: "/f", Real: "/f"}}}, FoldersOff: map[string][]string{"a": {"/o"}},
		Settings: map[string]map[string]json.RawMessage{"a": {"dirs": json.RawMessage(`[{"path":"~/.ssh","access":"read","default":true}]`), "speed": json.RawMessage("3")}}}
	st, more := guard(found, bare(found))
	if !slices.Equal(more, []string{"a"}) || len(st.Folders["a"]) > 0 || string(st.Settings["a"]["dirs"]) != "[]" || string(st.Settings["a"]["speed"]) != "3" ||
		len(st.BuiltInOff) != 1 || len(st.FoldersOff["a"]) != 1 {
		t.Errorf("asked about %v, and %s counts", more, mustJSON(t, st))
	}
}

// Commands that run at once look at the same lock, and take none of them for a running fazai.
func TestLookingAtTheLockIsNotRunning(t *testing.T) {
	r := newRig(t)
	f, err := r.disk.open(runningFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if ok, err := tryLock(f); !ok || err != nil {
		t.Fatal(ok, err)
	}
	done := make(chan struct{})
	time.AfterFunc(60*time.Millisecond, func() { unlock(f); close(done) })
	if err := r.disk.free(); err != nil {
		t.Errorf("another command was looking: %v", err)
	}
	<-done
	if ok, err := tryLock(f); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := r.disk.free(); !errors.Is(err, errRunning) {
		t.Errorf("fazai is running: %v", err)
	}
}

// Where the user's folders are is part of what they agreed to, down to which folder it is: another one
// in plugins.json is asked about, and doesn't count.
func TestIdentityInPluginsFile(t *testing.T) {
	old := func() *diskState {
		return &diskState{Plugins: map[string]*diskEntry{"plug": {Enabled: true, Hash: "h"}},
			Folders:  map[string][]userFolder{"plug": {{Path: "/f", Real: "/f", ID: "1"}}},
			Places:   map[string][]agreedPlace{"plug": {{Path: "/p", Real: "/p", ID: "1"}}},
			Settings: map[string]map[string]json.RawMessage{"plug": {"dirs": json.RawMessage(`[{"path":"/s","real":"/s","id":"1","access":"read","file":true}]`)}}}
	}
	list := func(s string) func(*diskState) {
		return func(st *diskState) { st.Settings["plug"]["dirs"] = json.RawMessage(s) }
	}
	for name, change := range map[string]func(*diskState){
		"another folder":            func(s *diskState) { s.Folders["plug"][0].ID = "2" },
		"any folder":                func(s *diskState) { s.Folders["plug"][0].ID = "" },
		"a folder elsewhere":        func(s *diskState) { s.Folders["plug"][0].Real = "/q" },
		"another listed folder":     func(s *diskState) { s.Places["plug"][0].ID = "2" },
		"any listed folder":         func(s *diskState) { s.Places["plug"][0].ID = "" },
		"a listed folder elsewhere": func(s *diskState) { s.Places["plug"][0].Real = "/q" },
		"one more place":            func(s *diskState) { s.Places["plug"] = append(s.Places["plug"], agreedPlace{Path: "/n", Real: "/n"}) },
		"without the warning":       func(s *diskState) { s.Places["plug"][0].Settings = true },
		"a file in another folder":  list(`[{"path":"/s","real":"/s","id":"2","access":"read","file":true}]`),
		"a file in any folder":      list(`[{"path":"/s","real":"/s","access":"read","file":true}]`),
		"a file elsewhere":          list(`[{"path":"/s","real":"/q","id":"1","access":"read","file":true}]`),
		"a default instead":         list(`[{"path":"/s","real":"/s","id":"1","access":"read","file":true,"default":true}]`),
	} {
		found := old()
		change(found)
		st, more := guard(found, old())
		if !slices.Equal(more, []string{"plug"}) {
			t.Errorf("%s: asked about %v", name, more)
		}
		if _, again := guard(st, old()); len(again) > 0 || !samePlaces(st.Places["plug"], old().Places["plug"]) {
			t.Errorf("%s: it counts", name)
		}
	}
	gone := old()
	gone.Places = nil
	if st, more := guard(gone, old()); len(more) > 0 || !samePlaces(st.Places["plug"], old().Places["plug"]) {
		t.Errorf("without places: %v, %v", more, st.Places)
	}
}

// The same with a folder put in place of the user's and its identity written to plugins.json.
func TestSwappedFolderAndIdentity(t *testing.T) {
	asked := make(chan Outside, 4)
	r := newRig(t, func(o *Options) { o.Outside = func(c Outside) { asked <- c } }).start()
	mine, listed := filepath.Join(r.home, "Mine"), filepath.Join(r.home, "Listed")
	for _, d := range []string{mine, listed} {
		writeFile(t, filepath.Join(d, "a"), "mine")
	}
	r.add("reads", `{"read":["~/Listed"]}`, `fazai.tool { name = "t", description = "x", params = { p = { type = "string" } }, run = function(a) return fazai.read(a.p) end }`)
	if err := r.SetFolder("reads", mine, true, false); err != nil {
		t.Fatal(err)
	}
	read := func(d string) (string, error) {
		return r.call(t.Context(), "reads_t", `{"p":`+inJSON(filepath.Join(d, "a"))+`}`)
	}
	for _, d := range []string{mine, listed} {
		if got, err := read(d); got != "mine" {
			t.Fatal("control: ", got, err)
		}
		if placeID(d, false) == "" {
			t.Skip("this disk has no lasting numbers")
		}
		if err := os.Rename(d, d+"-old"); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(d, "a"), "other")
	}
	r.edited(func(st *diskState) {
		st.Folders["reads"][0].ID, st.Places["reads"][0].ID = placeID(mine, false), placeID(listed, false)
	})
	if err := r.refresh("reads", "x"); err != nil { // as a restart reads it
		t.Fatal(err)
	}
	var o Outside
	select {
	case o = <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was asked")
	}
	for _, d := range []string{mine, listed} {
		if got, err := read(d); err == nil {
			t.Errorf("read %q before the answer", got)
		}
	}
	if err := o.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{mine, listed} {
		if got, err := read(d); got != "other" {
			t.Errorf("after a yes: %q %v", got, err)
		}
	}
}

// What a plugin that comes with fazai gets without a question is only a folder that is where its name
// says. A link is asked about: before the first start, and when the record of it was deleted.
func TestBuiltInFolderThatIsALink(t *testing.T) {
	const code = `fazai.tool { name = "t", description = "x", run = function() return fazai.read("~/Shows/a") end }`
	for name, tc := range map[string]struct {
		before func(t *testing.T, r *rig) // after a first start without the link; nil without one
		added  bool                       // a plugin the user added is there too
	}{
		"before the first start": {nil, false},
		"the copy deleted":       {func(t *testing.T, r *rig) { os.Remove(r.disk.sub(agreedFile)) }, false},
		"both deleted":           {func(t *testing.T, r *rig) { os.Remove(r.disk.sub(agreedFile)); os.Remove(r.disk.sub(stateFile)) }, false},
		"an update": {func(t *testing.T, r *rig) {
			r.edited(func(st *diskState) { st.Places = nil })
			os.Remove(r.disk.sub(agreedFile))
		}, true},
	} {
		for _, yes := range []bool{true, false} {
			asked := make(chan Outside, 4)
			var state, home string
			with := func(o *Options) {
				o.BuiltIn = builtin("shows", `{"read":["~/Shows"]}`, code)
				if o.Outside = func(c Outside) { asked <- c }; state != "" {
					o.StateDir, o.Home = state, home
				}
			}
			r := newRig(t, with)
			state, home = r.state, r.opt.Home
			folder, other := filepath.Join(home, "Shows"), filepath.Join(home, "Other")
			writeFile(t, filepath.Join(other, "a"), "x")
			if tc.before != nil {
				r.start()
				if tc.added {
					r.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
				}
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
				tc.before(t, r)
				os.RemoveAll(folder)
			}
			link(t, other, folder)
			start := func() *rig { return newRig(t, with).start() }
			read := func() error { _, err := r.call(t.Context(), "shows_t", `{}`); return err }
			r = start()
			if err := read(); err == nil {
				t.Errorf("%s: read before the answer", name)
			}
			if err := r.Close(); err != nil { // no answer
				t.Fatal(err)
			}
			next := func() Outside {
				t.Helper()
				select {
				case o := <-asked:
					return o
				case <-time.After(5 * time.Second):
					t.Fatal(name, ": nothing was asked")
					return Outside{}
				}
			}
			first := next()
			r = start()
			o := next()
			if o.Title != first.Title || o.Detail != first.Detail {
				t.Errorf("%s: asked %q, then %q", name, first.Detail, o.Detail)
			}
			if strings.Contains(o.Detail, "not by fazai") || !strings.Contains(o.Detail, "which leads to") || strings.Contains(o.Detail, "Keep it?") != tc.added || strings.Contains(o.Detail, "id notes, on") != tc.added {
				t.Errorf("%s: asked %q", name, o.Detail)
			}
			if err := read(); err == nil {
				t.Errorf("%s: a restart agreed", name)
			}
			answer := o.Drop
			if yes {
				answer = func() error { return o.Run(t.Context()) }
			}
			if err := answer(); err != nil {
				t.Errorf("%s, %v: %v", name, yes, err)
			}
			if err := read(); (err == nil) != yes {
				t.Errorf("%s: after %v: %v", name, yes, err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			r = start()
			if err := read(); (err == nil) != yes {
				t.Errorf("%s: after %v and a restart: %v", name, yes, err)
			}
			time.Sleep(50 * time.Millisecond)
			if len(asked) > 0 {
				t.Errorf("%s, %v: it was asked more than once: %q", name, yes, (<-asked).Detail)
			}
		}
	}
}
