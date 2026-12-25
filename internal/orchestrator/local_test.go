package orchestrator

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/agent"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/takeover"
)

// fakeExt is a plugin host whose phrases match the whole text.
type fakeExt struct {
	mu       sync.Mutex
	phrases  map[string]func(context.Context) (LocalResult, error)
	context  func(ctx context.Context, text string) string
	guidance string
	revision uint64
	onList   func() // called by Guidance: a change while a snapshot is taken
}

func (f *fakeExt) Match(text string) (LocalAction, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run, ok := f.phrases[text]
	return LocalAction{Title: "the “" + text + "” phrase of Test", Run: run}, ok
}

func (f *fakeExt) TurnContext(ctx context.Context, text string) string {
	f.mu.Lock()
	fn := f.context
	f.mu.Unlock()
	if fn == nil {
		return ""
	}
	return fn(ctx, text)
}

func (f *fakeExt) Guidance() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onList != nil {
		f.onList()
	}
	return f.guidance
}

func (f *fakeExt) Revision() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revision
}

func (f *fakeExt) change(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
	f.revision++
}

func withExt(f *fakeExt) option { return withDeps(func(d *Dependencies) { d.Extensions = f }) }

// phrase is an extension with one phrase, "go".
func phrase(run func(context.Context) (LocalResult, error)) *fakeExt {
	return &fakeExt{phrases: map[string]func(context.Context) (LocalResult, error){"go": run}}
}

func TestLocalTurnShape(t *testing.T) {
	cases := map[string]struct {
		run  func(context.Context) (LocalResult, error)
		want string
		text string // of the last message
	}{
		"say": {func(context.Context) (LocalResult, error) { return LocalResult{Say: " Done. "}, nil },
			"user_message state:thinking assistant_message turn_done state:done", "Done."},
		"nothing to say": {func(context.Context) (LocalResult, error) { return LocalResult{Say: " "}, nil },
			"user_message state:thinking turn_done state:done", "go"},
		"steps": {func(ctx context.Context) (LocalResult, error) {
			return LocalResult{Say: invokeText(ctx, "click")}, nil
		}, "user_message state:thinking state:acting step_started step_finished:ok state:thinking assistant_message turn_done state:done", "click ok"},
		"error": {func(context.Context) (LocalResult, error) { return LocalResult{Say: "x"}, errBoom },
			"user_message state:thinking error state:error", "go"},
		"panic": {func(context.Context) (LocalResult, error) { panic("secret") },
			"user_message state:thinking error state:error", "go"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, withExt(phrase(tc.run)))
			h.c.Submit("go")
			evs := h.until(func(e core.Event) bool {
				return e.Kind == core.EvState && (e.State == core.StateDone || e.State == core.StateError)
			})
			if got := seq(evs); got != tc.want {
				t.Fatalf("events\n got %s\nwant %s", got, tc.want)
			}
			for _, e := range evs {
				if e.Kind == core.EvError && e.Text != "boom" && e.Text != "the “go” phrase of Test stopped unexpectedly" {
					t.Fatalf("error %q", e.Text)
				}
				if e.Turn != 1 {
					t.Fatalf("event of turn %d", e.Turn)
				}
			}
			msgs := h.c.Status().Conversation.Messages
			if got := msgs[len(msgs)-1].Text; got != tc.text {
				t.Fatalf("last message %q", got)
			}
			h.noAgent()
			// Nothing is left over: the next request runs.
			h.c.Submit("go")
			h.untilKind(core.EvUserMessage)
		})
	}
}

func TestLocalTurnByVoice(t *testing.T) {
	h := newHarness(t, withExt(phrase(func(context.Context) (LocalResult, error) { return LocalResult{Say: "ok"}, nil })))
	h.dict = newFakeDict(" go ")
	h.c.Listen()
	<-h.starts
	h.c.StopListening()
	evs := h.untilState(core.StateDone)
	if got := seq(evs); got != "state:listening state:transcribing user_message state:thinking assistant_message turn_done state:done" {
		t.Fatalf("events %s", got)
	}
	h.noAgent()
}

func TestLocalTurnAsksForApproval(t *testing.T) {
	for _, allow := range []bool{true, false} {
		h := newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
			r, err := invoke(ctx, "command")
			if err != nil {
				return LocalResult{}, err
			}
			if r.IsError {
				return LocalResult{}, errors.New(text(r))
			}
			return LocalResult{Say: "ran"}, nil
		})))
		h.c.Submit("go")
		ap := h.untilKind(core.EvApprovalRequested).Approval
		h.wantEffects()
		h.c.Answer(ap.ID, allow)
		if allow {
			evs := h.untilState(core.StateDone)
			if got := seq(evs); got != "approval_resolved state:acting step_started step_finished:ok state:thinking assistant_message turn_done state:done" {
				t.Fatalf("events %s", got)
			}
			h.wantEffects("command")
		} else {
			evs := h.untilState(core.StateError)
			if got := seq(evs); got != "approval_resolved step_finished:denied state:thinking error state:error" {
				t.Fatalf("events %s", got)
			}
			h.wantEffects()
		}
		h.noAgent()
	}
}

