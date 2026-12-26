package winhud

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	glideTime = 180 * time.Millisecond
	slowImage = kit.SlowMS * time.Millisecond
	frameTime = 16 * time.Millisecond
	// meterFrame paces a meter without an amount: it moves slowly, and a whole screen may have to
	// be sent for it.
	meterFrame = 33 * time.Millisecond
	// maxInput bounds the input waiting for one step; a thread that far behind is stuck.
	maxInput = 1024

	slideSlot = "slide"
	pagePath  = "page"
)

// shownPic is what one picture's place shows, and what it waits for.
type shownPic struct {
	slotted
	want  kit.ImageKey
	since time.Time
	slow  bool // long enough to say so
	pic   picture
	has   bool // pic is for want, or still for the one before while that takes no time
	done  bool // pic is for want

	fit *canvas // pic at the size it is drawn
}

// pressed is a button held down: where it went down and in which input generation.
type pressed struct {
	h  hit
	ok bool
}

type glide struct {
	from, to int
	start    time.Time
	on       bool
}

// nativeView is one open view: its window, what is laid out for it, and what is drawn. The bar
// and the foot stay; the body scrolls between them.
type nativeView struct {
	st   *nativeStage
	view core.View
	m    kit.Metrics
	win  viewWindow
	web  viewPage // a plugin's own page, nil without one
	ref  intent

	scr  screen
	sc   scale
	w, h int // the view's logical size
	x, y int // where it is, in device pixels; a framed window's own business
	dw   int // a framed window's content in device pixels
	dh   int

	t      *typesetter
	c      viewColors
	bar    int
	footH  int
	chrome sheet
	body   sheet
	port   layout.Rect // where the body shows
	spans  [][2]int
	cols   int
	cards  bool
	pageAt int
	title  string
	light  bool
	lit    bool // the window was told light

	pics   map[string]*shownPic
	shapes map[string]picShape // by file, kept after its pixels are gone

	off   int // how far the body is scrolled, in device pixels
	focus int // the 1-based item to keep in view, 0 for none
	jump  bool
	glide glide

	queue  []viewInput
	px, py int // the pointer in logical pixels, -1 when it is elsewhere
	over   *hit
	press  pressed
	tabbed hit // the button the user went to with Tab; no path for none

	born time.Time // when it was opened

	keys                       bool // it was told to hold the keyboard
	stale, lost, fresh, closed bool
	images                     bool // pictures came or are no longer near
	cv                         canvas
	dirty                      pxRect
	drawnX, drawnY             int
	shown                      bool
}

func (st *nativeStage) newView(v core.View) (*nativeView, error) {
	n := &nativeView{
		st: st, view: v, born: st.now(), m: kit.Places[v.Mode], cols: 1, jump: true, stale: true, px: -1, py: -1,
		pics: map[string]*shownPic{}, shapes: map[string]picShape{}, focus: max(1, v.Index),
	}
	ss, err := st.screens()
	if err != nil {
		return nil, err
	}
	n.setScreen(ss[min(max(st.plat.inUse(ss), 0), len(ss)-1)])
	win, err := st.plat.newView(v.Mode, v.HTML != "", n.record)
	if err != nil {
		return nil, err
	}
	// Registered before it can be shown, so it is in no screenshot and takes no click meant for
	// what is under it.
	ref, err := st.ov.register(roleInteractive, win)
	if err != nil {
		if derr := win.destroy(); derr != nil {
			err = fmt.Errorf("%w (and %w)", err, derr)
		}
		return nil, err
	}
	n.win, n.ref = win, ref
	if v.Mode == core.ViewWindow {
		work := n.scr.work
		w, h := min(n.sc.dev(kit.WindowW), work.w()*9/10), min(n.sc.dev(kit.WindowH), work.h()*85/100)
		x, y := work.x0+(work.w()-w)/2, work.y0+(work.h()-h)/2
		err := win.open(pxRect{x, y, x + w, y + h})
		if err == nil {
			err = win.holdKeys(true) // once, as any window that opens
		}
		if err != nil {
			st.free(n)
			return nil, err
		}
		n.resize(w, h, n.sc)
	}
	if n.isPage() {
		n.openPage()
	}
	return n, nil
}

