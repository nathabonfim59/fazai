package winhud

import (
	"bytes"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// plate is what the capsule's window shows: the box of its pixels on screen, and how opaque they
// are in the middle of it.
func (r *loopRig) plate() (box pxRect, alpha int) {
	s := r.passive()
	c := canvas{pix: s.pix, w: s.w, h: s.h}
	box = pxRect{s.w, s.h, 0, 0}
	for y := range s.h {
		for x := range s.w {
			if pixelAt(&c, x, y)[3] > 0 {
				box = pxRect{min(box.x0, x), min(box.y0, y), max(box.x1, x+1), max(box.y1, y+1)}
			}
		}
	}
	if box.x1 <= box.x0 {
		return pxRect{}, 0
	}
	alpha = int(pixelAt(&c, (box.x0+box.x1)/2, box.y0+3)[3])
	return pxRect{box.x0 + s.x, box.y0 + s.y, box.x1 + s.x, box.y1 + s.y}, alpha
}

// frames runs the clock for d and calls each after every picture of the capsule.
func (r *loopRig) frames(d time.Duration, each func()) (n int) {
	for end := r.clock.t.Add(d); r.clock.t.Before(end); {
		was := r.passive().presents
		r.play(5 * time.Millisecond)
		if r.passive().presents != was {
			n++
			each()
		}
	}
	return n
}

// covered checks that every button on screen lies on the capsule, and that the whole capsule is
// opaque by then.
func (r *loopRig) covered(t *testing.T) (shown int) {
	t.Helper()
	box, alpha := r.plate()
	for _, tg := range r.l.targets {
		s := tg.ops.(*loopSurface)
		if !s.visible || tg.t.Action == ActionBody {
			continue
		}
		shown++
		if at := (pxRect{s.x, s.y, s.x + s.w, s.y + s.h}); at.intersect(box) != at || alpha != 0xff {
			t.Fatalf("%v is on screen at %v, the capsule at %v with alpha %d", tg.t.Action, at, box, alpha)
		}
	}
	return shown
}

func slowRig(t *testing.T, mut func(*core.Settings)) *loopRig {
	s := core.DefaultSettings()
	if mut != nil {
		mut(&s)
	}
	r := newLoopRig(t, core.Status{State: core.StateIdle, Settings: s})
	r.slow = true
	return r
}

// asking is a capsule with a question, as large as it will be.
func asking(r *loopRig) []core.Event {
	st := loopWaiting("q1", r.clock.t.Add(time.Minute))
	r.ctl.status = st
	return []core.Event{{Kind: core.EvState, State: core.StateWaiting}, loopApprovalEvent(st)}
}

func TestTheCapsuleGrowsOutOfNothing(t *testing.T) {
	for _, edge := range []core.HUDEdge{core.HUDTop, core.HUDBottom} {
		r := slowRig(t, func(s *core.Settings) { s.HUDEdge = edge })
		r.event(asking(r)...)
		if !r.button(t, ActionBody).ops.(*loopSurface).visible {
			t.Error("clicks go through an opening capsule")
		}
		last, lastAlpha, sizes := pxRect{}, 0, 0
		n := r.frames(time.Second, func() {
			box, alpha := r.plate()
			if alpha < lastAlpha {
				t.Errorf("%s: alpha fell from %d to %d", edge, lastAlpha, alpha)
			}
			if !box.empty() && !last.empty() {
				if edge == core.HUDTop && box.y0 != last.y0 || edge == core.HUDBottom && box.y1 != last.y1 {
					t.Errorf("%s: the capsule let go of its edge: %v after %v", edge, box, last)
				}
				if box != last {
					sizes++
				}
			}
			last, lastAlpha = box, alpha
			r.covered(t)
		})
		if n < 15 || sizes < 8 || lastAlpha != 0xff {
			t.Errorf("%s: %d pictures of %d sizes, alpha %d at the end", edge, n, sizes, lastAlpha)
		}
		if r.covered(t) != 2 {
			t.Errorf("%s: Allow and Deny are not on screen", edge)
		}
		if !bytes.Equal(r.passive().pix, r.l.rest.pix) || r.passive().w != r.l.rest.w {
			t.Errorf("%s: it doesn't end as the frame", edge)
		}
		if n := r.frames(time.Second, func() {}); n != 0 || !r.l.motion.next.IsZero() {
			t.Errorf("%s: %d more pictures at rest", edge, n)
		}
		r.noFailures(t)
	}
}

// Whatever it changes to, no button is ever beside the capsule, and what is on it doesn't move.
func TestTheCapsuleChangesSize(t *testing.T) {
	r := slowRig(t, nil)
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	r.play(time.Second)
	small, _ := r.plate()
	r.play(5 * time.Millisecond)
	for _, tg := range r.l.targets {
		tg.ops.(*loopSurface).seen = nil
	}
	r.event(asking(r)...)
	for _, tg := range r.l.targets {
		for _, at := range tg.ops.(*loopSurface).seen {
			if tg.t.Action != ActionBody && at.intersect(small) != at {
				t.Errorf("%v flashed up at %v, outside the capsule at %v", tg.t.Action, at, small)
			}
		}
	}
	if d := r.l.motion.next.Sub(r.clock.t); d > morphFrame {
		t.Errorf("the first step of the way takes %v", d)
	}
	seen := map[int]bool{}
	r.frames(time.Second, func() {
		seen[r.covered(t)] = true
		if _, alpha := r.plate(); alpha != 0xff {
			t.Fatalf("a growing capsule is see-through: %d", alpha)
		}
	})
	large, _ := r.plate()
	if large.w() <= small.w() || large.h() <= small.h() {
		t.Fatalf("from %v to %v", small, large)
	}
	if !seen[0] || !seen[2] {
		t.Errorf("buttons on screen on the way: %v, want none and then both", seen)
	}
	r.ctl.status = core.Status{State: core.StateThinking}
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	sizes := 0
	r.frames(time.Second, func() {
		if box, _ := r.plate(); box != small && box != large {
			sizes++
		}
		if r.covered(t) != 1 {
			t.Fatal("Stop is not on screen while the capsule shrinks around it")
		}
	})
	w, h := r.l.painter.size()
	if box, _ := r.plate(); box.w() != w || box.h() != h || h >= large.h() || sizes < 8 {
		t.Errorf("it shrank to %v in %d steps, want %dx%d", box, sizes, w, h)
	}
}

func TestTheCapsuleFadesOut(t *testing.T) {
	r := slowRig(t, nil)
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	r.play(time.Second)
	box, _ := r.plate()
	r.event(core.Event{Kind: core.EvState, State: core.StateIdle})
	for _, tg := range r.l.targets {
		if tg.ops.(*loopSurface).visible {
			t.Fatalf("%v is still on screen", tg.t.Action)
		}
	}
	last, fades := 0xff, 0
	r.frames(style.ExitFade+2*morphFrame, func() {
		at, alpha := r.plate()
		if alpha > last || !at.empty() && at != box {
			t.Fatalf("on its way out: alpha %d after %d, at %v", alpha, last, at)
		}
		if alpha < last && alpha > 0 {
			fades++
		}
		last = alpha
	})
	if fades < 3 || r.passive().visible || r.plat.timerOn {
		t.Errorf("%d fading pictures, then visible %t, timer %t", fades, r.passive().visible, r.plat.timerOn)
	}
	// Asked again halfway out, it comes back from there.
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	r.play(time.Second)
	r.event(core.Event{Kind: core.EvState, State: core.StateIdle})
	r.play(style.ExitFade / 2)
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	if at, alpha := r.plate(); alpha == 0 || alpha == 0xff || at.w() != box.w() {
		t.Errorf("back with alpha %d at %v, want it from where it was", alpha, at)
	}
	r.play(time.Second)
	if _, alpha := r.plate(); alpha != 0xff {
		t.Errorf("it stays at alpha %d", alpha)
	}
	r.noFailures(t)
}

// A capture or fazai's own click ends every animation at once, so nothing has to be waited for
// and nothing goes on afterwards.
func TestAGuardEndsTheAnimation(t *testing.T) {
	r := slowRig(t, nil)
	open := func() { r.event(core.Event{Kind: core.EvState, State: core.StateThinking}) }
	guard := func(on bool) { r.ov.guard(on); r.l.settle() }
	open()
	r.play(60 * time.Millisecond)
	guard(true)
	if !r.l.motion.pose.Settled() || !bytes.Equal(r.passive().pix, r.l.rest.pix) {
		t.Error("an opening capsule isn't open once a guard holds")
	}
	guard(false)
	r.play(time.Second)
	r.event(core.Event{Kind: core.EvState, State: core.StateIdle})
	r.play(40 * time.Millisecond)
	guard(true)
	if r.passive().visible || r.plat.timerOn {
		t.Error("a capsule on its way out isn't gone once a guard holds")
	}
	open()
	if !r.l.motion.pose.Settled() || !r.l.motion.next.IsZero() {
		t.Error("a capsule opened during a guard is animated")
	}
	r.event(core.Event{Kind: core.EvState, State: core.StateIdle})
	if r.passive().visible {
		t.Error("a capsule closed during a guard fades")
	}
	guard(false)
	r.noFailures(t)
}

func TestReducedMotionOnlyFades(t *testing.T) {
	r := slowRig(t, nil)
	r.plat.reduced = true
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	at := map[pxRect]bool{}
	fades := 0
	r.frames(time.Second, func() {
		box, alpha := r.plate()
		if alpha > 0 {
			at[box] = true
		}
		if alpha > 0 && alpha < 0xff {
			fades++
		}
	})
	if len(at) != 1 || fades < 3 {
		t.Errorf("opening showed the sizes %v in %d fading pictures, want one size", at, fades)
	}
	r.event(asking(r)...)
	if !r.l.motion.pose.Settled() || r.covered(t) != 2 {
		t.Error("with reduced motion the capsule still grows")
	}
}

// Pages count as read only once the whole capsule is there.
func TestNoPageIsReadOnTheWay(t *testing.T) {
	r := slowRig(t, nil)
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	r.play(time.Second)
	st := loopWaiting("q1", r.clock.t.Add(time.Minute))
	st.Pending.Detail = numbered(300)
	r.ctl.status = st
	r.event(core.Event{Kind: core.EvState, State: core.StateWaiting}, loopApprovalEvent(st))
	if !livePages(r.l.frame) {
		t.Fatal("no pages")
	}
	for !r.l.motion.pose.Settled() {
		if len(r.ov.flushes) != 0 {
			t.Fatal("a page was taken as shown while the capsule still grew")
		}
		r.play(5 * time.Millisecond)
	}
	r.play(20 * time.Millisecond)
	if len(r.ov.flushes) == 0 {
		t.Error("the page is never taken as shown")
	}
}

// Another monitor or edge is no way to go: the capsule is there at once, and one on its way out
// is gone.
func TestTheCapsuleNeverCrossesMonitors(t *testing.T) {
	r := slowRig(t, nil)
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	r.play(60 * time.Millisecond)
	s := r.ctl.settings
	s.HUDEdge = core.HUDBottom
	r.ctl.settings = s
	r.event(core.Event{Kind: core.EvSettings})
	if box, alpha := r.plate(); !r.l.motion.pose.Settled() || alpha != 0xff || box.y1 != 1040-style.HUDMarginBottom {
		t.Errorf("moved to the other edge it is at %v with alpha %d", box, alpha)
	}
	r.event(core.Event{Kind: core.EvState, State: core.StateIdle})
	r.play(30 * time.Millisecond)
	s.HUDEdge = core.HUDTop
	r.ctl.settings = s
	r.event(core.Event{Kind: core.EvSettings})
	if r.passive().visible {
		t.Error("a capsule on its way out went on at the other edge")
	}
	// Moved and wanted again at once, it opens there from nothing.
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	r.play(time.Second)
	r.event(core.Event{Kind: core.EvState, State: core.StateIdle})
	s.HUDEdge = core.HUDBottom
	r.ctl.settings = s
	r.event(core.Event{Kind: core.EvSettings}, core.Event{Kind: core.EvState, State: core.StateThinking})
	if _, alpha := r.plate(); alpha != 0 {
		t.Errorf("it opens at the other edge with alpha %d", alpha)
	}
	r.noFailures(t)
}

// Smaller than the frame it uncovers, the plate keeps its own round corners; larger, it shows
// nothing of the frame's.
func TestMorphKeepsItsCorners(t *testing.T) {
	const side, rad = 60, 14
	mark := func(w, h int) *canvas {
		c := newTestCanvas(t, w, h)
		for i := range c.pix {
			c.pix[i] = 0xff
		}
		return c
	}
	c := newTestCanvas(t, 100, 100)
	small := pxRect{20, 20, 20 + side, 20 + side}
	c.morph(mark(100, 100), c.bounds(), small, rad, 1, 1)
	if a := pixelAt(c, 21, 21)[3]; a != 0 {
		t.Errorf("outside the plate's corner alpha is %d", a)
	}
	if px := pixelAt(c, 24, 24); px == [4]uint8{0xff, 0xff, 0xff, 0xff} {
		t.Error("the frame covers the plate's outline in its corner")
	}
	c.morph(mark(side, side), small, c.bounds(), rad, 1, 1)
	if px := pixelAt(c, 22, 22); px != opaque(style.HUDPlate) {
		t.Errorf("the frame's corner shows on a larger plate: %v", px)
	}
	if px := pixelAt(c, 50, 50); px != [4]uint8{0xff, 0xff, 0xff, 0xff} {
		t.Errorf("the frame isn't uncovered: %v", px)
	}
}

func TestMorphEndsAsTheFrame(t *testing.T) {
	for _, dpi := range []int{96, 120, 144, 192} {
		r := newLoopRig(t, core.Status{State: core.StateIdle})
		r.plat.ss = []screen{loopScreen(t, dpi)}
		r.l.displaysChanged()
		r.event(asking(r)...)
		rest := &r.l.rest
		var c canvas
		if err := c.resize(rest.w, rest.h); err != nil {
			t.Fatal(err)
		}
		c.morph(rest, c.bounds(), c.bounds(), r.l.sc.devf(style.RadiusCapsule), max(1, r.l.sc.devf(1)), 1)
		premultiplied(t, "morph", &c)
		for i := range c.pix {
			if d := int(c.pix[i]) - int(rest.pix[i]); d > 1 || d < -1 {
				t.Fatalf("at %d dpi pixel (%d, %d) is %v, want %v", dpi, i/4%c.w, i/4/c.w, c.pix[i/4*4:i/4*4+4], rest.pix[i/4*4:i/4*4+4])
			}
		}
	}
}
