package winhud

import (
	"strings"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The reply is read as on Linux: three lines, more after Expand, and the rest by scrolling. Text
// is selected with the mouse. The capsule never has the keyboard, so nothing could press Ctrl+C
// in it: a Copy button takes the selection, or the whole reply without one.

const (
	// barW is the scrollbar's width, in the capsule's inset beside the text.
	barW = style.Space4
	// barMin keeps the thumb of a very long reply big enough to grab.
	barMin = style.Space16
	// wheelLines is what one notch scrolls.
	wheelLines = 3
)

// replyLine is one drawn line: the bytes of the reply it shows, and what is drawn for them, one
// character for each of theirs.
type replyLine struct {
	from, to int
	s        string
	cont     bool // a soft break: the source has no line break before it
	odd      bool // one cluster wider than the line, drawn as "…"
}

// replyText breaks a reply into lines of one width, only as far as asked for, so a long reply
// costs what is read of it. Line breaks and indentation stay; other whitespace is a space each.
type replyText struct {
	src   string
	w     int
	lines []replyLine
	next  int  // where the next line starts
	cont  bool // the next line continues the last
	done  bool // no line is left

	rs []rune
	at []int // the offset after each of rs
}

// set takes the reply for lines of w pixels and reports whether it is the last one, possibly
// with more at its end. A stream only appends, and then just the last lines are broken again.
func (t *replyText) set(src string, w int) (same bool) {
	same = strings.HasPrefix(src, t.src)
	switch {
	case same && w == t.w && len(src) == len(t.src):
		return true
	case same && w == t.w && len(t.lines) > 1:
		// The last line can go on, and even fit where it did not: a character may join its first.
		t.src = src
		keep := len(t.lines) - 2
		t.next, t.cont, t.done = t.lines[keep].from, t.lines[keep].cont, false
		t.lines = t.lines[:keep]
	default:
		*t = replyText{src: src, w: w, lines: t.lines[:0], next: skipSpace(src, 0), rs: t.rs, at: t.at}
	}
	return same
}

// need breaks lines until there are n or the reply ends, and reports how many there are.
func (t *replyText) need(n int, m Measurer) int {
	for len(t.lines) < n && !t.done {
		t.add(m)
	}
	return len(t.lines)
}

func (t *replyText) add(m Measurer) {
	if t.w <= 0 || skipSpace(t.src, t.next) == len(t.src) {
		t.done = true // blank lines at the end show nothing
		return
	}
	full := t.fill()
	piece, n, ok := fitPrefix(t.rs, FontBody, t.w, true, full, m)
	l := replyLine{from: t.next, to: t.next, s: piece, cont: t.cont, odd: !ok}
	if n > 0 {
		l.to = t.at[n-1]
	}
	if ok {
		if k := utf8.RuneCountInString(piece); k == 0 {
			l.to = l.from
		} else {
			l.to = t.at[k-1]
		}
	}
	t.lines = append(t.lines, l)
	i := t.next
	if n > 0 {
		i = t.at[n-1]
	}
	if t.cont = n < len(t.rs) || full; t.cont {
		// The spaces at a soft break are not drawn on either line.
		for i < len(t.src) && !lineEnd(t.src, i) {
			r, size := utf8.DecodeRuneInString(t.src[i:])
			if !isSpace(r) {
				t.next = i
				return
			}
			i += size
		}
	}
	t.cont = false
	if crlf(t.src, i) {
		i++
	}
	t.next = min(i+1, len(t.src))
}

// fill reads the source line at next into rs, and reports whether it goes on past them.
func (t *replyText) fill() (full bool) {
	t.rs, t.at = t.rs[:0], t.at[:0]
	for i := t.next; i < len(t.src) && !lineEnd(t.src, i); {
		if len(t.rs) == lineRunes {
			return true
		}
		r, size := utf8.DecodeRuneInString(t.src[i:])
		switch i += size; {
		case isSpace(r):
			r = ' '
		case unsafeRune(r, size):
			r = utf8.RuneError
		}
		t.rs, t.at = append(t.rs, r), append(t.at, i)
	}
	return false
}

func lineEnd(s string, i int) bool { return s[i] == '\n' || crlf(s, i) }

// total is how many lines there are, estimated from those already broken until all are.
func (t *replyText) total() int {
	n := len(t.lines)
	if t.done || n == 0 || t.next <= 0 {
		return n
	}
	left := len(t.src) - t.next
	return n + max(1, (left*n+t.next-1)/t.next)
}

// x is how far into line l the byte at off is drawn.
func (t *replyText) x(l *replyLine, off int, m Measurer) int {
	switch {
	case off <= l.from:
		return 0
	case off >= l.to || l.odd:
		return m.Advance(l.s, FontBody)
	}
	rs := []rune(l.s)
	return m.Advance(string(rs[:min(len(rs), utf8.RuneCountInString(t.src[l.from:off]))]), FontBody)
}

// offset is the byte nearest to x on line l, never inside a cluster.
func (t *replyText) offset(l *replyLine, x int, m Measurer) int {
	if l.odd {
		if x*2 > m.Advance(l.s, FontBody) {
			return l.to
		}
		return l.from
	}
	rs := []rune(l.s)
	width := func(k int) int { return m.Advance(string(rs[:k]), FontBody) }
	k := largest(len(rs), func(k int) bool { return width(k) <= x })
	for !clusterCut(rs, k) {
		k--
	}
	after := k + 1
	for after < len(rs) && !clusterCut(rs, after) {
		after++
	}
	if after <= len(rs) && x-width(k) > width(after)-x {
		k = after
	}
	off := l.from
	for range k {
		_, size := utf8.DecodeRuneInString(t.src[off:])
		off += size
	}
	return off
}

// copyResult is what became of the last press on Copy.
type copyResult uint8

const (
	copyNone copyResult = iota
	copyDone
	copyFailed
)

// replyReader is how far the reply on screen was read: what is scrolled to and selected. Whether
// it is expanded is the model's.
type replyReader struct {
	conv string
	turn int
	text replyText

	top          int // the first line shown
	anchor, head int // the selection's ends in the reply, equal for none
	dragging     bool
	offered      bool // its buttons are shown; a drag changes nothing about that
	copied       copyResult

	// Where the last frame has it.
	card  layout.Rect
	shown int
	thumb layout.Rect // empty when everything shows
}

// bind follows the view. Another turn or another text starts over.
func (r *replyReader) bind(v hudmodel.View, reply string, w int) {
	if reply == "" || v.Conversation != r.conv || v.Turn != r.turn {
		*r = replyReader{conv: v.Conversation, turn: v.Turn, text: r.text}
		r.text.set("", w)
	}
	r.card, r.thumb, r.shown = layout.Rect{}, layout.Rect{}, 0
	n := len(r.text.src)
	if !r.text.set(reply, w) {
		r.top, r.anchor, r.head, r.dragging = 0, 0, 0, false
	}
	if len(r.text.src) != n {
		r.copied = copyNone
	}
}

func (r *replyReader) selected() bool { return r.anchor != r.head }

// copyText is what Copy takes: the reply's own text, whatever was drawn for it.
func (r *replyReader) copyText() string {
	if !r.selected() {
		return r.text.src
	}
	return r.text.src[min(r.anchor, r.head):max(r.anchor, r.head)]
}

// place draws the reply from y in at most room pixels, its last gap included, and returns the y
// below it. free is where a row's buttons may end at the left, 0 when the row is all theirs and
// they go to the right, as on Linux; still is a page of a decision, which shows the start of the
// reply and nothing to press.
func (r *replyReader) place(f *Frame, s layout.Scene, y, room, free int, still bool, m Measurer) int {
	lh, inner := FontBody.Spec().Line, f.W-2*padX
	limit := layout.ReplyLines
	if s.Expanded && !still {
		limit = layout.ReplyOpen / lh
	}
	lines := min(limit, (room-gap)/lh)
	if lines < 1 || r.text.need(lines+1, m) == 0 {
		return y
	}
	row, lines := replyRow(r.controls(s, m), lines, min(limit, (room-gap-buttonH-gap)/lh), inner, free, still)
	if still {
		r.top = 0
	}
	r.top = max(0, min(r.top, r.text.need(r.top+lines+1, m)-lines))
	r.shown = min(lines, len(r.text.lines)-r.top)
	h := r.shown * lh
	if !still {
		r.card = layout.Rect{X: padX, Y: y, W: f.W - padX - layout.Border, H: h}
		f.Reply = r.card
	}
	a, b := min(r.anchor, r.head), max(r.anchor, r.head)
	for i := range r.shown {
		l := &r.text.lines[r.top+i]
		box := layout.Rect{X: padX, Y: y + i*lh, W: inner, H: lh}
		if x0, x1 := r.text.x(l, a, m), r.text.x(l, b, m); x1 > x0 {
			f.Fills = append(f.Fills, Fill{Box: layout.Rect{X: padX + x0, Y: box.Y, W: x1 - x0, H: lh}, Color: style.HUDSelected})
		}
		str := l.s
		if still && i == r.shown-1 && len(r.text.lines) > r.shown {
			str = fitEnd(str+ellipsis, FontBody, inner, m)
		}
		if str != "" {
			f.Texts = append(f.Texts, Text{S: str, Font: FontBody, Color: style.HUDLabel, Box: box})
		}
	}
	if total := r.text.total(); !still && total > r.shown {
		th := min(h, max(barMin, h*r.shown/total))
		r.thumb = layout.Rect{X: f.W - padX + (padX-barW)/2, Y: y + (h-th)*min(r.top, total-r.shown)/(total-r.shown), W: barW, H: th}
		f.Fills = append(f.Fills, Fill{Box: r.thumb, Radius: barW / 2, Color: style.HUDMuted})
	}
	y += h + gap
	if len(row) == 0 {
		return y
	}
	if free > 0 {
		x := padX
		for i := range row {
			placeButton(&row[i], x, y)
			x += row[i].Box.W + gap
		}
	} else {
		placeRight(row, f.W-padX, y)
	}
	f.Buttons = append(f.Buttons, row...)
	return y + buttonH + gap
}

// replyRow is which of a reply's buttons are drawn under it, and with how many lines: lines without
// any, beside with them. A question's page has none, however much room it leaves: they would be
// beside Previous and Next, and come and go from page to page. Neither do they show where they
// would reach into the answers' columns, which start at free, or leave no line of the text.
func replyRow(row []Button, lines, beside, inner, free int, still bool) ([]Button, int) {
	w := buttonsWidth(row)
	if still || len(row) == 0 || w > inner || free > 0 && padX+w+gap > free || beside < 1 {
		return nil, lines
	}
	return row, beside
}

// controls are Copy and Expand. A short reply has neither until some of it is selected.
func (r *replyReader) controls(s layout.Scene, m Measurer) []Button {
	long := r.text.need(layout.ReplyLines+1, m) > layout.ReplyLines
	if !r.dragging {
		r.offered = r.selected()
	}
	if !long && !r.offered {
		return nil
	}
	label := copybook.HUDCopy
	switch r.copied {
	case copyDone:
		label = copybook.HUDCopied
	case copyFailed:
		label = copybook.HUDCopyFailed
	}
	c := newButton(Target{Action: ActionCopy}, copybook.Text(label), false, m)
	// As wide as its longest label, so the answer to a press moves nothing.
	for _, k := range []copybook.Key{copybook.HUDCopy, copybook.HUDCopied, copybook.HUDCopyFailed} {
		c.Box.W = max(c.Box.W, m.Advance(copybook.Text(k), FontLabel)+2*buttonPadX)
	}
	row := []Button{*c}
	if long {
		label := copybook.HUDExpand
		if s.Expanded {
			label = copybook.HUDCollapse
		}
		row = append(row, *newButton(Target{Action: ActionExpand}, copybook.Text(label), false, m))
	}
	return row
}

// scroll moves n lines down, or up.
func (r *replyReader) scroll(n int, m Measurer) bool {
	if r.shown == 0 || r.thumb.Empty() {
		return false
	}
	to := max(0, r.top+n)
	to = max(0, min(to, r.text.need(to+r.shown, m)-r.shown))
	moved := to != r.top
	r.top = to
	return moved
}

// onBar reports whether a press at x is for the scrollbar.
func (r *replyReader) onBar(x int) bool {
	return !r.thumb.Empty() && x >= r.card.X+r.card.W-padX+layout.Border
}

// toBar scrolls so that the thumb's top is at y, as near as whole lines allow.
func (r *replyReader) toBar(y int, m Measurer) bool {
	track, total := r.card.H-r.thumb.H, r.text.total()
	if track <= 0 {
		return false
	}
	at := max(0, min(y-r.card.Y, track))
	return r.scroll((at*(total-r.shown)+track/2)/track-r.top, m)
}

// point puts an end of the selection at (x, y), both ends when it begins there.
func (r *replyReader) point(x, y int, begin bool, m Measurer) bool {
	if r.shown == 0 {
		return false
	}
	lh := FontBody.Spec().Line
	i := max(0, min((y-r.card.Y)/lh, r.shown-1))
	off := r.text.offset(&r.text.lines[r.top+i], x-r.card.X, m)
	a, h := r.anchor, r.head
	if r.head = off; begin {
		r.anchor = off
	}
	if a == r.anchor && h == r.head && r.dragging {
		return false
	}
	r.dragging, r.copied = true, copyNone
	return true
}
