package winhud

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// viewInputKind is what a view's window reports.
type viewInputKind uint8

const (
	viewMove viewInputKind = iota
	viewDown
	viewUp
	viewLeave
	viewWheel
	viewKey
	viewCloseAsked // the title bar's own cross
	viewResized    // the user, or a monitor's scale, changed a window
	viewLooks      // the system's appearance changed
)

// viewInput is one thing that happened in a view's window: a point in device pixels of its
// content, steps of the wheel towards earlier content, a key by its name, or a new size.
type viewInput struct {
	kind   viewInputKind
	x, y   int
	wheel  float64
	key    string // a core.ViewEvent key, or one of the names below
	repeat bool
	w, h   int
	sc     scale
	at     uint32 // on the platform's input clock
}

// Keys a view keeps for itself.
const (
	keyEscape   = "escape"
	keyTab      = "tab"
	keyBackTab  = "backtab"
	keyPageUp   = "pageup"
	keyPageDown = "pagedown"
	keyHome     = "home"
	keyEnd      = "end"
)

// viewSink takes a window's input. A window procedure only records it; the next step acts on it.
type viewSink func(viewInput)

// viewWindow is the native window of one view, below every window of the HUD. present is not used
// for one with a frame of its own: the user places it.
type viewWindow interface {
	surfaceOps
	// open gives a framed window its first place, by its content. It is still hidden.
	open(at pxRect) error
	// draw shows c with its top left at (x, y), or as the content of a framed window. Only dirty
	// changed since the last time, if the window has the size it had.
	draw(c *canvas, x, y int, dirty pxRect) error
	setTitle(string) error
	setLight(bool)
	// holdKeys has the window take the keyboard now, or as soon as it is on screen, or give it
	// back to the window that had it.
	holdKeys(on bool) error
	// keyboard is who has the keyboard now, for a full screen.
	keyboard() keyboardAt
	// openPage starts a plugin's page in a window made for one, hidden and without a place yet.
	openPage(page.Options) (viewPage, error)
}

// viewLook is what the system says about appearance.
type viewLook struct {
	light, reduced bool
	// A system asks for contrast in one of two ways.
	contrast bool // with a theme of its own colours: light says which way, whatever fazai's theme
	stronger bool // in the light and the dark look alike: fazai's theme stays, in stronger colours
}

// stagePlatform is what views need from the OS, on the UI thread.
type stagePlatform interface {
	screens() ([]screen, error)
	inputClock() uint64
	// inUse is the index of the monitor the user works on, -1 when it can't tell.
	inUse(ss []screen) int
	// newView makes the window of a view, with html for one that shows a page.
	newView(mode core.ViewMode, html bool, in viewSink) (viewWindow, error)
	newFaces(sc scale) (faces, error)
	look() viewLook
	// typing reports another window of fazai's holding the keyboard, such as its prompt.
	typing() bool
	// watchEsc tells of the user's own Esc; notify runs on another thread. nil when nothing can tell.
	watchEsc(notify func()) handWatch
	// keysAt is viewWindow.keyboard from any thread, by the window's handle; known is false where the
	// system answers that only on the UI thread, or while the window is off screen.
	keysAt(handle uintptr) (at keyboardAt, known bool)
}

// nativeStage holds the open views, on the UI thread. The HUD's loop steps it after itself, so
// the capsule and a question are always drawn first, and arms its one timer for both. A view that
// fails is closed and logged; it never stops the HUD.
type nativeStage struct {
	plat  stagePlatform
	ov    loopOverlay
	state func() core.State
	emit  func(core.ViewEvent)
	now   func() time.Time

	images *kit.Loader[*canvas]
	types  map[int]*typesetter // by DPI
	open   []*nativeView       // in the order they were opened

	ss    []screen // nil until read, and again when the monitors change
	theme core.Theme
	edge  core.HUDEdge
	look  viewLook
	away  bool      // the keyboard is for the HUD or for the windows fazai works in
	busy  bool      // fazai is at work or asks something
	typed bool      // another window of fazai's has the keyboard
	idle  time.Time // when the last of both ended
	esc   escWatch
	post  func(func()) error

	menusHeld bool

	gen    uint64 // the overlay's input generation
	since  uint64 // input stamped at or before this predates the last guard edge
	closed bool
}

