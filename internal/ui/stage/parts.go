//go:build linux

package stage

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// hooks is what blocks tell their view.
type hooks struct {
	pick    func(index int) // a top-level item was clicked
	press   func(id string)
	lost    func() // the focused button is going
	reduced func() bool
	loading bool // images say so when they take a while
}

// newPart builds the widgets for an item inside another.
func newPart(it core.ViewItem, h *hooks) *block {
	b := &block{hooks: h, item: core.ViewItem{Kind: it.Kind}}
	b.buildColumn()
	if it.Kind == core.ItemCard {
		b.onClick(func() bool { return false })
	}
	b.fill(it)
	return b
}

// onClick presses a card that has an ID, and does other for anything else. A click taken here
// never reaches the item around it.
func (b *block) onClick(other func() bool) {
	click := gtk.NewGestureClick()
	click.SetButton(1)
	click.ConnectReleased(func(_ int, x, y float64) {
		if b.root.Contains(x, y) && (b.press() || other()) {
			click.SetState(gtk.EventSequenceClaimed)
		}
	})
	b.root.AddController(click)
}

// press sends what pressing b means, and reports whether it means anything.
func (b *block) press() bool {
	if b.item.ID == "" || (b.item.Kind != core.ItemButton && b.item.Kind != core.ItemCard) {
		return false
	}
	b.hooks.press(b.item.ID)
	return true
}

// focused is the block with the keyboard focus, b or one inside it.
func (b *block) focused() *block {
	if b.button != nil && b.button.HasFocus() || b.button == nil && b.root.HasFocus() {
		return b
	}
	for _, k := range b.kids {
		if f := k.focused(); f != nil {
			return f
		}
	}
	return nil
}

// images calls fn with every image in b.
func (b *block) images(fn func(*block)) {
	if b.image != nil {
		fn(b)
	}
	for _, k := range b.kids {
		k.images(fn)
	}
}

// release lets go of what b holds before its widgets are dropped. The focus goes nowhere: GTK
// would hand it to the next button, and the next Space would press that.
func (b *block) release() {
	if b.focused() != nil {
		b.hooks.lost()
		if r := b.root.Root(); r != nil {
			r.SetFocus(nil)
		}
	}
	b.images(func(i *block) { i.image.blank() })
	b.quiet()
}

func (b *block) quiet() {
	if b.meter != nil {
		b.meter.stop()
	}
	for _, k := range b.kids {
		k.quiet()
	}
}

// parts are the items drawn inside it. A lone button or meter in a cell is its own part.
func (b *block) parts(it core.ViewItem) []core.ViewItem {
	if b.card && !kit.Holds(it.Kind) {
		return []core.ViewItem{it}
	}
	return it.Items
}

// fillKids brings the parts in line with it, keeping every widget that still fits.
func (b *block) fillKids(it core.ViewItem) {
	if b.body == nil {
		return
	}
	items := b.parts(it)
	for i, k := range items {
		if i < len(b.kids) && b.kids[i].item.Kind == k.Kind {
			b.kids[i].fill(k)
			continue
		}
		n := newPart(k, b.hooks)
		if i < len(b.kids) {
			b.body.InsertChildAfter(n.root, b.kids[i].root)
			b.kids[i].release()
			b.body.Remove(b.kids[i].root)
			b.kids[i] = n
		} else {
			b.body.Append(n.root)
			b.kids = append(b.kids, n)
		}
	}
	for _, k := range b.kids[len(items):] {
		k.release()
		b.body.Remove(k.root)
	}
	clear(b.kids[len(items):])
	b.kids = b.kids[:len(items)]
}

// layout arranges b for a width of w px, in which images may be maxH tall.
func (b *block) layout(w, maxH int) {
	switch {
	case b.body != nil:
		if b.item.Kind == core.ItemCard {
			w -= 2 * kit.BoxInset
		}
		b.layoutKids(max(1, w), maxH)
	case b.image != nil:
		b.w, b.maxH = w, maxH
		b.sizeImage()
	case b.button != nil:
		if w > 2*kit.PartMin+style.Space48 {
			b.button.SetHAlign(gtk.AlignStart)
		} else {
			b.button.SetHAlign(gtk.AlignFill)
		}
	case b.line != nil:
		b.line.SetMarginTop(style.Space8)
		b.line.SetMarginBottom(style.Space8)
	case b.item.Kind != core.ItemCode && b.item.Kind != core.ItemProgress:
		b.root.SetMarginEnd(max(0, w-kit.ColumnMax)) // lines no longer than one can follow
	}
}

func (b *block) layoutKids(w, maxH int) {
	if b.item.Kind != core.ItemRow {
		for _, k := range b.kids {
			k.layout(w, maxH)
		}
		return
	}
	parts := make([]kit.Want, len(b.kids))
	tall := false
	for i, k := range b.kids {
		if parts[i].Weight = kit.Weight(k.item); parts[i].Weight == 0 {
			parts[i].Natural = k.wide()
		}
		tall = tall || k.image != nil || kit.Holds(k.item.Kind)
	}
	gap := kit.RowGap(b.item.Items)
	widths, ok := kit.Share(w, gap, parts)
	if !ok {
		b.body.SetOrientation(gtk.OrientationVertical)
		b.body.SetSpacing(style.Space16)
		for _, k := range b.kids {
			k.root.SetSizeRequest(-1, -1)
			k.root.SetVAlign(gtk.AlignFill)
			k.layout(w, kit.Folded(maxH))
		}
		return
	}
	b.body.SetOrientation(gtk.OrientationHorizontal)
	b.body.SetSpacing(gap)
	for i, k := range b.kids {
		switch {
		case kit.Holds(k.item.Kind) || k.line != nil:
			k.root.SetVAlign(gtk.AlignFill)
		case tall:
			k.root.SetVAlign(gtk.AlignStart)
		default:
			k.root.SetVAlign(gtk.AlignCenter)
		}
		k.layout(widths[i], maxH)
		// GTK adds margins to a size request, and layout gives long texts one.
		k.root.SetSizeRequest(widths[i]-k.root.MarginEnd(), -1)
		if k.button != nil {
			k.button.SetHAlign(gtk.AlignFill)
		}
		if k.line != nil {
			k.line.SetMarginTop(0)
			k.line.SetMarginBottom(0)
		}
	}
}

// wide is the width b takes in a row when it asks for no share.
func (b *block) wide() int {
	if b.body == nil {
		if b.natural == 0 {
			b.root.SetSizeRequest(-1, -1)
			b.root.SetMarginEnd(0)
			b.natural = max(1, naturalWidth(&b.root.Widget))
		}
		return b.natural
	}
	n := 0
	for _, k := range b.kids {
		if b.item.Kind == core.ItemRow {
			n += k.wide()
		} else {
			n = max(n, k.wide())
		}
	}
	switch b.item.Kind {
	case core.ItemRow:
		n += max(0, len(b.kids)-1) * kit.RowGap(b.item.Items)
	case core.ItemCard:
		n = max(n, naturalWidth(&b.title.Widget), naturalWidth(&b.caption.Widget)) + 2*kit.BoxInset
	}
	return n
}

func naturalWidth(w *gtk.Widget) int {
	if !w.Visible() {
		return 0
	}
	_, n, _, _ := w.Measure(gtk.OrientationHorizontal, -1)
	return n
}
