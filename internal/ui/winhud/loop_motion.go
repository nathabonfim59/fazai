package winhud

import (
	"time"

	"github.com/nathabonfim59/fazai/internal/ui/hud/dots"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	// dotFrame is how long the dots hold one picture. Windows rounds a timer up to its 15.6 ms
	// clock, so a little under two ticks gives 32 pictures a second there.
	dotFrame = 30 * time.Millisecond
	// looksEvery is how often a running animation asks whether the user turned them off.
	looksEvery = time.Second
)

// partPresenter is a surface that can show a change to part of what it last presented for less
// than the whole.
type partPresenter interface {
	presentPart(c *canvas, x, y int, part pxRect) error
}

// motion is what moves on the capsule: the mark's dots and its color. Nothing here asks for a
// timer once it holds still, is hidden, or while a guard hides fazai from a capture or clicks.
type motion struct {
	field   *dots.Field
	tint    layout.Tint
	reduced bool

	last   time.Time // the picture before; zero while nothing moves
	next   time.Time // when the next one is due; zero while nothing moves
	looked time.Time // when reduced was read
}

func newMotion() motion { return motion{field: dots.New(), tint: layout.NewTint(style.HUDMuted)} }

// setReduced follows the system's setting for animations.
func (m *motion) setReduced(on bool, now time.Time) {
	m.looked, m.reduced = now, on
	m.field.SetReduced(on)
}

// show turns the mark to what f says; an opening capsule starts there.
func (m *motion) show(f *Frame, opening bool) {
	if opening {
		m.field = dots.New()
		m.field.SetReduced(m.reduced)
		m.tint.Jump(f.DotColor)
	}
	m.field.SetMode(f.Scene.Field)
	m.tint.Set(f.DotColor, m.reduced)
}

func (m *motion) stop() { m.last, m.next = time.Time{}, time.Time{} }

// still reports that f's mark would look the same in the next picture.
func (m *motion) still(f *Frame) bool {
	return f.Lead.Empty() || m.tint.Done() && (f.Mark != "" || m.field.Settled())
}

// syncMotion draws the mark's next picture when it is due and says when the one after is.
func (l *hudLoop) syncMotion() error {
	m := &l.motion
	if l.frame.Empty() || !l.ov.onScreen(l.passive.ref) || m.still(l.frame) {
		m.stop()
		return nil
	}
	now := l.now()
	if now.Sub(m.looked) >= looksEvery {
		m.setReduced(l.plat.reducedMotion(), now)
	}
	if m.last.IsZero() {
		m.last, m.next = now, now.Add(dotFrame)
		return nil
	}
	if now.Before(m.next) {
		return nil
	}
	m.field.SetLevel(l.model.View().Level)
	m.field.Advance(now.Sub(m.last))
	m.tint.Advance(now.Sub(m.last))
	m.last, m.next = now, now.Add(dotFrame)
	part := l.painter.drawMark(&l.rest, m.field, m.tint.Color())
	if m.still(l.frame) {
		m.stop()
	}
	return l.presentPart(part)
}

// presentPart shows the capsule's window again after a change inside part.
func (l *hudLoop) presentPart(part pxRect) error {
	if s, ok := l.passive.ops.(partPresenter); ok {
		return s.presentPart(&l.rest, l.ox, l.oy, part)
	}
	return l.passive.ops.present(&l.rest, l.ox, l.oy)
}
