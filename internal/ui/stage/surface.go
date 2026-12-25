//go:build linux

package stage

import (
	"errors"
	"fmt"
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/capture"
	"github.com/nathabonfim59/fazai/internal/ui/capture/pointergtk"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/layershell"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/window"
)

const (
	panelW = 360
	// hudRoom is what the HUD capsule needs in the middle of its edge: the widest it opens to
	// and some air. The bar and the foot of a full screen keep it free of words.
	hudRoom = style.PanelMaxW + 2*style.Space16

	// The size a view's window opens at, less on a small screen.
	windowW = 1100
	windowH = 760
)

// metrics are one place's measures in logical px.
type metrics struct {
	pad     int // free at the sides
	bar     int
	foot    int // with words in it
	footLow int // with only the hint
	footOff int // with nothing
	cardMin int
	class   string
}

var places = map[core.ViewMode]metrics{
	core.ViewFullscreen: {pad: 32, bar: 72, foot: 96, footLow: 64, footOff: 32, cardMin: cardMin, class: style.StageFull},
	core.ViewWindow:     {pad: 24, bar: 56, foot: 76, footLow: 48, footOff: 24, cardMin: 220, class: style.StageWindow},
	core.ViewPanel:      {pad: 16, bar: 52, foot: 72, footLow: 40, footOff: 16, cardMin: 140, class: style.StageCorner},
}

// surface is one open view: a layer surface over the screen or in its corner, or a window. It
// registers with the capture coordinator before it can map, so a view never shows up in a
// screenshot and never takes a click meant for what is under it.
type surface struct {
	st   *Stage
	view core.View
	m    metrics

	win     *gtk.Window
	reg     *capture.Surface
	pointer *pointergtk.Participant

	root              *gtk.Box
	title, sub, pos   *gtk.Label
	prev, next, close *gtk.Button
	bar               *gtk.CenterBox
	foot, words       *gtk.Box
	barRoom, footRoom *gtk.Box // the HUD's part of the bar and the foot
	itemTitle         *gtk.Label
	caption, hint     *gtk.Label
	pages             *gtk.Stack
	slide             *imageView
	page              *gtk.ScrolledWindow // a slide that isn't an image
	pageBox           *gtk.Box
	pageBlock         *block
	pageHooks         *hooks
	pageAt            int // the 1-based item it shows
	list              *list
	empty             *gtk.Label
	web               *page

	w, h    int // the room of root
	scale   float64
	footH   int
	frames  int // until settle runs, 0 when it isn't due
	jump    bool
	held    map[uint]bool
	tabbed  bool         // the user went to a button with Tab
	mon     *gdk.Monitor // the one it is on, to come back to after a capture
	raise   bool
	unpin   func()
	placed  int // a panel's distance from its edge
	closed  bool
	settled func() // for tests: after each settle
}

func newSurface(st *Stage, v core.View) (*surface, error) {
	s := &surface{st: st, view: v, m: places[v.Mode], held: make(map[uint]bool), jump: true, placed: -1}
	s.build()
	s.guess()

	win := s.win
	win.SetApplication(st.app)
	switch v.Mode {
	case core.ViewWindow:
		// As the main window: client-side edges, and the bar is the handle.
		titlebar := gtk.NewBox(gtk.OrientationHorizontal, 0)
		titlebar.SetVisible(false)
		win.SetTitlebar(titlebar)
	default:
		layershell.Init(win, "fazai-view")
		layershell.SetLayer(win, layershell.LayerOverlay)
		layershell.SetKeyboard(win, layershell.KeyboardNone)
		if v.Mode == core.ViewFullscreen {
			for _, e := range []layershell.Edge{layershell.EdgeLeft, layershell.EdgeRight, layershell.EdgeTop, layershell.EdgeBottom} {
				layershell.Anchor(win, e, true)
			}
			layershell.ExclusiveZone(win, -1) // over bars too
			break
		}
		// Not resizable, so the window always has its content's size.
		win.SetResizable(false)
		layershell.Anchor(win, layershell.EdgeRight, true)
		layershell.Margin(win, layershell.EdgeRight, style.Space16)
	}
	s.connect()

	reg, err := st.coord.RegisterSurface(s.setMapped)
	if err != nil {
		win.Destroy()
		return nil, fmt.Errorf("register capture surface: %w", err)
	}
	s.reg = reg
	if s.pointer, err = pointergtk.NewParticipant(win, reg, s.restoreInput); err != nil {
		reg.Unregister()
		win.Destroy()
		return nil, fmt.Errorf("register pointer participant: %w", err)
	}
	s.syncKeyboard()
	return s, nil
}

