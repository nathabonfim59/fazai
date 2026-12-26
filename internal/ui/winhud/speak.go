package winhud

import (
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
)

// Every window of the capsule has a name and a role for screen readers, and a question is
// announced. Only reading: no action is offered to them, so nothing but a click answers.

// spoken is what a screen reader has for one window.
type spoken struct {
	button bool
	text   string
}

// spokenSurface is a surface screen readers can read. A system that can't is no reason to stop
// the HUD, so failures stay with the surface.
type spokenSurface interface {
	// describe names the window.
	describe(spoken)
	// announce has readers speak the window's text now, whatever has the focus, and leaves the
	// focus alone.
	announce()
}

// syncSpoken names the windows of a new frame, and announces a question once it is on screen.
func (l *hudLoop) syncSpoken() {
	f := l.frame
	if f.Empty() {
		l.said, l.asked = nil, ""
		return
	}
	if f != l.said {
		l.said = f
		whole := layout.Spoken(f.Scene)
		l.passive.describe(spoken{text: whole})
		for _, tg := range l.targets {
			if tg.inUse {
				tg.describe(spokenTarget(f, tg.t, whole))
			}
		}
	}
	a := f.Scene.Approval
	switch {
	case !f.Scene.HasApproval:
		l.asked = ""
	case a.Enabled && a.ID != l.asked && l.ov.onScreen(l.passive.ref):
		l.asked = a.ID
		if s, ok := l.passive.ops.(spokenSurface); ok {
			s.announce()
		}
	}
}

// spokenTarget is what t reads as on f, whose whole text is whole.
func spokenTarget(f *Frame, t Target, whole string) spoken {
	switch t.Action {
	case ActionBody:
		return spoken{text: whole}
	case ActionReply:
		return spoken{text: f.Scene.Reply}
	case ActionExpand:
		key := copybook.HUDA11yExpandReply
		if f.Scene.Expanded {
			key = copybook.HUDA11yCollapseReply
		}
		return spoken{true, copybook.Text(key)}
	}
	for _, b := range f.Buttons {
		if b.Target == t {
			return spoken{true, b.Label.S}
		}
	}
	return spoken{button: true}
}

// describe passes on what changed.
func (s *hudSurface) describe(d spoken) {
	if o, ok := s.ops.(spokenSurface); ok && d != s.spoken {
		s.spoken = d
		o.describe(d)
	}
}
