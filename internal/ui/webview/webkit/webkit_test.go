package webkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

type answer struct {
	status            int
	headers           map[string]string
	body              []byte
	pieces            int
	finished, refused bool
}

// fakeWeb is a web view that does nothing by itself.
type fakeWeb struct {
	s       Settings
	ev      Events
	calls   []string
	got     []string
	pings   int
	memory  int64
	blind   error
	loadErr error
	answers map[uint64]*answer
	onData  func(task uint64)
	closed  bool
}

func (w *fakeWeb) say(f string, a ...any) { w.calls = append(w.calls, fmt.Sprintf(f, a...)) }

func (w *fakeWeb) Load(uri string) error     { w.say("load %s", uri); return w.loadErr }
func (w *fakeWeb) Receive(data string) error { w.got = append(w.got, data); return nil }
func (w *fakeWeb) Ping() error               { w.pings++; return nil }
func (w *fakeWeb) Place(at Rect) error       { w.say("place %v", at); return nil }
func (w *fakeWeb) Show(on bool)              { w.say("show %t", on) }
func (w *fakeWeb) Focus()                    { w.say("focus") }
func (w *fakeWeb) Blur()                     { w.say("blur") }
func (w *fakeWeb) HoldMenus(on bool)         { w.say("hold %t", on) }
func (w *fakeWeb) Mute(on bool)              { w.say("mute %t", on) }
func (w *fakeWeb) Memory() (int64, error)    { return w.memory, w.blind }
func (w *fakeWeb) Close()                    { w.closed = true }
func (w *fakeWeb) Finish(task uint64)        { w.at(task).finished = true }
func (w *fakeWeb) Refuse(task uint64)        { w.at(task).refused = true }

func (w *fakeWeb) at(task uint64) *answer {
	if w.answers[task] == nil {
		w.answers[task] = &answer{}
	}
	return w.answers[task]
}

func (w *fakeWeb) Respond(task uint64, status int, h map[string]string) bool {
	a := w.at(task)
	a.status, a.headers = status, h
	return true
}

func (w *fakeWeb) Data(task uint64, b []byte) bool {
	a := w.at(task)
	a.body, a.pieces = append(a.body, b...), a.pieces+1
	if w.onData != nil {
		w.onData(task)
	}
	return true
}

type rig struct {
	*View
	t        *testing.T
	posts    chan func()
	at       time.Time
	webs     []*fakeWeb
	makeErr  error
	messages []string
	states   []page.State
}

func newRig(t *testing.T, change func(*page.Options)) *rig {
	t.Helper()
	if why := page.Refused(); why != "" {
		t.Fatalf("an earlier test turned pages off: %s", why)
	}
	r := &rig{t: t, posts: make(chan func(), 1000), at: time.Unix(1000, 0)}
	o := page.Options{
		HTML: "<p>", Keys: true, Post: func(fn func()) bool { r.posts <- fn; return true },
		Message: func(s string) { r.messages = append(r.messages, s) },
		State:   func(s page.State) { r.states = append(r.states, s) },
	}
	if change != nil {
		change(&o)
	}
	r.View = start(o, func(s Settings, ev Events) (Web, error) {
		if r.makeErr != nil {
			return nil, r.makeErr
		}
		w := &fakeWeb{s: s, ev: ev, answers: map[uint64]*answer{}}
		r.webs = append(r.webs, w)
		return w, nil
	}, func() time.Time { return r.at })
	t.Cleanup(r.Close)
	return r
}

func (r *rig) last() *fakeWeb { return r.webs[len(r.webs)-1] }

// run does what is posted until ok.
func (r *rig) run(what string, ok func() bool) {
	r.t.Helper()
	end := time.After(5 * time.Second)
	for !ok() {
		select {
		case fn := <-r.posts:
			fn()
		case <-time.After(time.Millisecond): // not all that ok waits for comes with a post
		case <-end:
			r.t.Fatalf("no %s", what)
		}
	}
}

func (r *rig) drain() {
	for len(r.posts) > 0 {
		(<-r.posts)()
	}
}

// arrive has the page there, after the check of the sandbox found nothing.
func (r *rig) arrive() {
	r.t.Helper()
	for i := range 2 {
		w := r.last()
		if !w.ev.Navigate(page.URI, true) {
			r.t.Fatal("a load of ours was refused")
		}
		w.ev.Finished()
		if i == 0 {
			w.ev.Message(`{"open":[],"done":true}`)
		}
	}
}