func (n *nativeView) framed() bool { return n.view.Mode == core.ViewWindow }

func (n *nativeView) setScreen(s screen) {
	n.scr, n.sc = s, s.d.Sc
	switch n.view.Mode {
	case core.ViewFullscreen:
		n.x, n.y = s.d.Dev.x0, s.d.Dev.y0
		n.dw, n.dh = s.d.Dev.w(), s.d.Dev.h()
		n.w, n.h = n.sc.logicalLen(n.dw), n.sc.logicalLen(n.dh)
	case core.ViewPanel:
		n.w = min(kit.PanelW, max(1, n.sc.logicalLen(s.work.w())-2*style.Space16))
	}
}

// resize takes a framed window's new content size, in device pixels.
func (n *nativeView) resize(w, h int, sc scale) {
	if w <= 0 || h <= 0 || sc.dpi == 0 || (w == n.dw && h == n.dh && sc == n.sc) {
		return
	}
	n.dw, n.dh, n.sc = w, h, sc
	n.w, n.h = max(1, sc.logicalLen(w)), max(1, sc.logicalLen(h))
	n.stale = true
}

// record queues what the window reports. Moves in a row are one.
func (n *nativeView) record(ev viewInput) {
	if n.closed || len(n.queue) >= maxInput {
		return
	}
	if k := len(n.queue); ev.kind == viewMove && k > 0 && n.queue[k-1].kind == viewMove {
		n.queue[k-1] = ev
		return
	}
	n.queue = append(n.queue, ev)
}

func (n *nativeView) columns() int {
	if n.view.Layout == core.LayoutGrid && !n.isPage() {
		return max(1, n.cols)
	}
	return 1
}

func (n *nativeView) emit(ev core.ViewEvent) {
	ev.Plugin, ev.View, ev.Columns = n.view.Plugin, n.view.ID, n.columns()
	n.st.emit(ev)
}

// update shows v, which has the window's mode.
func (n *nativeView) update(v core.View) {
	old := n.view
	n.view = v
	if reflect.DeepEqual(old, v) {
		return
	}
	// A page of the same text and folder stays, so a plugin can change the title without losing
	// what the page has going on.
	switch {
	case !n.isPage():
	case n.web == nil:
		n.openPage()
	case !n.web.Shows(v.HTML, v.Assets):
		n.web.Load(v.HTML, v.Assets)
	}
	if old.ID != v.ID || old.Layout != v.Layout {
		n.jump, n.off, n.glide.on, n.pageAt = true, 0, false, 0
		n.focus = max(1, v.Index)
	} else if old.Index != v.Index {
		n.focus = v.Index
	}
	n.stale = true
}

// ---- Layout ----

// prepare brings the layout and the pictures up to date with everything that happened.
func (n *nativeView) prepare(now time.Time) error {
	if n.lost {
		ss, err := n.st.screens()
		if err != nil {
			return err
		}
		n.lost = false
		i := slices.IndexFunc(ss, func(s screen) bool { return s.d.Out.Name == n.scr.d.Out.Name })
		if i < 0 {
			i = min(max(n.st.plat.inUse(ss), 0), len(ss)-1)
		}
		if n.framed() {
			n.scr = ss[i] // its size and scale come from the window
		} else {
			n.setScreen(ss[i])
		}
	}
	// A picture that arrives can change the height of its place, once.
	for range 3 {
		if n.stale {
			if err := n.arrange(); err != nil {
				return err
			}
			n.images = true
		}
		if n.images {
			n.images = false
			n.refreshPics(now)
		}
		if !n.stale {
			break
		}
	}
	n.stale = false
	n.reveal(now)
	n.runGlide(now)
	for _, p := range n.pics {
		if !p.done && !p.slow && n.view.Layout == core.LayoutSlides && now.Sub(p.since) >= slowImage {
			p.slow, p.has, p.pic, p.fit = true, false, picture{}, nil
			n.touch(p.box, true)
		}
	}
	return nil
}

