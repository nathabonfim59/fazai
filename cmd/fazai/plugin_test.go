package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nathabonfim59/fazai/internal/ipc"
	"github.com/nathabonfim59/fazai/internal/plugin"
)

// pluginRun runs `fazai plugin` with its own state folder and socket.
type pluginRun struct {
	t       *testing.T
	builtIn fstest.MapFS
	dir     string
}

func newPluginRun(t *testing.T) *pluginRun {
	dir, err := os.MkdirTemp("", "fz") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, k := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(k, filepath.Join(dir, k))
	}
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home"))
	t.Setenv("FAZAI_SOCKET", filepath.Join(dir, "s"))
	if err := os.MkdirAll(filepath.Join(dir, "home", "Work"), 0o700); err != nil {
		t.Fatal(err)
	}
	return &pluginRun{t: t, dir: dir, builtIn: fstest.MapFS{
		"ship/plugin.json": {Data: []byte(`{"id":"ship","name":"Ship","version":"1","api":1,
			"permissions":{"read":["~/Docs"],"write":["~/Out"]},"settings":[
			{"key":"depth","type":"number","label":"Depth","min":-9,"default":1,"unit":"m"},
			{"key":"flag","type":"toggle","label":"Flag"},
			{"key":"name","type":"text","label":"Name"},
			{"key":"places","type":"paths","label":"Places","default":["~/Pics"]}]}`)},
		"ship/main.lua": {Data: []byte(`fazai.phrase { match = "ahoy", run = print }`)},
	}}
}

