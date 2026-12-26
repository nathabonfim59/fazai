package winsys

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNotPlain(t *testing.T) {
	for _, p := range []string{
		`\\?\C:\Users\ana`, `//?/C:/Users/ana`, `\\.\C:\x`, `\??\C:\x`, `\\?\UNC\nas\x\y`, `\\?\GLOBALROOT\Device\HarddiskVolume3\x`,
		`\\?\Volume{0c2ae6b2-0000-0000-0000-100000000000}\x`,
		`C:foo`, `C:`, `c:..\x`, `\foo`, `/foo`, `\\nas`, `\\`, `\\\x\y`,
		`\\localhost\C$\Users`, `\\LOCALHOST\x\y`, `\\127.0.0.1\C$\x`, `\\127.1\C$\x`, `\\0--1.ipv6-literal.net\C$\x`, `\\ana-pc\C$\x`, `\\ANA-PC.lan\x\y`,
		`\\localhost@80\x\y`, `\\wsl$\Ubuntu\mnt\c\Users`, `\\wsl.localhost\Ubuntu\home`,
		`C:\Users\ana\Work.`, `C:\Users\ana \Work`, `~/AppData.`, `~/AppData /x`, `~/.. /x`, `~/.../x`, `~/.ssh.`,
		`C:\x\a.txt:hidden`, `~/.ssh::$INDEX_ALLOCATION`, `~/a.txt::$DATA`, `a.txt:b`, `~/C:/x`,
		`C:\x\NUL`, `C:\x\nul.txt`, `C:\x\CON .txt`, `~/com1`, `~/LPT9.log`, "~/com\u00b9", `~/conin$`, `aux`,
		`C:\x\a*`, `C:\x\a?`, `C:\x\"a"`, `C:\x\<`, "C:\\x\\a\nb",
	} {
		if NotPlain("windows", p, "ana-pc") == "" {
			t.Errorf("%q is taken", p)
		}
		if why := NotPlain("linux", p, "ana-pc") + NotPlain("darwin", p, "ana-pc"); why != "" {
			t.Errorf("%q isn't odd elsewhere: %s", p, why)
		}
	}
	for _, p := range []string{`C:\Users\ana\Work`, `c:/Users/ana/Work`, `D:\`, `~/Work/a b/c.d`, `a/b.txt`, `.hidden`, `~/../x`, `~`, ``,
		`\\nas\photos\2024`, `//nas/photos`, `C:\PROGRA~1`, `C:\Users\ana\console`, `C:\x\com`, `C:\x\com10`, `C:\x\é`} {
		if why := NotPlain("windows", p, "ana-pc"); why != "" {
			t.Errorf("%q %s", p, why)
		}
	}
}

func TestPlaceID(t *testing.T) {
	base := t.TempDir()
	at := filepath.Join(base, "a")
	id := func(p string) string {
		t.Helper()
		id, err := PlaceID(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if open, err := OpenedID(f); open != id || err != nil {
			t.Errorf("%s is %q by its name and %q open, %v", p, id, open, err)
		}
		return id
	}
	mkdir := func() {
		t.Helper()
		if err := os.Mkdir(at, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mkdir()
	first := id(at)
	if first == "" {
		t.Skip("this disk doesn't number its files for good")
	}
	if err := os.WriteFile(filepath.Join(at, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if id(at) != first {
		t.Error("another one after a change in it")
	}
	if err := os.Rename(at, at+"2"); err != nil {
		t.Fatal(err)
	}
	if id(at+"2") != first {
		t.Error("another one by another name")
	}
	mkdir()
	if id(at) == first {
		t.Error("the same as the folder it took the place of")
	}
	if _, err := PlaceID(filepath.Join(base, "none")); err == nil {
		t.Error("nothing has an id")
	}
}

func TestOpenedPath(t *testing.T) {
	base, err := Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(base, "a.txt")
	if err := os.WriteFile(at, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(at)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if p, err := OpenedPath(f); p != at || err != nil {
		t.Errorf("%q %v", p, err)
	}
	if own, err := OwnShare(at); own || err != nil {
		t.Errorf("a file on a disk is a share: %v %v", own, err)
	}
}