func (n *nativeView) lightNow() bool {
	if !n.framed() { // dark like the HUD above it: images read best on a dark ground
		return false
	}
	if n.st.look.contrast {
		return n.st.look.light
	}
	switch n.st.theme {
	case core.ThemeLight:
		return true
	case core.ThemeDark:
		return false
	}
	return n.st.look.light
}

func (n *nativeView) arrange() error {
	n.stale = false
	v := n.view
	t, err := n.st.typesetter(n.sc)
	if err != nil {
		return err
	}
	n.t, n.light = t, n.lightNow()
	n.c = colorsFor(n.light)
	if n.st.look.stronger {
		n.c = n.c.stronger(n.light)
	}
	if n.framed() && (n.light != n.lit || !n.shown) {
		n.lit = n.light
		n.win.setLight(n.light)
	}
	if n.web != nil {
		n.web.SetLight(n.light)
	}
	title := v.Title
	if title == "" {
		title = copybook.Text(copybook.WindowTitle)
	}
	if title != n.title {
		n.title = title
		if err := n.win.setTitle(title); err != nil {
			return err
		}
	}
	n.bar, n.footH = n.m.Bar, n.m.FootHeight(v)
	if n.framed() && kit.Subtitle(v) == "" && kit.Position(v) == "" {
		n.bar = style.Space16 // the title bar says the rest
	}
	n.port = layout.Rect{X: 0, Y: n.bar, W: n.w, H: max(1, n.h-n.bar-n.footH)}
	n.layBody()
	if v.Mode == core.ViewPanel {
		n.port.H = min(n.body.h, n.panelRoom())
		if len(v.Items) > 0 && v.Layout == core.LayoutSlides && v.Items[kit.Current(v)].Kind == core.ItemImage {
			n.port.H = n.body.h
		}
		n.h = n.bar + n.port.H + n.footH
		n.dw, n.dh = n.sc.dev(n.w), n.sc.dev(n.h)
	}
	n.layChrome()
	if err := t.takeErr(); err != nil {
		return err
	}
	if !n.cv.resizeView(n.dw, n.dh) {
		return fmt.Errorf("winhud: a view of %d×%d pixels", n.dw, n.dh)
	}
	n.off = min(n.off, n.maxOff())
	n.syncPics()
	n.point(n.px, n.py)
	if n.tabbed.path != "" && !slices.ContainsFunc(n.body.hits, func(h hit) bool { return sameHit(h, n.tabbed) }) {
		n.tabbed = hit{}
	}
	n.dirty = n.cv.bounds()
	return nil
}

// panelRoom is the most a panel's content takes before it scrolls: under half the screen, so it
// never reaches the HUD at the other edge.
func (n *nativeView) panelRoom() int {
	return max(96, n.sc.logicalLen(n.scr.d.Dev.h())*45/100-n.bar-n.footH)
}