func (p *pluginRun) run(stdin string, args ...string) (string, error) {
	p.t.Helper()
	f, err := os.CreateTemp(p.t.TempDir(), "in")
	if err != nil {
		p.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(stdin); err != nil {
		p.t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		p.t.Fatal(err)
	}
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(p.t.Context(), 30*time.Second)
	defer cancel()
	err = (&pluginCmd{in: f, out: &out, builtIn: p.builtIn, ctx: ctx}).run(args)
	return out.String(), err
}

func (p *pluginRun) want(part string, args ...string) {
	p.t.Helper()
	out, err := p.run("", args...)
	if err != nil {
		p.t.Fatalf("%v: %v", args, err)
	}
	part = regexp.MustCompile(`~(/\w+)+`).ReplaceAllStringFunc(part, filepath.FromSlash) // as this system writes it
	if !strings.Contains(out, part) {
		p.t.Errorf("%v: %q, want %q", args, out, part)
	}
}

func (p *pluginRun) fails(part string, args ...string) {
	p.t.Helper()
	if out, err := p.run("", args...); err == nil || !strings.Contains(err.Error(), part) {
		p.t.Errorf("%v: %q %v, want an error with %q", args, out, err, part)
	}
}

func (p *pluginRun) lifecycle(running bool) {
	t := p.t
	src := filepath.Join(p.dir, "src")
	p.want("Made", "new", "my-tool", src)
	p.fails("isn't empty", "new", "my-tool", src)
	p.want("my_tool_hello", "check", src)
	zip := filepath.Join(p.dir, "out.zip")
	p.want("Packed 2 files", "pack", src, zip)
	p.fails("already exists", "pack", src, zip)
	p.want("It is off", "install", zip)
	p.want("off ", "list")
	p.want("My tool is on", "on", "my-tool")
	p.want("stays on", "install", zip)
	p.want("ship", "list")
	if running { // only a running plugin has any
		p.want("Tools:\n  my_tool_hello", "info", "my-tool")
	}
	p.want("my-tool is off", "off", "my-tool")
	p.want("is on", "install", zip, "--yes")

	manifest := `{"id":"my-tool","name":"My tool","version":"2","api":1,"permissions":{"secrets":["KEY"],"http":["api.example.com"]}}`
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "main.lua"), []byte(`fazai.on("message", function(m) return #m.text .. (fazai.secret("KEY") or "-") end)`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := p.run("", "install", src)
	if err != nil || !strings.Contains(out, "Updated My tool from 0.1.0 to 2") || !strings.Contains(out, "Reach api.example.com") ||
		!strings.Contains(out, plugin.SeesRequests) || !strings.Contains(out, "It is off") {
		t.Errorf("%q %v", out, err)
	}
	p.want("plugin secret my-tool KEY", "on", "my-tool")
	if out, err := p.run("s3cret\n", "secret", "my-tool", "KEY"); err != nil || !strings.Contains(out, "KEY is set") || strings.Contains(out, "s3cret") {
		t.Errorf("%q %v", out, err)
	}
	p.want("Secret KEY: set", "info", "my-tool")
	p.fails("NOPE", "secret", "my-tool", "NOPE")
	if running {
		// Flags are text here. A secret never comes out, also when the plugin returns it.
		p.want("5•••\n", "send", "my-tool", "he", "--")
		if out, err := p.run("from stdin", "send", "my-tool"); err != nil || out != "10•••\n" {
			t.Errorf("%q %v", out, err)
		}
	} else {
		p.fails("isn't running", "send", "my-tool", "x")
	}
	work := filepath.Join(p.dir, "home", "Work")
	p.want("Work", "folder", "my-tool", "add", work)
	p.want("which you allowed", "info", "my-tool")
	p.fails("too broad", "folder", "my-tool", "add", filepath.Join(p.dir, "home"))
	p.want("no folders", "folder", "my-tool", "remove", work)
	p.want("on   ~/Work  (read, change and delete; added by you)", "folder", "my-tool", "add", work, "--write")
	p.fails("goes with add", "folder", "my-tool", "remove", work, "--write")
	p.want("no folders", "folder", "my-tool", "remove", work)

	p.settings(work)

	p.want("Removed", "remove", "my-tool")
	p.fails("there is no plugin", "info", "my-tool")
	p.fails("can be turned off", "remove", "ship")
	p.want("ship is off", "off", "ship")
	p.want("Ship is on", "on", "ship")
}

func (p *pluginRun) settings(work string) {
	p.want("depth = 1 m\n    Depth: -9 or more", "settings", "ship")
	p.want("depth = -5 m", "settings", "ship", "depth", "-5")
	p.want("depth = -5 m", "settings", "ship", "depth")
	p.fails("-9 or more", "settings", "ship", "depth", "-10")
	p.fails("isn't a number", "settings", "ship", "depth", "deep")
	p.want("depth = 1 m", "settings", "ship", "depth", "--reset")
	p.want("flag = on", "settings", "ship", "flag", "on")
	p.fails("say on or off", "settings", "ship", "flag", "maybe")
	p.want(`name = "two words"`, "settings", "ship", "name", "two", "words")
	p.want("places:\n  ~/Pics\n  ~/Work\n", "settings", "ship", "places", "add", work)
	p.want("Read files in ~/Work, which you allowed", "info", "ship")
	p.want("Settings: depth, flag, name, places", "info", "ship")
	p.want("places:\n  ~/Work\n", "settings", "ship", "places", "remove", "~/Pics")
	p.want("places:\n  (none)\n", "settings", "ship", "places", "remove", work)
	p.fails("isn't in the list", "settings", "ship", "places", "remove", work)
	p.fails("say add <path>", "settings", "ship", "places", work)
	p.fails("too broad", "settings", "ship", "places", "add", filepath.Join(p.dir, "home"))
	p.want("places:\n  ~/Pics\n", "settings", "ship", "places", "--reset")
	p.fails("no setting", "settings", "ship", "nope", "1")
	p.want("no settings", "settings", "my-tool")

	p.want("on   ~/Docs\non   ~/Out  (read, change and delete)\n", "folder", "ship")
	p.want("off  ~/Out", "folder", "ship", "off", "~/Out")
	p.want("on   ~/Out  (read, change and delete)", "folder", "ship", "on", "~/Out")
	p.want("off  ~/Docs", "folder", "ship", "off", filepath.Join(filepath.Dir(work), "Docs"))
	p.want("on   ~/Docs", "folder", "ship", "add", "~/Docs")
	p.fails("one of the settings", "folder", "ship", "remove", "~/Pics")
}

func TestPluginCommandWithoutDaemon(t *testing.T) { newPluginRun(t).lifecycle(false) }

func TestPluginCommandWithDaemon(t *testing.T) {
	p := newPluginRun(t)
	m, err := plugin.New(plugin.Options{BuiltIn: p.builtIn})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv := &ipc.Server{}
	m.Register(srv)
	if err := srv.Listen(ipc.SocketPath()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	defer func() { cancel(); <-done }()
	p.lifecycle(true)
}

func TestPluginCommandUsage(t *testing.T) {
	p := newPluginRun(t)
	p.fails("usage:")
	p.fails("unknown plugin command", "frob")
	p.fails("wrong number", "info")
	p.fails("wrong number", "settings")
	p.fails("settings <id> <key> --reset")
	p.fails("folder <id> off <folder>")
	p.fails("--yes and --link", "remove", "x", "--yes")
	p.fails("--write is for", "remove", "x", "--write")
	p.fails("-nope", "install", "x", "--nope")
	p.fails("the id", "new", "Bad Id")
	p.fails("not", "install", filepath.Join(p.dir, "nothing.zip"))
}

func TestPluginCommandTest(t *testing.T) {
	p := newPluginRun(t)
	src := filepath.Join(p.dir, "src")
	p.want("Made", "new", "my-tool", src)
	out, err := p.run("say hello\nsay say hello to Bia\nexpect Hello, Bia\n", "test", src)
	if err != nil || !strings.Contains(out, "would go to the agent") || !strings.Contains(out, "No problems. Steps: 3") {
		t.Errorf("%q %v", out, err)
	}
	if _, err = p.run("say say hello to Bia\nexpect Bye\n", "test", src, "-"); err == nil || !strings.Contains(err.Error(), "1 problem") {
		t.Errorf("%v", err)
	}
	if err := os.WriteFile(filepath.Join(src, "test.txt"), []byte("tool hello {\"name\":\"Bia\"}\nexpect Hello, Bia"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.want("No problems. Steps: 2", "test", src)
	p.fails("doesn't exist", "test", src, "other.txt")
	if out, err := p.run("", "list"); err != nil || strings.Contains(out, "my-tool") {
		t.Errorf("the test left something: %q %v", out, err)
	}
}

// A plugin's texts can't drive the terminal they are printed in.
func TestPluginCommandCleansOutput(t *testing.T) {
	p := newPluginRun(t)
	src := filepath.Join(p.dir, "src")
	p.want("Made", "new", "evil", src)
	if err := os.WriteFile(filepath.Join(src, "main.lua"), []byte("error('\\27]0;owned\\7')"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := p.run("", "check", src)
	if err == nil || strings.ContainsRune(err.Error(), 27) {
		t.Errorf("%q", err)
	}
}
