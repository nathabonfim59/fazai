package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// realTemp is a temporary folder without links in its own path (macOS has one).
func realTemp(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func put(t *testing.T, path, body string, mode os.FileMode) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func pathArgs(t *testing.T, p string) string {
	t.Helper()
	return jsonArgs(t, map[string]any{"path": p})
}

func openerArgv(path string, dir bool) []string {
	switch runtime.GOOS {
	case "windows":
		if dir {
			path += `\`
		}
		return []string{"fazai-win32:open", path}
	case "darwin":
		return []string{"/usr/bin/open", path}
	}
	return []string{"xdg-open", path}
}

func TestOpenFile(t *testing.T) {
	dir := realTemp(t)
	// Names that would mean something without the folder in front, and ordinary odd ones.
	for _, name := range []string{"notes.txt", "-rf.txt", "--help.pdf", "a b & $(id) 100%.png", "ünï 日本.md", "http;x.txt", "page.html"} {
		c := newConvDeps(t)
		file := put(t, filepath.Join(dir, name), "hello", 0o644)
		p := c.prepare(t, "open_file", pathArgs(t, file))
		if n := len(c.cmds.Calls()); n != 0 {
			t.Fatalf("Prepare ran %d commands", n)
		}
		if !p.Mutates || !p.RequiresTakeover || p.MandatoryApproval || p.AlwaysAsk || p.Consequential {
			t.Fatalf("flags %+v", p)
		}
		if p.Step.Title != "Opening “"+name+"”" || p.Step.Detail != "open "+file {
			t.Fatalf("step %+v", p.Step)
		}
		res, err := p.Run(context.Background())
		if err != nil || !strings.Contains(resText(t, res), file) {
			t.Fatalf("%q: %v %v", name, res, err)
		}
		call := c.cmds.Calls()[0]
		wantArgv(t, call, openerArgv(file, false)...)
		if call.Lifetime != Detached || runtime.GOOS == "linux" && !call.KeepRunning {
			t.Fatalf("the app may not outlive the call: %+v", call)
		}
	}
	// Folders open too, also ones named like a script.
	sub := filepath.Join(dir, "node.js")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	c := newConvDeps(t)
	c.run(t, "open_file", pathArgs(t, sub))
	wantArgv(t, c.cmds.Calls()[0], openerArgv(sub, true)...)
}

func TestOpenFileHome(t *testing.T) {
	home := realTemp(t)
	file := put(t, filepath.Join(home, "a.txt"), "x", 0o644)
	c := newConvDeps(t)
	c.reg.deps.Exec.HomeDir = func() (string, error) { return home, nil }
	c.run(t, "open_file", `{"path":"~/a.txt"}`)
	wantArgv(t, c.cmds.Calls()[0], openerArgv(file, false)...)
}

func TestOpenFileRejectsPaths(t *testing.T) {
	c := newConvDeps(t)
	dir := realTemp(t)
	for _, p := range []string{
		"", " ", "a.txt", "./a.txt", "../a.txt", "-a", "--version", "~", "~root/a.txt", "file:///etc/hosts", "https://example.com/a.txt",
		filepath.Join(dir, "missing.txt"), dir + "/a\nhttp://x", dir + "/a\x00.txt", dir + "/a\u2028b", dir + "/a\u202etxt.png",
		dir + "/" + strings.Repeat("a/", maxOpenPath),
	} {
		c.prepareErr(t, "open_file", pathArgs(t, p))
	}
	c.prepareErr(t, "open_file", `{}`)
	c.prepareErr(t, "open_file", `{"path":"/tmp","app":"x"}`)
	c.prepareErr(t, "open_file", jsonArgs(t, map[string]any{"path": dir, "consequential": true}))
}

func TestOpenFileRefusesPrograms(t *testing.T) {
	c := newConvDeps(t)
	dir := realTemp(t)
	for _, name := range []string{
		"a.sh", "a.SH", "a.desktop", "a.AppImage", "a.jar", "a.exe", "a.bat", "a.cmd", "a.ps1", "a.lnk", "a.url", "a.command",
		"a.terminal", "a.py", "a.js", "a.vbs", "a.hta", "a.msi", "a.pkg", "a.dmg", "a.deb", "a.scpt", "a.fileloc", "a.reg",
		"photo.png.exe", "a.settingcontent-ms",
	} {
		c.prepareErr(t, "open_file", pathArgs(t, put(t, filepath.Join(dir, name), "plain", 0o644)))
	}
	for what, body := range map[string]string{
		"elf": "\x7fELF\x02\x01", "pe": "MZ\x90\x00", "macho": "\xcf\xfa\xed\xfe\x07", "fat": "\xca\xfe\xba\xbe\x00",
		"script": "#!/bin/sh\n", "bom script": "\xef\xbb\xbf#!/bin/sh\n", "shortcut": "L\x00\x00\x00\x01\x14\x02\x00",
		"entry": "# x\n[Desktop Entry]\nExec=id\n", "jar": "PK\x03\x04" + strings.Repeat("\x00", 26) + "META-INF/MANIFEST.MF",
	} {
		file := put(t, filepath.Join(dir, what+".png"), body, 0o644)
		if err := c.prepareErr(t, "open_file", pathArgs(t, file)); !strings.Contains(err.Error(), "program or a script") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	for _, name := range []string{"Evil.app", "x.workflow", "plain"} {
		app := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		c.prepareErr(t, "open_file", pathArgs(t, app))
	}
	installer := filepath.Join(dir, "Setup.PKG") // by name alone
	if err := os.Mkdir(installer, 0o755); err != nil {
		t.Fatal(err)
	}
	c.prepareErr(t, "open_file", pathArgs(t, installer))
	// Documents that only look a little like those.
	for name, body := range map[string]string{"book.epub": "PK\x03\x04" + strings.Repeat("\x00", 26) + "mimetype", "empty.txt": "", "doc.md": "# Title\n"} {
		c.prepare(t, "open_file", pathArgs(t, put(t, filepath.Join(dir, name), body, 0o644)))
	}
}

// What was checked, and maybe approved, is not what is there any more: nothing opens.
func TestOpenFileRechecksBeforeOpening(t *testing.T) {
	for what, change := range map[string]func(t *testing.T, file string){
		"a program now": func(t *testing.T, f string) { put(t, f, "MZ\x90", 0o644) },
		"gone":          func(t *testing.T, f string) { _ = os.Remove(f) },
		"a folder now": func(t *testing.T, f string) {
			_ = os.Remove(f)
			if err := os.Mkdir(f, 0o755); err != nil {
				t.Fatal(err)
			}
		},
	} {
		c := newConvDeps(t)
		file := put(t, filepath.Join(realTemp(t), "a.txt"), "hello", 0o644)
		p := c.prepare(t, "open_file", pathArgs(t, file))
		change(t, file)
		if _, err := p.Run(context.Background()); err == nil || len(c.cmds.Calls()) != 0 {
			t.Fatalf("%s: err %v, %d commands", what, err, len(c.cmds.Calls()))
		}
	}
}

func TestOpenFileStopsAndFails(t *testing.T) {
	c := newConvDeps(t)
	args := pathArgs(t, put(t, filepath.Join(realTemp(t), "a.txt"), "hello", 0o644))
	p := c.prepare(t, "open_file", args)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Run(ctx); err == nil {
		t.Fatal("ran after a cancel")
	}
	c.reg.Reset()
	if _, err := p.Run(context.Background()); err == nil {
		t.Fatal("ran after a reset")
	}
	if n := len(c.cmds.Calls()); n != 0 {
		t.Fatalf("%d commands", n)
	}
	c.cmds.res = CmdResult{ExitCode: 3}
	if _, err := c.prepare(t, "open_file", args).Run(context.Background()); err == nil || !strings.Contains(err.Error(), "check that an app is set") {
		t.Fatalf("err %v", err)
	}
}
