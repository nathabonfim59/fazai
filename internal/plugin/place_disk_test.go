package plugin

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// place is a home folder with something private in it, and the rules a daemon has there.
type place struct {
	t                    *testing.T
	home, state, private string
	secret               string // a file in the private folder
}

func newPlace(t *testing.T) *place {
	t.Helper()
	base := realPath(t.TempDir())
	p := &place{t: t, home: filepath.Join(base, "ana"), state: filepath.Join(base, "ana", "Hidden", "fazai"), private: filepath.Join(base, "ana", "Hidden")}
	p.secret = filepath.Join(p.home, ".ssh", "id")
	writeFile(t, p.secret, "SECRET")
	writeFile(t, filepath.Join(p.state, "plugins.json"), "STATE")
	writeFile(t, filepath.Join(p.home, "Work", "a.txt"), "a")
	return p
}

// agree is the user allowing path, and what the plugin then has. It is nil when that is refused.
func (p *place) agree(path string) *fileAccess {
	p.t.Helper()
	f, err := checkUserFolder(p.home, []string{p.private, p.state}, path)
	if err != nil {
		return nil
	}
	f.Write = true
	a := newFileAccess(p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	a.now.Store(accessOf(&Manifest{}, p.home, choices{folders: []userFolder{f}}, false))
	return a
}

func (p *place) refused(paths ...string) {
	p.t.Helper()
	for _, path := range paths {
		if _, err := checkUserFolder(p.home, []string{p.private, p.state}, path); !errors.Is(err, errDenied) {
			p.t.Errorf("%s: %v", path, err)
		}
	}
}

func text(s string) func(io.Writer) error {
	return func(w io.Writer) error { _, err := io.WriteString(w, s); return err }
}

func TestLinksToPrivatePlaces(t *testing.T) {
	p := newPlace(t)
	link(t, filepath.Dir(p.secret), filepath.Join(p.home, "keys"))
	link(t, p.home, filepath.Join(p.home, "Work", "up"))
	link(t, p.state, filepath.Join(p.home, "Work", "state"))
	p.refused(filepath.Join(p.home, "keys"), filepath.Join(p.home, "Work", "up"), filepath.Join(p.home, "Work", "up", ".ssh"),
		filepath.Join(p.home, "Work", "state"), filepath.Join(p.home, "Work", "up", "nothing", "..", ".ssh"))
	a := p.agree(filepath.Join(p.home, "Work"))
	if a == nil {
		t.Fatal("the folder itself is refused")
	}
	for _, rel := range []string{"up/.ssh/id", "state/plugins.json"} {
		full := filepath.Join(p.home, "Work", filepath.FromSlash(rel))
		if b, err := a.readFile(full, 100); err == nil {
			t.Errorf("%s: read %q", rel, b)
		}
		if _, err := a.writeFile(full, text("x")); err == nil {
			t.Errorf("%s: written", rel)
		}
		if _, err := a.list(filepath.Dir(full)); err == nil {
			t.Errorf("%s: listed", rel)
		}
	}
	// What a manifest names is checked where it leads, too.
	link(t, p.state, filepath.Join(p.home, "Out"))
	m := accessFor(&Permissions{Write: []string{"~/Out"}}, p.home, filepath.Join(p.state, "data"), "", []string{p.state})
	if b, err := m.readFile("~/Out/plugins.json", 100); err == nil {
		t.Errorf("read %q", b)
	}
}

// The folder the user agreed to is exchanged for a link, before the check and right after it.
func TestExchangedFolder(t *testing.T) {
	p := newPlace(t)
	work := filepath.Join(p.home, "Work")
	a := p.agree(work)
	s, err := a.find(filepath.Join(work, "id"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(work, work+"-old"); err != nil {
		t.Fatal(err)
	}
	link(t, filepath.Dir(p.secret), work)
	if b, err := a.readFile(filepath.Join(work, "id"), 100); err == nil {
		t.Errorf("read %q", b)
	}
	root, err := os.OpenRoot(s.dir) // as open does after find
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := checkRoot(root, s.dir, ""); !errors.Is(err, errElsewhere) {
		t.Errorf("the folder that was opened is taken for the one that was checked: %v", err)
	}
}

// TestExchangedWhileRead exchanges the folder all the time: whatever moment it hits, nothing of the
// other place is read.
func TestExchangedWhileRead(t *testing.T) {
	if onWine() {
		t.Skip("Wine ends up with a folder it can't open; TestExchangedFolder does one exchange there")
	}
	p := newPlace(t)
	work, private := filepath.Join(p.home, "Work"), filepath.Dir(p.secret)
	a := p.agree(work)
	swap := func() error { return os.Symlink(private, work) }
	if probe := filepath.Join(p.home, "probe"); os.Symlink(private, probe) != nil {
		swap = func() error { return makeJunction(private, work) }
	} else {
		os.Remove(probe)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if os.Rename(work, work+"-old") != nil {
				continue
			}
			_ = swap()
			// Windows can refuse while the reader has it open.
			for os.Remove(work) != nil {
				if _, err := os.Lstat(work); err != nil {
					break // it wasn't made
				}
			}
			for os.Rename(work+"-old", work) != nil {
			}
		}
	}()
	rounds := 20000
	if runtime.GOOS == "windows" {
		rounds = 1000
	}
	for i := range rounds {
		if i == rounds/2 { // and on a disk that doesn't tell folders apart
			for i := range a.now.Load().grants {
				a.now.Load().grants[i].id = ""
			}
		}
		if b, err := a.readFile(filepath.Join(work, "id"), 100); err == nil {
			t.Errorf("read %q", b)
			break
		}
	}
	close(stop)
	<-done
}

// What was opened is checked by where it is, whatever way led to it.
func TestCheckOpen(t *testing.T) {
	p := newPlace(t)
	work := filepath.Join(p.home, "Work")
	writeFile(t, filepath.Join(work, "off", "b.txt"), "b")
	a := p.agree(work)
	root, s, err := a.open(work, false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	check := func(path string) error {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		return a.checkOpen(root, s, f, path)
	}
	if err := check(filepath.Join(work, "a.txt")); err != nil {
		t.Error(err)
	}
	if err := check(p.secret); !errors.Is(err, errDenied) {
		t.Errorf("a file outside: %v", err)
	}
	s.from = &access{off: []string{filepath.Join(work, "off")}}
	s.g = &grant{path: work}
	if err := check(filepath.Join(work, "off", "b.txt")); !errors.Is(err, errDenied) {
		t.Errorf("a file of a switched-off folder: %v", err)
	}
}

// A hard link is the file itself: nothing tells that it has a second name. The plugin can read
// it, and making one takes somebody who can already reach the file. Writing gives the name a new
// file and leaves the private one alone.
func TestHardLink(t *testing.T) {
	p := newPlace(t)
	at := filepath.Join(p.home, "Work", "hard.txt")
	if err := os.Link(p.secret, at); err != nil {
		t.Fatal(err)
	}
	a := p.agree(filepath.Join(p.home, "Work"))
	if b, err := a.readFile(at, 100); err != nil || string(b) != "SECRET" {
		t.Errorf("%q %v", b, err)
	}
	if _, err := a.writeFile(at, text("changed")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p.secret); string(b) != "SECRET" {
		t.Errorf("the private file is %q now", b)
	}
}

// Places are also told by what they are. A share, a second mount or a spelling only the disk
// understands can't be made here without rights, so two names stand in for them.
func TestChain(t *testing.T) {
	p := newPlace(t)
	work := filepath.Join(p.home, "Work")
	c := chainOf(filepath.Join(work, "none", "x"))
	if rel, ok := c.from(p.home); !ok || rel != filepath.Join("Work", "none", "x") {
		t.Errorf("%q %v", rel, ok)
	}
	if c.holds(work) || c.touches(p.state) || c.touches("") {
		t.Error("a folder that isn't there holds something")
	}
	if up := chainOf(p.home); !up.holds(p.state) || !up.touches(p.state) || up.holds(filepath.Dir(p.home)) {
		t.Error("the home folder doesn't hold what is in it")
	}
	again := filepath.Join(filepath.Dir(p.home), "again")
	if runtime.GOOS == "windows" {
		again = `\\?\` + p.home // refused by its name before; here only what it is counts
	} else {
		link(t, p.home, again) // not resolved, as if it were another mount
	}
	if why := offLimits(p.home, nil, filepath.Join(again, ".ssh"), filepath.Join(again, ".ssh")); why == "" {
		t.Error("a private folder is allowed by another name of the home folder")
	}
	if why := offLimits(p.home, []string{p.private}, filepath.Join(again, "Hidden", "x"), filepath.Join(again, "Hidden", "x")); why != whyOthers {
		t.Errorf("a private place by another name: %q", why)
	}
	if why := offLimits(p.home, nil, again, again); why != whyBroad {
		t.Errorf("the home folder by another name: %q", why)
	}
	if why := offLimits(p.home, nil, filepath.Join(again, ".config", "x"), filepath.Join(again, ".config", "x")); why != whyPrograms {
		t.Errorf("settings of programs by another name of the home folder: %q", why)
	}
	above := again + "-above"
	if runtime.GOOS == "windows" {
		above = `\\?\` + filepath.Dir(p.home)
	} else {
		link(t, filepath.Dir(p.home), above)
	}
	if why := offLimits(p.home, nil, above, above); why != whyBroad {
		t.Errorf("a folder that holds the home folder by another name: %q", why)
	}
	// fazai's settings can be outside the home folder.
	other := filepath.Join(filepath.Dir(p.home), "settings")
	writeFile(t, filepath.Join(other, "x", "a.txt"), "a")
	alias := other + "-again"
	if runtime.GOOS == "windows" {
		alias = `\\?\` + other
	} else {
		link(t, other, alias)
	}
	if why := offLimits(p.home, []string{other}, filepath.Join(alias, "x"), filepath.Join(alias, "x")); why != whyOthers {
		t.Errorf("fazai's settings by another name: %q", why)
	}
	if why := offLimits(p.home, []string{p.private}, filepath.Join(again, "Work"), filepath.Join(again, "Work")); why != "" {
		t.Errorf("an ordinary folder: %s", why)
	}
}

// Another folder with the same path isn't the one the user agreed to.
func TestReplacedFolder(t *testing.T) {
	p := newPlace(t)
	work := filepath.Join(p.home, "Work")
	f, err := checkUserFolder(p.home, nil, work)
	if err != nil {
		t.Fatal(err)
	}
	if f.ID == "" {
		t.Skip("this disk doesn't number its files for good")
	}
	a := p.agree(work)
	if err := os.Rename(work, work+"-old"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(work, "a.txt"), "another")
	if b, err := a.readFile(filepath.Join(work, "a.txt"), 100); !errors.Is(err, errDenied) {
		t.Errorf("read %q %v", b, err)
	}
	if _, err := a.writeFile(filepath.Join(work, "b.txt"), text("x")); !errors.Is(err, errDenied) {
		t.Errorf("written: %v", err)
	}
	if _, err := a.find(work, true); !errors.Is(err, errDenied) { // what fazai.allow asks before the user is
		t.Errorf("it counts as allowed: %v", err)
	}
	root, err := os.OpenRoot(work) // exchanged after the check
	if err != nil {
		t.Fatal(err)
	}
	if err := checkRoot(root, realPath(work), f.ID); !errors.Is(err, errElsewhere) {
		t.Errorf("%v", err)
	}
	root.Close()
	if p.agree(work) == nil {
		t.Error("it can't be agreed to again")
	}
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(work+"-old", work); err != nil {
		t.Fatal(err)
	}
	if b, err := a.readFile(filepath.Join(work, "a.txt"), 100); string(b) != "a" {
		t.Errorf("the first one is back: %q %v", b, err)
	}
}