// restoreInput gives the pointer back after a pass-through: a window's own shape, or all of a
// layer surface.
func (s *surface) restoreInput() (*cairo.Region, error) {
	if s.view.Mode == core.ViewWindow {
		return pointergtk.RestoreNormal(s.win)
	}
	return nil, nil
}

func (s *surface) button(i icon.Icon, name copybook.Key, do func()) *gtk.Button {
	b := gtk.NewButton()
	b.SetChild(icon.New(i, style.IconSize))
	b.SetFocusable(false) // Enter and Space belong to the view
	b.SetVAlign(gtk.AlignCenter)
	accessibleLabel(b, copybook.Text(name))
	b.ConnectClicked(do)
	return b
}

func (s *surface) build() {
	pad := s.m.pad

	s.title = plain("", style.StageViewTitle)
	s.sub = plain("", style.StageQuiet)
	cut(s.title, 1)
	cut(s.sub, 1)
	names := gtk.NewBox(gtk.OrientationVertical, 0)
	names.SetVAlign(gtk.AlignCenter)
	names.Append(s.title)
	names.Append(s.sub)

	s.pos = plain("", style.StageQuiet, style.ClassTabular)
	s.prev = s.button(icon.Left, copybook.StagePrevious, func() { s.pick(current(s.view)) })
	s.next = s.button(icon.Right, copybook.StageNext, func() { s.pick(current(s.view) + 2) })
	s.close = s.button(icon.Cross, copybook.StageClose, s.userClose)
	tools := gtk.NewBox(gtk.OrientationHorizontal, style.Space4)
	tools.SetVAlign(gtk.AlignCenter)
	tools.SetHAlign(gtk.AlignEnd)
	tools.Append(s.prev)
	tools.Append(s.pos)
	tools.Append(s.next)
	tools.Append(s.close)
	// The cross lines up with the content's edge, not the button's.
	inset := (style.CloseTarget - style.IconSize) / 2

	s.barRoom = gtk.NewBox(gtk.OrientationHorizontal, 0)
	s.bar = gtk.NewCenterBox()
	s.bar.SetSizeRequest(-1, s.m.bar)
	s.bar.SetMarginStart(pad)
	s.bar.SetMarginEnd(pad - inset)
	s.bar.SetStartWidget(names)
	s.bar.SetCenterWidget(s.barRoom)
	s.bar.SetEndWidget(tools)

	s.itemTitle = plain("", style.StageItemTitle)
	s.caption = plain("", style.StageCaption)
	cut(s.itemTitle, 1)
	cut(s.caption, 2)
	s.words = gtk.NewBox(gtk.OrientationVertical, style.Space2)
	s.words.SetVAlign(gtk.AlignCenter)
	s.words.SetHExpand(true)
	s.words.Append(s.itemTitle)
	s.words.Append(s.caption)
	s.hint = plain("", style.StageQuiet)
	s.hint.SetXAlign(1)
	s.hint.SetVAlign(gtk.AlignCenter)
	cut(s.hint, 1)
	s.hint.SetMaxWidthChars(60) // the words beside it keep the rest
	s.footRoom = gtk.NewBox(gtk.OrientationHorizontal, 0)
	s.foot = gtk.NewBox(gtk.OrientationHorizontal, style.Space24)
	s.foot.SetMarginStart(pad)
	s.foot.SetMarginEnd(pad)
	s.foot.Append(s.words)
	s.foot.Append(s.footRoom)
	s.foot.Append(s.hint)

	s.slide = newImageView(true)
	s.slide.root.SetMarginStart(pad)
	s.slide.root.SetMarginEnd(pad)
	s.pageBox = gtk.NewBox(gtk.OrientationVertical, 0)
	s.pageBox.SetVAlign(gtk.AlignCenter)
	s.page = gtk.NewScrolledWindow()
	s.page.SetFocusable(false)
	s.page.SetPolicy(gtk.PolicyExternal, gtk.PolicyAutomatic)
	s.page.SetChild(s.pageBox)
	lost := func() { s.tabbed = false }
	s.list = newList(&hooks{pick: s.pick, press: s.press, lost: lost, reduced: s.reduced}, s.later)
	s.pageHooks = &hooks{pick: func(int) {}, press: s.press, lost: lost, reduced: s.reduced, loading: true}
	s.empty = plain(copybook.Text(copybook.StageEmpty), style.StageMessage)
	s.empty.SetHAlign(gtk.AlignCenter)
	s.empty.SetVAlign(gtk.AlignCenter)

	// Not homogeneous, so a page that isn't shown never sizes a panel. Pages change at once.
	s.pages = gtk.NewStack()
	s.pages.SetHhomogeneous(false)
	s.pages.SetVhomogeneous(false)
	s.pages.SetTransitionType(gtk.StackTransitionTypeNone)
	s.pages.SetVExpand(true)
	s.pages.SetHExpand(true)
	s.web = newPage(s)
	for _, w := range []gtk.Widgetter{s.slide.root, s.page, s.list.scroll, s.empty, s.web.root} {
		s.pages.AddChild(w)
	}

	s.root = gtk.NewBox(gtk.OrientationVertical, 0)
	if s.view.Mode == core.ViewWindow {
		handle := gtk.NewWindowHandle()
		handle.SetChild(s.bar)
		s.root.Append(handle)
	} else {
		s.root.Append(s.bar)
	}
	s.root.Append(s.pages)
	s.root.Append(s.foot)

	s.win = gtk.NewWindow()
	s.win.AddCSSClass(style.StageClass)
	s.win.AddCSSClass(s.m.class)
	s.win.SetChild(s.root)
	if s.view.Mode == core.ViewPanel {
		s.root.AddCSSClass(style.StagePlate)
		s.root.SetSizeRequest(panelW, -1)
		s.root.SetOverflow(gtk.OverflowHidden)
		for _, sc := range []*gtk.ScrolledWindow{s.page, s.list.scroll} {
			sc.SetPropagateNaturalHeight(true)
			sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic) // the natural height is the one at its width
		}
	}
	s.look()
}