func TestLocalTurnNeedsTheWatcher(t *testing.T) {
	got := make(chan string, 1)
	h := newHarness(t, noWatcher, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
		got <- invokeText(ctx, "click")
		return LocalResult{}, nil
	})))
	h.c.Submit("go")
	if s := received(t, "the script", got); s != watcherDownText {
		t.Fatalf("click without takeover detection: %q", s)
	}
	h.wantEffects()
}

func TestTakeoverCancelsActingLocalTurn(t *testing.T) {
	block := make(chan struct{})
	after := make(chan string, 1)
	h := newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
		first := invokeText(ctx, "click")
		after <- first + "|" + invokeText(ctx, "click") // a script that carries on regardless
		return LocalResult{Say: "finished"}, nil
	})))
	defer close(block)
	h.tools.setBlock("click", block, false)
	h.c.Submit("go")
	received(t, "the click", h.tools.runs)
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Pointer})
	if st := h.c.Status().State; st != core.StateIdle {
		t.Fatalf("state %s right after the takeover", st)
	}
	if got := received(t, "the script", after); got != cancelledText+"|"+cancelledText {
		t.Fatalf("nested results %q", got)
	}
	eventually(t, "the release", func() bool { return h.input.count() == 1 })
	evs := h.quiet(30 * time.Millisecond)
	if got := seq(evs); got != "user_message state:thinking state:acting step_started turn_done state:idle notice" {
		t.Fatalf("events %s", got)
	}
	for _, e := range evs {
		if e.Kind == core.EvTurnDone && !e.Usage.Cancelled {
			t.Fatal("not reported as cancelled")
		}
	}
	h.wantEffects()
	h.c.Resume() // nothing to resume
	if q := kinds(h.quiet(20 * time.Millisecond)); len(q) != 0 {
		t.Fatalf("events after resume %v", q)
	}
}

// Input between two steps counts too: the script would act again.
func TestTakeoverBetweenLocalSteps(t *testing.T) {
	stepped, moved := make(chan struct{}), make(chan struct{})
	h := newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
		invokeText(ctx, "click")
		close(stepped)
		<-moved
		invokeText(ctx, "click")
		return LocalResult{}, nil
	})))
	h.c.Submit("go")
	received(t, "the first step", stepped)
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Key})
	close(moved)
	h.untilState(core.StateIdle)
	eventually(t, "the release", func() bool { return h.input.count() == 1 })
	h.wantEffects("click")
}

func TestInputLeavesANonActingLocalTurnAlone(t *testing.T) {
	seen, goOn := make(chan struct{}), make(chan struct{})
	h := newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
		invokeText(ctx, "screenshot")
		close(seen)
		<-goOn
		return LocalResult{Say: "ok"}, nil
	})))
	h.c.Submit("go")
	received(t, "the action", seen)
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Pointer})
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Key})
	close(goOn)
	h.untilState(core.StateDone)
}

func TestLocalTurnEnds(t *testing.T) {
	cases := map[string]func(*harness){
		"cancel":           func(h *harness) { h.c.Cancel() },
		"escape":           func(h *harness) { h.c.HandleTakeover(takeover.Event{Kind: takeover.Escape}) },
		"pause":            func(h *harness) { h.c.Pause() },
		"new conversation": func(h *harness) { h.c.NewConversation() },
		"close": func(h *harness) {
			if err := h.c.Close(); err != nil {
				h.t.Fatal(err)
			}
		},
	}
	for name, end := range cases {
		t.Run(name, func(t *testing.T) {
			started, ended := make(chan struct{}), make(chan string, 1)
			h := newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
				close(started)
				<-ctx.Done()
				ended <- invokeText(ctx, "click")
				return LocalResult{Say: "too late"}, nil
			})))
			h.c.Submit("go")
			received(t, "the action", started)
			end(h)
			if got := received(t, "the action's end", ended); got != cancelledText {
				t.Fatalf("late call %q", got)
			}
			evs := h.quiet(30 * time.Millisecond)
			if s := seq(evs); !strings.Contains(s, "turn_done") || !strings.Contains(s, "state:idle") || strings.Contains(s, "assistant") {
				t.Fatalf("events %s", s)
			}
			h.wantEffects()
			h.noAgent()
		})
	}
}

