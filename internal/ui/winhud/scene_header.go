package winhud

import (
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/dots"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The Yolo marker's bolt, a little under the text it stands beside, and its gap.
const (
	boltSize = style.Space12
	boltGap  = style.Space4
)

// header is the capsule's top row before it has a width: the mark and lead (status label,
// step title or live words) on the left; the Yolo marker, step counter and one control on the right.
type header struct {
	mark         icon.Icon // "" for the dots
	markW        int       // 0 without a mark
	bolt         bool
	label        string
	stable, tent string
	leadNeed     int // the lead width the capsule widens for, up to the monitor
	yolo         string
	yoloW        int
	count        string
	countW       int
	control      *Button
}

func newHeader(s layout.Scene, st core.State, m Measurer) header {
	h := header{markW: int(dots.Width)}
	if l := layout.LeadFor(s); l.None {
		h.markW = 0
	} else if l.Icon != "" {
		h.mark, h.markW = l.Icon, style.IconSize
	}
	if s.Stable != "" || s.Tentative != "" {
		h.stable, h.tent = oneLine(s.Stable, true), oneLine(s.Tentative, false)
		h.leadNeed = min(m.Advance(h.stable+" "+h.tent, FontLabel), minLead)
	} else if h.label = oneLine(s.Label, false); h.label != "" {
		h.leadNeed = m.Advance(h.label, FontLabel)
		if h.label != statusLabel(st) {
			h.leadNeed = min(h.leadNeed, minLead) // a step title is capped; the status word is reserved whole
		}
	}
	if s.Yolo {
		// The exact copybook label, never cut: it is the one sign that approvals are skipped.
		h.yolo = copybook.Text(copybook.HUDYolo)
		h.yoloW, h.bolt = m.Advance(h.yolo, FontMeta), true
	}
	if s.Count != "" {
		h.count = oneLine(s.Count, false)
		h.countW = m.Advance(h.count, FontMeta)
	}
	switch {
	case s.Close:
		h.control = newButton(Target{Action: ActionClose}, copybook.Text(copybook.HUDClose), false, m)
	case st.Busy() && !s.Paused && !(s.HasApproval && s.Approval.Enabled):
		// No keyboard reaches a no-activate capsule, so a running turn keeps a visible Stop.
		h.control = newButton(Target{Action: ActionStop}, copybook.Text(copybook.HUDStop), false, m)
	}
	return h
}

// statusLabel is the state's own label, as layout.Present shows it with no live content.
func statusLabel(st core.State) string {
	return layout.Present(hudmodel.View{Visible: true, State: st}).Label
}

// width is what the row needs at full padding, with the lead's minimum when lead is set.
func (h *header) width(lead bool) int {
	w := 2*padX + h.markW
	if h.bolt {
		w += boltSize + boltGap
	}
	n := 0
	for _, iw := range []int{h.yoloW, h.countW, h.controlW()} {
		if iw > 0 {
			w += iw
			n++
		}
	}
	if lead && h.leadNeed > 0 {
		w += h.leadNeed
		n++
	}
	if h.markW > 0 && n > 0 {
		n++
	}
	return w + max(0, n-1)*gap
}

func (h *header) controlW() int {
	if h.control == nil {
		return 0
	}
	return h.control.Box.W
}

// fit gives way on a narrow monitor, least important first: the lead shrinks (in place), then
// the counter, the mark, the bolt and the control go. The Yolo marker's words stay whole; when the monitor is
// narrower than it and its padding, the padding gives way. It returns the padding to use.
func (h *header) fit(w int) int {
	for h.width(false) > w {
		switch {
		case h.count != "":
			h.count, h.countW = "", 0
		case h.markW > 0:
			h.markW = 0
		case h.bolt:
			h.bolt = false
		case h.control != nil:
			h.control = nil
		default:
			return max(0, min(padX, (w-h.yoloW)/2))
		}
	}
	return padX
}

// place lays the row out from both ends and fits the lead into what remains between them.
func (h *header) place(f *Frame, w, hh int, accentText style.RGB, m Measurer) {
	pad := h.fit(w)
	y := layout.Border
	x, right := pad, w-pad
	if h.markW > 0 {
		mh := style.IconSize
		if h.mark == "" {
			mh = int(dots.Height)
		}
		f.Mark, f.Lead = h.mark, layout.Rect{X: x, Y: y + (hh-mh)/2, W: h.markW, H: mh}
		x += h.markW + gap
	}
	if h.control != nil {
		right -= h.control.Box.W
		placeButton(h.control, right, y+(hh-buttonH)/2)
		f.Buttons = append(f.Buttons, *h.control)
		right -= gap
	}
	for _, it := range []struct {
		s string
		w int
	}{{h.count, h.countW}, {h.yolo, h.yoloW}} {
		if it.s == "" {
			continue
		}
		right -= it.w
		f.Texts = append(f.Texts, Text{S: it.s, Font: FontMeta, Color: style.HUDMuted, Box: layout.Rect{X: right, Y: y, W: it.w, H: hh}})
		if h.bolt && it.s == h.yolo {
			right -= boltSize + boltGap
			f.Bolt = layout.Rect{X: right, Y: y + (hh-boltSize)/2, W: boltSize, H: boltSize}
		}
		right -= gap
	}
	avail := right - x // right sits one gap left of the nearest item, or at the padding
	if avail <= 0 {
		return
	}
	text := func(s string, font Font, c style.RGB, x, w int) {
		if s != "" {
			f.Texts = append(f.Texts, Text{S: s, Font: font, Color: c, Box: layout.Rect{X: x, Y: y, W: w, H: hh}})
		}
	}
	if h.label != "" {
		text(fitEnd(h.label, FontLabel, avail, m), FontLabel, accentText, x, avail)
		return
	}
	// Settled words keep their newest end; tentative words follow and give way first.
	used := 0
	if s := fitStart(h.stable, FontLabel, avail, m); s != "" {
		used = m.Advance(s, FontLabel)
		text(s, FontLabel, style.HUDLabel, x, used)
		used += wordsGap
	}
	if rest := avail - used; rest > 0 {
		text(fitEnd(h.tent, FontTentative, rest, m), FontTentative, style.HUDMuted, x+used, rest)
	}
}

func newButton(t Target, label string, primary bool, m Measurer) *Button {
	lw := m.Advance(label, FontLabel)
	b := &Button{
		Target: t, Primary: primary, Radius: style.RadiusCapsuleButton,
		Box:   layout.Rect{W: lw + 2*buttonPadX, H: buttonH},
		Label: Text{S: label, Font: FontLabel, Color: style.HUDLabel, Box: layout.Rect{W: lw, H: buttonH}},
		Fill:  style.HUDButton, Hover: style.HUDSelected,
	}
	if primary {
		b.Label.Color, b.Fill, b.Hover = style.HUDPrimaryText, style.HUDPrimaryFill, style.HUDPrimaryHover
	}
	return b
}

func placeButton(b *Button, x, y int) {
	b.Box.X, b.Box.Y = x, y
	b.Label.Box.X, b.Label.Box.Y = x+(b.Box.W-b.Label.Box.W)/2, y
}