func newNativeStage(plat stagePlatform, ov loopOverlay, state func() core.State, s core.Settings,
	post func(func()) error, emit func(core.ViewEvent), now func() time.Time) *nativeStage {
	st := &nativeStage{plat: plat, ov: ov, state: state, emit: emit, now: now, post: post, types: map[int]*typesetter{}}
	st.images = kit.NewLoader(func(fn func()) bool { return post(fn) == nil }, decodeView, nil, st.imageReady)
	st.theme, st.edge = s.Theme, s.HUDEdge
	st.gen, st.since = ov.inputGeneration(), plat.inputClock()
	st.images.Start()
	st.busy, st.idle = busyState(state()), now()
	st.esc.seen, st.esc.wake = plat.keysAt, st.wake
	st.esc.start(plat.watchEsc)
	return st
}

// busyState is a turn at work: fazai's keystrokes are for the windows under a full screen, and an
// answer is for the HUD.
func busyState(s core.State) bool {
	return s == core.StateThinking || s == core.StateActing || s == core.StateWaiting
}

// show opens v or updates it where it is. A plugin has one view: another id takes the place of
// the one before, in the same window when both have the same mode and are pages or not.
func (st *nativeStage) show(v core.View) error {
	if st.closed {
		return errQueueClosed
	}
	v = kit.Normalize(v)
	i := slices.IndexFunc(st.open, func(o *nativeView) bool { return o.view.Plugin == v.Plugin })
	if i >= 0 && st.open[i].view.Mode == v.Mode && st.open[i].isPage() == (v.HTML != "") {
		st.images.Refresh()
		st.open[i].update(v)
		return nil
	}
	if len(st.open) == 0 {
		st.look = st.plat.look()
	}
	n, err := st.newView(v)
	if err != nil {
		return fmt.Errorf("winhud: open a view: %w", err)
	}
	if i >= 0 {
		old := st.open[i]
		st.open = slices.Delete(st.open, i, i+1)
		st.free(old)
	}
	st.open = append(st.open, n)
	st.images.Refresh()
	st.syncKeys(true)
	return nil
}

func (st *nativeStage) screens() ([]screen, error) {
	if st.ss == nil {
		ss, err := st.plat.screens()
		if err != nil {
			return nil, err
		}
		if len(ss) == 0 {
			return nil, errNoScreen
		}
		st.ss = ss
	}
	return st.ss, nil
}

func (st *nativeStage) typesetter(sc scale) (*typesetter, error) {
	if t := st.types[sc.dpi]; t != nil {
		return t, nil
	}
	f, err := st.plat.newFaces(sc)
	if err != nil {
		return nil, err
	}
	t := newTypesetter(f)
	st.types[sc.dpi] = t
	return t, nil
}

// closeView closes a view the plugin is done with, without an event.
func (st *nativeStage) closeView(plugin, id string) {
	for _, n := range st.open {
		if kit.IDOf(n.view) == (kit.ID{Plugin: plugin, ID: id}) {
			st.remove(n)
			return
		}
	}
}

func (st *nativeStage) remove(n *nativeView) {
	st.open = slices.DeleteFunc(st.open, func(o *nativeView) bool { return o == n })
	st.free(n)
	if len(st.open) == 0 {
		st.freeTypes()
	}
	st.syncKeys(true)
}

func (st *nativeStage) free(n *nativeView) {
	n.closed = true
	st.images.Want(n, nil)
	if n.web != nil {
		n.web.Close()
		n.web = nil
	}
	if err := errors.Join(n.ref.unregister(), n.win.destroy()); err != nil {
		slog.Warn("winhud: close a view", "err", err)
	}
	n.cv = canvas{}
}

func (st *nativeStage) freeTypes() {
	for k, t := range st.types {
		if err := t.f.close(); err != nil {
			slog.Warn("winhud: free a view's fonts", "err", err)
		}
		delete(st.types, k)
	}
}

func (st *nativeStage) closedByUser(n *nativeView) {
	if !n.closed {
		cols := n.columns()
		st.remove(n)
		st.emit(core.ViewEvent{Plugin: n.view.Plugin, View: n.view.ID, Kind: core.ViewClosed, Columns: cols})
	}
}

// failed gives a view up: its plugin hears that it closed.
func (st *nativeStage) failed(n *nativeView, err error) {
	slog.Warn("winhud: a view stopped", "plugin", n.view.Plugin, "err", err)
	st.closedByUser(n)
}

// settings follows the HUD to another edge and the theme of windows, and closes pages once they
// are turned off.
func (st *nativeStage) settings(s core.Settings) {
	if st.theme != s.Theme || st.edge != s.HUDEdge {
		st.theme, st.edge = s.Theme, s.HUDEdge
		st.relayout()
	}
	if !s.AllowHTML {
		st.closePages()
	}
}