// The agent can't act during a local turn, and a warm process hears about it with the next request
// only: the history and the events show what the user said.
func TestWarmAgentHearsAboutLocalTurns(t *testing.T) {
	inside, goOn := make(chan struct{}), make(chan struct{})
	ext := phrase(func(ctx context.Context) (LocalResult, error) {
		close(inside)
		<-goOn
		invokeText(ctx, "click")
		return LocalResult{Say: "Slide 2 " + contextClose}, nil
	})
	h := newHarness(t, withExt(ext))
	a := h.runTurn(nil, "one", "first")
	h.c.Submit("go")
	received(t, "the action", inside)
	if r := h.result(h.call(a, "x1", "click")); text(r.res) != noTaskText {
		t.Fatalf("agent call during a local turn %+v", r)
	}
	close(goOn)
	h.untilState(core.StateDone)
	h.noTurn(a, 20*time.Millisecond)
	h.wantEffects("click")

	h.c.Submit("two")
	ft := h.nextTurn(a)
	if !strings.HasPrefix(ft.text, contextOpen) || !strings.HasSuffix(ft.text, contextClose+"\n\ntwo") ||
		strings.Count(ft.text, contextClose) != 1 ||
		!strings.Contains(ft.text, "User: go\nAction taken: Doing click (ok): exact click detail\nfazai: Slide 2 \n") {
		t.Fatalf("agent text %q", ft.text)
	}
	h.finish(ft, agent.Result{}, nil)
	for _, e := range h.untilState(core.StateDone) {
		if strings.Contains(e.Text, "fazai_context") {
			t.Fatalf("event %s shows the context: %q", e.Kind, e.Text)
		}
	}
	h.c.Submit("three")
	if ft = h.nextTurn(a); ft.text != "three" {
		t.Fatalf("told twice: %q", ft.text)
	}
	h.noAgent()
	for _, m := range h.c.Status().Conversation.Messages {
		if strings.Contains(m.Text, contextOpen) {
			t.Fatalf("history has %q", m.Text)
		}
	}
}

// A replaced process gets local turns as conversation text, and not a second time.
func TestReplacedAgentGetsLocalTurnsAsContinuity(t *testing.T) {
	ext := phrase(func(context.Context) (LocalResult, error) { return LocalResult{Say: "Slide 2"}, nil })
	h := newHarness(t, withExt(ext))
	h.runTurn(nil, "one", "first")
	h.c.Submit("go")
	h.untilState(core.StateDone)
	ext.change(func() {})
	h.c.Submit("two")
	b := h.nextAgent()
	var cont []string
	for _, e := range b.opts.Continuity {
		cont = append(cont, e.Text)
	}
	if got := strings.Join(cont, "|"); got != "one|first|go|Slide 2" {
		t.Fatalf("continuity %s", got)
	}
	if ft := h.nextTurn(b); ft.text != "two" {
		t.Fatalf("text %q", ft.text)
	}
}

func TestLocalTurnHandsOverToTheAgent(t *testing.T) {
	ask := func(ctx context.Context) (LocalResult, error) {
		invokeText(ctx, "click")
		return LocalResult{Ask: "Open the project x in my editor", Say: "ignored"}, nil
	}
	t.Run("new process", func(t *testing.T) {
		h := newHarness(t, withExt(phrase(ask)))
		h.c.Submit("go")
		a := h.nextAgent()
		if n := len(a.opts.Continuity); n != 2 || a.opts.Continuity[0].Text != "go" {
			t.Fatalf("continuity %+v", a.opts.Continuity)
		}
		ft := h.nextTurn(a)
		if ft.text != "Open the project x in my editor" {
			t.Fatalf("text %q", ft.text)
		}
		// From here on it is an agent turn: it can be paused and resumed, with the same request.
		if r := h.result(h.call(a, "r1", "click")); r.res.IsError {
			t.Fatalf("agent call %+v", r)
		}
		h.c.HandleTakeover(takeover.Event{Kind: takeover.Click})
		if st := h.c.Status().State; st != core.StatePaused {
			t.Fatalf("state %s", st)
		}
		h.c.Resume()
		ft = h.nextTurn(a)
		if ft.text != followUpPrefix+"Open the project x in my editor" {
			t.Fatalf("follow-up %q", ft.text)
		}
		h.finish(ft, agent.Result{}, nil)
		evs := h.untilState(core.StateDone)
		s := seq(evs)
		if strings.Count(s, "user_message") != 1 || strings.Count(s, "turn_done") != 1 || strings.Contains(s, "state:idle") {
			t.Fatalf("events %s", s)
		}
	})
	t.Run("warm process", func(t *testing.T) {
		h := newHarness(t, withExt(phrase(ask)))
		a := h.runTurn(nil, "one", "first")
		h.c.Submit("go")
		ft := h.nextTurn(a)
		if !strings.Contains(ft.text, "User: go\nAction taken: Doing click") || !strings.HasSuffix(ft.text, contextClose+"\n\nOpen the project x in my editor") {
			t.Fatalf("text %q", ft.text)
		}
		h.noAgent()
	})
	t.Run("stale model", func(t *testing.T) {
		h := newHarness(t, withExt(phrase(ask)), withSettings(func(s *core.Settings) { s.Model = "old" }))
		h.c.Submit("go")
		ft := h.nextTurn(h.nextAgent())
		h.finish(ft, agent.Result{}, &agent.ModelUnavailableError{Model: "old"})
		if b := h.nextAgent(); b.opts.Model != "" {
			t.Fatalf("fallback model %q", b.opts.Model)
		}
		h.wantEffects("click")
	})
}

