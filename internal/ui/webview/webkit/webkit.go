// Package webkit shows a page with WKWebView. It holds everything about that but the calls into
// WebKit, which are in package cocoa, so it is tested on every system.
package webkit

import (
	"encoding/json"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

const (
	maxMemory = 1536 << 20 // of the page's process, as with the other engines
	// maxReads bounds the files a page has open at once; the rest wait their turn.
	maxReads  = 16
	chunk     = 256 << 10
	tickEvery = time.Second
	// wakeTime is how long a page has to answer after it was hidden, when macOS may hold its
	// process still.
	wakeTime = 5 * time.Second
	// maxBlind is how many times in a row the memory may go unread.
	maxBlind = 3
)

// off are WebKit's features a page has no use for. The policy and the closed network refuse most
// of them already; this takes the doors out, in every frame. Scripts can't do that alone: WebKit
// runs none of them in a frame that never loaded anything.
var off = []string{
	"PeerConnectionEnabled", "WebRTCEncodedTransformEnabled", "WebTransportEnabled", "WebSocketEnabled", "BeaconAPIEnabled",
	"DNSPrefetchingEnabled", "LinkPreconnect", "LinkPreconnectEarlyHintsEnabled", "LinkPrefetchEnabled", "SpeculationRulesPrefetchEnabled",
	"HyperlinkAuditingEnabled", "PrivateClickMeasurementEnabled",
	"ServiceWorkersEnabled", "ServiceWorkerNavigationPreloadEnabled", "SharedWorkerEnabled", "PushAPIEnabled", "NotificationsEnabled", "NotificationEventEnabled",
	"AsyncClipboardAPIEnabled", "JavaScriptCanAccessClipboard", "DOMPasteAllowed", "DOMPasteAccessRequestsEnabled",
	"GeolocationAPIEnabled", "MediaDevicesEnabled", "ScreenCaptureEnabled", "SpeechRecognitionEnabled", "EncryptedMediaAPIEnabled", "LegacyEncryptedMediaAPIEnabled",
	"WebAuthenticationEnabled", "DigitalCredentialsEnabled", "ApplePayEnabled", "WebShareEnabled", "ContactPickerAPIEnabled", "StorageAccessAPIEnabled",
	"DownloadAttributeEnabled", "FullScreenEnabled", "PictureInPictureAPIEnabled", "RemotePlaybackEnabled", "WebXREnabled",
	"InputTypeColorEnabled", // its panel is a window of its own
	"DeveloperExtrasEnabled", "AllowTopNavigationToDataURLs", "JavaScriptCanOpenWindowsAutomatically",
	"AllowFileAccessFromFileURLs", "AllowUniversalAccessFromFileURLs",
}

// must are those nothing else would close if WebKit gave them another name.
var must = []string{"PeerConnectionEnabled"}

// Rules is the block list WebKit's network process applies: nothing but what the page has already
// or fazai answers itself.
func Rules() string {
	type rule struct {
		Trigger map[string]string `json:"trigger"`
		Action  map[string]string `json:"action"`
	}
	rules := []rule{{map[string]string{"url-filter": ".*"}, map[string]string{"type": "block"}}}
	for _, scheme := range []string{page.Scheme, "blob", "data"} {
		rules = append(rules, rule{map[string]string{"url-filter": "^" + scheme + ":"}, map[string]string{"type": "ignore-previous-rules"}})
	}
	b, err := json.Marshal(rules)
	if err != nil {
		panic(err) // strings only
	}
	return string(b)
}

// View is one page. All of it belongs to the main thread.
type View struct {
	*page.Core
	make Maker
	now  func() time.Time
	run  int // counts web views: what an ended one still says is dropped
	web  Web // nil before Load made one, and after it ended

	at      Rect
	wanted  bool // Show's
	held    bool // HoldMenus'
	visible bool // the window is on screen
	through bool // clicks go through the window
	focus   bool

	shown  bool
	since  time.Time // when it was last shown
	shut   bool      // no menus
	muted  bool      // no pointer
	blind  int
	closed bool
	stop   chan struct{}
	reads  chan struct{}
	live   map[uint64]chan struct{} // closed when WebKit drops the request
}

type engine struct{ v *View }

// New prepares a page and starts loading it. It is hidden until Show and
// Window have it on screen.
func New(o page.Options, newWeb Maker) *View {
	v := start(o, newWeb, time.Now)
	go v.ticks()
	return v
}

func start(o page.Options, newWeb Maker, now func() time.Time) *View {
	v := &View{make: newWeb, now: now, stop: make(chan struct{}), reads: make(chan struct{}, maxReads), live: map[uint64]chan struct{}{}, shut: true}
	v.Core = page.NewCore(o, engine{v}, true)
	v.Start()
	return v
}

func (v *View) ticks() {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		select {
		case <-v.stop:
			return
		case <-t.C:
			v.Options().Post(v.tick)
		}
	}
}

// tick notices a page that hangs, and ends one that uses too much memory.
func (v *View) tick() {
	if v.closed || v.web == nil {
		return
	}
	used, err := v.web.Memory()
	switch {
	case err != nil:
		if v.blind++; v.blind >= maxBlind {
			v.fail("its memory can't be read: " + err.Error())
			return
		}
	case used > maxMemory:
		v.fail("it used too much memory")
		return
	default:
		v.blind = 0
	}
	if !v.shown || v.now().Sub(v.since) < wakeTime {
		return
	}
	v.Tick(func() { v.log("ask a page", v.web.Ping()) })
}

func (v *View) fail(why string) {
	v.end()
	v.Gone(why)
}

