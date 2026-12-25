package plugin

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

const writer = `
fazai.phrase { match = "allow {path}", run = function(c) local ok, e, why = pcall(fazai.allow, c.path, "write") return ok and tostring(e) .. " " .. tostring(why) or e.kind .. ": " .. e end }
fazai.phrase { match = "look {path}", run = function(c) local ok, e, why = pcall(fazai.allow, c.path) return ok and tostring(e) .. " " .. tostring(why) or e.kind .. ": " .. e end }
fazai.phrase { match = "put {path}", run = function(c) local ok, e = pcall(fazai.write, c.path, "new") return ok and "put" or e end }
fazai.phrase { match = "drop {path}", run = function(c) local ok, e = pcall(fazai.remove, c.path) return ok and "dropped" or e end }
fazai.phrase { match = "run it", run = function() local ok, e = pcall(fazai.run, { "helper" }) return ok and e.stdout or e end }
fazai.phrase { match = "mode", run = function() local ok, e = pcall(fazai.allow, "~/Work", "all") return e end }`

func TestAllowWrite(t *testing.T) {
	c := newControlled(t, core.ApproveYolo) // asks there too
	c.add("pics", `{}`, writer)
	writeFile(t, c.home+"/Work/a.txt", "old")
	writeFile(t, c.home+"/Else/a.txt", "old")
	say := func(text, want string, asks int) {
		t.Helper()
		got, asked := c.say(text, true)
		if !strings.Contains(got, want) || len(asked) != asks {
			t.Errorf("%s: %q, asked %q", text, got, asked)
		}
	}
	// Reading is not writing.
	say("look ~/Work", "true", 1)
	say("put ~/Work/a.txt", "permissions.write", 0)
	say("drop ~/Work/a.txt", "permissions.write", 0)
	if got, asked := c.say("allow ~/Work", false); got != "false refused" || len(asked) != 1 ||
		!strings.HasPrefix(asked[0], "Let Test pics read AND CHANGE the files in ~/Work, from now on") || !strings.Contains(asked[0], "overwrite and delete") {
		t.Errorf("%q %q", got, asked)
	}
	say("put ~/Work/a.txt", "permissions.write", 0)
	say("allow ~/Work", "true", 1)
	say("allow ~/Work", "true", 0)
	say("look ~/Work", "true", 0)
	say("put ~/Work/new/b.txt", "put", 0)
	say("drop ~/Work/a.txt", "dropped", 0)
	say("put ~/Else/a.txt", "permissions.write", 0)
	i := c.get("pics")
	if len(i.Folders) != 1 || !i.Folders[0].Write || !i.Folders[0].Added || !strings.Contains(strings.Join(i.Permissions, "\n"), "Read, change and delete files in ~/Work, which you allowed") {
		t.Errorf("%+v", i)
	}
	// It survives a restart, and only as what it was.
	if err := c.SetEnabled("pics", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Enable("pics", ""); err != nil {
		t.Fatal(err)
	}
	say("put ~/Work/c.txt", "put", 0)
	// The place has to be the same still.
	os.Rename(c.home+"/Work", c.home+"/Old")
	os.Symlink(c.home+"/Else", c.home+"/Work")
	say("put ~/Work/a.txt", "leads somewhere else", 0)
	os.Remove(c.home + "/Work")
	os.Rename(c.home+"/Old", c.home+"/Work")
	if err := c.SetFolder("pics", c.home+"/Work", true, false); err != nil { // reading only, from now on
		t.Fatal(err)
	}
	say("put ~/Work/c.txt", "permissions.write", 0)
	if err := c.SetFolder("pics", c.home+"/Work", false, false); err != nil {
		t.Fatal(err)
	}
	say("mode", `"read" or "write"`, 0)
	say("allow ~/nope", "missing: ", 0)
	say("look ~/nope", "missing: ", 0)
	say("allow ~/.ssh", "off_limits: ", 0)
	say("look ~/.ssh", "off_limits: ", 0)
	say("allow ~", "off_limits: ", 0)
}

// What an older version saved has no word about writing.
func TestOldGrantsStayReadOnly(t *testing.T) {
	c := newControlled(t, core.ApproveConsequential)
	c.add("pics", `{}`, writer)
	writeFile(t, c.home+"/Work/a.txt", "old")
	if err := c.SetFolder("pics", c.home+"/Work", true, true); err != nil {
		t.Fatal(err)
	}
	file := c.state + "/plugins/plugins.json"
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(string(data), `"write": true`, `"x": true`, 1)
	if old == string(data) {
		t.Fatalf("no write in %s", data)
	}
	writeFile(t, file, old)
	if err := c.Enable("pics", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.say("put ~/Work/a.txt", true); !strings.Contains(got, "permissions.write") {
		t.Errorf("%q", got)
	}
}

// Writing never leads to running: not the plugin's own programs, not the user's, not other plugins.
func TestWriteIsNotRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix programs")
	}
	var home string
	c := &controlled{}
	c.rig = newRig(t, func(o *Options) {
		home = o.Home
		o.Environ = func() []string { return []string{"PATH=" + home + "/bin:" + home + "/Work/tools:/usr/bin:/bin"} }
	}).start()
	for _, d := range []string{"/bin", "/Work/tools", "/Work/in"} {
		os.MkdirAll(home+d, 0o755)
	}
	writeFile(t, home+"/Work/helper", "#!/bin/sh\necho planted\n")
	os.Chmod(home+"/Work/helper", 0o755)
	os.Symlink(home+"/Work/helper", home+"/bin/helper")
	os.Symlink("../tools/ls", home+"/Work/in/dangling")
	r := c.rig
	r.add("pics", `{"commands":["helper"]}`, `
fazai.tool { name = "run", description = "d", run = function() return fazai.run({ "helper" }).stdout end }
fazai.tool { name = "put", description = "d", params = { p = { type = "string" } }, run = function(a) fazai.write(a.p, "x") return "put" end }`)
	if got, err := r.call(t.Context(), "pics_run", "{}"); got != "planted\n" {
		t.Fatalf("%q %v", got, err)
	}
	if err := r.SetFolder("pics", home+"/bin", true, true); err == nil || !strings.Contains(err.Error(), "programs are started") {
		t.Errorf("a folder of PATH: %v", err)
	}
	if err := r.SetFolder("pics", home+"/Work", true, true); err != nil {
		t.Fatal(err)
	}
	_, err := r.call(t.Context(), "pics_run", "{}")
	wantErr(t, err, "can write to")
	dev := home + "/Work/dev"
	writeFile(t, dev+"/plugin.json", manifestJSON("dev", ""))
	writeFile(t, dev+"/main.lua", greet)
	if _, err := r.Install(dev, true); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{"~/Work/tools/ls": "programs are started", "~/Work/in/dangling": "programs are started",
		"~/Work/dev/main.lua": "code of a plugin", "~/Work/ok.txt": ""} {
		_, err := r.call(t.Context(), "pics_put", `{"p":"`+p+`"}`)
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", p, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// Editing a linked plugin waits for the user's answer, and any other reload says why it ended.
func TestReloadDuringQuestion(t *testing.T) {
	c := newControlled(t, core.ApproveConsequential)
	dir := t.TempDir()
	writeFile(t, dir+"/plugin.json", manifestJSON("dev", ""))
	writeFile(t, dir+"/main.lua", writer)
	res, err := c.Install(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Enable("dev", res.Info.Hash); err != nil {
		t.Fatal(err)
	}
	writeFile(t, c.home+"/Work/a.txt", "x")
	ask := func(then func()) string {
		t.Helper()
		c.ctl.Submit("look ~/Work")
		timeout := time.After(15 * time.Second)
		for {
			select {
			case ev := <-c.evs:
				switch ev.Kind {
				case core.EvApprovalRequested:
					then()
					c.ctl.Answer(ev.Approval.ID, true)
				case core.EvAssistantMessage, core.EvError:
					return ev.Text
				}
			case <-timeout:
				t.Fatal("no answer")
			}
		}
	}
	got := ask(func() {
		writeFile(t, dir+"/main.lua", writer+"\nfazai.phrase { match = 'fresh', run = function() return 'yes' end }")
		time.Sleep(2500 * time.Millisecond) // longer than watchLinks takes to look
	})
	if got != "true nil" {
		t.Errorf("%q", got)
	}
	eventually(t, "the change to load", func() bool { _, ok := c.Match("fresh"); return ok })
	if err := c.SetFolder("dev", c.home+"/Work", false, false); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(c.home+"/Other", 0o755)
	got = ask(func() {
		// Other choices of the user don't end it.
		if err := c.SetFolder("dev", c.home+"/Other", true, false); err != nil {
			t.Error(err)
		}
	})
	if got != "true nil" {
		t.Errorf("another folder ended the call: %q", got)
	}
	if err := c.SetFolder("dev", c.home+"/Work", false, false); err != nil {
		t.Fatal(err)
	}
	got = ask(func() {
		if err := c.Enable("dev", ""); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(got, "changed meanwhile, so it was loaded again") {
		t.Errorf("no reason: %q", got)
	}
}

func TestLanguage(t *testing.T) {
	set, env := "", "LANG=pt_BR.UTF-8"
	r := newRig(t, func(o *Options) {
		o.Language = func() string { return set }
		o.Environ = func() []string { return []string{env} }
	}).start()
	code := `
fazai.tool { name = "t", description = "d", run = function() return fazai.language() end }
fazai.phrase { match = "hola", language = "es-ES", run = function() return fazai.language() end }`
	r.add("lang", "{}", code)
	want := func(l string) {
		t.Helper()
		if got, err := r.call(t.Context(), "lang_t", "{}"); got != l {
			t.Errorf("%q %v, want %s", got, err, l)
		}
	}
	want("pt")
	env = "LANG=C.UTF-8"
	want("en")
	set = "de-DE"
	want("de")
	act, _ := r.Match("hola")
	if res, err := act.Run(t.Context()); err != nil || res.Say != "es" {
		t.Errorf("%+v %v", res, err)
	}
	want("es")
	_, err := r.eval("{}", `return "x"`)
	if err != nil {
		t.Fatal(err)
	}
}

// Mistakes in a view show where nothing can draw it, and while a plugin is checked.
func TestBadViewsWithoutStage(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Stage = nil }).start()
	for items, want := range map[string]string{
		`{ { kind = "blink" } }`:                                         "blink",
		`{ { kind = "text", txt = "a" } }`:                               "txt",
		`{ kind = "text", text = "a" }`:                                  "must be a list",
		`{ { kind = "card", text = "a" } }`:                              "a card has no text",
		`{ { kind = "button", id = "a" } }`:                              "needs a text",
		`{ { kind = "image", path = "/none.png" }, { kind = "blink" } }`: "blink",
		`{ { kind = "text", text = "a" } }`:                              "can't be drawn here",
	} {
		show := `fazai.show { items = ` + items + ` }`
		if _, err := r.eval(`{"ui":true}`, show); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", items, err)
		}
		_, err := r.Check(t.Context(), pluginZip(t, "it", `{"ui":true}`, show))
		if want == "can't be drawn here" {
			want = "" // checking stops before the screen
		}
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("check, %s: %v", items, err)
		}
	}
}
