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
