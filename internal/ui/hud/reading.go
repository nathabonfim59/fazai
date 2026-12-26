//go:build linux

package hud

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// A question longer than the capsule can only be allowed after all of it was on screen, by click
// and by Enter alike. layout.Decision has the rule; this file tells it what each frame showed,
// says on the button what is missing, and scrolls with the keyboard.

// reader is the HUD's side of a layout.Decision.
type reader struct {
	layout.Decision
	wait  int // frames until what was last laid out can be read back, see layoutLag
	frame [2]layout.Span
	taken bool // frame holds what the frame being drawn shows
	busy  bool // the last frames showed something new
}

// watchReading looks again after anything scrolled or was laid out anew.
func (h *HUD) watchReading() {
	for _, a := range []*gtk.Adjustment{h.w.clip.VAdjustment(), h.w.detailScroll.VAdjustment()} {
		a.ConnectValueChanged(h.lookAgain)
		a.ConnectChanged(h.lookAgain)
	}
}

func (h *HUD) lookAgain() {
	if h.drawn.HasApproval && h.drawn.Approval.Enabled {
		h.read.busy = true
		h.animate()
	}
}

// bindReading follows the drawn scene's question.
func (h *HUD) bindReading() {
	h.read.Bind(h.drawn.Approval)
	h.read.wait, h.read.taken, h.read.busy = layoutLag, false, h.drawn.Approval.Enabled
	h.showReading()
}

// readFrame runs once a frame. What the previous call took was drawn since, so it counts now.
// Nothing counts while the capsule moves or is off the screen.
func (h *HUD) readFrame() {
	r := &h.read
	if !r.busy {
		return
	}
	if !h.pose.Settled() || !h.w.win.Visible() || h.covered {
		r.taken = false
		return
	}
	if r.wait > 0 {
		r.wait--
		return
	}
	now := [2]layout.Span{h.w.panelSpan(), h.w.boxSpan()}
	if r.taken {
		r.Show(r.frame[0], r.frame[1])
		h.showReading()
		r.busy = now != r.frame
	}
	r.frame, r.taken = now, true
}

// showReading makes Allow say what is missing.
func (h *HUD) showReading() {
	h.w.setUnread(!h.read.Read() && (h.overflow || h.w.detailLong))
}

func span(s *gtk.ScrolledWindow) layout.Span {
	a := s.VAdjustment()
	return layout.Span{
		From: int(math.Floor(a.Value())), To: int(math.Ceil(a.Value() + a.PageSize())),
		Total: int(math.Floor(a.Upper())), Width: s.Width(),
	}
}

func (w *widgets) panelSpan() layout.Span { return span(w.clip) }

// boxSpan is what shows of the exact text: a panel too tall for its output can cut its box too.
func (w *widgets) boxSpan() layout.Span {
	if !w.detailScroll.Visible() {
		return layout.Span{}
	}
	s := span(w.detailScroll)
	b, ok := w.detailScroll.ComputeBounds(w.clip)
	if !ok {
		return layout.Span{Total: s.Total + 1} // never read
	}
	return s.Clip(int(math.Floor(float64(b.Y()))), w.clip.Height())
}

// scrollPressed scrolls a long question with the arrow and page keys, before a focused button
// sees them.
func (h *HUD) scrollPressed(keyval, _ uint, mods gdk.ModifierType) bool {
	by := layout.ScrollOf(keyval)
	if h.closed || by == layout.ScrollNone || !h.scene.Answerable(h.scene.Approval.ID) ||
		mods&(gdk.ShiftMask|gdk.ControlMask|gdk.AltMask|gdk.SuperMask) != 0 {
		return false
	}
	if !h.overflow && !h.w.detailLong {
		return false
	}
	h.w.scrollQuestion(by)
	return true // at the end too, or the key would move the focus instead
}

// scrollQuestion scrolls the box with the exact text while it has more that way, and the panel
// around it otherwise. The panel stops where the box comes into view, so nothing in it is skipped.
func (w *widgets) scrollQuestion(by layout.Scroll) {
	box, panel := w.detailScroll.VAdjustment(), w.clip.VAdjustment()
	line, sign, inner := float64(style.TypeMono.Line), 1.0, float64(w.clip.Height())
	if by < 0 {
		sign = -1
	}
	step := func(page float64) float64 {
		if by == layout.ScrollPageUp || by == layout.ScrollPageDown {
			return max(line, page-line)
		}
		return 2 * line
	}
	// move scrolls a and reports whether it could; SetValue keeps the value within its bounds.
	move := func(a *gtk.Adjustment, by float64) bool {
		was := a.Value()
		a.SetValue(was + sign*by)
		return a.Value() != was
	}
	more := box.Value() > 0
	if by > 0 {
		more = box.Value()+box.PageSize() < box.Upper()
	}
	if b, ok := w.detailScroll.ComputeBounds(w.clip); ok && more && w.detailScroll.Visible() {
		top, bottom := float64(b.Y()), float64(b.Y()+b.Height())
		away := top // how far the panel can go before the box starts to leave it
		if by < 0 {
			away = -top
		}
		inView := top >= 0 && bottom <= inner
		if !inView && away > 0 && move(panel, min(step(panel.PageSize()), away)) {
			return
		}
		if (inView || away <= 0) && move(box, step(min(box.PageSize(), inner))) {
			return
		}
	}
	move(panel, step(panel.PageSize()))
}

// setUnread shows the button that allows as one that can't be pressed yet, and why.
func (w *widgets) setUnread(on bool) {
	if w.allow == nil || on == w.unread {
		return
	}
	w.unread = on
	w.allow.SetSensitive(!on)
	w.allow.SetLabel(allowLabel(on))
	if on {
		w.allow.RemoveCSSClass("fazai-primary")
	} else {
		w.allow.AddCSSClass("fazai-primary")
	}
}

// drawContinued marks each line that only goes on from the one above, so a wrapped command never
// looks like two.
func (w *widgets) drawContinued(_ *gtk.DrawingArea, cr *cairo.Context, width, _ int) {
	r, g, b := unit(style.HUDMuted)
	cr.SetSourceRGB(r, g, b)
	it := w.detail.Layout().Iter()
	_, top := w.detail.LayoutOffsets()
	for more := it != nil; more; more = it.NextLine() {
		if l := it.LineReadonly(); l == nil || l.IsParagraphStart() {
			continue
		}
		y0, y1 := it.LineYrange()
		y := float64(top) + float64(y0)/pango.SCALE
		cr.Rectangle(float64(width-style.Space2), y+style.Space2, style.Space2, float64(y1-y0)/pango.SCALE-2*style.Space2)
	}
	cr.Fill()
}
