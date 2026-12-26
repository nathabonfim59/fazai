package winhud

import (
	"math"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The look of fazai's native windows on Windows, apart from Windows: which one applies and its
// colours by role. macOS has roles of its own (NSColor's semantic colours); see cocoa.Theme.

// look is how a native window is drawn.
type look uint8

const (
	lookLight look = iota
	lookDark
	// lookContrast is the user's high contrast theme. Its colours are the system's, whatever
	// Theme says, and the controls draw themselves.
	lookContrast
)

// systemLook is what the system says about appearance.
type systemLook struct{ light, contrast bool }

// lookFor is a window's look under a saved theme.
func lookFor(t core.Theme, sys systemLook) look {
	switch {
	case sys.contrast:
		return lookContrast
	case t == core.ThemeLight, t != core.ThemeDark && sys.light:
		return lookLight
	}
	return lookDark
}

// roles are a look's colours. Text, muted, link, warn and bad are read on window, face and down;
// fieldText and muted on field.
type roles struct {
	window style.RGB // behind everything
	field  style.RGB // inside edits and lists
	face   style.RGB // a button
	hover  style.RGB // a button under the pointer
	down   style.RGB // a button held down

	text      style.RGB
	fieldText style.RGB
	muted     style.RGB // explains the text beside it
	disabled  style.RGB
	link      style.RGB
	underline bool // links are underlined: their colour alone doesn't tell them
	warn      style.RGB
	bad       style.RGB

	line     style.RGB // separates; decoration
	edge     style.RGB // outlines a field, a box or a button
	accent   style.RGB // what is on, and the focus
	onAccent style.RGB // the mark on accent
	thumb    style.RGB // of a scroll bar, on window
}

var (
	// The light window is Windows' own: its controls draw themselves on these.
	lightRoles = roles{
		window: style.RGB{R: 0xf0, G: 0xf0, B: 0xf0},
		field:  style.RGB{R: 0xff, G: 0xff, B: 0xff},
		face:   style.RGB{R: 0xf0, G: 0xf0, B: 0xf0},
		hover:  style.RGB{R: 0xe8, G: 0xe8, B: 0xe8},
		down:   style.RGB{R: 0xe3, G: 0xe3, B: 0xe3},

		text:      style.RGB{},
		fieldText: style.RGB{},
		muted:     style.RGB{R: 0x5a, G: 0x5a, B: 0x5a},
		disabled:  style.RGB{R: 0x6d, G: 0x6d, B: 0x6d},
		link:      style.RGB{R: 0x00, G: 0x5f, B: 0xb8},
		warn:      style.RGB{R: 0x8a, G: 0x4f, B: 0x00},
		bad:       style.RGB{R: 0xb8, G: 0x26, B: 0x18},

		line:     style.RGB{R: 0xd0, G: 0xd0, B: 0xd0},
		edge:     style.RGB{R: 0x7a, G: 0x7a, B: 0x7a},
		accent:   style.RGB{R: 0x00, G: 0x5f, B: 0xb8},
		onAccent: style.RGB{R: 0xff, G: 0xff, B: 0xff},
		thumb:    style.RGB{R: 0x80, G: 0x80, B: 0x80},
	}
	darkRoles = roles{
		window: style.Dark.Panel,
		field:  style.Dark.Base,
		face:   style.Dark.Button,
		hover:  style.Dark.Selected,
		down:   style.Dark.Hover,

		text:      style.Dark.Text,
		fieldText: style.Dark.Text,
		muted:     style.Dark.Muted,
		disabled:  style.RGB{R: 0x86, G: 0x86, B: 0x86},
		link:      style.RGB{R: 0x86, G: 0xa8, B: 0xff},
		warn:      style.Dark.Warn,
		bad:       style.Dark.Bad,

		line:     style.Dark.ButtonEdge,
		edge:     style.Dark.ChipEdge,
		accent:   style.HUDFocus,
		onAccent: style.HUDPrimaryHover,
		thumb:    style.Dark.ChipEdge,
	}
)

// readableLinks gives links the plain text's colour and an underline where their own can't be read.
// The system's link colour is made for its window colour, and fazai's windows have a button's.
func (r roles) readableLinks() roles {
	if min(ratio(r.link, r.window), ratio(r.link, r.down)) < 4.5 {
		r.link, r.underline = r.text, true
	}
	return r
}

// ratio is the contrast of two colours as WCAG has it, 1 to 21.
func ratio(a, b style.RGB) float64 {
	light := func(c style.RGB) float64 {
		part := func(v uint8) float64 {
			f := float64(v) / 255
			if f <= 0.04045 {
				return f / 12.92
			}
			return math.Pow((f+0.055)/1.055, 2.4)
		}
		return 0.2126*part(c.R) + 0.7152*part(c.G) + 0.0722*part(c.B)
	}
	x, y := light(a), light(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// barView is what a scroll bar shows: page of all units, from pos.
type barView struct{ all, page, pos int }

func (b barView) needed() bool { return b.page > 0 && b.all > b.page }

// thumb is where the bar's thumb lies on a track, never shorter than least.
func (b barView) thumb(track, least int) (at, size int) {
	if !b.needed() || track <= 0 {
		return 0, 0
	}
	size = min(track, max(least, track*b.page/b.all))
	return (track - size) * min(max(b.pos, 0), b.all-b.page) / (b.all - b.page), size
}

// posAt is the position that puts the thumb at a place on the track.
func (b barView) posAt(track, least, at int) int {
	_, size := b.thumb(track, least)
	free := track - size
	if free <= 0 {
		return 0
	}
	at = min(max(at, 0), free)
	return (at*(b.all-b.page) + free/2) / free
}

// buttonState is what a button drawn by fazai shows.
type buttonState struct {
	hot, down, disabled, focus bool
	main                       bool // the one Return presses
}

// paintButton draws a push button without its text over all of c.
func (r *roles) paintButton(c *canvas, sc scale, s buttonState) {
	c.fillRoundRect(c.bounds(), 0, opaque(r.window))
	fill, edge := r.face, r.line
	switch {
	case s.disabled:
	case s.down:
		fill = r.down
	case s.hot:
		fill = r.hover
	}
	if s.main && !s.disabled {
		edge = r.edge
	}
	rad, w := float64(sc.dev(4)), float64(max(1, sc.dev(1)))
	if s.focus {
		edge, w = r.accent, float64(sc.dev(2))
	}
	c.fillRoundRect(c.bounds(), rad, opaque(fill))
	c.strokeInside(c.bounds(), rad, w, opaque(edge))
}

// paintMark draws a checkbox or a radio, on or off, over all of c.
func (r *roles) paintMark(c *canvas, sc scale, radio, on bool, s buttonState) {
	c.fillRoundRect(c.bounds(), 0, opaque(r.window))
	b, w := c.bounds(), float64(max(1, sc.dev(1)))
	rad := float64(sc.dev(3))
	if radio {
		rad = float64(b.w()) / 2
	}
	fill, edge, mark := r.field, r.edge, r.onAccent
	switch {
	case on && s.disabled:
		fill, edge, mark = r.line, r.line, r.disabled
	case on:
		fill, edge = r.accent, r.accent
	case s.disabled:
		fill, edge = r.window, r.line
	case s.down:
		fill = r.down
	case s.hot:
		fill = r.hover
	}
	c.fillRoundRect(b, rad, opaque(fill))
	c.strokeInside(b, rad, w, opaque(edge))
	if !on {
		return
	}
	if radio {
		in := b.w() * 3 / 10
		c.fillDisc(float64(b.x0+b.x1)/2, float64(b.y0+b.y1)/2, float64(min(b.w(), b.h()))/2-float64(in), opaque(mark))
		return
	}
	size := float64(b.w())
	tail := [4]float64{0.43 * size, 0.71 * size, 0.77 * size, 0.31 * size}
	strokeShape(c, arrowLine{[maxSpans][4]float64{{0.24 * size, 0.52 * size, 0.43 * size, 0.71 * size}, tail, tail}},
		0.12*size, opaque(mark))
}
