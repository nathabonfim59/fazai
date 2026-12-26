package plugin

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Other names Windows has for a private folder, each tried on the disk.
func TestWindowsNames(t *testing.T) {
	p := newPlace(t)
	ssh, work := filepath.Join(p.home, ".ssh"), filepath.Join(p.home, "Work")
	p.refused(strings.ToUpper(ssh), filepath.ToSlash(ssh), ssh+".", ssh+" ", ssh+"::$INDEX_ALLOCATION", ssh+":$I30:$INDEX_ALLOCATION",
		`\\?\`+ssh, `\\.\`+ssh, `//?/`+filepath.ToSlash(ssh), `\\?\`+work, `\\?\`+p.state, `\\.\`+p.state,
		`\\localhost\`+ssh[:1]+`$`+ssh[2:], `\\127.0.0.1\`+work[:1]+`$`+work[2:], filepath.Join(work, "..", ".ssh"), filepath.Join(work, "NUL"))
	for _, same := range []string{strings.ToUpper(work), filepath.ToSlash(work), work + `\`} {
		a := p.agree(same)
		if a == nil {
			t.Errorf("%s is refused", same)
			continue
		}
		for _, ask := range []string{work, strings.ToLower(work), filepath.ToSlash(work)} {
			if b, err := a.readFile(ask+`\a.txt`, 10); string(b) != "a" {
				t.Errorf("agreed to %s, asked for %s: %q %v", same, ask, b, err)
			}
		}
		for _, ask := range []string{work + `\a.txt::$DATA`, work + `\a.txt:x`, work + `\a.txt.`, work + `\a.txt `, `\\?\` + work + `\a.txt`, work + `\nul`,
			work[2:] + `\a.txt`, work[:2] + `a.txt`} {
			if b, err := a.readFile(ask, 10); err == nil {
				t.Errorf("%s: read %q", ask, b)
			}
			if _, err := a.writeFile(ask, text("x")); err == nil {
				t.Errorf("%s: written", ask)
			}
		}
	}
}

func TestShortNames(t *testing.T) {
	p := newPlace(t)
	long := filepath.Join(p.home, ".password-store")
	writeFile(t, filepath.Join(long, "a.gpg"), "x")
	name, _ := windows.UTF16PtrFromString(long)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(name, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(filepath.Base(short), filepath.Base(long)) {
		t.Skip("this disk makes no short names")
	}
	p.refused(short)
}

func TestSubstDrive(t *testing.T) {
	p := newPlace(t)
	drive := ""
	for _, d := range "XYWVUT" {
		if _, err := os.Stat(string(d) + `:\`); err != nil {
			drive = string(d) + ":"
			break
		}
	}
	// What subst does; the program itself does nothing under Wine.
	name, _ := windows.UTF16PtrFromString(drive)
	subst := func(to string) {
		t.Helper()
		target, _ := windows.UTF16PtrFromString(to)
		if err := windows.DefineDosDevice(0, name, target); err != nil {
			t.Fatal(err)
		}
	}
	off := func() error { return windows.DefineDosDevice(windows.DDD_REMOVE_DEFINITION, name, nil) }
	subst(p.home)
	defer off()
	if _, err := os.Stat(drive + `\`); err != nil && windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil {
		t.Skip("Wine makes the drive, but opens nothing on it")
	}
	p.refused(drive+`\`, drive+`\.ssh`, drive+`\Hidden\fazai`)
	a := p.agree(drive + `\Work`)
	if a == nil {
		t.Fatal("an ordinary folder is refused")
	}
	if b, err := a.readFile(drive+`\Work\a.txt`, 10); string(b) != "a" {
		t.Errorf("%q %v", b, err)
	}
	// The drive leads elsewhere now: the agreement was about the folder.
	writeFile(t, filepath.Join(p.home, "Else", "Work", "a.txt"), "other")
	if err := off(); err != nil {
		t.Fatal(err)
	}
	subst(filepath.Join(p.home, "Else"))
	if b, err := a.readFile(drive+`\Work\a.txt`, 10); err == nil {
		t.Errorf("read %q", b)
	}
}

// This computer's own shares, by an address no list of names has.
func TestOwnShare(t *testing.T) {
	p := newPlace(t)
	addrs, _ := net.InterfaceAddrs()
	tried := false
	for _, a := range addrs {
		ip, ok := a.(*net.IPNet)
		if !ok || ip.IP.IsLoopback() || ip.IP.To4() == nil {
			continue
		}
		share := `\\` + ip.IP.String() + `\` + p.home[:1] + `$` + p.home[2:]
		if _, err := os.Stat(share); err != nil {
			t.Logf("%s: %v", share, err)
			continue
		}
		tried = true
		p.refused(share, share+`\.ssh`, share+`\Hidden\fazai`, share+`\Work`)
	}
	if !tried {
		t.Skip("this computer shares no drive, or this account may not open it")
	}
}
