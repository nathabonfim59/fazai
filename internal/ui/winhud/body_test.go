package winhud

import (
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

func (r *loopRig) body(t *testing.T) (*target, *loopSurface) {
	t.Helper()
	tg := r.button(t, ActionBody)
	return tg, tg.ops.(*loopSurface)
}

// later lets d pass, with the timer the loop armed.
func (r *loopRig) later(d time.Duration) {
	r.clock.advance(d)
	r.l.timer()
	r.l.settle()
	r.land()
}

// The pointer anywhere on the capsule holds a finished answer, and leaving lets it go.
func TestThePointerOnTheCapsuleHoldsTheAnswer(t *testing.T) {
	r := replyRig(t, "All set.")
	tg, s := r.body(t)
	if tg != r.l.targets[0] || s.w != r.passive().w || s.h != r.passive().h || s.x != r.passive().x || s.y != r.passive().y {
		t.Fatalf("the body is window %d, %dx%d at %d,%d under a capsule of %dx%d at %d,%d", tg.index, s.w, s.h, s.x, s.y,
			r.passive().w, r.passive().h, r.passive().x, r.passive().y)
	}
	presents, capsule := s.presents, r.passive().presents
	r.input(tg, pointerMove, 3, 60)
	r.later(time.Hour)
	if !r.passive().visible {
		t.Fatal("the answer went away under the pointer")
	}
	r.input(tg, pointerDown, 3, 60)
	r.input(tg, pointerUp, 3, 60)
	if s.presents != presents || r.passive().presents != capsule || !r.passive().visible {
		t.Error("the pointer on the body drew something")
	}
	r.input(tg, pointerLeave, 0, 0)
	r.later(time.Hour)
	if r.passive().visible || s.visible {
		t.Error("the answer stays without the pointer")
	}
	r.noFailures(t)
}

func TestTheBodyIsNotDrawnAgain(t *testing.T) {
	r := replyRig(t, numbered(40))
	_, s := r.body(t)
	presents, capsule := s.presents, r.passive().presents
	r.input(r.button(t, ActionReply), pointerWheel, -wheelNotch, 0)
	if r.passive().presents == capsule || s.presents != presents {
		t.Errorf("scrolling drew the capsule %d times and the body %d", r.passive().presents-capsule, s.presents-presents)
	}
}

// Seen, the body would darken what the capsule shows; clear, Windows would let clicks through.
func TestTheBodyIsNotSeen(t *testing.T) {
	r := replyRig(t, "All set.")
	_, s := r.body(t)
	for i := 0; i < len(s.pix); i += 4 {
		if [4]byte(s.pix[i:i+4]) != [4]byte{0, 0, 0, 1} {
			t.Fatalf("pixel %d is %v", i/4, s.pix[i:i+4])
		}
	}
}

// It keeps the hold while the capsule grows under a still pointer.
func TestTheHoldSurvivesAGrowingCapsule(t *testing.T) {
	r := replyRig(t, numbered(40))
	tg, s := r.body(t)
	r.input(tg, pointerMove, 3, 60)
	h := s.h
	r.l.model.SetExpanded(true)
	r.l.dirty = true
	r.l.settle()
	r.land()
	if s.h <= h || s.h != r.passive().h {
		t.Fatalf("the body is %d high under a capsule of %d", s.h, r.passive().h)
	}
	if !r.l.model.View().Hovered {
		t.Error("growing let the answer go")
	}
}

// Yolo's idle marker can be up all day: clicks go through it.
func TestTheIdleMarkerTakesNoClicks(t *testing.T) {
	st := core.DefaultSettings()
	st.Approvals = core.ApproveYolo
	r := newLoopRig(t, core.Status{State: core.StateIdle, Settings: st})
	if !r.passive().visible {
		t.Fatal("no marker")
	}
	for _, tg := range r.l.targets {
		if tg.inUse {
			t.Errorf("a window takes the mouse for %v", tg.t)
		}
	}
}

// fazai's own click goes through the body, and a guard lets go of the hold.
func TestAGuardEndsTheHold(t *testing.T) {
	r := replyRig(t, "All set.")
	tg, s := r.body(t)
	if s.role != roleInteractive {
		t.Errorf("the body has role %v: no guard makes it let input through", s.role)
	}
	r.input(tg, pointerMove, 3, 60)
	r.ov.guard(true)
	r.l.settle()
	if r.l.model.View().Hovered {
		t.Error("held during a guard")
	}
	r.input(tg, pointerMove, 4, 60)
	if r.l.model.View().Hovered {
		t.Error("fazai's own pointer holds the answer")
	}
}
