package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/agent"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/takeover"
	"github.com/nathabonfim59/fazai/internal/tools"
)

func okResult(s string) mcp.CallResult {
	return mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: s}}}
}

func invoke(ctx context.Context, name string) (mcp.CallResult, error) {
	return tools.Invoke(ctx, name, json.RawMessage(`{}`))
}

// invokeText is what a script sees: the result's text, or the error's.
func invokeText(ctx context.Context, name string) string {
	r, err := invoke(ctx, name)
	if err != nil {
		return "error: " + err.Error()
	}
	return text(r)
}

func received[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitFor):
		t.Fatalf("timed out waiting for %s", what)
	}
	panic("unreachable")
}

func TestNestedCallIsAStepOfItsOwn(t *testing.T) {
	h := newHarness(t)
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		return okResult(invokeText(ctx, "click") + "+" + invokeText(ctx, "nope")), nil
	})
	a, ft := h.startTurn("q")
	resets := h.tools.resetCount()
	r := h.result(h.call(a, "r1", "plug"))
	if r.err != nil || r.res.IsError || text(r.res) != `click ok+tools: unknown tool "nope"` {
		t.Fatalf("outer call %+v", r)
	}
	evs := h.untilState(core.StateThinking)
	if got := seq(evs); got != "state:acting step_started step_started step_finished:ok step_finished:ok state:thinking" {
		t.Fatalf("events %s", got)
	}
	if evs[2].Step.Tool != "click" || evs[3].Step.Tool != "click" || evs[4].Step.Tool != "plug" || evs[1].Step.ID == evs[2].Step.ID {
		t.Fatalf("steps %+v %+v %+v", evs[2].Step, evs[3].Step, evs[4].Step)
	}
	var hist []string
	for _, m := range h.c.Status().Conversation.Messages {
		if m.Role == core.RoleStep {
			hist = append(hist, m.Step.Tool)
		}
	}
	if strings.Join(hist, ",") != "click,plug" {
		t.Fatalf("history %v", hist)
	}
	if h.tools.resetCount() != resets+1 {
		t.Fatal("the agent keeps grounding a nested call may have replaced")
	}
	h.c.mu.Lock()
	acted, left, eff := h.c.cur.acted, len(h.c.cur.calls), len(h.c.effects)
	h.c.mu.Unlock()
	if !acted || left != 0 || eff != 0 {
		t.Fatalf("acted %v, %d calls and %d effects left", acted, left, eff)
	}
	h.finish(ft, agent.Result{}, nil)
	for _, e := range h.untilState(core.StateDone) {
		if e.Kind == core.EvTurnDone && e.Usage.Steps != 2 {
			t.Fatalf("usage %+v", e.Usage)
		}
	}
}

func TestNestedApprovalReturnsToActing(t *testing.T) {
	h := newHarness(t)
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		return invoke(ctx, "command")
	})
	a, _ := h.startTurn("q")
	out := h.call(a, "r1", "plug")
	ap := h.untilKind(core.EvApprovalRequested).Approval
	if ap.Title != "Run this command?" || ap.Detail != "exact command detail" {
		t.Fatalf("approval %+v", ap)
	}
	// Reaching for Allow is not a takeover, even though the outer tool is running.
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Pointer})
	h.wantEffects()
	h.c.Answer(ap.ID, true)
	if r := h.result(out); r.res.IsError {
		t.Fatalf("call %+v", r)
	}
	evs := h.untilState(core.StateThinking)
	if got := seq(evs); got != "approval_resolved state:acting step_started step_finished:ok step_finished:ok state:thinking" {
		t.Fatalf("events %s", got)
	}
	h.wantEffects("command")
}

func TestNestedRefusalStopsEveryFurtherCall(t *testing.T) {
	for name, answer := range map[string]bool{"denied": true, "expired": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, withDeps(func(d *Dependencies) {
				if !answer {
					d.Timing.ApprovalTimeout = 40 * time.Millisecond
				}
			}))
			h.tools.plugin("inner", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
				return okResult(invokeText(ctx, "send")), nil // swallows the refusal
			})
			h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
				return okResult(strings.Join([]string{invokeText(ctx, "inner"), invokeText(ctx, "click"), invokeText(ctx, "send")}, "|")), nil
			})
			a, _ := h.startTurn("q")
			out := h.call(a, "r1", "plug")
			ap := h.untilKind(core.EvApprovalRequested).Approval
			want := expiredText
			if answer {
				h.c.Answer(ap.ID, false)
				want = deniedText
			}
			if r := h.result(out); text(r.res) != want+"|"+want+"|"+want {
				t.Fatalf("results %q", text(r.res))
			}
			evs := h.untilState(core.StateThinking)
			if got := seq(evs); got != "approval_resolved step_finished:denied state:acting step_finished:ok step_finished:ok state:thinking" {
				t.Fatalf("events %s", got)
			}
			h.wantEffects()
			// The refusal ends with the outer call: the agent's next one is judged by itself.
			if r := h.result(h.call(a, "r2", "click")); r.res.IsError {
				t.Fatalf("next call %+v", r)
			}
		})
	}
}

