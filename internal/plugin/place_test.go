package plugin

import (
	"strings"
	"testing"
)

func TestSplitAndBelow(t *testing.T) {
	for _, c := range []struct {
		goos, dir, path string
		in              bool
		rel             string
	}{
		{"linux", "/a/b", "/a/b", true, ""},
		{"linux", "/a/b", "/a/b/c/d", true, "c/d"},
		{"linux", "/a/b", "/a/bc", false, ""},
		{"linux", "/a/b", "/A/b/c", false, ""},
		{"linux", "/", "/a", true, "a"},
		{"linux", "", "/a", false, ""},
		{"darwin", "/Users/ana/Work", "/users/ANA/work/x", true, "x"},
		{"darwin", "/Users/ana", "/System/Volumes/Data/Users/ana/x", true, "x"},
		{"darwin", "/System/Volumes/Data/Users/ana", "/Users/ana/x", true, "x"},
		{"darwin", "/Users/ana", "/System/Volumes/Other/Users/ana/x", false, ""},
		{"windows", `C:\a`, `c:/A/b\c`, true, "b/c"},
		{"windows", `C:\a`, `D:\a\b`, false, ""},
		{"windows", `C:\`, `C:\a`, true, "a"},
		{"windows", `\\nas\pics`, `\\NAS\Pics\x`, true, "x"},
		{"windows", `\\nas\pics`, `\\nas\picsx\x`, false, ""},
		{"windows", `C:\a`, `\\nas\C\a`, false, ""},
		// Letters that change their length with their case don't shift what is left.
		{"windows", `C:\İx`, `C:\İx\y`, true, "y"},
		{"windows", "C:\\\u212Aelvin", `C:\kelvin\y`, true, "y"},
	} {
		rel, ok := below(c.goos, c.dir, c.path, false)
		if ok != c.in || strings.Join(rel, "/") != c.rel {
			t.Errorf("%s: %s in %s: %v %q", c.goos, c.path, c.dir, ok, rel)
		}
	}
	if _, ok := below("linux", "/Home/ana", "/home/ANA/x", true); !ok {
		t.Error("loose minds upper case")
	}
}

func TestOddNames(t *testing.T) {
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
		if oddName("windows", p, "ana-pc") == "" {
			t.Errorf("%q is taken", p)
		}
		if why := oddName("linux", p, "ana-pc") + oddName("darwin", p, "ana-pc"); why != "" {
			t.Errorf("%q isn't odd elsewhere: %s", p, why)
		}
	}
	for _, p := range []string{`C:\Users\ana\Work`, `c:/Users/ana/Work`, `D:\`, `~/Work/a b/c.d`, `a/b.txt`, `.hidden`, `~/../x`, `~`, ``,
		`\\nas\photos\2024`, `//nas/photos`, `C:\PROGRA~1`, `C:\Users\ana\console`, `C:\x\com`, `C:\x\com10`, `C:\x\é`} {
		if why := oddName("windows", p, "ana-pc"); why != "" {
			t.Errorf("%q %s", p, why)
		}
	}
}

func TestOffLimitsByName(t *testing.T) {
	const roaming, state = `C:\Users\ana\AppData\Roaming`, `D:\fazai`
	for _, c := range []struct {
		goos, home string
		private    []string
		no, yes    []string
	}{
		{"linux", "/home/ana", []string{"/data/conf"},
			[]string{"/", "/home", "/HOME", "/home/ana", "/home/ana/.ssh", "/home/ana/.CONFIG/x", "/home/ana/snap/x", "/home/ana/Work/.gnupg/x",
				"/data", "/data/conf", "/data/conf/x", "/DATA/Conf", "/etc", "/usr/share", "/proc/self", "/tmp", "/var/lib", "/run/user/1000"},
			[]string{"/home/ana/Work", "/home/ana/AppData", "/home/ana/Library", "/mnt/disk/photos", "/tmp/x", "/run/media/ana/USB", "/srv/films", "/data2"}},
		{"darwin", "/Users/ana", []string{"/Users/ana/Library/Application Support/fazai"},
			[]string{"/", "/Users", "/Users/ana", "/users/ANA", "/Users/ana/Library", "/Users/ana/library/Keychains", "/Users/ana/.ssh",
				"/System/Volumes/Data/Users/ana", "/System/Volumes/Data/Users/ana/.ssh", "/System/Volumes/Data/Users/ana/Library/Mail", "/system/volumes/data/users/ana/LIBRARY/Mail",
				"/System/Volumes/Data", "/System/Library", "/Library", "/Applications", "/private/etc", "/private/tmp", "/tmp", "/etc", "/Volumes"},
			[]string{"/Users/ana/Work", "/System/Volumes/Data/Users/ana/Work", "/Users/ana/Library/Mobile Documents/x", "/Volumes/USB", "/private/tmp/x", "/Users/Shared/x"}},
		{"windows", `C:\Users\ana`, []string{roaming, state, `C:\ProgramData`},
			[]string{`C:\`, `D:\`, `C:\Users`, `c:\users\ANA`, `C:/Users/ana`, `C:\Users\ana\AppData`, `C:\Users\ana\appdata\Local\x`, `C:\Users\ana\.ssh`,
				`C:\Users\ana\NTUSER.DAT`, `C:\Users\ana\Work\.aws`, `C:\Users\bob\AppData\Roaming`, `C:\Windows`, `C:\windows\System32`, `C:\Windows.old\Users\ana`,
				`C:\Program Files\App`, `C:\Program Files (x86)`, `C:\ProgramData\x`, `D:\ProgramData`, `C:\$Recycle.Bin\S-1`, `C:\System Volume Information`,
				`D:\fazai`, `d:\FAZAI\plugins`, `\\nas\home\.ssh`, `\\nas\photos`, `\\nas\photos\`},
			[]string{`C:\Users\ana\Work`, `C:\Users\ana\Documents\appdata`, `C:\Users\Public\Pictures`, `D:\Photos`, `D:\etc`, `\\nas\photos\2024`, `C:\Users\ana\Library`}},
	} {
		for _, p := range c.no {
			if offLimitsName(c.goos, []string{c.home}, c.private, p) == "" {
				t.Errorf("%s: %s is allowed", c.goos, p)
			}
		}
		for _, p := range c.yes {
			if why := offLimitsName(c.goos, []string{c.home}, c.private, p); why != "" {
				t.Errorf("%s: %s %s", c.goos, p, why)
			}
		}
	}
}

// A plugin.json is refused for the same folders on every system.
func TestManifestFolders(t *testing.T) {
	for _, p := range []string{"~", "~/", "~/.", "~//", "/", "//", `\`, "C:", "C:/", `C:\`, `\\nas\x`, `//nas/x/`, "relative", "~x/y", `~\x`,
		"~/../x", "/a/../b", "~/a/./b", `/a\..\b`, `C:\a\..\b`, `c:/a/../b`, `C:/a/.. /b`, `C:foo`, `C:foo/..`, `\foo`, `\\nas\x\..\y`,
		`\\?\C:\a\b`, `//?/C:/a`, `\\.\C:\a`, `\\localhost\C$\a`, `C:\a.`, `C:\a::$DATA`, `C:\nul`, "~/... /x", "~/.. /x"} {
		if checkFolder(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	for _, p := range []string{"~/Pictures", "/mnt/x", "~/a b/c", "C:/Data/x", `C:\Data`, `d:\x`, `\\nas\photos\2024`, "~/.config/app"} {
		if err := checkFolder(p); err != nil {
			t.Errorf("%q %v", p, err)
		}
	}
}