func TestTheCheckComesFirst(t *testing.T) {
	r := newRig(t, func(o *page.Options) { o.HTML = "the plugin's" })
	w := r.last()
	w.ev.Request(1, "GET", page.URI, "")
	if a := w.at(1); !a.finished || a.status != 200 || strings.Contains(string(a.body), "plugin's") || a.headers["Content-Security-Policy"] != page.CSP {
		t.Errorf("before the check: %d %v %.40q", a.status, a.headers, a.body)
	}
	r.arrive()
	w.ev.Request(2, "GET", page.URI, "")
	if a := w.at(2); string(a.body) != "the plugin's" || a.headers["Content-Length"] != "12" {
		t.Errorf("after it: %v %q", a.headers, a.body)
	}
}

func TestSettingsCloseTheDoors(t *testing.T) {
	r := newRig(t, nil)
	s := r.last().s
	if s.Policy != page.CSP || s.Scheme != page.Scheme || !strings.Contains(s.Script, "RTCPeerConnection") {
		t.Errorf("settings %+v", s)
	}
	for _, name := range append(slices.Clone(s.Must), "PeerConnectionEnabled", "WebTransportEnabled", "ServiceWorkersEnabled", "DOMPasteAllowed", "DeveloperExtrasEnabled") {
		if !slices.Contains(s.Off, name) {
			t.Errorf("%s stays on", name)
		}
	}
	if !slices.Contains(s.Must, "PeerConnectionEnabled") {
		t.Error("calls between browsers may stay on")
	}
}

// allowed applies the list as WebKit does: the last rule that fits wins.
func allowed(t *testing.T, uri string) bool {
	t.Helper()
	var rules []struct{ Trigger, Action map[string]string }
	if err := json.Unmarshal([]byte(Rules()), &rules); err != nil {
		t.Fatal(err)
	}
	ok := true
	for _, r := range rules {
		if regexp.MustCompile("(?i)" + r.Trigger["url-filter"]).MatchString(uri) {
			ok = r.Action["type"] == "ignore-previous-rules"
		}
	}
	return ok
}

func TestRules(t *testing.T) {
	for uri, want := range map[string]bool{
		page.URI: true, page.URI + "a.js": true, "data:image/png;base64,AA": true, "blob:fazai-view://page/1": true,
		"https://example.org/": false, "http://127.0.0.1:1/fazai-view://page/": false, "ws://a/": false, "file:///etc/passwd": false,
		"https://example.org/?data:": false, "about:blank": false, "fazai-viewer://page/": false,
	} {
		if got := allowed(t, uri); got != want {
			t.Errorf("%s allowed %t, want %t", uri, got, want)
		}
	}
}

func TestNowhereToGo(t *testing.T) {
	r := newRig(t, nil)
	w := r.last()
	if w.ev.Navigate(page.URI, false) {
		t.Error("a frame may load the page")
	}
	if w.ev.Navigate("https://example.org/", true) {
		t.Error("the page may leave")
	}
	r.arrive()
	if w.ev.Navigate(page.URI, true) {
		t.Error("the page may load itself again")
	}
	if !w.ev.Response(page.URI) || w.ev.Response(page.URI+"a.pdf") || w.ev.Response("https://example.org/") {
		t.Error("an answer that isn't the page is shown")
	}
}

func TestMessages(t *testing.T) {
	r := newRig(t, nil)
	r.arrive()
	w := r.last()
	if !w.ev.Take(3, true) || w.ev.Take(3, false) || w.ev.Take(page.MaxMessage+1, true) {
		t.Error("a message too long, or not from the page's own frame, is taken")
	}
	w.ev.Message("1")
	r.Post("2")
	if !slices.Equal(r.messages, []string{"1"}) || !slices.Equal(w.got, []string{"2"}) {
		t.Errorf("sent %q, got %q", r.messages, w.got)
	}
	// What a frame sends counts too, so it can't flood on the page's behalf.
	for range 5000 {
		w.ev.Take(1, false)
	}
	if r.State() != page.Flooded || !w.closed {
		t.Errorf("after a flood: state %v, ended %t", r.State(), w.closed)
	}
	if w.ev.Take(1, true) || w.ev.Navigate(page.URI, true) {
		t.Error("an ended page goes on")
	}
}