// A failed input is released before the next one, and that release can't wait for the outer call:
// the outer call is waiting for the next one, which waits for the release.
func TestNestedFailureReleasesWithoutDeadlock(t *testing.T) {
	for _, acts := range []bool{false, true} {
		h := newHarness(t)
		h.tools.setErr("click", errBoom)
		h.tools.plugin("plug", toolSpec{mutates: acts}, func(ctx context.Context) (mcp.CallResult, error) {
			one, before := invokeText(ctx, "click"), h.input.count()
			h.tools.setErr("click", nil)
			two := invokeText(ctx, "click")
			if before > 1 || h.input.count() != 1 {
				return errResult("not released before the next input"), nil
			}
			return okResult(one + "|" + two), nil
		})
		a, _ := h.startTurn("q")
		if r := h.result(h.call(a, "r1", "plug")); text(r.res) != "boom|click ok" {
			t.Fatalf("acts %v: %q", acts, text(r.res))
		}
		h.wantEffects("click", "click")
	}
}

func TestTakeoverStopsNestedAndOuter(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	h.tools.setBlock("click", block, true) // ignores cancellation
	after := make(chan string, 1)
	leave := make(chan struct{})
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		first := invokeText(ctx, "click")
		after <- first + "|" + invokeText(ctx, "screenshot")
		<-leave
		return okResult("all good"), nil
	})
	a, _ := h.startTurn("q")
	out := h.call(a, "r1", "plug")
	received(t, "the nested click", h.tools.runs)
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Pointer})
	if r := h.result(out); text(r.res) != PausedText {
		t.Fatalf("outer call %+v", r)
	}
	time.Sleep(20 * time.Millisecond)
	if h.input.count() != 0 {
		t.Fatal("released while the nested click was still running")
	}
	close(block)
	if got := received(t, "the script", after); got != PausedText+"|"+PausedText {
		t.Fatalf("nested results %q", got)
	}
	time.Sleep(20 * time.Millisecond)
	if h.input.count() != 0 {
		t.Fatal("released while the outer tool was still running")
	}
	close(leave)
	eventually(t, "the release", func() bool { return h.input.count() == 1 })
	if st := h.c.Status().State; st != core.StatePaused {
		t.Fatalf("state %s", st)
	}
	evs := h.quiet(30 * time.Millisecond)
	if got := seq(evs); got != "state:acting step_started step_started state:paused step_finished:failed step_finished:failed" {
		t.Fatalf("events %s", got)
	}
	h.wantEffects("click") // the noncooperative one that was already running
}

// The outer tool doesn't act, the nested one does: only the latter is stopped by a dead watcher,
// and nothing more runs from that script.
func TestWatcherFailureStopsNestedInput(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	defer close(block)
	h.tools.setBlock("click", block, false)
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		return okResult(invokeText(ctx, "click") + "|" + invokeText(ctx, "screenshot")), nil
	})
	a, _ := h.startTurn("q")
	out := h.call(a, "r1", "plug")
	received(t, "the nested click", h.tools.runs)
	h.c.ReportTakeover(takeover.Health{Alive: false})
	if r := h.result(out); text(r.res) != errUnhealthy.text+"|"+errUnhealthy.text {
		t.Fatalf("results %q", text(r.res))
	}
	eventually(t, "the release", func() bool { return h.input.count() == 1 })
	h.wantEffects()
}

func TestNestingDepthIsBounded(t *testing.T) {
	h := newHarness(t)
	var runs atomic.Int32
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		runs.Add(1)
		return okResult(invokeText(ctx, "plug")), nil
	})
	a, _ := h.startTurn("q")
	if r := h.result(h.call(a, "r1", "plug")); text(r.res) != "error: "+errTooDeep.Error() {
		t.Fatalf("result %q", text(r.res))
	}
	if n := runs.Load(); n != 1+maxNesting {
		t.Fatalf("%d levels ran, want the agent's call and %d nested", n, maxNesting)
	}
}

func TestNestedCallsPerTurnAreBounded(t *testing.T) {
	h := newHarness(t)
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		return invoke(ctx, "screenshot")
	})
	a, _ := h.startTurn("q")
	h.c.mu.Lock()
	h.c.cur.nested = maxNestedCalls
	h.c.mu.Unlock()
	if r := h.result(h.call(a, "r1", "plug")); text(r.res) != tooManyNestedText {
		t.Fatalf("result %q", text(r.res))
	}
}

func TestNestedCallsFromGoroutinesAreSerialized(t *testing.T) {
	h := newHarness(t)
	var running, most atomic.Int32
	h.tools.plugin("leaf", toolSpec{mutates: true}, func(context.Context) (mcp.CallResult, error) {
		n := running.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(time.Millisecond)
		running.Add(-1)
		return okResult("ok"), nil
	})
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		var wg sync.WaitGroup
		var bad atomic.Int32
		for range 8 {
			wg.Go(func() {
				if invokeText(ctx, "leaf") != "ok" {
					bad.Add(1)
				}
			})
		}
		wg.Wait()
		if bad.Load() != 0 {
			return errResult("a nested call failed"), nil
		}
		return okResult("ok"), nil
	})
	a, _ := h.startTurn("q")
	if r := h.result(h.call(a, "r1", "plug")); text(r.res) != "ok" {
		t.Fatalf("result %q", text(r.res))
	}
	if most.Load() != 1 {
		t.Fatalf("%d nested calls ran at once", most.Load())
	}
	if got := strings.Count(seq(h.untilState(core.StateThinking)), "step_started"); got != 9 {
		t.Fatalf("%d steps", got)
	}
}

