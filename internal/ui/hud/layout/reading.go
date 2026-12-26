package layout

import "github.com/nathabonfim59/fazai/internal/ui/hudmodel"

// Span is the part of a scrolled area that is on screen: From up to To of Total pixels, laid out
// Width wide.
type Span struct{ From, To, Total, Width int }

// Decision follows how much of the question on screen the user has had in front of them. A long one
// scrolls in two places, the box with the exact text and the panel around it, and both count. The
// zero value has no question.
type Decision struct {
	q             Approval
	box, panel    hudmodel.Reading
	boxAt, paneAt Span
	shown         bool // Show was called since the question or its layout changed
}

// Bind starts over when a is another question than before, to the letter. Being answered or
// expired doesn't make it another.
func (d *Decision) Bind(a Approval) {
	if a.Enabled = false; a != d.q {
		*d = Decision{q: a}
	}
}

// Show records one frame. Text laid out anew, as on another output, moves everything, so the area
// it is in starts over.
func (d *Decision) Show(panel, box Span) {
	d.shown = true
	see(&d.panel, &d.paneAt, panel)
	see(&d.box, &d.boxAt, box)
}

func see(r *hudmodel.Reading, was *Span, now Span) {
	if was.Total != now.Total || was.Width != now.Width {
		r.Restart()
	}
	*was = now
	if now.To > now.From {
		r.Show(now.From, now.To)
	}
}

// Read reports that the whole question was on screen, so it may be allowed.
func (d *Decision) Read() bool {
	return d.shown && d.panel.All(d.paneAt.Total) && d.box.All(d.boxAt.Total)
}

// Clip narrows s to what of it shows in a window of height h around it, in which it starts at y.
func (s Span) Clip(y, h int) Span {
	from, to := s.From+max(0, -y), min(s.To, s.From+h-y)
	s.From, s.To = from, max(from, to)
	return s
}
