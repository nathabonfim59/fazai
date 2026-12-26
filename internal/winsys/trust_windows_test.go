package winsys

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCheckWritersOnDisk(t *testing.T) {
	user := userSID(t)
	base := t.TempDir()
	own := "D:P(A;OICI;FA;;;" + user + ")"
	setDACL(t, base, own)
	dir, file := filepath.Join(base, "bin"), filepath.Join(base, "bin", "tool.exe")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, file} {
		setDACL(t, p, own)
		if err := CheckWriters(p); err != nil {
			t.Errorf("mine: %v", err)
		}
	}
	for _, p := range []string{dir, file} {
		setDACL(t, p, "D:P(A;;FA;;;"+user+")(A;;0x1200a9;;;WD)")
		if err := CheckWriters(p); err != nil {
			t.Errorf("others read: %v", err)
		}
		setDACL(t, p, "D:P(A;;FA;;;"+user+")(A;;0x1301bf;;;WD)")
		if err := CheckWriters(p); !errors.Is(err, ErrOthersCanWrite) {
			t.Errorf("others write: %v", err)
		}
		setDACL(t, p, own)
	}
	if err := CheckWriters(filepath.Join(base, "missing")); err == nil {
		t.Error("a missing file passed")
	}
}

// A link to a folder others write to is no better than the folder. Scoop puts such links in PATH.
func TestCheckWritersThroughJunction(t *testing.T) {
	base := t.TempDir()
	dir, link := filepath.Join(base, "bin"), filepath.Join(base, "link")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	junction(t, link, dir)
	own := "D:P(A;OICI;FA;;;" + userSID(t) + ")"
	setDACL(t, dir, own)
	if err := CheckWriters(link); err != nil {
		t.Error(err)
	}
	setDACL(t, dir, own+"(A;;0x1301bf;;;WD)")
	if err := CheckWriters(link); !errors.Is(err, ErrOthersCanWrite) {
		t.Error(err)
	}
}

// Windows' own programs must stay usable.
func TestCheckWritersSystem(t *testing.T) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{sys, filepath.Join(sys, "hostname.exe"), os.Getenv("ProgramFiles")} {
		if err := CheckWriters(p); err != nil {
			t.Error(err)
		}
	}
}

func TestAppAlias(t *testing.T) {
	dir := t.TempDir()
	target := `C:\Program Files\WindowsApps\Pkg_1\tool.exe`
	plain, alias := filepath.Join(dir, "plain.exe"), filepath.Join(dir, "tool.exe")
	for _, p := range []string{plain, alias} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h, err := openAny(alias, windows.GENERIC_WRITE, allShare)
	if err != nil {
		t.Fatal(err)
	}
	b := appExecLink(target)
	var n uint32
	err = windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &b[0], uint32(len(b)), nil, 0, &n, nil)
	windows.CloseHandle(h)
	if err != nil {
		if windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil {
			t.Skipf("Wine makes no app aliases: %v", err)
		}
		t.Fatal(err)
	}
	if got, err := AppAlias(alias); err != nil || got != target {
		t.Errorf("%q %v", got, err)
	}
	if !PackagedApp(target) || PackagedApp(alias) {
		t.Error("PackagedApp")
	}
	if got, err := AppAlias(plain); err != nil || got != "" {
		t.Errorf("a plain file: %q %v", got, err)
	}
	if c, err := ResolveAgent(alias, nil); err != nil || c.Path != alias {
		t.Errorf("%+v %v", c, err)
	}
	if err := CheckWriters(alias); err != nil {
		t.Error(err)
	}
}
