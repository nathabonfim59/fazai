package winhud

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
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

// askAloud shows st on a rig whose shortcuts work as the test set them up, and gives what readers
// were told.
func askAloud(t *testing.T, st core.Status, sys shortcut.System, set func(*loopSurface, *fakeHands)) (*loopRig, *[]string) {
	t.Helper()
	r, h := newLoopRig(t, core.Status{State: core.StateIdle}), &fakeHands{}
	r.l.answers.watch(sys, h)
	if set != nil {
		set(r.passive(), h)
	}
	r.ctl.status = st
	r.event(core.Event{Kind: core.EvState, State: core.StateWaiting}, loopApprovalEvent(st))
	return r, &r.passive().announced
}

// Who can't use the mouse hears the keys, and only keys that work.
func TestAQuestionSaysHowToAnswerIt(t *testing.T) {
	taken := errors.New("taken")
	for _, c := range []struct {
		name        string
		sys         shortcut.System
		set         func(*loopSurface, *fakeHands)
		says        string
		allow, deny string
	}{
		{"both", shortcut.Windows, nil, "Press Ctrl+Alt+Enter to allow it. Press Ctrl+Alt+Backspace to deny it.",
			"Allow, Ctrl+Alt+Enter", "Deny, Ctrl+Alt+Backspace"},
		{"on macOS", shortcut.Mac, nil, "Press Control-Option-Return to allow it. Press Control-Option-Delete to deny it.",
			"Allow, Control-Option-Return", "Deny, Control-Option-Delete"},
		{"Allow's taken", shortcut.Windows, func(s *loopSurface, _ *fakeHands) { s.answerErr[answerAllow] = taken },
			"Press Ctrl+Alt+Backspace to deny it.", "Allow", "Deny, Ctrl+Alt+Backspace"},
		{"nobody watches the hand", shortcut.Windows, func(_ *loopSurface, h *fakeHands) { h.err = taken },
			"Use the mouse to answer.", "Allow", "Deny"},
	} {
		r, told := askAloud(t, loopWaiting("q1", loopExpiry), c.sys, c.set)
		if len(*told) != 1 || !strings.HasSuffix((*told)[0], "\necho hello\n"+c.says) {
			t.Errorf("%s: announced %q", c.name, *told)
		}
		for a, want := range map[Action]string{ActionAllow: c.allow, ActionDeny: c.deny} {
			if got := r.button(t, a).ops.(*loopSurface).said.text; got != want {
				t.Errorf("%s: a button reads as %q, want %q", c.name, got, want)
			}
		}
		if got := r.button(t, ActionBody).ops.(*loopSurface).said.text; !strings.HasSuffix(got, c.says) {
			t.Errorf("%s: the capsule reads as %q", c.name, got)
		}
	}
}

// A long question can be read and answered from start to end with what is said alone.
func TestALongQuestionSaysHowToGoOn(t *testing.T) {
	r, told := askAloud(t, pagedWaiting("q1"), shortcut.Windows, nil)
	const first = "This question has more than one page. Press Ctrl+Alt+Page Down for the next page. Allow comes after the last page.\n"
	if len(*told) != 1 || !strings.HasPrefix((*told)[0], first) || !strings.Contains((*told)[0], "echo line 149") ||
		!strings.HasSuffix((*told)[0], "\nPress Ctrl+Alt+Backspace to deny it.") {
		t.Fatalf("announced %q", *told)
	}
	for r.offers(ActionNext) {
		r.confirm(nil)
		r.ov.guard(true) // a look at the screen says nothing again
		r.l.settle()
		r.ov.guard(false)
		r.l.settle()
		r.confirm(nil)
		if n := r.l.frame.Page; len(*told) != n {
			t.Fatalf("%d announcements on page %d: %q", len(*told), n, (*told)[1:])
		}
		r.key(pageKeyNext)
	}
	last := r.l.frame.Page
	if len(*told) != last-1 || last < 3 {
		t.Fatalf("the last page was announced before its Allow: %q", (*told)[1:])
	}
	r.confirm(nil)
	r.confirm(nil)
	if !r.passive().answers[answerAllow] {
		t.Fatal("no shortcut for Allow on the last page")
	}
	if len(*told) != last || (*told)[1] != "Page 2. Press Ctrl+Alt+Page Down for the next page. Press Ctrl+Alt+Backspace to deny it." ||
		(*told)[last-1] != fmt.Sprintf("Page %d, the last one. Press Ctrl+Alt+Enter to allow it. Press Ctrl+Alt+Backspace to deny it.", last) {
		t.Errorf("announced %q", (*told)[1:])
	}

	_, told = askAloud(t, pagedWaiting("q1"), shortcut.Windows, func(s *loopSurface, _ *fakeHands) {
		s.keyErr[pageKeyNext] = errors.New("taken")
	})
	if len(*told) != 1 || !strings.HasPrefix((*told)[0], "This question has more than one page. Other apps have the keys for turning pages.") {
		t.Errorf("without the key: announced %q", *told)
	}
}

// Whether the keys work is known once the buttons are on screen, so nothing is said before.
func TestALongQuestionWaitsForItsKeys(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateIdle})
	r.l.answers.watch(shortcut.Windows, &fakeHands{})
	r.passive().keyErr[pageKeyNext] = errors.New("taken")
	r.ov.late = true
	r.ctl.status = pagedWaiting("q1")
	r.event(core.Event{Kind: core.EvState, State: core.StateWaiting}, loopApprovalEvent(r.ctl.status))
	r.land()
	if told := r.passive().announced; len(told) != 0 {
		t.Fatalf("announced too soon: %.200q", told)
	}
	r.ov.late = false
	r.l.settle()
	if told := r.passive().announced; len(told) != 1 || strings.Contains(told[0], "Page Down") {
		t.Errorf("announced %.200q", told)
	}
	if got := r.button(t, ActionBody).ops.(*loopSurface).said.text; strings.Contains(got, "Page Down") {
		t.Errorf("the capsule still reads as %.200q", got)
	}
}

// Whatever a question gets to say on screen is said aloud too.
func TestNothingOfAQuestionGoesUnsaid(t *testing.T) {
	s := layout.Scene{Shape: layout.Panel, HasApproval: true}
	v := reflect.ValueOf(&s.Approval).Elem()
	for i := range v.NumField() {
		if v.Field(i).Kind() == reflect.String {
			v.Field(i).SetString("the " + v.Type().Field(i).Name)
		}
	}
	text := layout.Spoken(s)
	for i := range v.NumField() {
		if f := v.Field(i); f.Kind() == reflect.String && v.Type().Field(i).Name != "ID" && !strings.Contains(text, f.String()) {
			t.Errorf("%s isn't said", v.Type().Field(i).Name)
		}
	}
}