func (s *surface) light() bool { return s.view.Mode == core.ViewWindow && s.st.light }

// look puts the appearance on: only a window follows the theme. The full screen is dark like
// the HUD above it, as images read best on a dark ground, and so is the panel beside it.
func (s *surface) look() {
	on, off := style.StageDark, style.StageLight
	if s.light() {
		on, off = off, on
	}
	if s.web.web != nil {
		s.web.web.SetLight(s.light())
	}
	s.win.RemoveCSSClass(off)
	s.win.AddCSSClass(on)
}

// guess sizes the view before the compositor has, so its first frame is already right on the
// usual desk with one screen.
func (s *surface) guess() {
	w, h, scale := 1920, 1080, 1.0
	if m := s.st.screen(); m != nil {
		if g := m.Geometry(); g != nil && g.Width() > 0 && g.Height() > 0 {
			w, h, scale = g.Width(), g.Height(), m.Scale()
		}
	}
	s.scale = max(scale, 0.5)
	switch s.view.Mode {
	case core.ViewFullscreen:
		s.w, s.h = w, h
	case core.ViewWindow:
		s.w, s.h = window.Fit(s.win.Widget.Display(), windowW, windowH)
	default:
		s.w, s.h = panelW, h
	}
}

func (s *surface) connect() {
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(s.keyPressed)
	keys.ConnectKeyReleased(func(sym, _ uint, _ gdk.ModifierType) { delete(s.held, sym) })
	s.win.AddController(keys)
	// GTK gives a new window's first button the focus, and the next one when a focused button
	// goes. Space and Enter are the view's until the user moves to a button with Tab.
	s.win.NotifyProperty("focus-widget", func() {
		if !s.tabbed && s.win.Focus() != nil {
			s.win.SetFocus(nil)
		}
	})
	s.win.NotifyProperty("is-active", func() {
		if !s.win.IsActive() {
			clear(s.held)
		}
	})
	s.win.ConnectCloseRequest(func() bool {
		s.userClose()
		return true
	})
	s.win.ConnectMap(func() {
		if !s.closed && s.view.Mode != core.ViewWindow {
			s.st.mapped()
		}
	})
	s.win.ConnectRealize(func() {
		native := s.win.Widget.Native()
		if native == nil || native.Surface() == nil {
			return
		}
		base := gdk.BaseSurface(native.Surface())
		base.ConnectEnterMonitor(func(m *gdk.Monitor) { s.mon = m })
		// After GTK's own handler, which gives the widgets their new sizes.
		base.ConnectAfter("layout", func(_, _ int) { s.resized() })
	})
	s.win.NotifyProperty("scale-factor", s.resized)
}