func (n *nativeView) layBody() {
	v := n.view
	n.body = sheet{inks: n.body.inks[:0], hits: n.body.hits[:0], pics: n.body.pics[:0]}
	n.spans, n.cols, n.cards = nil, 1, false
	full := v.Mode == core.ViewFullscreen
	b := &setter{t: n.t, c: n.c, out: &n.body, shape: func(file string) picShape { return n.shapes[file] }}
	if len(v.Items) == 0 {
		note, h := copybook.StageEmpty, 96
		if n.isPage() {
			note, h = n.pageNote(), kit.PanelPageH
		}
		if v.Mode != core.ViewPanel {
			h = n.port.H
		}
		if n.body.h = h; note == "" {
			return
		}
		f := typeScale{full: full}.message()
		lines := n.t.wrap(copybook.Text(note), f, max(1, n.w-2*n.m.Pad), 0)
		for i, s := range lines {
			w := n.t.width(s, f)
			b.lines(s, f, n.c.muted, (n.w-w)/2, (h-len(lines)*f.line())/2+i*f.line(), w, 1, 0, n.c.muted)
		}
		return
	}
	if v.Layout != core.LayoutSlides {
		n.cards = v.Layout == core.LayoutGrid
		n.spans, n.cols = b.list(v.Items, n.cards, n.w, n.m.Pad, n.m.CardMin, v.Index, full)
		return
	}
	i := kit.Current(v)
	it := v.Items[i]
	w, h := n.slideRoom()
	if n.pageAt != i+1 {
		n.pageAt, n.off, n.glide.on = i+1, 0, false
	}
	if it.Kind == core.ItemImage {
		b.picture(it, slideSlot, layout.Rect{X: n.m.Pad, Y: 0, W: w, H: h}, h, false)
		n.body.h = h
		return
	}
	// Prose stays narrow; what a plugin arranged itself gets the room there is.
	side := n.m.Pad
	if !kit.HasRow(it) && !kit.Elastic(it) {
		side += max(0, w-kit.ColumnMax-120) / 2
	}
	b.numbed = true
	m := n.body.mark()
	bh := b.item(it, place{x: side, w: max(1, n.w-2*side), maxH: h, ts: typeScale{full: full}, path: pagePath})
	if v.Mode != core.ViewPanel && bh < n.port.H {
		n.body.shift(m, (n.port.H-bh)/2)
		bh = n.port.H
	}
	n.body.h = bh
}

// slideRoom is the room of one slide.
func (n *nativeView) slideRoom() (w, h int) {
	w = max(1, n.w-2*n.m.Pad)
	if n.view.Mode == core.ViewPanel {
		return w, w * 10 / 16
	}
	return w, n.port.H
}

