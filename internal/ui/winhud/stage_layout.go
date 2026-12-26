package winhud

import (
	"slices"
	"strconv"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// inkKind is what one mark of a view is.
type inkKind uint8

const (
	inkBox   inkKind = iota // a fill, an edge or both
	inkLine                 // one line of text, vertically centred in its box
	inkImage                // the picture of ink.pic
	inkIcon
	inkMeter
)

// ink is one mark, in logical pixels. hot, when over is a hit, is how it looks while the pointer
// is on that hit.
type ink struct {
	kind   inkKind
	box    layout.Rect
	radius int
	top    bool // only the upper corners are round

	fill, edge       style.RGB
	filled           bool
	edgeW            int
	text             string
	face             face
	icon             icon.Icon
	pic              string  // a picture's place, a key of viewLayout.pics
	value            float64 // a meter's, below 0 while the amount is unknown
	over             int     // the hit it belongs to, plus 1; 0 for none
	hotFill, hotEdge style.RGB
}

// hitKind is what pressing a place does.
type hitKind uint8

const (
	hitPick  hitKind = iota // a top-level item: index
	hitPress                // a button or card with an ID
	hitPrev
	hitNext
	hitClose
)

// hit is a place that takes the pointer. The last one under the pointer is the innermost.
type hit struct {
	kind  hitKind
	box   layout.Rect
	index int
	id    string
	path  string // names the place across updates, for the keyboard focus
	up    int    // the hit around it, plus 1; 0 for none
}

// slotted is the room of one picture.
type slotted struct {
	key  string // the place, stable while the item stays where it is
	path string
	box  layout.Rect // all the room, with the picture in its middle
	maxH int
	cell bool
	name string
}

// sheet is laid out content: marks, places to press and pictures, in one coordinate space.
type sheet struct {
	inks []ink
	hits []hit
	pics []slotted
	h    int
}

type sheetMark struct{ inks, hits, pics int }

func (s *sheet) mark() sheetMark { return sheetMark{len(s.inks), len(s.hits), len(s.pics)} }

// shift moves all that was added since m down by dy.
func (s *sheet) shift(m sheetMark, dy int) {
	if dy == 0 {
		return
	}
	for i := m.inks; i < len(s.inks); i++ {
		s.inks[i].box.Y += dy
	}
	for i := m.hits; i < len(s.hits); i++ {
		s.hits[i].box.Y += dy
	}
	for i := m.pics; i < len(s.pics); i++ {
		s.pics[i].box.Y += dy
	}
}

func (s *sheet) cut(m sheetMark) {
	s.inks, s.hits, s.pics = s.inks[:m.inks], s.hits[:m.hits], s.pics[:m.pics]
}

// picShape is what is known of a picture before or after it was read.
type picShape struct {
	ratio  float64 // width over height, 0 until known
	height int     // at most this tall, 0 for any: a small picture, or a word about a missing one
}

// setter lays items out into a sheet.
type setter struct {
	t      *typesetter
	c      viewColors
	out    *sheet
	shape  func(file string) picShape
	numbed bool // top-level items can't be picked
}

// place is where and how an item is laid out.
type place struct {
	x, y, w int
	maxH    int // of an image
	ts      typeScale
	path    string
	up      int  // the hit around it, plus 1
	inRow   bool // beside others: a button fills its part
	flat    bool // on a card already: a second surface needs no fill
}

func (p place) at(y int) place { p.y = y; return p }

// lines sets s as wrapped lines and returns the height.
func (b *setter) lines(s string, f face, col style.RGB, x, y, w, max int, over int, hot style.RGB) int {
	h := 0
	for _, l := range b.t.wrap(s, f, w, max) {
		b.out.inks = append(b.out.inks, ink{
			kind: inkLine, box: layout.Rect{X: x, Y: y + h, W: w, H: f.line()}, text: l, face: f, fill: col, over: over, hotFill: hot,
		})
		h += f.line()
	}
	return h
}

// stack runs blocks below each other with gap between those that have a height.
func stack(y, gap int, blocks ...func(y int) int) int {
	at, any := y, false
	for _, b := range blocks {
		start := at
		if any {
			start += gap
		}
		if h := b(start); h > 0 {
			at, any = start+h, true
		}
	}
	return at - y
}

// item lays out it and returns its height.
func (b *setter) item(it core.ViewItem, p place) int {
	words := p.w
	switch it.Kind {
	case core.ItemHeading, core.ItemText, core.ItemStat:
		words = min(p.w, kit.ColumnMax) // lines no longer than one can follow
	}
	line := func(s string, f face, col style.RGB) func(int) int {
		return func(y int) int { return b.lines(s, f, col, p.x, y, words, 0, 0, col) }
	}
	title, caption := line(it.Title, p.ts.itemTitle(), b.c.text), line(it.Caption, p.ts.caption(), b.c.muted)
	switch it.Kind {
	case core.ItemDivider:
		b.out.inks = append(b.out.inks, ink{kind: inkBox, box: layout.Rect{X: p.x, Y: p.y + style.Space8, W: p.w, H: 1}, fill: b.c.hairline, filled: true})
		return 2*style.Space8 + 1
	case core.ItemRow:
		return b.row(it, p)
	case core.ItemColumn:
		return b.column(it.Items, p, style.Space16)
	case core.ItemCard:
		return b.box(it, p)
	case core.ItemButton:
		return b.button(it, p)
	case core.ItemProgress:
		return stack(p.y, style.Space8, func(y int) int { return b.meter(it, p.at(y)) }, caption)
	case core.ItemImage:
		return stack(p.y, style.Space8, func(y int) int { return b.image(it, p.at(y)) }, title, caption)
	case core.ItemHeading:
		return style.Space8 + stack(p.y+style.Space8, style.Space8, line(kit.Prose(it), p.ts.heading(), b.c.tone(it.Tone)), caption)
	case core.ItemStat:
		return stack(p.y, 0, line(it.Text, p.ts.figure(), b.c.tone(it.Tone)), line(it.Title, p.ts.quiet(), b.c.muted), caption)
	case core.ItemCode:
		return stack(p.y, style.Space8, title, func(y int) int { return b.code(it, p.at(y)) }, caption)
	}
	return stack(p.y, style.Space8, title, line(it.Text, p.ts.text(), b.c.tone(it.Tone)), caption)
}

const (
	codePadX = style.Space16 + 1
	codePadY = style.Space12 + 1
)

func (b *setter) code(it core.ViewItem, p place) int {
	if it.Text == "" {
		return 0
	}
	if p.ts.cell {
		return b.lines(it.Text, p.ts.code(), b.c.tone(it.Tone), p.x, p.y, p.w, 0, 0, b.c.text)
	}
	i := len(b.out.inks)
	b.out.inks = append(b.out.inks, ink{kind: inkBox, radius: style.RadiusLG, fill: b.c.card, filled: true, edge: b.c.hairline, edgeW: 1})
	h := 2*codePadY + b.lines(it.Text, p.ts.code(), b.c.tone(it.Tone), p.x+codePadX, p.y+codePadY, max(1, p.w-2*codePadX), 0, 0, b.c.text)
	b.out.inks[i].box = layout.Rect{X: p.x, Y: p.y, W: p.w, H: h}
	return h
}

// column lays items below each other.
func (b *setter) column(items []core.ViewItem, p place, gap int) int {
	run := make([]func(int) int, len(items))
	for i, k := range items {
		q := p
		q.path, q.inRow = p.path+"."+strconv.Itoa(i), false
		run[i] = func(y int) int { return b.item(k, q.at(y)) }
	}
	return stack(p.y, gap, run...)
}

func (b *setter) row(it core.ViewItem, p place) int {
	if len(it.Items) == 0 {
		return 0
	}
	p.ts.inner = true
	parts := make([]kit.Want, len(it.Items))
	tall := false
	for i, k := range it.Items {
		if parts[i].Weight = kit.Weight(k); parts[i].Weight == 0 {
			parts[i].Natural = b.wide(k, p.ts)
		}
		tall = tall || k.Kind == core.ItemImage || kit.Holds(k.Kind)
	}
	gap := kit.RowGap(it.Items)
	widths, ok := kit.Share(p.w, gap, parts)
	if !ok {
		p.maxH = kit.Folded(p.maxH)
		return b.column(it.Items, p, style.Space16)
	}
	marks, heights, x, h := make([]sheetMark, len(it.Items)), make([]int, len(it.Items)), p.x, 0
	for i, k := range it.Items {
		marks[i] = b.out.mark()
		if k.Kind != core.ItemDivider {
			q := p
			q.x, q.w, q.inRow, q.path = x, widths[i], true, p.path+"."+strconv.Itoa(i)
			heights[i] = b.item(k, q)
			h = max(h, heights[i])
		}
		x += widths[i] + gap
	}
	// What was laid out from the top now finds its place in the height of the tallest.
	x = p.x
	for i, k := range it.Items {
		next := b.out.mark()
		if i+1 < len(it.Items) {
			next = marks[i+1]
		}
		switch {
		case k.Kind == core.ItemDivider:
			b.out.inks = append(b.out.inks, ink{kind: inkBox, box: layout.Rect{X: x, Y: p.y, W: max(1, widths[i]), H: h}, fill: b.c.hairline, filled: true})
		case k.Kind == core.ItemCard:
			b.out.inks[marks[i].inks].box.H = h
			if it := marks[i].hits; k.ID != "" && it < next.hits {
				b.out.hits[it].box.H = h
			}
		case !tall:
			b.lower(marks[i], next, (h-heights[i])/2)
		}
		x += widths[i] + gap
	}
	return h
}

// lower moves what lies between two marks down.
func (b *setter) lower(from, to sheetMark, dy int) {
	part := sheet{inks: b.out.inks[from.inks:to.inks], hits: b.out.hits[from.hits:to.hits], pics: b.out.pics[from.pics:to.pics]}
	part.shift(sheetMark{}, dy)
}

// box is a card a plugin put inside a view: a column on a raised surface.
func (b *setter) box(it core.ViewItem, p place) int {
	i := len(b.out.inks)
	surface := ink{kind: inkBox, radius: style.RadiusLG, fill: b.c.card, filled: !p.flat, edge: b.c.hairline, edgeW: 1}
	j := -1
	if it.ID != "" {
		j = len(b.out.hits)
		b.out.hits = append(b.out.hits, hit{kind: hitPress, id: it.ID, path: p.path, up: p.up})
		p.up = j + 1
		surface.over, surface.hotFill, surface.hotEdge = j+1, b.c.hover, b.c.edge
	}
	b.out.inks = append(b.out.inks, surface)
	q := p
	q.x, q.w, q.ts.inner, q.flat = p.x+kit.BoxInset, max(1, p.w-2*kit.BoxInset), true, true
	h := 2*kit.BoxInset + stack(p.y+kit.BoxInset, style.Space12,
		func(y int) int { return b.lines(it.Title, q.ts.itemTitle(), b.c.text, q.x, y, q.w, 0, 0, b.c.text) },
		func(y int) int { return b.column(it.Items, q.at(y), style.Space12) },
		func(y int) int {
			return b.lines(it.Caption, q.ts.caption(), b.c.muted, q.x, y, q.w, 0, 0, b.c.muted)
		})
	at := layout.Rect{X: p.x, Y: p.y, W: p.w, H: h}
	b.out.inks[i].box = at
	if j >= 0 {
		b.out.hits[j].box = at
	}
	return h
}

// buttonPads are a button's height and the room beside its words.
func buttonPads(ts typeScale) (h, side int) {
	if ts.full {
		return 24 + 2*9 + 2, 18 + 1
	}
	return 20 + 2*7 + 2, 14 + 1
}

func (b *setter) button(it core.ViewItem, p place) int {
	h, side := buttonPads(p.ts)
	f := p.ts.button()
	text := kit.Prose(it)
	w := p.w
	if !p.inRow && p.w > 2*kit.PartMin+style.Space48 {
		w = min(p.w, b.t.width(bounded(text), f)+2*side)
	}
	at := layout.Rect{X: p.x, Y: p.y, W: w, H: h}
	plate := ink{kind: inkBox, box: at, radius: style.RadiusMD, fill: b.c.card, filled: true, edge: b.c.edge, edgeW: 1, hotFill: b.c.hover, hotEdge: b.c.edge}
	col := b.c.tone(it.Tone)
	if it.Tone == "accent" {
		plate.fill, plate.edge, plate.hotFill, plate.hotEdge = b.c.primary, b.c.primary, b.c.primaryHover, b.c.primary
		col = b.c.primaryInk
	}
	over := 0
	if it.ID == "" { // nothing to send: it can't be pressed
		plate.fill, plate.edge, col = mixed(b.c.base, plate.fill, 0.4), mixed(b.c.base, plate.edge, 0.4), mixed(plate.fill, col, 0.4)
	} else {
		b.out.hits = append(b.out.hits, hit{kind: hitPress, box: at, id: it.ID, path: p.path, up: p.up})
		over = len(b.out.hits)
		plate.over = over
	}
	s := b.t.fit(text, f, max(1, w-2*side))
	tw := b.t.width(s, f)
	b.out.inks = append(b.out.inks, plate, ink{
		kind: inkLine, box: layout.Rect{X: p.x + (w-tw)/2, Y: p.y + (h-f.line())/2, W: tw, H: f.line()}, text: s, face: f, fill: col, over: over, hotFill: col,
	})
	return h
}

const meterH = 6

func (b *setter) meter(it core.ViewItem, p place) int {
	h := 0
	if it.Title != "" {
		f, q := p.ts.text(), p.ts.quiet()
		room := p.w
		if it.Value >= 0 {
			amount := strconv.Itoa(int(it.Value*100+0.5)) + "%"
			w := b.t.width(amount, q)
			b.lines(amount, q, b.c.muted, p.x+p.w-w, p.y+(f.line()-q.line())/2, w, 1, 0, b.c.muted)
			room -= w + style.Space8
		}
		h = b.lines(it.Title, f, b.c.text, p.x, p.y, max(1, room), 1, 0, b.c.text) + style.Space8
	}
	b.out.inks = append(b.out.inks, ink{
		kind: inkMeter, box: layout.Rect{X: p.x, Y: p.y + h, W: p.w, H: meterH}, radius: meterH / 2, fill: b.c.hairline, edge: b.c.accent, value: it.Value,
	})
	return h + meterH
}

// image gives a picture the height its proportions need. Until they are known it holds the room
// of a common one.
func (b *setter) image(it core.ViewItem, p place) int {
	s := b.shape(it.Path)
	h := p.w * 10 / 16
	if s.ratio > 0 {
		h = int(float64(p.w)/s.ratio + 0.5)
	}
	h = max(1, min(h, p.maxH))
	if s.height > 0 {
		h = min(h, s.height)
	}
	b.picture(it, p.path, layout.Rect{X: p.x, Y: p.y, W: p.w, H: h}, p.maxH, false)
	return h
}

func (b *setter) picture(it core.ViewItem, path string, at layout.Rect, maxH int, cell bool) {
	b.out.pics = append(b.out.pics, slotted{key: path, path: it.Path, box: at, maxH: maxH, cell: cell, name: kit.ImageName(it)})
	mark := ink{kind: inkImage, box: at, pic: path}
	if cell {
		mark.radius, mark.top = style.RadiusLG-1, true
	}
	b.out.inks = append(b.out.inks, mark)
}

// wide is the width it takes in a row when it asks for no share.
func (b *setter) wide(it core.ViewItem, ts typeScale) int {
	n := 0
	switch it.Kind {
	case core.ItemRow:
		ts.inner = true
		for _, k := range it.Items {
			n += b.wide(k, ts)
		}
		return n + max(0, len(it.Items)-1)*kit.RowGap(it.Items)
	case core.ItemColumn, core.ItemCard:
		ts.inner = ts.inner || it.Kind == core.ItemCard
		for _, k := range it.Items {
			n = max(n, b.wide(k, ts))
		}
		if it.Kind == core.ItemCard {
			n = max(n, b.t.natural(it.Title, ts.itemTitle()), b.t.natural(it.Caption, ts.caption())) + 2*kit.BoxInset
		}
		return n
	case core.ItemDivider:
		return 1
	case core.ItemButton:
		_, side := buttonPads(ts)
		return b.t.width(bounded(kit.Prose(it)), ts.button()) + 2*side
	case core.ItemHeading:
		n = b.t.natural(kit.Prose(it), ts.heading())
	case core.ItemStat:
		n = max(b.t.natural(it.Text, ts.figure()), b.t.natural(it.Title, ts.quiet()))
	case core.ItemCode:
		n = max(b.t.natural(it.Text, ts.code())+2*codePadX, b.t.natural(it.Title, ts.itemTitle()))
	default:
		n = max(b.t.natural(it.Text, ts.text()), b.t.natural(it.Title, ts.itemTitle()))
	}
	return max(1, n, b.t.natural(it.Caption, ts.caption()))
}

// list lays top-level items out as a grid of cards or one column, for a room of width px with pad
// kept free at each side. spans are where each item is, to scroll to it.
func (b *setter) list(items []core.ViewItem, grid bool, width, pad, minCard, marked int, full bool) (spans [][2]int, cols int) {
	room := max(1, width-2*pad)
	spans = make([][2]int, len(items))
	ts := typeScale{full: full}
	y := style.Space4 // the ring of a marked card
	if !grid {
		w := min(room, kit.ColumnMax)
		if slices.ContainsFunc(items, kit.HasRow) {
			w = min(room, kit.WideMax)
		}
		x := (width - w) / 2
		for i, it := range items {
			if i > 0 {
				y += style.Space16
			}
			h := b.top(i, it, func(up int) int {
				return b.item(it, place{x: x, y: y, w: w, maxH: w * kit.ColumnTall, ts: ts, path: strconv.Itoa(i), up: up})
			}, func(h int) layout.Rect { return layout.Rect{X: x, Y: y, W: w, H: h} })
			spans[i] = [2]int{y, y + h}
			y += h
		}
		b.out.h = y + style.Space24
		return spans, 1
	}
	cols, card := kit.Columns(room, kit.LongestRun(items), minCard)
	used := cols*card + (cols-1)*kit.GridGap
	x0 := (width - used) / 2
	cells := kit.Cells(items, cols)
	for i := 0; i < len(items); {
		// One row of the grid: every cell gets the height of the tallest.
		end := i + 1
		for end < len(items) && cells[end].Row == cells[i].Row {
			end++
		}
		if i > 0 {
			y += kit.GridGap
		}
		rowH := 0
		for pass := range 2 {
			from, uneven := b.out.mark(), false
			tallest := 0
			for j := i; j < end; j++ {
				it, c := items[j], cells[j]
				x := x0 + c.Col*(card+kit.GridGap)
				var h int
				if kit.Spans(it.Kind) {
					h = b.top(j, it, func(up int) int {
						return b.item(it, place{x: x, y: y, w: used, maxH: used, ts: ts, path: strconv.Itoa(j), up: up})
					}, func(h int) layout.Rect { return layout.Rect{X: x, Y: y, W: used, H: h} })
				} else {
					h = b.top(j, it, func(up int) int {
						return b.cell(it, j, layout.Rect{X: x, Y: y, W: card, H: rowH}, full, up, j+1 == marked)
					}, func(h int) layout.Rect { return layout.Rect{X: x, Y: y, W: card, H: h} })
				}
				uneven = uneven || j > i && h != tallest
				tallest = max(tallest, h)
			}
			rowH = tallest
			if pass == 0 && uneven {
				b.out.cut(from)
				continue
			}
			break
		}
		for j := i; j < end; j++ {
			spans[j] = [2]int{y, y + rowH}
		}
		y += rowH
		i = end
	}
	b.out.h = y + style.Space24
	return spans, cols
}

// top puts the hit of a top-level item under what draw lays out.
func (b *setter) top(i int, _ core.ViewItem, draw func(up int) int, at func(h int) layout.Rect) int {
	if b.numbed {
		return draw(0)
	}
	j := len(b.out.hits)
	b.out.hits = append(b.out.hits, hit{kind: hitPick, index: i + 1})
	h := draw(j + 1)
	b.out.hits[j].box = at(h)
	return h
}

// cell is a card of a grid: a picture area over a line with the title and the item's number,
// which is what the user can say to pick it. at.H is the least height.
func (b *setter) cell(it core.ViewItem, i int, at layout.Rect, full bool, up int, marked bool) int {
	ts := typeScale{full: full, cell: true}
	plate := len(b.out.inks)
	pressed := it.Kind == core.ItemCard && it.ID != ""
	if pressed {
		b.out.hits = append(b.out.hits, hit{kind: hitPress, id: it.ID, path: strconv.Itoa(i), up: up})
		up = len(b.out.hits)
	}
	press := up - 1
	surface := ink{kind: inkBox, radius: style.RadiusLG, fill: b.c.card, filled: true, edge: b.c.hairline, edgeW: 1, over: up, hotFill: b.c.hover, hotEdge: b.c.hairline}
	if pressed {
		surface.hotEdge = b.c.edge
	}
	if marked {
		surface.edge, surface.hotEdge = b.c.accent, b.c.accent
	}
	b.out.inks = append(b.out.inks, surface)

	// The words under the picture area, whose height decides how much of a stretched card is left.
	title, caption := it.Title, it.Caption
	if it.Kind == core.ItemProgress {
		title, caption = "", "" // its part says them
	}
	small := ts.caption()
	small.digits = true
	const side = style.Space12
	inner := max(1, at.W-2*side)
	capH := len(b.t.wrap(caption, ts.caption(), inner, 2)) * ts.caption().line()
	wordsH := style.Space8 + cardTitle.line() + style.Space12
	if capH > 0 {
		wordsH += style.Space2 + capH
	}

	thumb := kit.ThumbHeight(at.W)
	area := max(thumb, at.H-wordsH)
	x, w := at.X+style.Space16, max(1, at.W-2*style.Space16)
	switch it.Kind {
	case core.ItemImage:
		b.out.inks = append(b.out.inks, ink{kind: inkBox, box: layout.Rect{X: at.X + 1, Y: at.Y + 1, W: at.W - 2, H: area - 1}, radius: style.RadiusLG - 1, top: true, fill: b.c.base, filled: true})
		b.picture(it, strconv.Itoa(i), layout.Rect{X: at.X + 1, Y: at.Y + 1, W: at.W - 2, H: area - 1}, thumb, true)
	case core.ItemRow, core.ItemColumn, core.ItemCard, core.ItemButton, core.ItemProgress:
		m := b.out.mark()
		p := place{x: at.X + kit.BoxInset, y: at.Y + style.Space16, w: max(1, at.W-2*kit.BoxInset), maxH: thumb, ts: ts, path: strconv.Itoa(i), up: up, flat: true}
		var h int
		switch it.Kind {
		case core.ItemRow:
			h = b.row(it, p)
		case core.ItemColumn, core.ItemCard:
			h = b.column(it.Items, p, style.Space12)
		default:
			p.path += ".0"
			h = b.item(it, p)
			b.out.shift(m, max(0, (area-style.Space16-style.Space8-h)/2))
		}
		area = max(area, style.Space16+h+style.Space8)
	case core.ItemStat:
		f := ts.figure()
		b.lines(b.t.fit(it.Text, f, w), f, b.c.tone(it.Tone), x, at.Y+area-f.line(), w, 1, 0, b.c.text)
	case core.ItemCode:
		f := ts.code()
		b.lines(it.Text, f, b.c.tone(it.Tone), x, at.Y+style.Space16, w, max(1, (area-style.Space16)/f.line()), 0, b.c.text)
	default:
		f := ts.text()
		b.lines(it.Text, f, b.c.tone(it.Tone), x, at.Y+style.Space16, w, max(1, (area-style.Space16)/f.line()), 0, b.c.text)
	}

	y := at.Y + area + style.Space8
	number := strconv.Itoa(i + 1)
	nw := b.t.width(number, small)
	b.lines(number, small, b.c.muted, at.X+at.W-side-nw, y+(cardTitle.line()-small.line())/2, nw, 1, up, b.c.text)
	b.lines(title, cardTitle, b.c.text, at.X+side, y, max(1, inner-nw-style.Space8), 1, 0, b.c.text)
	b.lines(caption, ts.caption(), b.c.muted, at.X+side, y+cardTitle.line()+style.Space2, inner, 2, up, b.c.text)

	h := area + wordsH
	whole := layout.Rect{X: at.X, Y: at.Y, W: at.W, H: h}
	b.out.inks[plate].box = whole
	if pressed {
		b.out.hits[press].box = whole
	}
	if marked { // a ring outside the card, so the picture keeps its size
		b.out.inks = append(b.out.inks, ink{kind: inkBox, box: grow(whole, 3), radius: style.RadiusLG + 3, edge: b.c.accent, edgeW: 3})
	}
	return h
}
