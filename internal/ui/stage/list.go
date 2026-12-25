//go:build linux

package stage

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	columnMax  = 760 // the widest a column of text and images gets
	columnTall = 3   // an image in a column is at most this many times as tall as wide
	scrollTime = 180_000
)

// list is a scrolling grid of cards or column of blocks. Only images near what is on screen are
// asked for, and the others are let go, so the number of items costs widgets but no pixels.
type list struct {
	scroll *gtk.ScrolledWindow
	grid   *gtk.Grid
	hooks  *hooks
	moved  func() // the user or a jump scrolled

	cards  bool
	blocks []*block
	width  int // the room the content has
	cols   int
	card   int // a card's or the column's width

	focus   int  // the 1-based item to keep in view, 0 for none
	moving  bool // a scroll of ours, not the user's
	tick    uint
	reduced bool
}

func newList(h *hooks, moved func()) *list {
	l := &list{hooks: h, moved: moved}
	l.grid = gtk.NewGrid()
	l.grid.SetVAlign(gtk.AlignStart)
	l.scroll = gtk.NewScrolledWindow()
	l.scroll.SetFocusable(false)
	// External: a window can get narrower than its content was laid out for.
	l.scroll.SetPolicy(gtk.PolicyExternal, gtk.PolicyAutomatic)
	l.scroll.SetHExpand(true)
	l.scroll.SetVExpand(true)
	l.scroll.SetChild(l.grid)
	l.scroll.VAdjustment().ConnectValueChanged(func() {
		if !l.moving {
			l.focus = 0 // the user looks elsewhere now
			l.stop()
		}
		l.moved()
	})
	return l
}

// show brings the blocks in line with items, keeping every widget that still fits.
func (l *list) show(items []core.ViewItem, cards bool) {
	if cards != l.cards {
		l.clear()
		l.cards = cards
	}
	for i, it := range items {
		if i < len(l.blocks) && l.blocks[i].matches(it.Kind, cards) {
			l.blocks[i].fill(it)
			continue
		}
		b := newBlock(it, cards, i+1, l.hooks)
		if i < len(l.blocks) {
			l.drop(l.blocks[i])
			l.blocks[i] = b
		} else {
			l.blocks = append(l.blocks, b)
		}
	}
	for _, b := range l.blocks[len(items):] {
		l.drop(b)
	}
	clear(l.blocks[len(items):])
	l.blocks = l.blocks[:len(items)]
}

func (l *list) drop(b *block) {
	b.release()
	if b.at.width > 0 {
		l.grid.Remove(b.root)
	}
}

func (l *list) clear() {
	for _, b := range l.blocks {
		l.drop(b)
	}
	l.blocks = nil
	l.focus = 0
}

// layout places the blocks for a content room of width px with pad px kept free at each side.
func (l *list) layout(width, pad, minCard int) {
	l.width = width
	room := max(1, width-2*pad)
	items := make([]core.ViewItem, len(l.blocks))
	for i, b := range l.blocks {
		items[i] = b.item
	}
	used := room
	if l.cards {
		l.cols, l.card = columns(room, longestRun(items), minCard)
		used = l.cols*l.card + (l.cols-1)*gridGap
		l.grid.SetColumnSpacing(gridGap)
		l.grid.SetRowSpacing(gridGap)
	} else {
		l.cols, l.card = 1, min(room, columnMax)
		if slices.ContainsFunc(items, hasRow) {
			l.card = min(room, wideMax)
		}
		used = l.card
		l.grid.SetRowSpacing(style.Space16)
	}
	l.grid.SetColumnHomogeneous(l.cards)
	side := (width - used) / 2
	l.grid.SetMarginStart(side)
	l.grid.SetMarginEnd(width - used - side)
	l.grid.SetMarginTop(style.Space4) // the ring of a marked card
	l.grid.SetMarginBottom(style.Space24)
	for i, c := range cells(items, l.cols) {
		b := l.blocks[i]
		if b.at != c {
			if b.at.width > 0 {
				l.grid.Remove(b.root)
			}
			l.grid.Attach(b.root, c.col, c.row, c.width, 1)
			b.at = c
		}
		if l.cards {
			b.size(l.card)
		} else {
			b.layout(l.card, l.card*columnTall)
		}
	}
}

func (l *list) mark(index int) {
	for i, b := range l.blocks {
		if b.card {
			b.mark(i+1 == index)
		}
	}
}

// span is where w is, in the content's coordinates.
func (l *list) span(w *gtk.Widget) (top, bottom float64, ok bool) {
	r, ok := w.ComputeBounds(l.grid)
	if !ok || w.Height() == 0 {
		return 0, 0, false
	}
	return float64(r.Y()), float64(r.Y() + r.Height()), true
}

// near lists the images on screen, then those within a screen below, then above.
func (l *list) near() []*block {
	adj := l.scroll.VAdjustment()
	y, page := adj.Value(), adj.PageSize()
	if page <= 0 {
		return nil
	}
	var on, below, above []*block
	for _, top := range l.blocks {
		if from, _, ok := l.span(&top.root.Widget); ok && from > y+2*page {
			break // blocks come in order
		}
		top.images(func(b *block) {
			from, to, ok := l.span(&b.image.root.Widget)
			switch {
			case !ok || to < y-page || from > y+2*page:
			case to < y:
				above = append(above, b)
			case from > y+page:
				below = append(below, b)
			default:
				on = append(on, b)
			}
		})
	}
	return append(append(on, below...), above...)
}

// reveal brings the item in focus on screen with as little movement as it takes.
func (l *list) reveal(animate bool) {
	if l.focus < 1 || l.focus > len(l.blocks) {
		return
	}
	top, bottom, ok := l.span(&l.blocks[l.focus-1].root.Widget)
	if !ok {
		return
	}
	const air = style.Space24
	adj := l.scroll.VAdjustment()
	y, page := adj.Value(), adj.PageSize()
	to := y
	if bottom+air > y+page {
		to = bottom + air - page
	}
	if top-air < to {
		to = top - air // the top wins for an item taller than the screen
	}
	to = max(0, min(to, adj.Upper()-page))
	if to != y {
		l.glide(to, animate && !l.reduced)
	}
}

func (l *list) set(y float64) {
	l.moving = true
	l.scroll.VAdjustment().SetValue(y)
	l.moving = false
}

func (l *list) glide(to float64, animate bool) {
	l.stop()
	if !animate {
		l.set(to)
		return
	}
	from, start := l.scroll.VAdjustment().Value(), int64(0)
	l.tick = l.scroll.AddTickCallback(func(_ gtk.Widgetter, c gdk.FrameClocker) bool {
		now := gdk.BaseFrameClock(c).FrameTime()
		if start == 0 {
			start = now
		}
		t := float64(now-start) / scrollTime
		if t >= 1 {
			l.tick = 0
			l.set(to)
			return false
		}
		ease := 1 - (1-t)*(1-t)*(1-t)
		l.set(from + (to-from)*ease)
		return true
	})
}

func (l *list) stop() {
	if l.tick != 0 {
		l.scroll.RemoveTickCallback(l.tick)
		l.tick = 0
	}
}

// page scrolls by hand: steps are lines, pages are screens less a little.
func (l *list) page(lines, pages float64) {
	adj := l.scroll.VAdjustment()
	l.focus = 0
	l.stop()
	y := adj.Value() + lines*style.Space48 + pages*(adj.PageSize()-style.Space48)
	adj.SetValue(max(0, min(y, adj.Upper()-adj.PageSize())))
}