// layChrome lays the bar and the foot out. In a full screen the middle of the HUD's edge stays
// free of words.
func (n *nativeView) layChrome() {
	v, c, pad := n.view, n.c, n.m.Pad
	full := v.Mode == core.ViewFullscreen
	ts := typeScale{full: full}
	n.chrome = sheet{inks: n.chrome.inks[:0], hits: n.chrome.hits[:0]}
	b := &setter{t: n.t, c: c, out: &n.chrome}

	// The tools, from the right. The cross lines up with the content's edge, not the button's.
	x := n.w - pad + (style.CloseTarget-style.IconSize)/2
	mid := n.bar / 2
	button := func(i iconOf, kind hitKind, on bool) {
		x -= style.CloseTarget
		at := layout.Rect{X: x, Y: mid - style.CloseTarget/2, W: style.CloseTarget, H: style.CloseTarget}
		over, col := 0, mixed(c.base, c.muted, 0.4)
		if on {
			n.chrome.hits = append(n.chrome.hits, hit{kind: kind, box: at})
			over, col = len(n.chrome.hits), c.muted
			n.chrome.inks = append(n.chrome.inks, ink{kind: inkBox, box: at, radius: style.RadiusMD, over: over, hotFill: c.hover})
		}
		in := (style.CloseTarget - style.IconSize) / 2
		n.chrome.inks = append(n.chrome.inks, ink{
			kind: inkIcon, box: layout.Rect{X: at.X + in, Y: at.Y + in, W: style.IconSize, H: style.IconSize}, icon: i, fill: col, over: over, hotFill: c.text,
		})
		x -= style.Space4
	}
	if !n.framed() {
		button(iconCross, hitClose, true)
	}
	if pos := kit.Position(v); pos != "" {
		button(iconRight, hitNext, kit.Current(v)+1 < len(v.Items))
		f := ts.quiet()
		w := n.t.width(pos, f)
		x -= w
		b.lines(pos, f, c.muted, x, mid-f.line()/2, w, 1, 0, c.muted)
		x -= style.Space4
		button(iconLeft, hitPrev, kit.Current(v) > 0)
	}

	room := x - pad - style.Space12
	if full && !n.st.bottomHUD() {
		room = min(room, (n.w-2*pad-kit.HUDRoom)/2)
	}
	tf, sf := ts.viewTitle(), ts.quiet()
	name, sub := n.t.fit(v.Title, tf, room), n.t.fit(kit.Subtitle(v), sf, room)
	if n.framed() {
		name = ""
	}
	y := mid
	if name != "" {
		y -= tf.line() / 2
	}
	if sub != "" {
		y -= sf.line() / 2
	}
	y += b.lines(name, tf, c.text, pad, y, room, 1, 0, c.text)
	b.lines(sub, sf, c.muted, pad, y, room, 1, 0, c.muted)

	if n.footH == 0 {
		return
	}
	it := kit.Words(v)
	inner := max(1, n.w-2*pad)
	hintW, wordsW := inner, inner
	switch {
	case full && n.st.bottomHUD():
		side := max(1, (inner-kit.HUDRoom)/2-style.Space24) // equal, so the room is in the middle
		hintW, wordsW = side, side
	case it.Title != "" || it.Caption != "":
		hintW = min(n.t.width(v.Hint, sf), inner/2)
		if hintW > 0 {
			wordsW = max(1, inner-hintW-style.Space24)
		}
	}
	mid = n.h - n.footH/2
	if hint := n.t.fit(v.Hint, sf, hintW); hint != "" {
		w := n.t.width(hint, sf)
		b.lines(hint, sf, c.muted, n.w-pad-w, mid-sf.line()/2, w, 1, 0, c.muted)
	}
	itf, cf := ts.itemTitle(), ts.caption()
	head := n.t.fit(it.Title, itf, wordsW)
	capt := n.t.wrap(it.Caption, cf, wordsW, 2)
	hh := len(capt) * cf.line()
	if head != "" {
		hh += itf.line()
		if len(capt) > 0 {
			hh += style.Space2
		}
	}
	y = mid - hh/2
	if head != "" {
		y += b.lines(head, itf, c.text, pad, y, wordsW, 1, 0, c.text) + style.Space2
	}
	b.lines(strings.Join(capt, "\n"), cf, c.muted, pad, y, wordsW, 2, 0, c.muted)
}

// ---- Pictures ----

// key is the image at path for a box of logical px. A window's box moves in steps, so dragging
// its edge does not decode again at every pixel.
func (n *nativeView) key(path string, w, h int) kit.ImageKey {
	k := kit.ImageKey{Path: path, W: max(1, n.sc.dev(w)), H: max(1, n.sc.dev(h))}
	if n.framed() {
		const step = 256
		k.W, k.H = (k.W+step-1)/step*step, (k.H+step-1)/step*step
	}
	return k
}

// syncPics matches the pictures' places with the layout. A place that stays keeps its picture.
func (n *nativeView) syncPics() {
	in := make(map[string]bool, len(n.body.pics))
	for _, s := range n.body.pics {
		in[s.key] = true
		p := n.pics[s.key]
		if p == nil {
			p = &shownPic{}
			n.pics[s.key] = p
		}
		p.slotted = s
	}
	for k := range n.pics {
		if !in[k] {
			delete(n.pics, k)
		}
	}
}

func (n *nativeView) imageReady(k kit.ImageKey) {
	for _, p := range n.pics {
		if p.want == k {
			n.images = true
			return
		}
	}
}