// A tool that returns while its goroutine still has a call running or waiting: the running one is
// stopped and waited for, and nothing can be called afterwards.
func TestInvokerEndsWithItsTool(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	h.tools.setBlock("click", block, true)
	got := make(chan string, 2)
	kept := make(chan context.Context, 1)
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		kept <- ctx
		for range 2 { // one runs, the other waits for it
			go func() { got <- invokeText(ctx, "click") }()
		}
		<-h.tools.runs
		return okResult("left early"), nil
	})
	a, _ := h.startTurn("q")
	out := h.call(a, "r1", "plug")
	ctx := received(t, "the tool", kept) // it holds the gate now
	next := h.call(a, "r2", "screenshot")
	h.pendingCall(out) // its click still runs
	h.pendingCall(next)
	close(block)
	if r := h.result(out); text(r.res) != "left early" {
		t.Fatalf("outer %+v", r)
	}
	h.result(next)
	texts := received(t, "a nested call", got) + "|" + received(t, "a nested call", got)
	if !strings.Contains(texts, errOuterDone.text) || !strings.Contains(texts, errInvokerOver.Error()) {
		t.Fatalf("nested results %q", texts)
	}
	if _, err := invoke(ctx, "click"); !errors.Is(err, errInvokerOver) {
		t.Fatalf("late call: %v", err)
	}
	h.wantEffects("click", "screenshot")
}

func TestCancelToolDeniesNestedApproval(t *testing.T) {
	h := newHarness(t)
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		return okResult(invokeText(ctx, "send")), nil
	})
	a, _ := h.startTurn("q")
	out := h.call(a, "r1", "plug")
	ap := h.untilKind(core.EvApprovalRequested).Approval
	if err := h.c.CancelTool(mcp.CancelParams{Session: a.opts.SessionCapability, RequestID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if h.c.Status().Pending != nil {
		t.Fatal("the question is still up")
	}
	h.c.Answer(ap.ID, true)
	if r := h.result(out); text(r.res) != errToolCancelled.text {
		t.Fatalf("call %+v", r)
	}
	h.untilState(core.StateThinking)
	h.wantEffects()
}

// A script's own time limit on one call is not the user saying no.
func TestNestedCallerTimeoutDoesNotHalt(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	defer close(block)
	h.tools.setBlock("screenshot", block, false)
	h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
		short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		return okResult(invokeText(short, "screenshot") + "|" + invokeText(ctx, "click")), nil
	})
	a, _ := h.startTurn("q")
	if r := h.result(h.call(a, "r1", "plug")); text(r.res) != errToolCancelled.text+"|click ok" {
		t.Fatalf("result %q", text(r.res))
	}
}

func TestTurnEndingStopsNestedCalls(t *testing.T) {
	for name, end := range map[string]func(*harness){
		"cancel":           func(h *harness) { h.c.Cancel() },
		"escape":           func(h *harness) { h.c.HandleTakeover(takeover.Event{Kind: takeover.Escape}) },
		"new conversation": func(h *harness) { h.c.NewConversation() },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			block := make(chan struct{})
			defer close(block)
			h.tools.setBlock("click", block, false)
			after := make(chan string, 1)
			h.tools.plugin("plug", toolSpec{}, func(ctx context.Context) (mcp.CallResult, error) {
				invokeText(ctx, "click")
				after <- invokeText(ctx, "screenshot")
				return okResult(""), nil
			})
			a, _ := h.startTurn("q")
			out := h.call(a, "r1", "plug")
			received(t, "the nested click", h.tools.runs)
			end(h)
			h.untilState(core.StateIdle)
			if r := h.result(out); !r.res.IsError {
				t.Fatalf("call %+v", r)
			}
			if got := received(t, "the script", after); got != cancelledText {
				t.Fatalf("nested call after the end: %q", got)
			}
			eventually(t, "the release", func() bool { return h.input.count() == 1 })
			h.wantEffects()
		})
	}
}

func TestPluginApprovalText(t *testing.T) {
	for _, sp := range []toolSpec{{mandatory: true}, {mandatory: true, mutates: true, consequential: true}} {
		h := newHarness(t)
		h.tools.plugin("run_things", sp, func(context.Context) (mcp.CallResult, error) { return okResult("ok"), nil })
		a, _ := h.startTurn("q")
		out := h.call(a, "r1", "run_things")
		ap := h.untilKind(core.EvApprovalRequested).Approval
		if ap.Title != "Allow this action?" || strings.Contains(ap.Risk, "command") || ap.Detail != "exact run_things detail" {
			t.Fatalf("approval %+v", ap)
		}
		h.c.Answer(ap.ID, true)
		h.result(out)
	}
}
