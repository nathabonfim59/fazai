package page

import (
	_ "embed"
	"encoding/json"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Script runs in every page before the page's own scripts, and gives it fazai.
//
//go:embed page.js
var Script string

// State is what became of a page.
type State int

const (
	Working State = iota
	Hung          // it doesn't answer, and may again
	Failed        // it crashed, used too much memory or couldn't be loaded
	Flooded       // it was ended because it sent too much
)

// Options are what a page is shown with. Post runs a function on the UI thread, or reports false
// once it no longer will; every callback runs there.
type Options struct {
	HTML   string
	Assets string // the folder its files come from, or ""
	Light  bool
	Keys   bool // it may have the keyboard
	Post   func(func()) bool

	Message func(data string) // valid JSON
	State   func(State)
	Escape  func(repeat bool) // Esc, which the page never sees; not used by GTK
}

// Engine is the browser that shows a page, on the UI thread.
type Engine interface {
	// Load goes to URI anew.
	Load()
	// Call hands JSON to the page, which Core.Called follows once it has run.
	Call(data string)
	// End ends the page's process, hung or not.
	End()
}

// Core is one page's state. All of it belongs to the UI thread.
type Core struct {
	o      Options
	e      Engine
	now    func() time.Time
	limit  *limiter
	proof  *proof // nil once the engine has shown that it keeps a page in, or needn't
	wanted bool   // a load of ours is about to start
	loaded bool

	posts   []string // until the page has loaded
	waiting int      // handed to the page and not run yet
	state   State
	asked   time.Time // since when the oldest call goes without an answer
}

// NewCore makes the state of a page. With prove, the engine is first given a page of fazai's that
// looks for ways out; the plugin's own comes only after it found none.
func NewCore(o Options, e Engine, prove bool) *Core {
	c := &Core{o: o, e: e, now: time.Now}
	c.limit = newLimiter(c.now())
	if prove {
		c.proof = &proof{}
	}
	return c
}

// Options are the present ones.
func (c *Core) Options() Options { return c.o }

// State is what became of the page.
func (c *Core) State() State { return c.state }

// Shows reports whether the page is made of html and the files in assets.
func (c *Core) Shows(html, assets string) bool { return c.o.HTML == html && c.o.Assets == assets }

// Load replaces the page.
func (c *Core) Load(html, assets string) {
	c.o.HTML, c.o.Assets = html, assets
	c.Start()
}

// Start loads the page.
func (c *Core) Start() {
	c.loaded, c.wanted, c.waiting, c.asked = false, true, 0, time.Time{}
	if Refused() != "" { // by the check of another page, meanwhile
		c.wanted = false
		c.set(Failed)
		c.e.End()
		return
	}
	c.set(Working)
	if c.proof != nil {
		c.proof.since = c.now()
	}
	c.e.Load()
}

// Post hands JSON to the page, after it has loaded. A page that doesn't take its messages loses
// the oldest ones.
func (c *Core) Post(data string) {
	if len(data) > MaxMessage || !json.Valid([]byte(data)) {
		slog.Warn("webview: a message for a page was dropped", "bytes", len(data))
		return
	}
	if !c.ready() || c.waiting >= maxPosts {
		if len(c.posts) >= maxPosts {
			c.posts = c.posts[1:]
		}
		c.posts = append(c.posts, data)
		return
	}
	c.call(data)
}

func (c *Core) ready() bool { return c.loaded && c.proof == nil }

func (c *Core) call(data string) {
	if c.waiting == 0 {
		c.asked = c.now()
	}
	c.waiting++
	c.e.Call(strings.ToValidUTF8(data, "\ufffd"))
}

func (c *Core) flush() {
	for len(c.posts) > 0 && c.ready() && c.waiting < maxPosts {
		data := c.posts[0]
		c.posts = c.posts[1:]
		c.call(data)
	}
}

func (c *Core) set(s State) {
	if c.state != s {
		c.state = s
		c.o.State(s)
	}
}

// ---- What the engine asks and tells ----

// Navigate answers whether the page may go to uri: one load of ours, and then nowhere, not even
// to itself.
func (c *Core) Navigate(uri string) bool {
	if !c.wanted || uri != URI {
		return false
	}
	c.wanted = false
	return true
}

// Answer is what a request for path gets: the page itself, or the name of a file for OpenAsset.
// Neither is a refusal.
func (c *Core) Answer(method, path string) (html []byte, name string) {
	switch {
	case method != "GET":
	case path == "/" && c.proof != nil:
		return []byte(proofPage), ""
	case path == "/":
		return []byte(c.o.HTML), ""
	case c.o.Assets != "" && c.proof == nil:
		if plain, err := url.PathUnescape(path); err == nil {
			name = Asset(plain)
		}
	}
	return nil, name
}

// Finished is the page having loaded.
func (c *Core) Finished() {
	c.loaded = true
	c.flush()
}

// LoadFailed is a load that ended early. One of a link or a file of the page's means nothing.
func (c *Core) LoadFailed(uri, why string) {
	if c.loaded || uri != URI {
		return
	}
	slog.Warn("webview: a page didn't load", "err", why)
	c.set(Failed)
}

// Gone is the page's process having ended.
func (c *Core) Gone(why string) {
	c.loaded, c.waiting, c.posts = false, 0, nil
	if c.state != Flooded {
		slog.Warn("webview: a page's process ended", "reason", why)
		c.set(Failed)
	}
}

// Responds is the engine's own word on whether the page answers.
func (c *Core) Responds(on bool) {
	switch {
	case !on && c.state == Working:
		c.set(Hung)
	case on && c.state == Hung:
		c.set(Working)
	}
}

// Called follows each Engine.Call.
func (c *Core) Called() {
	c.waiting = max(0, c.waiting-1)
	c.asked = c.now()
	c.Responds(true)
	c.flush()
}

// Take decides on a message of size bytes before it is copied. A page that floods is ended.
func (c *Core) Take(size int) bool {
	if c.state == Flooded || c.state == Failed {
		return false
	}
	switch c.limit.take(c.now(), size) {
	case drop:
		return false
	case stop:
		c.set(Flooded)
		c.e.End()
		return false
	}
	return true
}

// Message is what the page sent, after Take let it through.
func (c *Core) Message(s string) {
	switch {
	case !json.Valid([]byte(s)): // not from fazai.send
	case c.proof != nil:
		c.proved(s)
	default:
		c.o.Message(s)
	}
}

// Sheet makes a page that styles nothing readable on the view's ground.
func Sheet(light bool) string {
	if light {
		return ":root { color-scheme: light; }"
	}
	return ":root { color-scheme: dark; }"
}

//go:embed doors.js
var doors string

// NativeScript is Script for an engine that can neither turn features off nor take a style sheet:
// it does both itself, in every frame.
func NativeScript(o Options) string {
	scheme := "dark"
	if o.Light {
		scheme = "light"
	}
	doors := strings.NewReplacer("KEYS", strconv.FormatBool(o.Keys), "SCHEME", strconv.Quote(scheme)).Replace(doors)
	return "if (window === window.top) {\n" + Script + "}\n" + doors
}

// Headers are what every answer to the page carries.
func Headers(kind string) map[string]string {
	return map[string]string{"Content-Type": kind, "Content-Security-Policy": CSP, "Cache-Control": "no-store"}
}