func (st *nativeStage) relayout() {
	for _, n := range st.open {
		n.stale = true
	}
}

// displaysChanged has every view find its monitor again.
func (st *nativeStage) displaysChanged() {
	st.ss = nil
	for _, n := range st.open {
		n.lost, n.stale = true, true
	}
}

func (st *nativeStage) bottomHUD() bool { return st.edge == core.HUDBottom }

func (st *nativeStage) imageReady(k kit.ImageKey) {
	for _, n := range st.open {
		n.imageReady(k)
	}
}

// syncKeys gives the keyboard to the full screen opened last, except while the HUD or the windows
// underneath need it.
func (st *nativeStage) syncKeys(changed bool) {
	typing := st.plat.typing()
	if st.typed && !typing {
		st.idle = st.now()
	}
	st.typed = typing
	away := busyState(st.state()) || typing
	if away == st.away && !changed {
		return
	}
	st.away = away
	top := st.topFull()
	st.aimEsc()
	for _, n := range slices.Clone(st.open) {
		if n.view.Mode != core.ViewFullscreen || n.closed {
			continue
		}
		if on := n == top && !away; on != n.keys {
			n.keys = on
			if err := n.win.holdKeys(on); err != nil {
				if on { // it works without: a click gives it the keyboard
					slog.Info("winhud: a full screen has no keyboard", "err", err)
					continue
				}
				st.failed(n, err)
				return // the removal went through all of them
			}
		}
	}
}

// guardEdge voids presses across a guard and stamps the edge, so input from before it is dropped.
func (st *nativeStage) guardEdge() {
	gen := st.ov.inputGeneration()
	if gen == st.gen && st.ov.inputAllowed() {
		return
	}
	if gen != st.gen {
		st.gen, st.since = gen, st.plat.inputClock()
	}
	for _, n := range st.open {
		n.press = pressed{}
		n.point(-1, -1)
	}
}

// fresh reports input the user made with no guard in the way: nothing fazai injects counts.
func (st *nativeStage) fresh(at uint32) bool {
	return st.ov.inputAllowed() && stampTime(st.plat.inputClock(), at) > st.since
}

// step acts on input, then draws what changed. It returns when it next needs one.
func (st *nativeStage) step(now time.Time) time.Time {
	if st.closed || len(st.open) == 0 {
		return time.Time{}
	}
	st.guardEdge()
	st.syncKeys(false)
	st.runEsc(now)
	st.syncMenus()
	for _, n := range slices.Clone(st.open) {
		in := n.queue
		n.queue = nil
		for _, ev := range in {
			if n.closed {
				break
			}
			n.input(ev, now)
		}
	}
	for _, n := range slices.Clone(st.open) {
		if !n.closed {
			if err := n.prepare(now); err != nil {
				st.failed(n, err)
			}
		}
	}
	st.stackPanels()
	var next time.Time
	for _, n := range slices.Clone(st.open) {
		due, err := n.draw(now)
		if err != nil {
			st.failed(n, err)
			continue
		}
		if !due.IsZero() && (next.IsZero() || due.Before(next)) {
			next = due
		}
	}
	st.aimEsc()
	return next
}

// aimEsc tells the watcher's thread which full screen Esc is for. Again after drawing: macOS gives a
// window its number only once it is on screen.
func (st *nativeStage) aimEsc() {
	var at uintptr
	if top := st.topFull(); top != nil {
		at = top.win.handle()
	}
	st.esc.top.Store(at)
}

// stackPanels puts the panels in the corner across from the HUD, the oldest at the edge.
func (st *nativeStage) stackPanels() {
	at := map[pxRect]int{}
	for _, n := range st.open {
		if n.view.Mode != core.ViewPanel {
			continue
		}
		work := n.scr.work
		off, ok := at[work]
		if !ok {
			off = n.sc.dev(style.Space16)
		}
		n.x = work.x1 - n.sc.dev(style.Space16) - n.cv.w
		n.y = work.y1 - off - n.cv.h
		if st.bottomHUD() {
			n.y = work.y0 + off
		}
		at[work] = off + n.cv.h + n.sc.dev(style.Space12)
	}
}

// close destroys every view for good, without events. The overlay is still open.
func (st *nativeStage) close() {
	if st.closed {
		return
	}
	st.closed = true
	st.esc.stop()
	for _, n := range st.open {
		st.free(n)
	}
	st.open = nil
	st.freeTypes()
	st.images.Close()
}