// setMapped is the capture participant. A view comes back from a capture on the monitor it was
// on; only one just opened may take the focus.
func (s *surface) setMapped(on bool) {
	if s.closed || on == s.win.Visible() {
		return
	}
	if !on {
		if s.view.Mode == core.ViewWindow {
			s.w, s.h = s.root.Width(), s.root.Height()
		}
		s.win.SetVisible(false)
		return
	}
	raise := s.raise
	s.raise = false
	if s.view.Mode != core.ViewWindow {
		if s.mon != nil && s.mon.IsValid() {
			layershell.SetMonitor(s.win, s.mon)
		} else {
			layershell.SetMonitor(s.win, nil)
		}
		s.win.SetVisible(true)
		return
	}
	if s.unpin != nil {
		s.unpin()
	}
	w, h := window.Fit(s.win.Widget.Display(), s.w, s.h)
	s.unpin = window.Pin(s.win, s.root, w, h)
	if raise {
		s.win.Present()
	} else {
		s.win.SetVisible(true)
	}
}

// open maps the view for the first time.
func (s *surface) open() {
	s.raise = true
	s.update(s.view)
	s.reg.SetVisible(true)
}

// destroy takes the view down for good. The coordinator forgets it first.
func (s *surface) destroy() {
	if s.closed {
		return
	}
	s.closed = true
	s.pointer.Close()
	s.reg.Unregister()
	if s.unpin != nil {
		s.unpin()
	}
	s.st.images.want(s, nil)
	s.slide.blank()
	s.dropPage()
	s.web.drop()
	s.list.stop()
	s.list.clear()
	s.win.Destroy()
}

// emit fills in what every event of this view says.
func (s *surface) emit(ev core.ViewEvent) {
	ev.Plugin, ev.View, ev.Columns = s.view.Plugin, s.view.ID, 1
	if s.view.Layout == core.LayoutGrid && s.view.HTML == "" {
		ev.Columns = max(1, s.list.cols)
	}
	s.st.emit(ev)
}

// userClose is Esc, the cross and the window's own close request.
func (s *surface) userClose() {
	if !s.closed {
		s.st.closedByUser(s)
	}
}

// pick reports the item the user chose with the pointer.
func (s *surface) pick(index int) {
	if !s.closed && index >= 1 && index <= len(s.view.Items) {
		s.emit(core.ViewEvent{Kind: core.ViewSelect, Index: index})
	}
}

// press reports a button or card the user pressed.
func (s *surface) press(id string) {
	if !s.closed {
		s.emit(core.ViewEvent{Kind: core.ViewPress, Item: id})
	}
}

func (s *surface) reduced() bool { return s.st.reduced }

// focused is the button or card with the keyboard focus, or nil.
func (s *surface) focused() *block {
	if s.pageBlock != nil {
		return s.pageBlock.focused()
	}
	for _, b := range s.list.blocks {
		if f := b.focused(); f != nil {
			return f
		}
	}
	return nil
}

