package winhud

import (
	"bytes"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/hud/dots"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
)

// play passes d and settles, telling the loop's timer when it was due.
func (r *loopRig) play(d time.Duration) {
	for end := r.clock.t.Add(d); r.clock.t.Before(end); {
		r.clock.advance(5 * time.Millisecond)
		if r.plat.timerOn && !r.clock.t.Before(r.l.armed) {
			r.plat.timerOn = false
			r.l.timer()
			r.l.settle()
		}
	}
}

func (r *loopRig) presentsIn(d time.Duration) int {
	n := r.passive().presents
	r.play(d)
	return r.passive().presents - n
}

func TestTheDotsMoveOnlyWhileFazaiListensOrWorks(t *testing.T) {
	for st, moves := range map[core.State]bool{
		core.StateListening: true, core.StateThinking: true, core.StateActing: true,
		core.StateDone: false, core.StateError: false, core.StatePaused: false,
	} {
		r := newLoopRig(t, core.Status{State: core.StateIdle})
		r.event(core.Event{Kind: core.EvState, State: st})
		if r.l.frame == nil {
			t.Fatalf("%s shows no capsule", st)
		}
		r.play(time.Second)
		n := r.presentsIn(time.Second)
		if moves && (n < 25 || n > 34) || !moves && n != 0 {
			t.Errorf("%s: %d pictures in a second", st, n)
		}
		if !moves && !r.l.motion.next.IsZero() {
			t.Errorf("%s: a timer runs with nothing moving", st)
		}
		r.noFailures(t)
	}
}

func TestTheDotsFollowTheVoice(t *testing.T) {
	light := func(level float64) (sum int) {
		r := newLoopRig(t, core.Status{State: core.StateListening})
		r.event(core.Event{Kind: core.EvLevel, Level: level})
		r.play(700 * time.Millisecond)
		at := r.l.sc.rect(r.l.frame.Lead)
		// Off the middle row, where only a voice reaches.
		for y := at.y0; y < at.y0+at.h()/3; y++ {
			for x := at.x0; x < at.x1; x++ {
				sum += int(pixelAt(&r.l.rest, x, y)[1])
			}
		}
		if !bytes.Equal(r.passive().pix, r.l.rest.pix) {
			t.Error("the window doesn't show the last picture")
		}
		once := paintFor(t, r.l.painter)(Target{})
		r.l.painter.drawMark(once, r.l.motion.field, r.l.motion.tint.Color())
		if !bytes.Equal(once.pix, r.l.rest.pix) {
			t.Error("earlier pictures show through the last one")
		}
		return sum
	}
	if quiet, loud := light(0), light(0.9); loud <= quiet*11/10 {
		t.Errorf("a loud voice lights %d, silence %d", loud, quiet)
	}
}

func TestNothingMovesForACaptureOrAClick(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateThinking})
	if r.presentsIn(300*time.Millisecond) == 0 {
		t.Fatal("the dots don't move")
	}
	r.ov.guard(true)
	r.l.settle()
	if n := r.presentsIn(time.Second); n != 0 || !r.l.motion.next.IsZero() {
		t.Errorf("%d pictures during a guard, the next due %v", n, r.l.motion.next)
	}
	r.ov.guard(false)
	r.l.settle()
	if r.presentsIn(300*time.Millisecond) == 0 {
		t.Error("the dots stay still after the guard")
	}
}

func TestReducedMotionStillsTheDots(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateIdle})
	r.plat.reduced = true
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	r.play(2 * time.Second)
	if n := r.presentsIn(time.Second); n != 0 {
		t.Errorf("%d pictures in a second with reduced motion", n)
	}
	// Turned off while it moves: noticed within a second.
	r = newLoopRig(t, core.Status{State: core.StateThinking})
	r.play(100 * time.Millisecond)
	r.plat.reduced = true
	r.play(2 * looksEvery)
	if n := r.presentsIn(time.Second); n != 0 {
		t.Errorf("%d pictures in a second after the user turned animations off", n)
	}
}

func TestStillStatesShowTheirIcon(t *testing.T) {
	for st, want := range map[core.State]icon.Icon{
		core.StateThinking: "", core.StateDone: icon.Done, core.StateError: icon.Failed,
		core.StatePaused: icon.Pause, core.StateWaiting: icon.Hand,
	} {
		p, _ := newTestPainter(t, 144)
		prepareOK(t, p, fullView(st), Bounds{W: 1706, H: 924})
		f := p.current()
		if f.Mark != want || f.Lead.Empty() {
			t.Errorf("%s: mark %q in %v, want %q", st, f.Mark, f.Lead, want)
		}
		var c canvas
		if err := p.fit(&c); err != nil {
			t.Fatal(err)
		}
		if err := p.paint(&c, Target{}); err != nil {
			t.Fatal(err)
		}
		field := dots.New()
		part := p.drawMark(&c, field, f.DotColor)
		if !changedOnlyIn(&c, &p.base, part) {
			t.Errorf("%s: the mark drew outside %v, or nothing", st, part)
		}
		if a := testing.AllocsPerRun(10, func() { p.drawMark(&c, field, f.DotColor) }); a != 0 {
			t.Errorf("%s: drawing the mark allocates %v", st, a)
		}
	}
}

func changedOnlyIn(c, base *canvas, part pxRect) bool {
	some := false
	for y := range c.h {
		for x := range c.w {
			if pixelAt(c, x, y) == pixelAt(base, x, y) {
				continue
			}
			if x < part.x0 || x >= part.x1 || y < part.y0 || y >= part.y1 {
				return false
			}
			some = true
		}
	}
	return some
}

// One picture of the working dots: the field's step and the drawing.
func BenchmarkDotPicture(b *testing.B) {
	p, _ := newTestPainter(b, 144)
	prepareOK(b, p, fullView(core.StateThinking), Bounds{W: 1706, H: 924})
	var c canvas
	if err := p.fit(&c); err != nil {
		b.Fatal(err)
	}
	field := dots.New()
	for _, m := range []struct {
		name string
		mode dots.Mode
	}{{"work", dots.Work}, {"voice", dots.Voice}} {
		field.SetMode(m.mode)
		field.SetLevel(0.7)
		b.Run(m.name+"/step", func(b *testing.B) {
			for b.Loop() {
				field.Advance(31 * time.Millisecond)
			}
		})
		b.Run(m.name+"/draw", func(b *testing.B) {
			for b.Loop() {
				p.drawMark(&c, field, p.frame.DotColor)
			}
		})
	}
}