func TestAnotherPageAfterACrash(t *testing.T) {
	r := newRig(t, nil)
	r.arrive()
	r.Place(Rect{0, 40, 300, 200})
	r.Show(true)
	r.Window(true, true)
	r.Focus()
	old := r.last()
	old.ev.Gone()
	if !old.closed || r.State() != page.Failed {
		t.Fatalf("after a crash: closed %t, state %v", old.closed, r.State())
	}
	r.Load("<b>", "")
	w := r.last()
	if w == old || !slices.Equal(w.calls, []string{"place {0 40 300 200}", "hold true", "mute true", "show true", "focus", "load " + page.URI}) {
		t.Fatalf("the next one was told %q", w.calls)
	}
	old.ev.Finished()
	old.ev.Message("1")
	old.ev.Gone()
	if w.closed || r.State() != page.Working || len(r.messages) != 0 {
		t.Error("the ended one is still heard")
	}
	if !w.ev.Navigate(page.URI, true) {
		t.Error("the next page can't load")
	}
}

func TestNoWebView(t *testing.T) {
	r := newRig(t, nil)
	r.makeErr = errors.New("no")
	r.last().ev.Gone()
	r.states = nil
	r.Load("<b>", "")
	if len(r.states) != 1 { // working; the failure comes once Load is done
		t.Errorf("at once: %v", r.states)
	}
	r.drain()
	if r.State() != page.Failed {
		t.Errorf("state %v", r.State())
	}
	r.Post("1")
	r.HoldMenus(false)
	r.Place(Rect{})
	r.tick()
}

func TestMemory(t *testing.T) {
	r := newRig(t, nil)
	r.arrive()
	w := r.last()
	w.memory = maxMemory
	r.tick()
	if w.closed {
		t.Fatal("ended at the limit")
	}
	w.memory++
	r.tick() // hidden or not
	if !w.closed || r.State() != page.Failed {
		t.Errorf("over it: ended %t, state %v", w.closed, r.State())
	}

	r.Load("<b>", "")
	w = r.last()
	w.blind = errors.New("no")
	r.tick()
	r.tick()
	w.blind = nil
	r.tick()
	w.blind = errors.New("no")
	r.tick()
	r.tick()
	if w.closed {
		t.Fatal("ended for a moment without a number")
	}
	r.tick()
	if !w.closed {
		t.Error("a page nobody can measure goes on")
	}
}

func TestHangs(t *testing.T) {
	r := newRig(t, nil)
	r.arrive()
	w := r.last()
	step := func(d time.Duration) { r.at = r.at.Add(d); r.tick() }
	step(time.Minute)
	if w.pings != 0 {
		t.Error("a hidden page is asked")
	}
	r.Show(true)
	r.Window(true, false)
	step(time.Second)
	if w.pings != 0 {
		t.Error("asked before macOS can have woken it")
	}
	step(wakeTime)
	if w.pings != 1 {
		t.Fatalf("asked %d times", w.pings)
	}
}

func TestFilesInPieces(t *testing.T) {
	dir := t.TempDir()
	big := bytes.Repeat([]byte("0123456789abcdef"), 5<<14) // 5 pieces
	for name, b := range map[string][]byte{"big.bin": big, "empty.txt": nil, "a name.txt": []byte("spaced")} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := newRig(t, func(o *page.Options) { o.Assets = dir })
	w := r.last()
	get := func(task uint64, path, span string) *answer {
		t.Helper()
		w.ev.Request(task, "GET", page.URI+path, span)
		a := w.at(task)
		r.run("answer for "+path, func() bool { return a.finished || a.refused })
		return a
	}
	if a := get(1, "big.bin", ""); !a.refused {
		t.Error("the check gets the plugin's files")
	}
	r.arrive()
	if a := get(2, "big.bin", ""); !a.finished || a.status != 200 || !bytes.Equal(a.body, big) || a.pieces != 5 || a.headers["Content-Security-Policy"] != page.CSP {
		t.Errorf("a file: %d in %d pieces, %d bytes, %v", a.status, a.pieces, len(a.body), a.headers)
	}
	if a := get(3, "big.bin", "bytes=5-20"); a.status != 206 || string(a.body) != string(big[5:21]) || a.headers["Content-Range"] != fmt.Sprintf("bytes 5-20/%d", len(big)) || a.headers["Content-Length"] != "16" {
		t.Errorf("a part: %d %q %v", a.status, a.body, a.headers)
	}
	if a := get(4, "empty.txt", ""); a.status != 200 || !a.finished || len(a.body) != 0 {
		t.Errorf("an empty file: %+v", a)
	}
	if a := get(5, "a%20name.txt", ""); string(a.body) != "spaced" {
		t.Errorf("a name with a space: %+v", a)
	}
	for i, p := range []string{"nothing", "..%2fsecret", "%2e%2e/%2e%2e/etc/passwd", "."} {
		if a := get(uint64(10+i), p, ""); !a.refused || a.body != nil {
			t.Errorf("%s: %+v", p, a)
		}
	}
	w.ev.Request(20, "POST", page.URI+"big.bin", "")
	w.ev.Request(21, "GET", "https://example.org/", "")
	if !w.at(20).refused || !w.at(21).refused {
		t.Error("a request that isn't for one of its files is answered")
	}
	if len(r.live) != 0 {
		t.Errorf("%d requests are still kept", len(r.live))
	}
}

