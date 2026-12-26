package winhud

import (
	"errors"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
)

func (s *loopSurface) registerAnswerKey(k answerKey) error {
	if s.answers[k] {
		*s.log = append(*s.log, "shortcut registered twice")
	}
	if s.answerErr[k] != nil {
		return s.answerErr[k]
	}
	s.answers[k] = true
	return nil
}

func (s *loopSurface) unregisterAnswerKey(k answerKey) error {
	if s.unkeyErr != nil {
		return s.unkeyErr
	}
	s.answers[k] = false
	return nil
}

// fakeHands is what the takeover watcher saw.
type fakeHands struct {
	at      [answerKeys]time.Time
	err     error
	stopped bool
}

func (h *fakeHands) Last(k int) time.Time { return h.at[k] }
func (h *fakeHands) Ready() error         { return h.err }
func (h *fakeHands) Stop()                { h.stopped = true }

// newAnswerRig shows st with a watcher that works. The question has just appeared.
func newAnswerRig(t *testing.T, st core.Status) (*loopRig, *fakeHands) {
	t.Helper()
	r := newLoopRig(t, st)
	h := &fakeHands{}
	r.l.answers.hand = h
	r.l.settle()
	return r, h
}

// hotKey is what the system reports of a shortcut, whoever pressed it.
func (r *loopRig) hotKey(k answerKey) {
	r.passive().in(pointerAnswerKey, int(k), 0, r.plat.stamp())
	r.l.settle()
}

// byHand is the user pressing it.
func (r *loopRig) byHand(h *fakeHands, k answerKey) {
	h.at[k] = r.clock.now()
	r.hotKey(k)
}

func (r *loopRig) wantAnswers(t *testing.T, want ...loopAnswer) {
	t.Helper()
	if len(r.ctl.answers) != len(want) || len(want) > 0 && r.ctl.answers[0] != want[0] {
		t.Fatalf("answers %v, want %v", r.ctl.answers, want)
	}
}

var bothAnswers = [answerKeys]bool{true, true}

func TestAnswerFromTheKeyboard(t *testing.T) {
	for k, allow := range map[answerKey]bool{answerAllow: true, answerDeny: false} {
		r, h := newAnswerRig(t, loopWaiting("q1", loopExpiry))
		if r.passive().answers != bothAnswers {
			t.Fatalf("held %v with a question open", r.passive().answers)
		}
		r.clock.advance(answerDelay)
		r.byHand(h, k)
		r.wantAnswers(t, loopAnswer{"q1", allow})
		if r.passive().answers != [answerKeys]bool{} {
			t.Error("shortcuts held after the answer")
		}
		r.noFailures(t)
	}
}

func TestAnswerKeysRefuse(t *testing.T) {
	for name, press := range map[string]func(r *loopRig, h *fakeHands){
		"a program's press": func(r *loopRig, h *fakeHands) { r.hotKey(answerAllow); r.hotKey(answerDeny) },
		"a program's press after the user's": func(r *loopRig, h *fakeHands) {
			h.at[answerAllow] = r.clock.now()
			r.clock.advance(handSlack + time.Millisecond)
			r.hotKey(answerAllow)
		},
		"no watcher": func(r *loopRig, h *fakeHands) { h.err = errors.New("no"); r.byHand(h, answerAllow) },
		"a guard": func(r *loopRig, h *fakeHands) {
			in := r.passive().in
			r.ov.guard(true)
			h.at[answerAllow] = r.clock.now()
			in(pointerAnswerKey, int(answerAllow), 0, r.plat.stamp())
			r.ov.guard(false)
			r.l.settle()
		},
		"pressed before a guard": func(r *loopRig, h *fakeHands) {
			h.at[answerAllow] = r.clock.now()
			r.passive().in(pointerAnswerKey, int(answerAllow), 0, r.plat.stamp())
			r.ov.guard(true)
			r.ov.guard(false)
			r.l.settle()
		},
		"another question by then": func(r *loopRig, h *fakeHands) {
			h.at[answerAllow] = r.clock.now()
			r.passive().in(pointerAnswerKey, int(answerAllow), 0, r.plat.stamp())
			st := loopWaiting("q2", loopExpiry)
			r.ctl.status = st
			r.event(loopApprovalEvent(st))
		},
		"the controller asks something else": func(r *loopRig, h *fakeHands) {
			r.ctl.status = loopWaiting("q2", loopExpiry)
			r.byHand(h, answerAllow)
			r.byHand(h, answerDeny)
		},
		"another text under the same id": func(r *loopRig, h *fakeHands) {
			r.ctl.status.Pending.Detail = "rm -rf ~"
			r.byHand(h, answerAllow)
		},
		"answered already elsewhere": func(r *loopRig, h *fakeHands) {
			r.ctl.status.State, r.ctl.status.Pending = core.StateThinking, nil
			r.byHand(h, answerAllow)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, h := newAnswerRig(t, loopWaiting("q1", loopExpiry))
			r.clock.advance(time.Second)
			press(r, h)
			r.wantAnswers(t)
			r.noFailures(t)
		})
	}
}

