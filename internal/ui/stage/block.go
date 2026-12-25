//go:build linux

package stage

import (
	"path/filepath"
	"strconv"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// plain is literal text: a plugin's words never style themselves.
func plain(text string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetUseMarkup(false)
	l.SetXAlign(0)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

func wrap(l *gtk.Label) {
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
}

// cut ends l with "…" after lines lines.
func cut(l *gtk.Label, lines int) {
	l.SetEllipsize(pango.EllipsizeEnd)
	if lines > 1 {
		wrap(l)
		l.SetLines(lines)
	}
}

// setText leaves an unchanged label alone, so an update lays out only what differs.
func setText(l *gtk.Label, s string) {
	if l.Text() != s {
		l.SetText(s)
	}
}

// setOptional hides a label with nothing to say.
func setOptional(l *gtk.Label, s string) {
	setText(l, s)
	l.SetVisible(s != "")
}

var tones = map[string]string{"accent": style.StageAccent, "ok": style.ClassOK, "warn": style.ClassWarn}

// block is one item as it is drawn: a cell of a grid, or a piece of a column. A block is built
// for its kind and keeps its widgets while the item changes under it.
type block struct {
	hooks *hooks
	item  core.ViewItem
	card  bool // a cell of a grid
	root  *gtk.Box
	image *imageView // nil unless the item is an image
	area  *gtk.Box   // a card's picture area, or what holds its text

	title, text, caption *gtk.Label // nil where the kind has none
	toned                *gtk.Label // the one that takes the item's tone

	body    *gtk.Box // where the parts of a row, column or card are
	kids    []*block
	button  *gtk.Button
	meter   *meter
	line    *gtk.Box // a divider's
	natural int      // the width it would like in a row; 0 until measured

	w, maxH int     // the room an image has
	at      cell    // where the grid has it
	ratio   float64 // of the image, kept after its pixels are gone; 0 until known
	height  int     // the height last asked for
	marked  bool
}

// matches reports whether b can show an item of kind k as it is.
func (b *block) matches(k core.ViewItemKind, card bool) bool {
	return b.item.Kind == k && b.card == card
}

// newBlock builds the widgets for a top-level item. i is its 1-based index.
func newBlock(it core.ViewItem, card bool, i int, h *hooks) *block {
	b := &block{hooks: h, item: core.ViewItem{Kind: it.Kind}, card: card}
	if card && !spans(it.Kind) {
		b.buildCard(i)
	} else {
		b.buildColumn()
	}
	b.onClick(func() bool { h.pick(i); return true })
	b.fill(it)
	return b
}

func (b *block) buildColumn() {
	b.root = gtk.NewBox(gtk.OrientationVertical, style.Space8)
	b.root.SetHExpand(true)
	switch b.item.Kind {
	case core.ItemDivider:
		b.line = gtk.NewBox(gtk.OrientationHorizontal, 0)
		b.line.AddCSSClass(style.StageDivider)
		b.root.Append(b.line)
		return
	case core.ItemRow:
		b.root.AddCSSClass(style.StageRow)
		b.root.SetOrientation(gtk.OrientationHorizontal)
		b.body = b.root
		return
	case core.ItemColumn:
		b.root.SetSpacing(style.Space16)
		b.body = b.root
		return
	case core.ItemCard:
		b.root.AddCSSClass(style.StageBox)
		b.root.SetSpacing(style.Space12)
		b.title = plain("", style.StageItemTitle)
		b.caption = plain("", style.StageCaption)
		wrap(b.title)
		wrap(b.caption)
		b.body = gtk.NewBox(gtk.OrientationVertical, style.Space12)
		b.root.Append(b.title)
		b.root.Append(b.body)
		b.root.Append(b.caption)
		return
	case core.ItemButton:
		b.text = plain("")
		b.text.SetXAlign(0.5)
		cut(b.text, 1)
		b.toned = b.text
		b.button = gtk.NewButton()
		b.button.AddCSSClass(style.StageButton)
		b.button.SetChild(b.text)
		// A click leaves the keys with the view: the next Space is not a second press.
		b.button.SetFocusOnClick(false)
		b.button.ConnectClicked(func() { b.press() })
		b.root.Append(b.button)
		return
	case core.ItemProgress:
		b.meter = newMeter(b.hooks.reduced)
		b.title = b.meter.name
		b.caption = plain("", style.StageCaption)
		wrap(b.caption)
		b.root.Append(b.meter.root)
		b.root.Append(b.caption)
		return
	case core.ItemImage:
		b.image = newImageView(b.hooks.loading)
		b.root.Append(b.image.root)
		b.title = plain("", style.StageItemTitle)
	case core.ItemHeading:
		b.text = plain("", style.StageHeading)
		b.toned = b.text
		b.root.SetMarginTop(style.Space8)
	case core.ItemStat:
		b.text = plain("", style.StageFigure)
		b.toned = b.text
		b.root.SetSpacing(0)
	case core.ItemCode:
		b.title = plain("", style.StageItemTitle)
		b.text = plain("", style.StageCode)
		b.toned = b.text
	default:
		b.title = plain("", style.StageItemTitle)
		b.text = plain("", style.StageText)
		b.toned = b.text
	}
	b.caption = plain("", style.StageCaption)
	if b.item.Kind == core.ItemStat {
		b.title = plain("", style.StageQuiet) // the figure's name, under it
	}
	order := []*gtk.Label{b.title, b.text, b.caption}
	if b.item.Kind == core.ItemStat {
		order = []*gtk.Label{b.text, b.title, b.caption}
	}
	for _, l := range order {
		if l != nil {
			wrap(l)
			b.root.Append(l)
		}
	}
}

// buildCard stacks a picture area over a line with the title and the item's number, which is
// what the user can say to pick it.
func (b *block) buildCard(i int) {
	b.root = gtk.NewBox(gtk.OrientationVertical, 0)
	b.root.AddCSSClass(style.ClassCard)
	b.root.SetHExpand(true)
	b.area = gtk.NewBox(gtk.OrientationVertical, 0)
	b.area.SetOverflow(gtk.OverflowHidden)
	b.area.SetVExpand(true) // beside a taller cell
	switch b.item.Kind {
	case core.ItemRow, core.ItemColumn, core.ItemCard, core.ItemButton, core.ItemProgress:
		b.body = gtk.NewBox(gtk.OrientationVertical, style.Space12)
		b.body.SetMarginStart(style.Space16)
		b.body.SetMarginEnd(style.Space16)
		b.body.SetMarginTop(style.Space16)
		b.body.SetMarginBottom(style.Space8)
		if !holds(b.item.Kind) {
			b.body.SetVAlign(gtk.AlignCenter)
			b.body.SetVExpand(true)
		}
		b.area.Append(b.body)
	case core.ItemImage:
		b.area.AddCSSClass(style.StageThumb)
		b.image = newImageView(false)
		b.image.root.SetVExpand(true)
		b.area.Append(b.image.root)
	default:
		class := style.StageText
		if b.item.Kind == core.ItemStat {
			class = style.StageFigure
		} else if b.item.Kind == core.ItemCode {
			class = style.StageCode
		}
		b.text = plain("", class)
		b.toned = b.text
		b.text.SetMarginStart(style.Space16)
		b.text.SetMarginEnd(style.Space16)
		b.text.SetMarginTop(style.Space16)
		if b.item.Kind == core.ItemStat {
			b.text.SetVExpand(true)
			b.text.SetYAlign(1)
			cut(b.text, 1)
		} else {
			b.text.SetYAlign(0)
			b.text.SetVAlign(gtk.AlignStart)
			cut(b.text, 4) // resized with the card
		}
		b.area.Append(b.text)
	}

	b.title = plain("", style.StageCardTitle)
	b.title.SetHExpand(true)
	cut(b.title, 1)
	number := plain(strconv.Itoa(i), style.StageCaption, style.ClassTabular)
	number.SetVAlign(gtk.AlignBaseline)
	line := gtk.NewBox(gtk.OrientationHorizontal, style.Space8)
	line.Append(b.title)
	line.Append(number)
	b.caption = plain("", style.StageCaption)
	cut(b.caption, 2)
	b.caption.SetVAlign(gtk.AlignStart)
	words := gtk.NewBox(gtk.OrientationVertical, style.Space2)
	words.SetMarginStart(style.Space12)
	words.SetMarginEnd(style.Space12)
	words.SetMarginTop(style.Space8)
	words.SetMarginBottom(style.Space12)
	words.Append(line)
	words.Append(b.caption)
	b.root.Append(b.area)
	b.root.Append(words)
}

// fill puts it, which has the block's kind, into the widgets.
func (b *block) fill(it core.ViewItem) {
	b.fillKids(it)
	old := b.item
	b.item = it
	if same(it, old) {
		return
	}
	b.natural = 0
	if b.meter != nil {
		b.meter.set(it.Value)
	}
	if b.button != nil {
		b.button.SetSensitive(it.ID != "")
		swapClass(b.button, style.ClassPrimary, it.Tone == "accent")
	}
	if it.Kind == core.ItemCard {
		b.root.SetFocusable(it.ID != "")
		swapClass(b.root, style.StagePress, it.ID != "")
	}
	if b.card && b.item.Kind == core.ItemProgress {
		it.Title, it.Caption = "", "" // its part says them
	}
	if b.title != nil {
		if b.card && !spans(it.Kind) {
			setText(b.title, it.Title) // the number keeps its line
		} else {
			setOptional(b.title, it.Title)
		}
	}
	if b.text != nil {
		setText(b.text, prose(it))
	}
	if b.caption != nil {
		setOptional(b.caption, it.Caption)
	}
	if b.toned != nil && old.Tone != it.Tone {
		if c := tones[old.Tone]; c != "" {
			b.toned.RemoveCSSClass(c)
		}
		if c := tones[it.Tone]; c != "" {
			b.toned.AddCSSClass(c)
		}
	}
	if b.image != nil {
		b.image.describe(imageName(it))
		if old.Path != it.Path {
			b.ratio = 0
		}
	}
}

func swapClass(w interface {
	AddCSSClass(string)
	RemoveCSSClass(string)
}, class string, on bool) {
	if on {
		w.AddCSSClass(class)
	} else {
		w.RemoveCSSClass(class)
	}
}

// prose is the text of an item that isn't an image. A heading or a button may come as its title.
func prose(it core.ViewItem) string {
	if (it.Kind == core.ItemHeading || it.Kind == core.ItemButton) && it.Text == "" {
		return it.Title
	}
	return it.Text
}

// imageName is what an image is called when it can't be seen.
func imageName(it core.ViewItem) string {
	if it.Title != "" {
		return it.Title
	}
	return filepath.Base(it.Path)
}

// mark rings the card in focus and says so to assistive technology.
func (b *block) mark(on bool) {
	if b.marked == on {
		return
	}
	b.marked = on
	if on {
		b.root.AddCSSClass(style.StageMarked)
	} else {
		b.root.RemoveCSSClass(style.StageMarked)
	}
}

// size makes b a cell w px wide with a picture area of the usual height, and gives its text the
// lines that fit.
func (b *block) size(w int) {
	h := thumbHeight(w)
	b.w, b.maxH = w, h
	if b.area == nil {
		return
	}
	if b.body != nil {
		b.layoutKids(max(1, w-2*boxInset), h)
	}
	if b.height == h {
		return
	}
	b.height = h
	b.area.SetSizeRequest(-1, h)
	switch b.item.Kind {
	case core.ItemText:
		b.text.SetLines(max(1, (h-style.Space16)/21))
	case core.ItemCode:
		b.text.SetLines(max(1, (h-style.Space16)/18))
	}
}

// sizeImage gives a column's image the height its proportions need. Until they are known it
// holds the room of a common one.
func (b *block) sizeImage() {
	h := b.w * 10 / 16
	if b.ratio > 0 {
		h = int(float64(b.w)/b.ratio + 0.5)
	}
	h = max(1, min(h, b.maxH))
	if p := b.image.shown; p != nil {
		if p.err != nil {
			h = min(h, 160)
		} else if p.small {
			h = min(h, p.h)
		}
	}
	if b.height != h {
		b.height = h
		b.image.root.SetSizeRequest(-1, h)
	}
}

func accessibleLabel(w interface {
	UpdateProperty([]gtk.AccessibleProperty, []coreglib.Value)
}, text string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
}
