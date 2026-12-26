package winhud

import (
	"fmt"
	"math"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/hud/dots"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	// dotFrame is how long the dots hold one picture. Windows rounds a timer up to its 15.6 ms
	// clock, so a little under two ticks gives 32 pictures a second there.
	dotFrame = 30 * time.Millisecond
	// morphFrame is the same while the capsule changes size or fades: one tick, 64 a second.
	morphFrame = minTimer
	// looksEvery is how often a running animation asks whether the user turned them off.
	looksEvery = time.Second
)

// partPresenter is a surface that can show a change to part of what it last presented for less
// than the whole.
type partPresenter interface {
	presentPart(c *canvas, x, y int, part pxRect) error
}

// motion is what moves on the capsule: its size and opacity, and the mark's dots and color.
// Nothing here asks for a timer once it holds still, is hidden, or while a guard hides fazai from
// a capture or clicks.
type motion struct {
	pose    layout.Pose // in logical pixels
	field   *dots.Field
	tint    layout.Tint
	reduced bool
	w, h    int    // the capsule's device size once it stops, or as it was before it left
	picture canvas // the capsule on its way

	last   time.Time // the picture before; zero while nothing moves
	next   time.Time // when the next one is due; zero while nothing moves
	looked time.Time // when reduced was read
}

func newMotion() motion { return motion{field: dots.New(), tint: layout.NewTint(style.HUDMuted)} }

// setReduced follows the system's setting for animations.
func (m *motion) setReduced(on bool, now time.Time) {
	m.looked, m.reduced = now, on
	m.pose.SetReduced(on)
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
	return f.Empty() || f.Lead.Empty() || m.tint.Done() && (f.Mark != "" || m.field.Settled())
}

// due sets when the picture after the one at now is.
func (m *motion) due(now time.Time) {
	d := dotFrame
	if !m.pose.Settled() {
		d = morphFrame
	}
	m.last, m.next = now, now.Add(d)
}

// aim heads the capsule for f, w by h device pixels. jump has it be there at once: it moved to
// another monitor or edge.
func (l *hudLoop) aim(f *Frame, w, h int, jump bool) {
	m := &l.motion
	starts := m.pose.Settled()
	m.pose.Show(f.W, f.H, m.pose.Gone())
	m.w, m.h = w, h
	if jump {
		m.pose.Land()
	}
	if starts && !m.pose.Settled() {
		m.stop() // the dots' next picture would come too late, and take a longer step
	}
}

// leave has the capsule fade out. Its buttons are gone already, and nothing on it takes the mouse.
func (l *hudLoop) leave() error {
	m := &l.motion
	if m.pose.Shown() {
		m.pose.Hide()
	}
	if m.pose.Gone() {
		return l.passive.want(false)
	}
	return nil
}

// syncMotion draws the next picture when it is due and says when the one after is. A guard ends
// every animation where it was heading: nothing fades back in after a capture, and a capsule on
// its way out is gone.
func (l *hudLoop) syncMotion() error {
	m := &l.motion
	moving := !m.pose.Settled()
	if !l.ov.onScreen(l.passive.ref) {
		m.stop()
		if !moving {
			return nil
		}
		m.pose.Land()
		return l.showPose()
	}
	if !moving && m.still(l.frame) {
		m.stop()
		return nil
	}
	now := l.now()
	if now.Sub(m.looked) >= looksEvery {
		m.setReduced(l.plat.reducedMotion(), now)
	}
	if m.last.IsZero() {
		m.due(now)
		return nil
	}
	if now.Before(m.next) {
		return nil
	}
	dt := now.Sub(m.last)
	var part pxRect
	if !m.still(l.frame) {
		m.field.SetLevel(l.model.View().Level)
		m.field.Advance(dt)
		m.tint.Advance(dt)
		part = l.painter.drawMark(&l.rest, m.field, m.tint.Color())
	}
	m.pose.Step(dt)
	if m.due(now); m.pose.Settled() && m.still(l.frame) {
		m.stop()
	}
	if moving {
		return l.showPose()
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

// showPose shows the capsule as large and as opaque as it is now, and the buttons it covers.
func (l *hudLoop) showPose() error {
	if l.motion.pose.Gone() {
		return l.passive.want(false)
	}
	if err := l.presentPose(); err != nil {
		return err
	}
	return l.showTargets()
}

func (l *hudLoop) presentPose() error {
	m := &l.motion
	if m.pose.Settled() {
		return l.passive.ops.present(&l.rest, l.ox, l.oy)
	}
	at, now := l.poseRects()
	// The window has the room of the whole way, so it isn't made anew for every picture.
	sw, sh := m.pose.Stage()
	all := l.around(max(at.w(), now.w(), l.sc.dev(sw)), max(at.h(), now.h(), l.sc.dev(sh)))
	if err := m.picture.resize(all.w(), all.h()); err != nil {
		return fmt.Errorf("winhud: draw the capsule's way: %w", err)
	}
	m.picture.morph(&l.rest, shift(at, all.x0, all.y0), shift(now, all.x0, all.y0),
		l.sc.devf(style.RadiusCapsule), max(1, l.sc.devf(layout.Border)), m.pose.Opacity.Value())
	return l.passive.ops.present(&m.picture, all.x0, all.y0)
}

// poseRects is where on screen the capsule ends up, and what it covers now.
func (l *hudLoop) poseRects() (at, now pxRect) {
	m := &l.motion
	at = l.around(m.w, m.h)
	if m.pose.Settled() {
		return at, at
	}
	dev := func(v float64) int { return max(1, int(math.Round(v*float64(l.sc.dpi)/baseDPI))) }
	return at, l.around(dev(m.pose.W.X), dev(m.pose.H.X))
}

// around is a w by h rectangle on screen that shares the capsule's middle and the edge it hangs
// from.
func (l *hudLoop) around(w, h int) pxRect {
	x, y := l.ox+floorHalf(l.motion.w-w), l.oy
	if l.settings.edge == core.HUDBottom {
		y += l.motion.h - h
	}
	return pxRect{x, y, x + w, y + h}
}

func floorHalf(d int) int { return int(math.Floor(float64(d) / 2)) }

// held reports a button that must wait: the capsule doesn't cover it yet, or is still fading in.
// Without a button of its own there the body takes the click, so it never reaches the window
// underneath.
func (l *hudLoop) held(tg *target, now pxRect) bool {
	if l.motion.pose.Settled() || tg.t.Action == ActionBody {
		return false
	}
	at := shift(tg.at, -l.ox, -l.oy)
	return !l.motion.pose.Opacity.Done() || at.intersect(now) != at
}

// holdTargets hides the windows of the buttons that must wait. A window bound to another button
// may still be on screen, and would show that one beside the capsule.
func (l *hudLoop) holdTargets() error {
	_, now := l.poseRects()
	for _, tg := range l.targets {
		if tg.inUse && l.held(tg, now) {
			if err := tg.want(false); err != nil {
				return err
			}
		}
	}
	return nil
}

// showTargets shows the windows of the buttons that can be used now.
func (l *hudLoop) showTargets() error {
	_, now := l.poseRects()
	for _, tg := range l.targets {
		if err := tg.want(tg.inUse && !l.held(tg, now)); err != nil {
			return err
		}
	}
	return nil
}