// refreshPics asks for the pictures in sight and those the user is likely to see next, and shows
// the ones there are.
func (n *nativeView) refreshPics(now time.Time) {
	near, keys := n.wanted()
	n.st.images.Want(n, keys)
	for name, p := range n.pics {
		if !near[name] {
			if p.want != (kit.ImageKey{}) {
				p.want, p.pic, p.fit, p.has, p.done = kit.ImageKey{}, picture{}, nil, false, false
			}
			continue
		}
		k := n.key(p.path, p.box.W, p.maxH)
		if p.want != k {
			p.want, p.done, p.since, p.slow = k, false, now, false
			if n.view.Layout != core.LayoutSlides {
				p.has = p.has && p.pic.Err == nil && n.framed() // only its size changed
			}
			n.touch(p.box, true)
		}
		got := n.st.images.Get(k)
		if got == nil || (p.done && p.pic == *got) {
			continue
		}
		p.pic, p.has, p.done, p.fit = *got, true, true, nil
		n.touch(p.box, true)
		if p.cell || name == slideSlot {
			continue
		}
		s := picShape{ratio: p.pic.Ratio}
		switch {
		case p.pic.Err != nil:
			s = picShape{height: 160}
		case p.pic.Small:
			s.height = max(1, n.sc.logicalLen(p.pic.H))
		}
		if n.shapes[p.path] != s {
			n.shapes[p.path] = s
			n.stale = true
		}
	}
}

// wanted lists the images to have, most urgent first, and which places are among them.
func (n *nativeView) wanted() (near map[string]bool, keys []kit.ImageKey) {
	near = map[string]bool{}
	add := func(s slotted) {
		near[s.key] = true
		keys = append(keys, n.key(s.path, s.box.W, s.maxH))
	}
	v := n.view
	if v.Layout == core.LayoutSlides && len(v.Items) > 0 {
		w, h := n.slideRoom()
		for i, s := range n.body.pics {
			if i == 0 {
				w, h = s.box.W, s.maxH // where the next picture is likely to be
			}
			add(s)
		}
		rw, rh := n.slideRoom()
		for _, j := range kit.Around(kit.Current(v), len(v.Items)) {
			for _, o := range kit.Slots(v.Items[j], rw, rh) {
				keys = append(keys, n.key(o.Path, o.W, o.H))
			}
		}
		for _, p := range v.Preload {
			keys = append(keys, n.key(p, w, h))
		}
		return near, keys
	}
	// Those on screen, then those within a screen below, then above.
	y := n.sc.logical(n.off)
	page := n.port.H
	var below, above []slotted
	for _, s := range n.body.pics {
		from, to := s.box.Y, s.box.Y+s.box.H
		switch {
		case to < y-page || from > y+2*page:
		case to < y:
			above = append(above, s)
		case from > y+page:
			below = append(below, s)
		default:
			add(s)
		}
	}
	for _, s := range append(below, above...) {
		add(s)
	}
	return near, keys
}

// ---- Scrolling ----

func (n *nativeView) maxOff() int { return max(0, n.sc.dev(n.body.h)-n.sc.dev(n.port.H)) }

func (n *nativeView) scrollTo(off int) {
	if off = min(max(off, 0), n.maxOff()); off != n.off {
		n.off = off
		n.images = true
		n.touch(n.port, false)
		n.point(n.px, n.py)
	}
}

// reveal brings the item in focus on screen with as little movement as it takes.
func (n *nativeView) reveal(now time.Time) {
	jump := n.jump
	n.jump = false
	if n.focus < 1 || n.focus > len(n.spans) {
		return
	}
	n.bring(n.spans[n.focus-1], !jump, now)
}

func (n *nativeView) bring(span [2]int, animate bool, now time.Time) {
	const air = style.Space24
	page := n.sc.dev(n.port.H)
	to := n.off
	if bottom := n.sc.dev(span[1] + air); bottom > to+page {
		to = bottom - page
	}
	if top := n.sc.dev(span[0] - air); top < to {
		to = top // the top wins for an item taller than the screen
	}
	to = min(max(to, 0), n.maxOff())
	switch {
	case n.glide.on && n.glide.to == to:
	case to == n.off:
		n.glide.on = false
	case animate && !n.st.look.reduced:
		n.glide = glide{from: n.off, to: to, start: now, on: true}
	default:
		n.glide.on = false
		n.scrollTo(to)
	}
}