func (s *surface) keyPressed(sym, _ uint, state gdk.ModifierType) bool {
	if s.closed || state&(gdk.ControlMask|gdk.AltMask|gdk.SuperMask) != 0 {
		return false
	}
	repeat := s.held[sym]
	s.held[sym] = true
	if sym == symEscape {
		if !repeat {
			s.userClose()
		}
		return true
	}
	if s.view.HTML != "" {
		return false // the page's
	}
	if s.view.Layout != core.LayoutSlides {
		switch sym {
		case symPageUp:
			s.list.page(0, -1)
		case symPageDown:
			s.list.page(0, 1)
		case symHome:
			s.list.page(0, -maxItems*columnTall)
		case symEnd:
			s.list.page(0, maxItems*columnTall)
		}
	}
	if sym == symTab || sym == symBackTab {
		s.tabbed = true
	}
	name := keyName(sym, rune(gdk.KeyvalToUnicode(sym)))
	if name == "" {
		return false
	}
	if repeat && !repeats(name) {
		return true
	}
	if name == "space" || name == "enter" {
		if b := s.focused(); b != nil && b.press() {
			return true
		}
	}
	if scrollsItself(s.view) {
		switch name {
		case "up":
			s.list.page(-1, 0)
		case "down":
			s.list.page(1, 0)
		}
	}
	s.emit(core.ViewEvent{Kind: core.ViewKey, Key: name})
	return true
}

// syncKeyboard asks for the keys a full screen should have. They are its alone, so that Esc
// always closes it and no key reaches a window the user can't see, except while the HUD needs
// them for an answer or fazai is typing into the windows underneath.
func (s *surface) syncKeyboard() {
	if s.view.Mode != core.ViewFullscreen {
		return
	}
	mode := layershell.KeyboardExclusive
	if s.st.keysAway() {
		mode = layershell.KeyboardNone
	}
	layershell.SetKeyboard(s.win, mode)
}

// update shows v, which has the surface's mode, in the widgets there are.
func (s *surface) update(v core.View) {
	old := s.view
	s.view = v
	if old.ID != v.ID || old.Layout != v.Layout {
		s.jump = true
	}
	switch {
	case s.jump:
		s.list.set(0) // GTK would keep the place in the layout before
		s.list.focus = max(1, v.Index)
	case old.Index != v.Index:
		s.list.focus = v.Index
	}

	name := v.Title
	if name == "" {
		name = copybook.Text(copybook.WindowTitle)
	}
	s.win.SetTitle(name)
	setOptional(s.title, v.Title)
	setOptional(s.sub, subtitle(v))
	setOptional(s.hint, v.Hint)
	many := position(v) != ""
	setOptional(s.pos, position(v))
	s.prev.SetVisible(many)
	s.next.SetVisible(many)
	s.prev.SetSensitive(current(v) > 0)
	s.next.SetSensitive(current(v)+1 < len(v.Items))
	s.arrange()
}

// arrange lays the current view out for the current size.
func (s *surface) arrange() {
	v := s.view
	s.st.edgeRoom(s)
	s.layFoot()
	if v.HTML != "" {
		s.list.clear()
		s.slide.blank()
		s.dropPage()
		s.st.images.want(s, nil)
		s.pages.SetOpacity(1)
		s.web.show(v)
		s.pages.SetVisibleChild(s.web.root)
		s.jump = false
		return
	}
	s.web.drop()
	if v.Layout == core.LayoutSlides || len(v.Items) == 0 {
		s.list.clear()
	}
	if len(v.Items) == 0 {
		s.slide.blank()
		s.dropPage()
		s.empty.SetSizeRequest(-1, 96)
		s.pages.SetVisibleChild(s.empty)
		s.st.images.want(s, nil)
		s.later()
		return
	}
	if v.Layout == core.LayoutSlides {
		s.showSlide()
		s.later()
		return
	}
	s.slide.blank()
	s.dropPage()
	s.list.reduced = s.st.reduced
	s.list.show(v.Items, v.Layout == core.LayoutGrid)
	s.list.layout(s.w, s.m.pad, s.m.cardMin)
	s.list.mark(v.Index)
	if v.Mode == core.ViewPanel {
		s.list.scroll.SetMaxContentHeight(s.panelRoom())
	}
	if s.jump && v.Index > 1 && v.Mode != core.ViewPanel {
		// The first frame can't know where the item is; it comes with the second.
		s.pages.SetOpacity(0)
	}
	// What was read already comes with this frame; settle asks for the rest.
	for _, b := range s.list.blocks {
		b.images(func(b *block) {
			k := s.key(b.item.Path, b.w, b.maxH)
			if p := s.st.images.get(k); p != nil {
				s.showIn(b, k, p)
			}
		})
	}
	s.pages.SetVisibleChild(s.list.scroll)
	s.later()
}

