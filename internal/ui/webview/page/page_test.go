package page

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeEngine struct {
	loads, ends int
	calls       []string
}

func (e *fakeEngine) Load()            { e.loads++ }
func (e *fakeEngine) Call(data string) { e.calls = append(e.calls, data) }
func (e *fakeEngine) End()             { e.ends++ }

type rig struct {
	*Core
	e        fakeEngine
	at       time.Time
	messages []string
	states   []State
}

func newRig(t *testing.T, prove bool) *rig {
	t.Helper()
	r := &rig{at: time.Unix(1000, 0)}
	r.Core = NewCore(Options{
		HTML: "<p>", Assets: "/a", Message: func(s string) { r.messages = append(r.messages, s) },
		State: func(s State) { r.states = append(r.states, s) },
	}, &r.e, prove)
	r.now = func() time.Time { return r.at }
	r.limit = newLimiter(r.at)
	t.Cleanup(func() { refused.why = "" })
	r.Start()
	return r
}

// arrive is the engine loading what it was told to.
func (r *rig) arrive(t *testing.T) {
	t.Helper()
	if !r.Navigate(URI) {
		t.Fatal("a load of ours was refused")
	}
	r.Finished()
}

func TestOneLoadAndThenNowhere(t *testing.T) {
	r := newRig(t, false)
	if r.Navigate("https://example.org/") || r.Navigate(URI+"a") {
		t.Error("the page may go elsewhere instead")
	}
	r.arrive(t)
	if r.Navigate(URI) {
		t.Error("the page may load itself again")
	}
	r.Load("<b>", "")
	r.arrive(t)
	if html, _ := r.Answer("GET", "/"); string(html) != "<b>" {
		t.Errorf("the new page is %q", html)
	}
}

func TestMessagesWaitForThePage(t *testing.T) {
	r := newRig(t, false)
	for i := range maxPosts + 5 {
		r.Post(fmt.Sprint(i))
	}
	r.Post("not JSON")
	r.Post(`"` + strings.Repeat("x", MaxMessage) + `"`)
	if len(r.e.calls) != 0 {
		t.Fatalf("called before it loaded: %v", r.e.calls)
	}
	r.arrive(t)
	if len(r.e.calls) != maxPosts || r.e.calls[0] != "5" {
		t.Fatalf("%d calls, first %v; the oldest should be lost", len(r.e.calls), r.e.calls[:1])
	}
	r.Post("1000")
	if len(r.e.calls) != maxPosts {
		t.Error("a page that runs nothing is handed more and more")
	}
	r.Called()
	if got := r.e.calls[len(r.e.calls)-1]; got != "1000" {
		t.Errorf("after an answer it got %s", got)
	}
}

func TestStates(t *testing.T) {
	r := newRig(t, false)
	r.LoadFailed(URI+"a.png", "x")
	r.LoadFailed("https://example.org/", "x")
	if len(r.states) != 0 {
		t.Errorf("a file that isn't there: %v", r.states)
	}
	r.arrive(t)
	r.LoadFailed(URI, "cancelled")
	r.Responds(false)
	r.Responds(true)
	r.Gone("crash")
	if r.Take(1) {
		t.Error("a page that is gone speaks")
	}
	r.Load("<p>2", "")
	r.arrive(t)
	for r.Take(1) || r.State() != Flooded {
	}
	r.Gone("ended")
	if want := []State{Hung, Working, Failed, Working, Flooded}; !slices.Equal(r.states, want) {
		t.Errorf("states %v, want %v", r.states, want)
	}
	if r.e.ends != 1 {
		t.Errorf("the flooding page was ended %d times", r.e.ends)
	}
}

func TestHangsAreNoticed(t *testing.T) {
	r := newRig(t, false)
	pings := 0
	tick := func(d time.Duration) { r.at = r.at.Add(d); r.Tick(func() { pings++ }) }
	tick(time.Minute)
	if pings != 0 || len(r.states) != 0 {
		t.Fatal("a page still loading counts as hung")
	}
	r.arrive(t)
	for range 5 {
		tick(time.Second)
		r.Called()
	}
	if pings != 5 || len(r.states) != 0 {
		t.Fatalf("%d pings, states %v", pings, r.states)
	}
	r.Post("1") // it counts for a ping
	tick(answerTime)
	if len(r.states) != 0 {
		t.Error("too early")
	}
	tick(time.Second)
	r.Called()
	if want := []State{Hung, Working}; pings != 5 || !slices.Equal(r.states, want) {
		t.Errorf("%d pings, states %v", pings, r.states)
	}
}