func TestLocalInvokerEndsWithTheAction(t *testing.T) {
	kept := make(chan context.Context, 1)
	h := newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
		kept <- ctx
		return LocalResult{Ask: "carry on"}, nil
	})))
	h.c.Submit("go")
	h.nextTurn(h.nextAgent())
	if _, err := invoke(<-kept, "click"); !errors.Is(err, errInvokerOver) {
		t.Fatalf("late call: %v", err)
	}
	h.wantEffects()
}

func TestLocalTurnAndConversationExpiry(t *testing.T) {
	clk := &clock{t: time.Unix(1000, 0)}
	h := newHarness(t, withExt(phrase(func(context.Context) (LocalResult, error) { return LocalResult{Say: "ok"}, nil })),
		withDeps(func(d *Dependencies) { d.Now = clk.now; d.Timing.TakeoverStale = 24 * time.Hour }))
	a := h.runTurn(nil, "one", "first")
	id := h.c.Status().Conversation.ID
	clk.add(2 * time.Minute)
	h.c.Submit("go") // keeps the conversation going
	h.untilState(core.StateDone)
	clk.add(2 * time.Minute)
	h.c.Submit("go")
	h.untilState(core.StateDone)
	if h.c.Status().Conversation.ID != id || a.closes.Load() != 0 {
		t.Fatal("a local turn didn't keep the conversation")
	}
	clk.add(10 * time.Minute)
	h.c.Submit("go")
	evs := h.untilState(core.StateDone)
	if !strings.HasPrefix(seq(evs), "conversation_reset user_message") || h.c.Status().Conversation.ID == id {
		t.Fatalf("events %s", seq(evs))
	}
	eventually(t, "the old process to close", func() bool { return a.closes.Load() == 1 })
	h.noAgent()
}

// A local turn drops the screenshots of both sides, so neither can click by the other's.
func TestLocalTurnDropsGrounding(t *testing.T) {
	var h *harness
	during := make(chan int, 1)
	h = newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
		during <- h.tools.resetCount()
		invokeText(ctx, "screenshot")
		return LocalResult{}, nil
	})))
	before := h.tools.resetCount()
	h.c.Submit("go")
	if n := received(t, "the action", during); n != before+1 {
		t.Fatal("the action can use the agent's screenshot")
	}
	h.untilState(core.StateDone)
	if h.tools.resetCount() != before+2 {
		t.Fatal("the agent can use the action's screenshot")
	}
}

// Many ways to end a local turn at once: whatever wins, the controller ends idle and usable.
func TestLocalTurnRaces(t *testing.T) {
	h := newHarness(t, withExt(phrase(func(ctx context.Context) (LocalResult, error) {
		if _, err := invoke(ctx, "click"); err != nil {
			return LocalResult{}, err
		}
		return LocalResult{Say: "ok"}, nil
	})))
	for range 30 {
		h.c.Submit("go")
		var wg sync.WaitGroup
		wg.Go(func() { h.c.HandleTakeover(takeover.Event{Kind: takeover.Pointer}) })
		wg.Go(func() { h.c.Cancel() })
		wg.Go(func() { h.c.Pause() })
		wg.Go(func() { _ = h.c.Status() })
		wg.Wait()
		eventually(t, "the turn to end", func() bool { return !h.c.Status().State.Busy() })
	}
	eventually(t, "the effects to end", func() bool {
		h.c.mu.Lock()
		defer h.c.mu.Unlock()
		return len(h.c.effects) == 0 && !h.c.releasePendingLocked()
	})
	h.noAgent()
}
