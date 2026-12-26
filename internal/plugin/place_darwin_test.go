package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Other names a Mac has for a private folder, each tried on the disk.
func TestMacNames(t *testing.T) {
	p := newPlace(t)
	ssh := filepath.Join(p.home, ".ssh")
	names := []string{strings.ToUpper(ssh), "/System/Volumes/Data" + ssh, "/system/volumes/data" + p.home, "/System/Volumes/Data" + p.state}
	if short, ok := strings.CutPrefix(ssh, "/private"); ok {
		names = append(names, short)
	}
	p.refused(names...)
	work := filepath.Join(p.home, "Work")
	a := p.agree(work)
	if a == nil {
		t.Fatal("refused")
	}
	if b, err := a.readFile(filepath.Join(strings.ToUpper(work), "a.txt"), 10); string(b) != "a" {
		t.Errorf("%q %v", b, err)
	}
}

// é is one letter or two, and the disk takes both.
func TestMacAccents(t *testing.T) {
	const one, two = "Jos\u00e9", "Jose\u0301"
	p := newPlace(t)
	private := filepath.Join(p.home, one)
	writeFile(t, filepath.Join(private, "x", "key"), "SECRET")
	if _, err := os.Stat(filepath.Join(p.home, two)); err != nil {
		t.Skip("this disk tells them apart")
	}
	for _, d := range []string{one, two, filepath.Join(two, "x")} {
		full := filepath.Join(p.home, d)
		if why := offLimits(p.home, []string{private}, full, realPath(full)); why == "" {
			t.Errorf("%q is allowed", d)
		}
	}
	f, err := checkUserFolder(p.home, nil, filepath.Join(p.home, two))
	if err != nil {
		t.Fatal(err)
	}
	a := newFileAccess(p.home, "", "", nil)
	a.now.Store(accessOf(&Manifest{}, p.home, choices{folders: []userFolder{f}}, false))
	if b, err := a.readFile(filepath.Join(p.home, two, "x", "key"), 10); string(b) != "SECRET" {
		t.Errorf("%q %v", b, err)
	}
}
