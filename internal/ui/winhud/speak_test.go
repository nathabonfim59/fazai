package winhud

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

// Every window on screen reads as what it shows.
func TestEveryWindowHasANameAndARole(t *testing.T) {
	r := replyRig(t, numbered(40))
	want := map[Action]spoken{
		ActionClose: {true, "Close"}, ActionCopy: {true, "Copy"}, ActionExpand: {true, "Expand reply"},
		ActionReply: {false, numbered(40)}, ActionBody: {false, "fazai status\nDone\n" + strings.TrimSpace(numbered(40))},
	}
	check := func() {
		t.Helper()
		for a, w := range want {
			if got := r.button(t, a).ops.(*loopSurface).said; got != w {
				t.Errorf("window %d reads as %+v, want %+v", a, got, w)
			}
		}
	}
	check()
	r.click(r.button(t, ActionExpand))
	want[ActionExpand] = spoken{true, "Collapse reply"}
	check()
	if got := r.passive().said.text; got != want[ActionBody].text {
		t.Errorf("the capsule reads as %q", got)
	}
}

func TestAQuestionIsAnnouncedOnce(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateIdle})
	r.ov.guard(true)
	r.event(asking(r)...)
	p := r.passive()
	if len(p.announced) != 0 {
		t.Fatal("a question was announced while a guard hid it")
	}
	r.ov.guard(false)
	r.l.settle()
	if len(p.announced) != 1 || !strings.Contains(p.announced[0], "Run a command?\nRuns on your computer\necho hello") {
		t.Fatalf("announced %q", p.announced)
	}
	for range 3 {
		r.event(core.Event{Kind: core.EvLevel, Level: 0.5}, core.Event{Kind: core.EvAssistantDelta, Text: "and "})
	}
	if len(p.announced) != 1 {
		t.Errorf("announced again: %q", p.announced)
	}
	allow, deny := r.button(t, ActionAllow), r.button(t, ActionDeny)
	if a, d := allow.ops.(*loopSurface).said, deny.ops.(*loopSurface).said; a != (spoken{true, "Allow"}) || d != (spoken{true, "Deny"}) {
		t.Errorf("the buttons read as %+v and %+v", a, d)
	}
	st := loopWaiting("q2", r.clock.t.Add(time.Minute))
	r.ctl.status = st
	r.event(loopApprovalEvent(st))
	if len(p.announced) != 2 {
		t.Errorf("another question: announced %q", p.announced)
	}
}

// A streaming answer doesn't chatter: it is given to readers once, when it is complete.
func TestAStreamingAnswerIsNotRenamed(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateThinking})
	n := r.passive().names
	for _, w := range []string{"All ", "is ", "set."} {
		r.event(core.Event{Kind: core.EvAssistantDelta, Text: w})
	}
	if got := r.passive().names; got != n {
		t.Errorf("the capsule was named %d times while the answer came in", got-n)
	}
	r.event(core.Event{Kind: core.EvAssistantMessage, Text: "All is set."}, core.Event{Kind: core.EvState, State: core.StateDone})
	if got := r.passive().said.text; !strings.HasSuffix(got, "All is set.") {
		t.Errorf("it reads as %q", got)
	}
	if slices.ContainsFunc(r.plat.surfaces, func(s *loopSurface) bool { return len(s.announced) > 0 }) {
		t.Error("an answer interrupts the reader")
	}
}

// A question that can't be answered now isn't announced until it can.
func TestAPausedQuestionWaits(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateIdle})
	r.ov.guard(true)
	r.event(asking(r)...)
	r.event(core.Event{Kind: core.EvState, State: core.StatePaused})
	r.ov.guard(false)
	r.l.settle()
	if p := r.passive(); !r.l.frame.Scene.HasApproval || len(p.announced) != 0 {
		t.Fatalf("while paused: question %t, announced %q", r.l.frame.Scene.HasApproval, p.announced)
	}
	r.event(core.Event{Kind: core.EvState, State: core.StateWaiting})
	if p := r.passive(); len(p.announced) != 1 {
		t.Errorf("after resuming: announced %q", p.announced)
	}
}
