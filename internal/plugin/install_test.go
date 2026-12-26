package plugin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/plugins"
)

const greet = `fazai.tool { name = "t", description = "d", run = function() return "v1" end }`

func TestInstallLifecycle(t *testing.T) {
	r := newRig(t).start()
	ctx := t.Context()
	res, err := r.Install(pluginZip(t, "life", `{"tools":["wait"]}`, greet), false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Info.Enabled || res.Replaced != "" {
		t.Errorf("%+v", res)
	}
	if _, err := r.call(ctx, "life_t", "{}"); err == nil {
		t.Error("a plugin runs before the user agreed")
	}
	if err := r.Enable("life", "0123"); err == nil {
		t.Error("enabled with the wrong hash")
	}
	if err := r.Enable("life", res.Info.Hash); err != nil {
		t.Fatal(err)
	}
	if s, err := r.call(ctx, "life_t", "{}"); s != "v1" {
		t.Fatal(s, err)
	}
	writeFile(t, r.state+"/plugins/data/life/keep.txt", "x")

	// Asks for less: stays on.
	res, err = r.Install(pluginZip(t, "life", `{}`, strings.ReplaceAll(greet, "v1", "v2")), false)
	if err != nil || !res.Kept || res.Replaced != "1.0.0" {
		t.Fatalf("%+v %v", res, err)
	}
	if s, _ := r.call(ctx, "life_t", "{}"); s != "v2" {
		t.Error(s)
	}
	// Broken updates change nothing.
	for name, zip := range map[string]string{
		"code":     pluginZip(t, "life", `{}`, `local = `),
		"manifest": makeZip(t, map[string]string{"plugin.json": "{", "main.lua": ""}),
		"not zip":  writeFile(t, filepath.Join(t.TempDir(), "x.zip"), "hello"),
	} {
		if _, err := r.Install(zip, false); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if s, _ := r.call(ctx, "life_t", "{}"); s != "v2" {
			t.Errorf("%s: %q", name, s)
		}
	}
	// Asks for more: off until agreed.
	res, err = r.Install(pluginZip(t, "life", `{"tools":["wait","click"]}`, strings.ReplaceAll(greet, "v1", "v3")), false)
	if err != nil || res.Kept || res.Info.Enabled {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := r.call(ctx, "life_t", "{}"); err == nil {
		t.Error("runs with permissions nobody agreed to")
	}
	if err := r.Remove("life"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Info("life"); err == nil {
		t.Error("still listed")
	}
	if _, err := os.Stat(r.state + "/plugins/data/life/keep.txt"); err != nil {
		t.Error("the user's files are gone")
	}
	if left, _ := os.ReadDir(r.state + "/plugins/installed"); len(left) != 0 {
		t.Error(left)
	}
}

func TestChangedFilesDontRun(t *testing.T) {
	r := newRig(t).start()
	r.add("tamper", `{}`, greet)
	state, conf, home := r.opt.StateDir, r.opt.ConfigDir, r.opt.Home
	r.Close()
	writeFile(t, state+"/plugins/installed/tamper/main.lua", strings.ReplaceAll(greet, "v1", "evil"))
	r2 := newRig(t, func(o *Options) { o.StateDir, o.ConfigDir, o.Home = state, conf, home }).start()
	if e := r2.get("tamper").Error; !strings.Contains(e, "files changed") {
		t.Errorf("%q", e)
	}
	if _, err := r2.call(t.Context(), "tamper_t", "{}"); err == nil {
		t.Error("changed files run")
	}
	// SetEnabled agrees to what List showed, not to what comes after it.
	r2.List()
	writeFile(t, state+"/plugins/installed/tamper/main.lua", strings.ReplaceAll(greet, "v1", "worse"))
	wantErr(t, r2.SetEnabled("tamper", true), "changed meanwhile")
	r2.List()
	if err := r2.SetEnabled("tamper", true); err != nil {
		t.Fatal(err)
	}
	if s, err := r2.call(t.Context(), "tamper_t", "{}"); s != "worse" {
		t.Error(s, err)
	}
}

func TestInterruptedInstall(t *testing.T) {
	r := newRig(t)
	if _, err := r.Install(pluginZip(t, "life", `{}`, greet), false); err != nil {
		t.Fatal(err)
	}
	b, err := readSource(pluginZip(t, "life", `{}`, strings.ReplaceAll(greet, "v1", "v2")))
	if err != nil {
		t.Fatal(err)
	}
	// Saving the state fails after the swap: the old files come back.
	if err := r.disk.put(b, func() error { return fs.ErrPermission }); err == nil {
		t.Fatal("no error")
	}
	got, err := os.ReadFile(r.state + "/plugins/installed/life/main.lua")
	if err != nil || !strings.Contains(string(got), "v1") {
		t.Errorf("%s %v", got, err)
	}
	// Killed between the two renames: Start puts the old one back.
	old, err := r.disk.setAside("life")
	if err != nil || old == "" {
		t.Fatal(old, err)
	}
	r.start()
	if _, err := os.Stat(r.state + "/plugins/installed/life/main.lua"); err != nil {
		t.Error("not recovered:", err)
	}
}

func TestLink(t *testing.T) {
	r := newRig(t).start()
	dir := t.TempDir()
	writeFile(t, dir+"/plugin.json", manifestJSON("dev", ""))
	writeFile(t, dir+"/main.lua", greet)
	if _, err := r.Install("relative", true); err == nil {
		t.Error("relative path accepted")
	}
	res, err := r.Install(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Enable("dev", res.Info.Hash); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir+"/main.lua", strings.ReplaceAll(greet, "v1", "v2 longer"))
	eventually(t, "the change to load", func() bool { s, _ := r.call(t.Context(), "dev_t", "{}"); return s == "v2 longer" })
	writeFile(t, dir+"/plugin.json", manifestJSON("dev", `{"ui":true}`))
	eventually(t, "more permissions to stop it", func() bool { return strings.Contains(r.get("dev").Error, "asks for more") })
	if err := r.Remove("dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir + "/main.lua"); err != nil {
		t.Error("removing a linked plugin deleted the author's folder")
	}
}

func TestBuiltInRules(t *testing.T) {
	bi := builtin("ship", "", greet)
	for n, f := range builtin("other", "", greet) {
		bi[n] = f
	}
	r := newRig(t, func(o *Options) { o.BuiltIn = bi }).start()
	if s, err := r.call(t.Context(), "ship_t", "{}"); s != "v1" {
		t.Error(s, err)
	}
	wantErr(t, r.Remove("ship"), "can be turned off")
	_, err := r.Install(pluginZip(t, "ship", "{}", greet), false)
	wantErr(t, err, "comes with fazai")
	if err := r.SetEnabled("ship", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.call(t.Context(), "ship_t", "{}"); err == nil {
		t.Error("runs while off")
	}
	if err := r.SetEnabled("ship", true); err != nil {
		t.Fatal(err)
	}
	if s, _ := r.call(t.Context(), "ship_t", "{}"); s != "v1" {
		t.Error("not back on")
	}
}

func TestBrowserSwitch(t *testing.T) {
	r := newRig(t, func(o *Options) { o.BuiltIn = plugins.FS }).start()
	i := r.get("browser")
	if len(i.Tools) == 0 || i.Error != "" {
		t.Fatalf("%+v", i)
	}
	for _, n := range i.Tools {
		if r.Tools().Hidden(n) {
			t.Errorf("%s hidden while on", n)
		}
	}
	rev := r.Revision()
	if err := r.SetEnabled("browser", false); err != nil {
		t.Fatal(err)
	}
	if r.Revision() == rev {
		t.Error("the revision didn't change")
	}
	for _, n := range i.Tools {
		if !r.Tools().Hidden(n) {
			t.Errorf("%s still there", n)
		}
	}
	if r.Tools().Hidden("click") {
		t.Error("hid click")
	}
}

// TestBuiltInsAsThirdParty is the proof that the plugins that come with fazai have no powers of
// their own: under another id, from a zip, they offer the same.
func TestBuiltInsAsThirdParty(t *testing.T) {
	allow := func(o *Options) { o.BuiltIn = plugins.FS; o.AllowHTML = func() bool { return true } }
	r := newRig(t, allow).start()
	entries, err := fs.ReadDir(plugins.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		id := e.Name()
		if id == "browser" {
			continue
		}
		t.Run(id, func(t *testing.T) {
			own := r.get(id)
			if own.Error != "" {
				t.Fatal(own.Error)
			}
			files := map[string]string{}
			err := fs.WalkDir(plugins.FS, id, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				b, err := fs.ReadFile(plugins.FS, p)
				s := string(b)
				if strings.HasSuffix(p, "plugin.json") {
					s = strings.Replace(s, `"id": "`+id+`"`, `"id": "x`+id+`"`, 1)
				}
				files[strings.TrimPrefix(p, id+"/")] = s
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			res, err := r.Install(makeZip(t, files), false)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Enable("x"+id, res.Info.Hash); err != nil {
				t.Fatal(err)
			}
			got := r.get("x" + id)
			if got.Error != "" {
				t.Fatal(got.Error)
			}
			for i := range got.Tools {
				got.Tools[i] = strings.TrimPrefix(got.Tools[i], "x")
			}
			if len(own.Tools)+len(own.Phrases) == 0 {
				t.Error("it adds nothing")
			}
			if !slices.Equal(got.Tools, own.Tools) {
				t.Errorf("tools %q, built in %q", got.Tools, own.Tools)
			}
			if !slices.Equal(got.Phrases, own.Phrases) {
				t.Errorf("phrases %q, built in %q", got.Phrases, own.Phrases)
			}
			if !slices.Equal(got.Permissions, own.Permissions) {
				t.Errorf("permissions %q, built in %q", got.Permissions, own.Permissions)
			}
		})
	}
}

func TestPluginCreate(t *testing.T) {
	r := newRig(t, func(o *Options) { o.BuiltIn = builtin("ship", "", greet) }).start()
	ctx := t.Context()
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00"))
	args := func(id, perm, code string, replace bool) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"id": id, "replace": replace, "files": map[string]string{
			"plugin.json": manifestJSON(id, perm), "main.lua": code, "web/i.html": "<p>", "web/x.png": "base64:" + png}})
		return b
	}
	p, _, err := r.Tools().Prepare(ctx, toolCreate, args("made", `{"http":["api.example.com"],"ui":true,"html":true}`, greet, false))
	if err != nil {
		t.Fatal(err)
	}
	if !p.Mutates || !p.MandatoryApproval || !p.AlwaysAsk || !p.Prose {
		t.Error("no approval, or one that doesn't wrap")
	}
	for _, s := range r.sentences(`{"http":["api.example.com"],"ui":true,"html":true}`) {
		if !strings.Contains(p.Step.Detail, s) {
			t.Errorf("the approval doesn't say %q", s)
		}
	}
	if _, err := r.Info("made"); err == nil {
		t.Fatal("installed before the user agreed")
	}
	if res, err := p.Run(ctx); err != nil || res.IsError || !strings.Contains(resultText(res), "made_t") {
		t.Fatal(err, resultText(res))
	}
	if b, err := os.ReadFile(r.state + "/plugins/installed/made/web/x.png"); err != nil || b[0] != 0x89 {
		t.Error("base64 file", err)
	}
	if s, err := r.call(ctx, "made_t", "{}"); s != "v1" {
		t.Error(s, err)
	}
	for want, a := range map[string]json.RawMessage{
		"replace":          args("made", `{}`, greet, false),
		"comes with fazai": args("ship", `{}`, greet, false),
		"fails: ":          args("broken", `{}`, `error("oops")`, false),
		"main.lua:1":       args("broken", `{}`, `x = = 1`, false),
		"unknown field":    json.RawMessage(`{"id":"zz","files":{},"approve":true}`),
		"not \"zz\"":       json.RawMessage(`{"id":"zz","files":{"plugin.json":` + quoted(manifestJSON("yy", "")) + `,"main.lua":""}}`),
		"leads out":        json.RawMessage(`{"id":"zz","files":{"plugin.json":` + quoted(manifestJSON("zz", "")) + `,"main.lua":"","../x":"y"}}`),
		"valid base64":     json.RawMessage(`{"id":"zz","files":{"plugin.json":"base64:!!"}}`),
	} {
		_, _, err := r.Tools().Prepare(ctx, toolCreate, a)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q: %v", want, err)
		}
	}
	// The version the user was asked about is gone by the time they say yes.
	p, _, err = r.Tools().Prepare(ctx, toolCreate, args("made", `{}`, strings.ReplaceAll(greet, "v1", "v9"), true))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Step.Detail, "REPLACE") {
		t.Error(p.Step.Detail)
	}
	if _, err := r.Install(pluginZip(t, "made", `{}`, strings.ReplaceAll(greet, "v1", "v5")), false); err != nil {
		t.Fatal(err)
	}
	if res, _ := p.Run(ctx); !res.IsError {
		t.Error("replaced a version nobody was asked about")
	}
}