func (v *View) log(what string, err error) {
	if err != nil {
		slog.Debug("webview: "+what, "err", err)
	}
}

// ---- What page.Core asks of the engine ----

func (e engine) Load() {
	v := e.v
	if why := page.Refused(); why != "" { // by the check of another page, meanwhile
		v.later(func() { v.fail(why) })
		return
	}
	if v.web == nil {
		// Its memory, its storage and its fate are shared with no other page.
		s := Settings{Scheme: page.Scheme, Policy: page.CSP, Script: page.NativeScript(v.Options()), Off: off, Must: must}
		if !v.Options().Keys { // a panel, the one kind of view with round corners
			s.Radius = style.RadiusCapsule
		}
		web, err := v.make(s, v.events())
		if err != nil {
			v.later(func() { v.fail(err.Error()) })
			return
		}
		v.web, v.blind = web, 0
		v.log("place a page", web.Place(v.at))
		web.HoldMenus(v.shut)
		web.Mute(v.muted)
		web.Show(v.shown)
		if v.focus {
			web.Focus()
		}
	}
	if err := v.web.Load(page.URI); err != nil {
		v.later(func() { v.fail(err.Error()) })
	}
}

func (e engine) Call(data string) {
	if e.v.web != nil {
		e.v.log("hand a page a message", e.v.web.Receive(data))
	}
}

func (e engine) End() { e.v.end() }

// later runs fn after the caller is done, unless the web view changed.
func (v *View) later(fn func()) {
	run := v.run
	v.Options().Post(func() {
		if !v.closed && v.run == run {
			fn()
		}
	})
}

func (v *View) end() {
	v.run++
	for task := range v.live {
		v.dropped(task)
	}
	if web := v.web; web != nil {
		v.web = nil
		web.Close()
	}
}

// ---- What WebKit asks and tells ----

// events are those of the next web view. What an ended one still says is dropped.
func (v *View) events() Events {
	run := v.run
	on := func() bool { return !v.closed && v.web != nil && v.run == run }
	return Events{
		Navigate: func(uri string, main bool) bool { return on() && main && v.Navigate(uri) },
		Response: func(uri string) bool { return on() && uri == page.URI },
		Finished: func() {
			if on() {
				v.Finished()
			}
		},
		Failed: func(uri, why string) {
			if on() {
				v.LoadFailed(uri, why)
			}
		},
		Gone: func() {
			if on() {
				v.fail("it crashed or was ended")
			}
		},
		Take: func(size int, ours bool) bool { return on() && v.Take(size) && ours },
		Message: func(s string) {
			if on() {
				v.Message(s)
			}
		},
		Called: func() {
			if on() {
				v.Called()
			}
		},
		Request: func(task uint64, method, uri, span string) {
			if on() {
				v.request(task, method, uri, span)
			}
		},
		Dropped: func(task uint64) {
			if on() {
				v.dropped(task)
			}
		},
	}
}

func (v *View) dropped(task uint64) {
	if gone := v.live[task]; gone != nil {
		delete(v.live, task)
		close(gone)
	}
}

func (v *View) request(task uint64, method, uri, span string) {
	u, err := url.Parse(uri)
	if err != nil || !page.Own(uri) {
		v.web.Refuse(task)
		return
	}
	html, name := v.Answer(method, u.EscapedPath())
	switch {
	case html != nil:
		h := page.Headers("text/html; charset=utf-8")
		h["Content-Length"] = strconv.Itoa(len(html))
		if v.web.Respond(task, 200, h) && v.web.Data(task, html) {
			v.web.Finish(task)
		}
	case name == "":
		v.web.Refuse(task)
	default:
		gone := make(chan struct{})
		v.live[task] = gone
		go v.read(v.web, task, v.Options(), name, span, gone)
	}
}

// ---- Its place ----

// Place moves the page within its window's content, in points from the top left.
func (v *View) Place(at Rect) {
	if at == v.at {
		return
	}
	v.at = at
	if v.web != nil {
		v.log("place a page", v.web.Place(at))
	}
}

// Show puts the page in its place or takes it away.
func (v *View) Show(on bool) {
	v.wanted = on
	v.sync()
}

// HoldMenus closes what the page has open outside its own place, and keeps it closed while on.
func (v *View) HoldMenus(on bool) {
	v.held = on
	v.sync()
}

// Window follows the page's window on and off the screen, and to letting clicks through. What a
// page has open is a window of its own, which neither would reach. Clicks go through it while
// fazai uses the pointer, and the page is to notice nothing of that.
func (v *View) Window(visible, through bool) {
	v.visible, v.through = visible, through
	v.sync()
}

func (v *View) sync() {
	shown, shut := v.wanted && v.visible, v.held || v.through || !v.visible
	if shut != v.shut {
		if v.shut = shut; v.web != nil {
			v.web.HoldMenus(shut)
		}
	}
	if v.through != v.muted {
		if v.muted = v.through; v.web != nil {
			v.web.Mute(v.muted)
		}
	}
	if shown != v.shown {
		if v.shown = shown; shown {
			v.since = v.now()
		}
		if v.web != nil {
			v.web.Show(shown)
		}
	}
}

// Focus gives the page the keyboard of its window, now or once there is a page.
func (v *View) Focus() {
	if !v.Options().Keys {
		return
	}
	if v.focus = true; v.web != nil {
		v.web.Focus()
	}
}

// Blur takes the keyboard from the page.
func (v *View) Blur() {
	if v.focus = false; v.web != nil {
		v.web.Blur()
	}
}

// Close ends the page and its process.
func (v *View) Close() {
	if v.closed {
		return
	}
	v.closed = true
	close(v.stop)
	v.end()
}
