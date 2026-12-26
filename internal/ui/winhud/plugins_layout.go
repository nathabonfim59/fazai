package winhud

import (
	"strings"

	"github.com/nathabonfim59/fazai/internal/ui/plugins"
)

// The plugins window's layout, apart from the system: lines of controls under each other, in a
// column that scrolls. Lengths are logical pixels scaled to the window's DPI.

const (
	plugMargin  = 16
	plugIndent  = 20 // what belongs to a plugin, under its name
	plugGap     = 8
	plugPad     = 24 // a button's text to its edges, together
	plugFlatPad = 16
	plugButtonW = 72
	plugMark    = 24 // a check or radio's mark and the gap after it
	plugCtlH    = 26
	plugMarkH   = 20
	plugMinFill = 110 // a label narrower than this gets a line of its own
	plugRows    = 6   // of an open list, before it scrolls

	plugWidth, plugHeight       = 520, 620
	plugMinWidth, plugMinHeight = 380, 320
)

// textSize is the size of text in a control's font, on one line or wrapped to width when that is
// above 0.
type textSize func(k plugins.Kind, text string, width int) (w, h int)

// plugMetrics is what the layout needs to know of the system.
type plugMetrics struct {
	sc         scale
	line, item int // the height of a line of text and of a list's row
	size       textSize
}

// laid is where a control goes and what it shows there.
type laid struct {
	r    pxRect
	text string
}

const (
	markClosed = "▸ "
	markOpen   = "▾ "
	markMenu   = " ▾"
)

// layoutLines places the controls of lines, in their order, in a column w wide. content is the
// column's height.
func layoutLines(lines []plugins.Line, w int, m plugMetrics) (out []laid, content int) {
	dev := m.sc.dev
	y := dev(plugMargin) / 2
	for _, l := range lines {
		y += dev(l.Gap)
		x0 := dev(plugMargin)
		if l.Inside {
			x0 += dev(plugIndent)
		}
		var row []laid
		row, y = m.layoutLine(l.Items, x0, y, max(1, w-dev(plugMargin)-x0))
		out = append(out, row...)
	}
	return out, y + dev(plugMargin)
}

func (m plugMetrics) layoutLine(items []plugins.Control, x0, y0, room int) ([]laid, int) {
	gap := m.sc.dev(plugGap)
	fill, others := -1, 0
	width := make([]int, len(items))
	for i, c := range items {
		if c.Fill && fill < 0 {
			fill = i
			continue
		}
		width[i] = min(m.natural(c), room)
		others += width[i] + gap
	}
	if fill >= 0 {
		need := min(m.natural(items[fill]), m.sc.dev(plugMinFill))
		if left := room - others; left >= need || len(items) == 1 {
			width[fill] = max(1, left)
			return m.row(items, width, x0, y0)
		}
		// No room beside it: the text first, then the rest under it.
		out, y := m.row(items[fill:fill+1], []int{room}, x0, y0)
		rest := append(append([]plugins.Control{}, items[:fill]...), items[fill+1:]...)
		under, y := m.layoutLine(rest, x0, y, room)
		return append(append(append([]laid{}, under[:fill]...), out...), under[fill:]...), y
	}
	var out []laid
	for len(items) > 0 {
		n, used := 0, 0
		for n < len(items) && (n == 0 || used+gap+width[n] <= room) {
			if n > 0 {
				used += gap
			}
			used += width[n]
			n++
		}
		var part []laid
		part, y0 = m.row(items[:n], width[:n], x0, y0)
		out = append(out, part...)
		items, width = items[n:], width[n:]
	}
	return out, y0
}

// row places controls side by side, centred on each other unless one of them has many lines.
func (m plugMetrics) row(items []plugins.Control, width []int, x, y int) ([]laid, int) {
	out := make([]laid, len(items))
	tall := 0
	for i, c := range items {
		text, h := m.fit(c, width[i])
		out[i] = laid{pxRect{x, y, x + width[i], y + h}, text}
		x += width[i] + m.sc.dev(plugGap)
		tall = max(tall, h)
	}
	if tall <= max(2*m.line, m.sc.dev(plugCtlH)) {
		for i := range out {
			d := (tall - out[i].r.h()) / 2
			out[i].r.y0, out[i].r.y1 = out[i].r.y0+d, out[i].r.y1+d
		}
	}
	return out, y + tall
}

// natural is the width a control takes when it can.
func (m plugMetrics) natural(c plugins.Control) int {
	if c.Width > 0 {
		return m.sc.dev(c.Width)
	}
	if c.Text == "" {
		return 0
	}
	w, _ := m.size(c.Kind, c.Text, 0)
	switch c.Kind {
	case plugins.KindButton:
		return max(m.sc.dev(plugButtonW), w+m.sc.dev(plugPad))
	case plugins.KindQuiet:
		return w + m.sc.dev(plugFlatPad)
	case plugins.KindCheck, plugins.KindRadio:
		return w + m.sc.dev(plugMark)
	}
	return w
}

// fit is what a control shows at a width, and how high it then is.
func (m plugMetrics) fit(c plugins.Control, w int) (string, int) {
	high := max(m.sc.dev(plugCtlH), m.line+m.sc.dev(plugGap))
	switch c.Kind {
	case plugins.KindRule:
		return "", 2
	case plugins.KindRow:
		mark := markClosed
		if c.On {
			mark = markOpen
		}
		return m.cut(c.Kind, mark+c.Text, "", w-m.sc.dev(plugFlatPad)), high
	case plugins.KindButton:
		if c.OneLine {
			return m.cut(c.Kind, c.Text, markMenu, w-m.sc.dev(plugPad)), high
		}
		return c.Text, high
	case plugins.KindQuiet, plugins.KindField, plugins.KindSlider:
		return c.Text, high
	case plugins.KindList:
		return "", min(max(len(c.Rows), 1), plugRows)*m.item + m.sc.dev(4)
	case plugins.KindCheck, plugins.KindRadio:
		text := m.wrap(c, w-m.sc.dev(plugMark))
		_, h := m.size(c.Kind, text, max(1, w-m.sc.dev(plugMark)))
		return text, max(h, m.sc.dev(plugMarkH))
	}
	if c.Text == "" {
		return "", 0
	}
	if c.OneLine {
		return m.cut(c.Kind, c.Text, "", w), m.line
	}
	text := m.wrap(c, w)
	_, h := m.size(c.Kind, text, w)
	return text, max(h, m.line)
}

// wrap breaks the paths in c's text for a width of w.
func (m plugMetrics) wrap(c plugins.Control, w int) string {
	return wrapPaths(c.Text, max(1, w), func(s string) int {
		tw, _ := m.size(c.Kind, s, 0)
		return tw
	})
}

// cut is text and end on one line of w, losing the end of text to "…" when it is too long.
func (m plugMetrics) cut(k plugins.Kind, text, end string, w int) string {
	fits := func(s string) bool {
		tw, _ := m.size(k, s+end, 0)
		return tw <= w
	}
	if fits(text) {
		return text + end
	}
	runes := []rune(text)
	lo, hi := 0, len(runes) // lo fits or is all there is
	for lo+1 < hi {
		if mid := (lo + hi) / 2; fits(string(runes[:mid]) + "…") {
			lo = mid
		} else {
			hi = mid
		}
	}
	return strings.TrimRight(string(runes[:lo]), " ") + "…" + end
}