// layFoot fills the foot. Its height depends on the whole view, not on the item, so nothing
// moves from one slide to the next.
func (s *surface) layFoot() {
	v := s.view
	var it core.ViewItem
	words := false
	if v.HTML == "" && v.Layout == core.LayoutSlides && len(v.Items) > 0 {
		it = v.Items[current(v)]
		for _, o := range v.Items {
			if o.Kind == core.ItemImage && (o.Title != "" || o.Caption != "") {
				words = true
				break
			}
		}
	}
	if it.Kind != core.ItemImage {
		it = core.ViewItem{} // the page itself says it
	}
	setOptional(s.itemTitle, it.Title)
	setOptional(s.caption, it.Caption)
	switch {
	case words:
		s.footH = s.m.foot
	case v.Hint != "":
		s.footH = s.m.footLow
	case v.HTML != "":
		s.footH = 0 // the page goes down to the edge
	default:
		s.footH = s.m.footOff
	}
	s.foot.SetSizeRequest(-1, s.footH)
}

// slideRoom is the room of one slide in logical px.
func (s *surface) slideRoom() (w, h int) {
	w = max(1, s.w-2*s.m.pad)
	if s.view.Mode == core.ViewPanel {
		return w, w * 10 / 16
	}
	return w, max(1, s.h-s.m.bar-s.footH)
}

func (s *surface) showSlide() {
	v := s.view
	i := current(v)
	it := v.Items[i]
	w, h := s.slideRoom()
	var keys []imageKey
	for _, j := range around(i, len(v.Items)) {
		for _, o := range slots(v.Items[j], w, h) {
			keys = append(keys, s.key(o.path, o.w, o.h))
		}
	}
	ahead := func(w, h int) {
		for _, p := range v.Preload {
			keys = append(keys, s.key(p, w, h))
		}
	}
	if it.Kind == core.ItemImage {
		ahead(w, h)
		s.dropPage()
		if v.Mode == core.ViewPanel {
			s.slide.root.SetSizeRequest(-1, h)
		}
		s.slide.describe(imageName(it))
		if p := s.st.images.get(keys[0]); p != nil {
			s.slide.show(keys[0], p)
		} else {
			s.slide.expect(keys[0])
		}
		s.pages.SetVisibleChild(s.slide.root)
		s.st.images.want(s, keys)
		return
	}
	s.slide.blank()
	if s.pageBlock == nil || !s.pageBlock.matches(it.Kind, false) {
		s.dropPage()
		s.pageBlock = newBlock(it, false, i+1, s.pageHooks)
		s.pageBox.Append(s.pageBlock.root)
	} else {
		s.pageBlock.fill(it)
	}
	if s.pageAt != i+1 {
		s.pageAt = i + 1
		s.page.VAdjustment().SetValue(0)
	}
	// Prose stays narrow; what a plugin arranged itself gets the room there is.
	side := s.m.pad
	if !hasRow(it) && !elastic(it) {
		side += max(0, w-columnMax-120) / 2
	}
	s.pageBox.SetMarginStart(side)
	s.pageBox.SetMarginEnd(side)
	if v.Mode == core.ViewPanel {
		s.page.SetMaxContentHeight(s.panelRoom())
	}
	s.pageBlock.layout(max(1, s.w-2*side), h)
	var mine []imageKey
	s.pageBlock.images(func(b *block) {
		if len(mine) == 0 {
			w, h = b.w, b.maxH // where the next picture is likely to be
		}
		k := s.key(b.item.Path, b.w, b.maxH)
		mine = append(mine, k)
		if p := s.st.images.get(k); p != nil {
			s.showIn(b, k, p)
		} else {
			b.image.expect(k)
		}
	})
	ahead(w, h)
	s.st.images.want(s, append(mine, keys...))
	s.pages.SetVisibleChild(s.page)
}