// With a check first, nothing of the plugin's reaches the engine before the check is passed.
func TestProofComesFirst(t *testing.T) {
	r := newRig(t, true)
	if html, _ := r.Answer("GET", "/"); string(html) != proofPage {
		t.Fatal("the plugin's page comes first")
	}
	if _, name := r.Answer("GET", "/a.js"); name != "" {
		t.Error("the check has the plugin's files")
	}
	r.arrive(t)
	r.Post("1")
	if len(r.e.calls) != 0 {
		t.Error("the check got the plugin's message")
	}
	r.Message(`{"open":[],"done":true}`)
	if len(r.messages) != 0 || r.e.loads != 2 {
		t.Fatalf("messages %v, %d loads", r.messages, r.e.loads)
	}
	r.arrive(t)
	if html, _ := r.Answer("GET", "/"); string(html) != "<p>" || len(r.e.calls) != 1 {
		t.Errorf("then comes %q, with %d messages", html, len(r.e.calls))
	}
	r.Message(`{"open":["x"],"done":true}`) // now it is the page's own word
	if len(r.messages) != 1 || Refused() != "" {
		t.Errorf("messages %v, refused %q", r.messages, Refused())
	}
}

func TestProofFails(t *testing.T) {
	for _, answer := range []string{`{"open":["windows"],"done":true}`, `{"open":[]}`, `{}`, `1`, `"done"`, `null`} {
		r := newRig(t, true)
		r.arrive(t)
		r.Message(answer)
		if r.State() != Failed || r.e.ends != 1 || r.e.loads != 1 || Refused() == "" {
			t.Errorf("%s: state %v, %d ends, %d loads, refused %q", answer, r.State(), r.e.ends, r.e.loads, Refused())
		}
		refused.why = ""
	}
	r := newRig(t, true)
	r.arrive(t)
	r.at = r.at.Add(proofTime + time.Second)
	r.Tick(func() { t.Error("it was asked something else") })
	if r.State() != Failed || r.e.ends != 1 || Refused() != "" {
		t.Errorf("without an answer: state %v, refused %q", r.State(), Refused())
	}
}

func TestAnswers(t *testing.T) {
	r := newRig(t, false)
	for _, c := range []struct{ method, path, html, name string }{
		{"GET", "/", "<p>", ""}, {"POST", "/", "", ""}, {"HEAD", "/a", "", ""}, {"GET", "/d/a.js", "", "d/a.js"}, {"GET", "/../x", "", "x"},
		{"GET", "/a%20b.js", "", "a b.js"}, {"GET", "/%2e%2e%2f%2e%2e/x", "", "x"}, {"GET", "/%zz", "", ""},
	} {
		if html, name := r.Answer(c.method, c.path); string(html) != c.html || name != c.name {
			t.Errorf("%s %s: %q %q", c.method, c.path, html, name)
		}
	}
	r.Load("<p>", "")
	if _, name := r.Answer("GET", "/a"); name != "" {
		t.Errorf("without a folder it has %q", name)
	}
}

func TestOpenAsset(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	for p, s := range map[string]string{filepath.Join(dir, "a.txt"): "mine", filepath.Join(out, "secret"): "secret"} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(out, filepath.Join(dir, "folder")); err != nil {
		t.Logf("no links here: %v", err)
	}
	f, size, err := OpenAsset(dir, "a.txt")
	if err != nil || size != 4 {
		t.Fatalf("%d, %v", size, err)
	}
	f.Close()
	for _, name := range []string{"folder/secret", "../" + filepath.Base(out) + "/secret", filepath.Join(out, "secret"), ".", "none"} {
		if f, _, err := OpenAsset(dir, name); err == nil {
			f.Close()
			t.Errorf("%s was opened", name)
		}
	}
}

// One open door turns pages off for good, so this runs in a process of its own.
func TestNoPageAfterAnOpenDoor(t *testing.T) {
	if os.Getenv("FAZAI_TEST_REFUSED") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNoPageAfterAnOpenDoor$")
		cmd.Env = append(os.Environ(), "FAZAI_TEST_REFUSED=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	e := &fakeEngine{}
	c := NewCore(Options{HTML: "<p>", Post: func(fn func()) bool { fn(); return true }, Message: func(string) {}, State: func(State) {}}, e, false)
	c.Start()
	refuse("another page got out")
	c.Load("<b>", "")
	if e.loads != 1 || e.ends != 1 || c.State() != Failed || c.Navigate(URI) {
		t.Errorf("%d loads, %d ends, state %v", e.loads, e.ends, c.State())
	}
}
