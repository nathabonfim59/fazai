package winhud

import (
	"fmt"
	"strings"

	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Type for plugin views. The HUD has five fixed roles; a view needs a dozen, larger where it is
// read from a chair.

// face is one font of a view, its size in logical pixels.
type face struct {
	size, weight int
	mono         bool
	digits       bool // every digit equally wide, for numbers that change in place
}

// line is the height of one line of text. Text to read gets more air than a label.
func (f face) line() int {
	switch {
	case f.size >= 22:
		return f.size + f.size/4
	case f.size >= 18 && f.weight >= 600:
		return f.size + f.size/3
	}
	return f.size + f.size/2
}

// faces draws one monitor scale's fonts. It belongs to the UI thread.
type faces interface {
	scale() scale
	// width is s's advance in logical pixels, rounded up.
	width(s string, f face) (int, error)
	// draw renders s into m (cleared by the caller), left-aligned and vertically centred.
	draw(m mask, s string, f face) error
	close() error
}

// maxCached bounds what a typesetter remembers, in entries and in bytes of coverage.
const (
	maxCachedWidths = 20_000
	maxCachedMasks  = 24 << 20
)

type (
	lineKey struct {
		s string
		f face
	}
	wrapKey struct {
		s        string
		f        face
		w, lines int
	}
)

// typesetter measures, breaks and rasterizes the text of views at one scale. What it did is kept,
// so showing a view again with one text changed costs that text.
type typesetter struct {
	f     faces
	sc    scale
	adv   map[lineKey]int
	wraps map[wrapKey][]string
	masks map[lineKey]mask
	bytes int
	err   error // the first failure since takeErr
}

func newTypesetter(f faces) *typesetter {
	t := &typesetter{f: f, sc: f.scale()}
	t.forget()
	return t
}

func (t *typesetter) forget() {
	t.adv, t.wraps, t.masks, t.bytes = map[lineKey]int{}, map[wrapKey][]string{}, map[lineKey]mask{}, 0
}

func (t *typesetter) takeErr() error {
	err := t.err
	t.err = nil
	return err
}

func (t *typesetter) width(s string, f face) int {
	if s == "" {
		return 0
	}
	k := lineKey{s, f}
	if w, ok := t.adv[k]; ok {
		return w
	}
	w, err := t.f.width(s, f)
	if err != nil {
		if t.err == nil {
			t.err = fmt.Errorf("winhud: measure a view's text: %w", err)
		}
		return 0
	}
	if len(t.adv) >= maxCachedWidths {
		clear(t.adv)
	}
	t.adv[k] = w
	return w
}

// faceMeasurer lets the HUD's line breaking work at any face.
type faceMeasurer struct {
	t *typesetter
	f face
}

func (m faceMeasurer) Advance(s string, _ Font) int { return m.t.width(s, m.f) }

// natural is the width s takes on lines of its own.
func (t *typesetter) natural(s string, f face) int {
	w := 0
	for p := range strings.SplitSeq(s, "\n") {
		if len(p) > 4*maxRunes {
			return 1 << 20 // whatever it is, no part of a row is that wide
		}
		w = max(w, t.width(untab(p, f), f))
	}
	return w
}

// fit is s on one line no wider than w, cut with "…".
func (t *typesetter) fit(s string, f face, w int) string {
	return fitEnd(bounded(s), FontLabel, w, faceMeasurer{t, f})
}

func bounded(s string) string {
	if len(s) <= maxRunes {
		return s
	}
	out, _ := flatten(s, false)
	return out
}

// wrap breaks s into lines no wider than w, at most lines of them (0 for any number), the last
// cut with "…" when there is more.
func (t *typesetter) wrap(s string, f face, w, lines int) []string {
	if s == "" || w <= 0 {
		return nil
	}
	k := wrapKey{s, f, w, lines}
	if out, ok := t.wraps[k]; ok {
		return out
	}
	limit := lines
	if limit <= 0 {
		limit = 1 << 20
	}
	m := faceMeasurer{t, f}
	var out []string
	paras := strings.Split(s, "\n")
	for i, p := range paras {
		p = untab(p, f)
		got, _ := wrapLine(p, FontLabel, w, limit-len(out), !f.mono, m)
		for _, l := range got {
			out = append(out, l.s)
		}
		if len(out) < limit {
			continue
		}
		// Spaces may have gone at the breaks, so what is left is counted without them.
		if i < len(paras)-1 || !sameWords(got, p) {
			out[len(out)-1] = cutLast(out[len(out)-1], w, m)
		}
		break
	}
	if len(t.wraps) >= maxCachedWidths/4 {
		clear(t.wraps)
	}
	t.wraps[k] = out
	return out
}

func sameWords(got []line, p string) bool {
	n := 0
	for _, l := range got {
		n += len(l.s) - strings.Count(l.s, " ")
	}
	return n == len(p)-strings.Count(p, " ")
}

// cutLast ends a line that has more after it with "…".
func cutLast(s string, w int, m Measurer) string {
	if out := s + ellipsis; m.Advance(out, FontLabel) <= w {
		return out
	}
	rs := []rune(s)
	k := largest(len(rs), func(k int) bool { return m.Advance(string(rs[:k])+ellipsis, FontLabel) <= w })
	for k > 0 && !clusterCut(rs, k) {
		k--
	}
	return strings.TrimRight(string(rs[:k]), " ") + ellipsis
}

// untab replaces tabs, which no renderer draws alike, by spaces: to the next stop in code.
func untab(s string, f face) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	if !f.mono {
		return strings.ReplaceAll(s, "\t", " ")
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r != '\t' {
			b.WriteRune(r)
			n++
			continue
		}
		for ok := true; ok; ok = n%tabStop != 0 {
			b.WriteByte(' ')
			n++
		}
	}
	return b.String()
}