func (n *nativeView) runGlide(now time.Time) {
	if !n.glide.on {
		return
	}
	t := float64(now.Sub(n.glide.start)) / float64(glideTime)
	if t >= 1 {
		n.glide.on = false
		n.scrollTo(n.glide.to)
		return
	}
	ease := 1 - math.Pow(1-t, 3)
	n.scrollTo(n.glide.from + int(math.Round(float64(n.glide.to-n.glide.from)*ease)))
}

// page scrolls by hand: steps are lines, pages are screens less a little.
func (n *nativeView) page(lines, pages float64) {
	n.focus, n.glide.on = 0, false
	d := lines*style.Space48 + pages*float64(n.port.H-style.Space48)
	n.scrollTo(n.off + int(math.Round(n.sc.devf(1)*d)))
}

// ---- Input ----

func sameHit(a, b hit) bool {
	return a.kind == b.kind && a.index == b.index && a.id == b.id && a.path == b.path
}

func contains(r layout.Rect, x, y int) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// find is the innermost place under a logical point.
func (n *nativeView) find(x, y int) *hit {
	for i := len(n.chrome.hits) - 1; i >= 0; i-- {
		if contains(n.chrome.hits[i].box, x, y) {
			return &n.chrome.hits[i]
		}
	}
	if x < 0 || !contains(n.port, x, y) {
		return nil
	}
	// By device pixels, as it is drawn.
	by := n.sc.logical(n.sc.dev(y) - n.sc.dev(n.port.Y) + n.off)
	for i := len(n.body.hits) - 1; i >= 0; i-- {
		if contains(n.body.hits[i].box, x, by) {
			return &n.body.hits[i]
		}
	}
	return nil
}

// point follows the pointer to a logical point, or off the view with -1.
func (n *nativeView) point(x, y int) {
	n.px, n.py = x, y
	was := n.over
	n.over = n.find(x, y)
	if was == n.over {
		return
	}
	for _, h := range []*hit{was, n.over} {
		if h == nil {
			continue
		}
		if h.path == "" && h.kind != hitPick { // the bar's
			n.touch(h.box, false)
			continue
		}
		n.touch(n.outermost(h).box, true)
	}
}

// outermost is the top-level place around h: all of it may look different under the pointer.
func (n *nativeView) outermost(h *hit) *hit {
	for h.up > 0 && h.up <= len(n.body.hits) {
		h = &n.body.hits[h.up-1]
	}
	return h
}

// touch marks a logical rectangle for drawing again, of the body or of the whole view. A little
// around it goes with it: rings and edges lie outside.
func (n *nativeView) touch(r layout.Rect, inBody bool) {
	p := n.sc.rect(grow(r, 6))
	if inBody {
		dy := n.sc.dev(n.port.Y) - n.off
		p.y0, p.y1 = p.y0+dy, p.y1+dy
		p = p.intersect(n.sc.rect(n.port))
	}
	p = p.intersect(pxRect{0, 0, n.dw, n.dh})
	switch {
	case p.empty():
	case n.dirty.empty():
		n.dirty = p
	default:
		d := n.dirty
		n.dirty = pxRect{min(d.x0, p.x0), min(d.y0, p.y0), max(d.x1, p.x1), max(d.y1, p.y1)}
	}
}