func (r *rig) sentences(perm string) []string {
	var p Permissions
	if err := json.Unmarshal([]byte(perm), &p); err != nil {
		r.t.Fatal(err)
	}
	return p.Sentences()
}

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestToolNameCollision(t *testing.T) {
	r := newRig(t).start()
	r.add("aa-b", `{}`, `fazai.tool { name = "c", description = "d", run = function() return "first" end }`)
	res, err := r.Install(pluginZip(t, "aa", `{}`, `fazai.tool { name = "b_c", description = "d", run = function() return "second" end }`), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Enable("aa", res.Info.Hash); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, d := range r.Tools().List() {
		if d.Name == "aa_b_c" {
			n++
		}
	}
	if n != 1 || r.get("aa").Error+r.get("aa-b").Error == "" {
		t.Errorf("%d tools called aa_b_c; %q %q", n, r.get("aa").Error, r.get("aa-b").Error)
	}
}

func TestCheckAndPack(t *testing.T) {
	r := newRig(t)
	dir := t.TempDir()
	writeFile(t, dir+"/plugin.json", manifestJSON("chk", `{"html":true}`))
	writeFile(t, dir+"/main.lua", greet+"\nfazai.phrase { match = \"hi\", run = print }")
	writeFile(t, dir+"/web/i.html", "<p>\n<script src=\"https://cdn.example.com/x.js\"></script>")
	writeFile(t, dir+"/web/ok.html", `<a>https://example.com</a><img src="a.png">`)
	rep, err := r.Check(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(all, "needs permissions.ui") || !strings.Contains(all, "web/i.html:2") || strings.Contains(all, "ok.html") {
		t.Errorf("%s", all)
	}
	if !slices.Equal(rep.Tools, []string{"chk_t"}) || !slices.Equal(rep.Phrases, []string{"hi"}) {
		t.Errorf("%+v", rep)
	}
	writeFile(t, dir+"/main.lua", "while true do end")
	if _, err := r.Check(t.Context(), dir); err == nil {
		t.Error("an endless main.lua passes")
	}
	writeFile(t, dir+"/main.lua", greet)
	f, err := os.Create(filepath.Join(t.TempDir(), "o.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Pack(dir, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	res, err := r.Install(f.Name(), false)
	if err != nil || res.Info.ID != "chk" {
		t.Error(res, err)
	}
}

func TestTwoManagers(t *testing.T) {
	// The command line and the daemon change the same folder at the same time.
	a := newRig(t)
	b := newRig(t, func(o *Options) { *o = a.opt })
	zips := map[string]string{}
	for i := range 6 {
		id := "both-" + string(rune('a'+i))
		zips[id] = pluginZip(t, id, "{}", greet)
	}
	errs := make(chan error, len(zips))
	i := 0
	for _, z := range zips {
		m := a.Manager
		if i++; i%2 == 0 {
			m = b.Manager
		}
		go func() { _, err := m.Install(z, false); errs <- err }()
	}
	for range zips {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	c := newRig(t, func(o *Options) { *o = a.opt })
	if n := len(c.List()); n != len(zips) {
		t.Errorf("%d plugins, want %d: a change was lost", n, len(zips))
	}
}

func TestLockFileMadeByManyAtOnce(t *testing.T) {
	for range 50 {
		d := newRig(t).disk
		if err := os.Remove(d.sub(lockFile)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		errs := make(chan error, 8)
		for range cap(errs) {
			go func() {
				f, err := d.open(lockFile)
				if err == nil {
					f.Close()
				}
				errs <- err
			}()
		}
		for range cap(errs) {
			if err := <-errs; err != nil {
				t.Error(err)
			}
		}
	}
}

func TestSlowPluginDoesntHoldUpStart(t *testing.T) {
	bi := builtin("slow", "", `fazai.sleep(4)`)
	for n, f := range builtin("quick", "", greet) {
		bi[n] = f
	}
	r := newRig(t, func(o *Options) { o.BuiltIn = bi })
	start := time.Now()
	if err := r.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Errorf("Start took %s", d)
	}
	if s, err := r.call(context.Background(), "quick_t", "{}"); s != "v1" {
		t.Error(s, err)
	}
}
