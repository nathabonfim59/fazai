package plugin

import (
	"encoding/json"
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
			Folders:    map[string][]userFolder{"a": {{Path: "/f", Real: "/f"}}},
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
	if st, _ := r.disk.read(stateFile); st.Plugins["notes"].Enabled {
		t.Error("saving another change took the plugin over")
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
		if err != nil || len(st.BuiltInOff) != 1 || len(st.FoldersOff["b"]) != 1 || string(st.Settings["b"]["dirs"]) != "[]" {
			t.Errorf("%s: %+v, %v", name, st, err)
		}
	}
	put := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(r.disk.sub(name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	agreed := &diskState{Version: stateVersion, BuiltInOff: []string{"b"}, FoldersOff: map[string][]string{"b": {"/o"}},
		Plugins: map[string]*diskEntry{"a": {Enabled: true}}, Settings: map[string]map[string]json.RawMessage{"b": {"dirs": json.RawMessage("[]")}}}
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
	if _, _, more, _, _ := r.disk.compare(); !slices.Equal(more, []string{"b"}) {
		t.Errorf("asked about %v", more) // a, which is gone, has nothing to ask
	}
	if err := os.Remove(r.disk.sub(agreedFile)); err != nil {
		t.Fatal(err)
	}
	if _, _, more, _, err := r.disk.compare(); err != nil || len(more) > 0 {
		t.Errorf("a new install: asked about %v, %v", more, err)
	}
}

// Without a copy what gives plugins something is off until the user answers, and the question says why.
func TestPluginsWithoutACopy(t *testing.T) {
	for name, broken := range map[string]string{"no copy": "", "a damaged one": "{", "another version's": `{"version":9}`} {
		for _, yes := range []bool{true, false} {
			asked := make(chan Outside, 4)
			first := newRig(t).start()
			first.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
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
			at := func(o *Options) { o.StateDir, o.Home = first.state, first.home }
			// The command line can't ask, and doesn't save over it.
			cli := newRig(t, at)
			if err := cli.SetEnabled("notes", false); err == nil || !strings.Contains(err.Error(), "start fazai") {
				t.Errorf("%s: the command line: %v", name, err)
			}
			r := newRig(t, at, func(o *Options) { o.Outside = func(c Outside) { asked <- c } }).start()
			on := func() bool { i, _ := r.Info("notes"); return i.Enabled }
			if on() {
				t.Errorf("%s: it is on before the answer", name)
			}
			var o Outside
			select {
			case o = <-asked:
			case <-time.After(5 * time.Second):
				t.Fatal(name, ": nothing was asked")
			}
			if strings.Contains(o.Detail, "not by fazai") || !strings.Contains(o.Detail, "id notes, on") || !strings.Contains(o.Detail, "Keep it?") {
				t.Errorf("%s: asked %q", name, o.Detail)
			}
			if _, _, _, fresh, err := r.disk.compare(); err != nil || !fresh {
				t.Errorf("%s: a copy was made before the answer (%v)", name, err)
			}
			answer := o.Drop
			if yes {
				answer = func() error { return o.Run(t.Context()) }
			}
			if err := answer(); err != nil || on() != yes {
				t.Errorf("%s: after %v: %v, on %v", name, yes, err, on())
			}
			if _, _, more, fresh, err := r.disk.compare(); err != nil || fresh || len(more) > 0 {
				t.Errorf("%s: after %v it would be asked again: %v %v %v", name, yes, more, fresh, err)
			}
			if len(asked) > 0 {
				t.Errorf("%s: it was asked more than once", name)
			}
		}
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