func TestDroppedRequest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.bin"), make([]byte, 10*chunk), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, func(o *page.Options) { o.Assets = dir })
	r.arrive()
	w := r.last()
	w.onData = func(task uint64) {
		if w.at(task).pieces == 2 {
			w.ev.Dropped(task)
		}
	}
	w.ev.Request(1, "GET", page.URI+"big.bin", "")
	a := w.at(1)
	r.run("second piece", func() bool { return a.pieces == 2 })
	r.run("place for another file", func() bool { return len(r.reads) == 0 })
	r.drain()
	if a.pieces != 2 || a.finished || a.refused {
		t.Errorf("a request WebKit dropped got %+v", *a)
	}

	// The page's end lets go of whatever still waits.
	w.onData = nil
	for i := range uint64(3 * maxReads) {
		w.ev.Request(100+i, "GET", page.URI+"big.bin", "")
	}
	r.Close()
	r.run("end of the reads", func() bool { return len(r.reads) == 0 })
}

func TestParts(t *testing.T) {
	for span, want := range map[string][3]int64{
		"": {0, 100, 200}, "bytes=0-1": {0, 2, 206}, "bytes=10-": {10, 90, 206}, "bytes=-10": {90, 10, 206}, "bytes=-500": {0, 100, 206},
		"bytes=90-500": {90, 10, 206}, "bytes=100-": {0, 0, 416}, "bytes=-0": {0, 0, 416}, "bytes=0-1,5-6": {0, 100, 200},
		"bytes=5-2": {0, 100, 200}, "lines=0-1": {0, 100, 200}, "bytes=a-b": {0, 100, 200}, "bytes=--5": {0, 100, 200},
		"bytes=0-9223372036854775807": {0, 100, 206}, "bytes=-": {0, 100, 200},
	} {
		from, n, status := part(span, 100)
		if got := [3]int64{from, n, int64(status)}; got != want {
			t.Errorf("%q: %v, want %v", span, got, want)
		}
	}
	if _, n, status := part("bytes=0-", 0); n != 0 || status != 416 {
		t.Errorf("a part of nothing: %d bytes, %d", n, status)
	}
}

func TestNoKeysInAPanel(t *testing.T) {
	r := newRig(t, func(o *page.Options) { o.Keys = false })
	r.Focus()
	if slices.Contains(r.last().calls, "focus") {
		t.Error("a panel's page has the keyboard")
	}
}

// Neither a menu nor the page itself is left on screen without its window.
func TestTheWindowAndThePage(t *testing.T) {
	r := newRig(t, nil)
	w := r.last()
	for _, c := range []struct {
		do   func()
		want []string
	}{
		{func() { r.Show(true) }, nil},
		{func() { r.Window(true, false) }, []string{"hold false", "show true"}},
		{func() { r.Window(true, true) }, []string{"hold true", "mute true"}},
		{func() { r.HoldMenus(true) }, nil},
		{func() { r.Window(true, false) }, []string{"mute false"}},
		{func() { r.HoldMenus(false) }, []string{"hold false"}},
		{func() { r.Show(false) }, []string{"show false"}},
		{func() { r.Show(true) }, []string{"show true"}},
		{func() { r.Window(false, false) }, []string{"hold true", "show false"}},
	} {
		w.calls = nil
		if c.do(); !slices.Equal(w.calls, c.want) {
			t.Errorf("told %q, want %q", w.calls, c.want)
		}
	}
}