func (s *surface) dropPage() {
	if s.pageBlock != nil {
		s.pageBlock.release()
		s.pageBox.Remove(s.pageBlock.root)
		s.pageBlock = nil
	}
}

// key is the image at path for a box of logical px. A window's box moves in steps, so dragging
// its edge does not decode again at every pixel.
func (s *surface) key(path string, w, h int) imageKey {
	px := func(v int) int { return max(1, int(math.Ceil(float64(v)*s.scale))) }
	k := imageKey{path, px(w), px(h)}
	if s.view.Mode == core.ViewWindow {
		const step = 256
		k.w, k.h = (k.w+step-1)/step*step, (k.h+step-1)/step*step
	}
	return k
}

// panelRoom is the most a panel's content takes before it scrolls: under half the screen, so it
// never reaches the HUD at the other edge.
func (s *surface) panelRoom() int {
	screen := 1080
	if m := s.st.screen(); m != nil {
		if g := m.Geometry(); g != nil && g.Height() > 0 {
			screen = g.Height()
		}
	}
	if s.mon != nil && s.mon.IsValid() {
		if g := s.mon.Geometry(); g != nil && g.Height() > 0 {
			screen = g.Height()
		}
	}
	return max(96, screen*45/100-s.m.bar-s.footH)
}

// resized follows the size and scale the compositor gave the view.
func (s *surface) resized() {
	if s.closed || !s.win.Mapped() {
		return
	}
	w, h, scale := s.root.Width(), s.root.Height(), s.scale
	if native := s.win.Widget.Native(); native != nil && native.Surface() != nil {
		scale = gdk.BaseSurface(native.Surface()).Scale()
	}
	if s.view.Mode == core.ViewPanel {
		h = s.h // its own doing
		s.st.stackPanels()
	}
	if w <= 0 || h <= 0 || (w == s.w && h == s.h && scale == s.scale) {
		return
	}
	s.w, s.h, s.scale = w, h, scale
	s.arrange()
}

// later runs settle once the widgets have their places: two frames on, since the next may lay
// out what was just changed.
func (s *surface) later() {
	due := s.frames > 0
	s.frames = 2
	if due {
		return
	}
	s.win.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if s.closed {
			return false
		}
		if s.frames--; s.frames > 0 {
			return true
		}
		s.settle()
		return s.frames > 0
	})
}

// settle asks for the images in sight and brings the item in focus on screen.
func (s *surface) settle() {
	if s.pages.Opacity() == 0 || s.jump {
		s.list.reveal(false)
		s.pages.SetOpacity(1)
		s.jump = false
	} else {
		s.list.reveal(true)
	}
	if len(s.list.blocks) > 0 {
		s.wantNear()
	}
	if s.settled != nil {
		s.settled()
	}
}

func (s *surface) wantNear() {
	near := s.list.near()
	in := make(map[*block]bool, len(near))
	keys := make([]imageKey, len(near))
	for i, b := range near {
		in[b] = true
		keys[i] = s.key(b.item.Path, b.w, b.maxH)
	}
	for _, b := range s.list.blocks {
		b.images(func(b *block) {
			if !in[b] {
				b.image.blank()
			}
		})
	}
	s.st.images.want(s, keys)
	for i, b := range near {
		if p := s.st.images.get(keys[i]); p != nil {
			s.showIn(b, keys[i], p)
		} else {
			b.image.expect(keys[i])
		}
	}
}

func (s *surface) showIn(b *block, k imageKey, p *picture) {
	b.image.show(k, p)
	if b.card {
		return
	}
	if p.ratio > 0 {
		b.ratio = p.ratio
	}
	old := b.height
	b.sizeImage()
	if b.height != old {
		s.later() // what is in sight moved
	}
}

// ready is the loader's word that k arrived.
func (s *surface) ready(k imageKey) {
	p := s.st.images.get(k)
	if p == nil {
		return
	}
	if s.slide.key == k {
		s.slide.show(k, p)
	}
	show := func(b *block) {
		if b.image.key == k {
			s.showIn(b, k, p)
		}
	}
	if s.pageBlock != nil {
		s.pageBlock.images(show)
	}
	for _, b := range s.list.blocks {
		b.images(show)
	}
}

var errClosed = errors.New("stage: closed")