func TestAnswerKeysWaitABit(t *testing.T) {
	for _, k := range []answerKey{answerAllow, answerDeny} {
		r, h := newAnswerRig(t, loopWaiting("q1", loopExpiry))
		r.clock.advance(answerDelay - time.Millisecond)
		r.byHand(h, k)
		r.clock.advance(100 * time.Millisecond)
		r.l.settle()
		r.wantAnswers(t)
		// The next question starts over.
		r.clock.advance(time.Minute)
		st := loopWaiting("q2", r.clock.now().Add(time.Hour))
		r.ctl.status = st
		r.event(loopApprovalEvent(st))
		r.byHand(h, k)
		r.wantAnswers(t)
		r.clock.advance(answerDelay)
		r.byHand(h, k)
		r.wantAnswers(t, loopAnswer{"q2", k == answerAllow})
	}
}

// On macOS the watcher may tell of a press later than the system does.
func TestAnswerWaitsForTheWatcher(t *testing.T) {
	r, h := newAnswerRig(t, loopWaiting("q1", loopExpiry))
	r.clock.advance(time.Second)
	at := r.clock.now()
	r.hotKey(answerAllow)
	r.clock.advance(50 * time.Millisecond)
	h.at[answerAllow] = at
	r.l.settle()
	r.wantAnswers(t, loopAnswer{"q1", true})
}

func TestAllowKeyNeedsEveryPage(t *testing.T) {
	st := pagedWaiting("q1")
	st.Pending.Expires = time.Time{}
	r, h := newAnswerRig(t, st)
	for r.offers(ActionNext) {
		if r.passive().answers != [answerKeys]bool{answerDeny: true} {
			t.Fatalf("held %v on page %d", r.passive().answers, r.l.frame.Page)
		}
		r.clock.advance(time.Second)
		r.byHand(h, answerAllow)
		r.confirm(nil)
		r.key(pageKeyNext)
	}
	r.wantAnswers(t)
	r.clock.advance(time.Minute) // however long the pages took, Allow is new
	r.confirm(nil)
	if r.passive().answers != bothAnswers {
		t.Fatalf("held %v with every page seen", r.passive().answers)
	}
	r.byHand(h, answerAllow)
	r.wantAnswers(t)
	r.clock.advance(answerDelay)
	r.byHand(h, answerAllow)
	r.wantAnswers(t, loopAnswer{"q1", true})
}

func TestAnswerKeysComeAndGo(t *testing.T) {
	r, h := newAnswerRig(t, loopWaiting("q1", loopExpiry))
	s := r.passive()
	if err := r.ov.release(); err != nil || s.answers != [answerKeys]bool{} {
		t.Fatalf("before a guard: held %v, %v", s.answers, err)
	}
	r.l.settle()
	if s.answers != bothAnswers {
		t.Fatal("not taken again after the guard")
	}
	s.unkeyErr = errors.New("stuck")
	if r.ov.release() == nil {
		t.Error("a guard may run with a shortcut still held")
	}
	s.unkeyErr = nil
	h.err = errors.New("gone")
	r.l.settle()
	if s.answers != [answerKeys]bool{} {
		t.Error("held with no watcher")
	}
	h.err = nil
	// Another app has one: the other still works, and it is asked for once a question.
	s.answerErr[answerAllow] = errors.New("taken")
	r.l.settle()
	if s.answers != [answerKeys]bool{answerDeny: true} {
		t.Errorf("held %v", s.answers)
	}
	s.answerErr[answerAllow] = nil
	r.l.settle()
	if s.answers[answerAllow] {
		t.Error("asked again within the question")
	}
	r.ctl.status = core.Status{State: core.StateThinking}
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking})
	if s.answers != [answerKeys]bool{} {
		t.Errorf("held %v with no question", s.answers)
	}
	if err := r.l.close(); err != nil || !h.stopped {
		t.Errorf("close: %v, watcher stopped %v", err, h.stopped)
	}
}