// mask is s's coverage, as wide as s and one line high, in device pixels.
func (t *typesetter) mask(s string, f face) (mask, error) {
	k := lineKey{s, f}
	if m, ok := t.masks[k]; ok {
		return m, nil
	}
	// The last glyph may lean out of its advance.
	w, h := t.sc.dev(t.width(s, f)+2)+1, t.sc.dev(f.line())
	n, err := canvasBytes(w, h)
	if err != nil {
		return mask{}, err
	}
	m := mask{cov: make([]byte, n/4), w: w, h: h}
	if err := t.f.draw(m, s, f); err != nil {
		return mask{}, fmt.Errorf("winhud: draw a view's text: %w", err)
	}
	if t.bytes += n / 4; t.bytes > maxCachedMasks {
		clear(t.masks)
		t.bytes = n / 4
	}
	t.masks[k] = m
	return m, nil
}

// viewColors are the colors of a view in one appearance. TestViewColorsAreTheStylesheets keeps
// them those of fazai-stage.css.
type viewColors struct {
	base, card, hover, hairline, edge style.RGB
	text, muted, accent, accentText   style.RGB
	primary, primaryHover, primaryInk style.RGB
	ok, warn                          style.RGB
}

func colorsFor(light bool) viewColors {
	p, primaryHover, accentText := style.Dark, style.HUDPrimaryHover, mixed(style.HUDFocus, style.Dark.Text, 0.3)
	if light {
		p, primaryHover, accentText = style.Light, style.Dark.Base, mixed(style.HUDFocus, style.Dark.Base, 0.15)
	}
	return viewColors{
		base: p.Base, card: p.Card, hover: p.Hover, hairline: p.Hairline, edge: p.ChipEdge,
		text: p.Text, muted: p.Muted, accent: style.HUDFocus, accentText: accentText,
		primary: p.Text, primaryHover: primaryHover, primaryInk: p.Base, ok: p.OK, warn: p.Warn,
	}
}

// stronger is c for a system set to more contrast: words are black or white, as in fazai's other
// windows (fz_ui_ink in cocoa), and every outline can be seen. What is chosen or done is black or
// white too, since blue is too close to the stronger outlines.
func (c viewColors) stronger(light bool) viewColors {
	ink := style.RGB{R: 0xff, G: 0xff, B: 0xff}
	if light {
		ink = style.RGB{}
	}
	c.hairline, c.edge = c.edge, c.muted
	c.text, c.muted, c.accent, c.accentText, c.primary, c.ok, c.warn = ink, ink, ink, ink, ink, ink, ink
	return c
}

// mixed is a with the share t of b in it.
func mixed(a, b style.RGB, t float64) style.RGB {
	ch := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return style.RGB{R: ch(a.R, b.R), G: ch(a.G, b.G), B: ch(a.B, b.B)}
}

// tone is the color of words with an item's tone.
func (c viewColors) tone(t string) style.RGB {
	switch t {
	case "accent":
		return c.accentText
	case "ok":
		return c.ok
	case "warn":
		return c.warn
	}
	return c.text
}

// typeScale says how large words are: by the place, and smaller inside a card or beside something
// else than on a page of their own. The sizes are those of fazai-stage.css.
type typeScale struct {
	full  bool // the full screen
	inner bool // in a row or a box
	cell  bool // in a cell of a grid
}

func (t typeScale) pick(small, full, inner, cell int) int {
	switch {
	case t.cell && !(t.full && t.inner):
		return cell
	case t.full && t.inner:
		return inner
	case t.full:
		return full
	}
	return small
}

func (t typeScale) itemTitle() face {
	if t.cell {
		return face{size: 14, weight: 600}
	}
	return face{size: t.pick(14, 18, 16, 14), weight: 600}
}

func (t typeScale) heading() face { return face{size: t.pick(18, 32, 22, 18), weight: 600} }

func (t typeScale) text() face {
	if t.cell {
		return face{size: 14, weight: 400}
	}
	return face{size: t.pick(14, 20, 16, 14), weight: 400}
}

func (t typeScale) figure() face {
	return face{size: t.pick(32, 72, 44, 40), weight: 600, digits: true}
}

func (t typeScale) code() face {
	if t.full && !t.cell {
		return face{size: 15, weight: 400, mono: true}
	}
	return face{size: 12, weight: 400, mono: true}
}

func (t typeScale) caption() face {
	return face{size: t.pick(13, 15, 15, 12), weight: 400}.but(t.cell, 12)
}

func (t typeScale) message() face {
	return face{size: t.pick(13, 15, 15, 12), weight: 400}.but(t.cell, 12)
}

func (t typeScale) quiet() face {
	if t.full {
		return face{size: 15, weight: 400, digits: true}
	}
	return face{size: 13, weight: 400, digits: true}
}

func (t typeScale) viewTitle() face {
	if t.full {
		return face{size: 15, weight: 500}
	}
	return face{size: 14, weight: 500}
}

func (t typeScale) button() face {
	if t.full {
		return face{size: 16, weight: 500}
	}
	return face{size: 14, weight: 500}
}

// but is f at another size when on.
func (f face) but(on bool, size int) face {
	if on {
		f.size = size
	}
	return f
}

var cardTitle = face{size: 13, weight: 530}

func grow(r layout.Rect, by int) layout.Rect {
	return layout.Rect{X: r.X - by, Y: r.Y - by, W: r.W + 2*by, H: r.H + 2*by}
}