func (n *nativeView) input(ev viewInput, now time.Time) {
	switch ev.kind {
	case viewLeave:
		n.press = pressed{}
		n.point(-1, -1)
		return
	case viewResized:
		n.resize(ev.w, ev.h, ev.sc)
		return
	case viewLooks:
		if l := n.st.plat.look(); l != n.st.look {
			n.st.look = l
			n.st.relayout()
		}
		return
	}
	if !n.st.fresh(ev.at) {
		n.press = pressed{}
		return
	}
	x, y := n.sc.logical(ev.x), n.sc.logical(ev.y)
	switch ev.kind {
	case viewMove:
		n.point(x, y)
	case viewDown:
		n.point(x, y)
		n.press = pressed{}
		n.setTabbed(hit{})
		if n.over != nil {
			n.press = pressed{*n.over, true}
		}
	case viewUp:
		n.point(x, y)
		p := n.press
		n.press = pressed{}
		if p.ok && n.over != nil && sameHit(p.h, *n.over) {
			n.act(p.h)
		}
	case viewWheel:
		n.page(-2*ev.wheel, 0)
	case viewCloseAsked:
		n.st.closedByUser(n)
	case viewKey:
		if ev.key == keyEscape && !ev.repeat {
			ago := n.st.plat.inputClock() - stampTime(n.st.plat.inputClock(), ev.at)
			if !n.st.esc.byKey(now.Add(-time.Duration(ago) * time.Millisecond)) {
				return
			}
		}
		n.key1(ev.key, ev.repeat, now)
	}
}

// act does what pressing h does.
func (n *nativeView) act(h hit) {
	switch h.kind {
	case hitClose:
		n.st.closedByUser(n)
	case hitPrev:
		n.pick(kit.Current(n.view))
	case hitNext:
		n.pick(kit.Current(n.view) + 2)
	case hitPick:
		n.pick(h.index)
	case hitPress:
		n.emit(core.ViewEvent{Kind: core.ViewPress, Item: h.id})
	}
}

func (n *nativeView) pick(index int) {
	if index >= 1 && index <= len(n.view.Items) {
		n.emit(core.ViewEvent{Kind: core.ViewSelect, Index: index})
	}
}

// key1 takes one key, as the GTK views do.
func (n *nativeView) key1(name string, repeat bool, now time.Time) {
	if n.view.Mode == core.ViewFullscreen && n.st.away {
		return // typed before the keyboard was gone
	}
	if name == keyEscape {
		if !repeat {
			n.st.closedByUser(n)
		}
		return
	}
	if n.isPage() {
		return // every other key is the page's, wherever it was typed
	}
	if n.view.Layout != core.LayoutSlides || len(n.view.Items) == 0 {
		switch name {
		case keyPageUp:
			n.page(0, -1)
		case keyPageDown:
			n.page(0, 1)
		case keyHome:
			n.focus, n.glide.on = 0, false
			n.scrollTo(0)
		case keyEnd:
			n.focus, n.glide.on = 0, false
			n.scrollTo(n.maxOff())
		}
	}
	switch name {
	case keyTab, keyBackTab:
		n.tab(name == keyBackTab, now)
		return
	case keyPageUp, keyPageDown, keyHome, keyEnd, "":
		return
	}
	if repeat && !kit.Repeats(name) {
		return
	}
	if (name == "space" || name == "enter") && n.tabbed.path != "" {
		n.act(n.tabbed)
		return
	}
	if kit.ScrollsItself(n.view) {
		switch name {
		case "up":
			n.page(-1, 0)
		case "down":
			n.page(1, 0)
		}
	}
	n.emit(core.ViewEvent{Kind: core.ViewKey, Key: name})
}

// tab moves the keyboard focus through the buttons and the cards that can be pressed.
func (n *nativeView) tab(back bool, now time.Time) {
	var all []hit
	at := -1
	for _, h := range n.body.hits {
		if h.kind == hitPress {
			if sameHit(h, n.tabbed) {
				at = len(all)
			}
			all = append(all, h)
		}
	}
	if len(all) == 0 {
		return
	}
	switch {
	case at < 0 && back:
		at = len(all) - 1
	case at < 0:
		at = 0
	case back:
		at = (at + len(all) - 1) % len(all)
	default:
		at = (at + 1) % len(all)
	}
	n.setTabbed(all[at])
	n.focus = 0
	n.bring([2]int{all[at].box.Y, all[at].box.Y + all[at].box.H}, true, now)
}

func (n *nativeView) setTabbed(h hit) {
	for _, o := range []hit{n.tabbed, h} {
		if o.path != "" {
			n.touch(o.box, true)
		}
	}
	n.tabbed = h
}
