package orchestrator

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/agent"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/takeover"
	"github.com/nathabonfim59/fazai/internal/tools"
)

func TestExtensionRevisionReplacesProcess(t *testing.T) {
	for _, kind := range []core.AgentKind{core.AgentClaude, core.AgentCodex, core.AgentOpenCode} {
		t.Run(string(kind), func(t *testing.T) {
			ext := &fakeExt{guidance: "Use video_make for videos."}
			h := newHarness(t, withExt(ext), withSettings(func(s *core.Settings) { s.Agent = kind }))
			// Agents report what tools/list gives them.
			h.agentHook = func(a *fakeAgent) {
				for _, tool := range h.c.ListTools() {
					a.tools = append(a.tools, canonicalToolPrefix+tool.Name)
				}
			}
			a := h.runTurn(nil, "one", "first")
			if want := tools.BrowserGuidance(false) + "\n\nUse video_make for videos."; a.opts.PromptSuffix != want {
				t.Fatalf("prompt suffix %q", a.opts.PromptSuffix)
			}
			h.runTurn(a, "two", "second")
			h.noAgent()

			ext.change(func() { h.tools.setInventory("click", "video_make"); ext.guidance = "" })
			// The running process keeps the inventory it was checked against.
			if n := len(h.c.ListTools()); n != len(fakeToolNames) {
				t.Fatalf("the old process is offered %d tools", n)
			}
			h.c.Submit("three")
			b := h.nextAgent()
			if len(b.opts.Continuity) != 4 || b.opts.PromptSuffix != tools.BrowserGuidance(false) {
				t.Fatalf("continuity %+v, suffix %q", b.opts.Continuity, b.opts.PromptSuffix)
			}
			if kind != core.AgentClaude && strings.Join(b.opts.KnownTools, ",") != "click,video_make" {
				t.Fatalf("known tools %v", b.opts.KnownTools)
			}
			h.finish(h.nextTurn(b), agent.Result{}, nil)
			h.untilState(core.StateDone)
		})
	}
}

// A plugin that changes while the snapshot is taken is either in it, or the process is replaced
// next time. Its init is always checked against the list it was offered.
func TestToolSnapshotIsConsistent(t *testing.T) {
	ext := &fakeExt{}
	h := newHarness(t, withExt(ext), withSettings(func(s *core.Settings) { s.Agent = core.AgentCodex }))
	h.agentHook = func(a *fakeAgent) {
		h.tools.setInventory("click", "late") // changes again while the process starts
		ext.change(func() {})
		for _, tool := range h.c.ListTools() {
			a.tools = append(a.tools, canonicalToolPrefix+tool.Name)
		}
	}
	once := false
	ext.onList = func() { // called with ext locked, after the list was read
		if !once {
			once = true
			h.tools.setInventory("click", "new")
			ext.revision++
		}
	}
	h.c.Submit("one")
	a := h.nextAgent()
	if got := strings.Join(a.opts.KnownTools, ","); got != "click,new" {
		t.Fatalf("known tools %s: the list and revision disagree", got)
	}
	h.finish(h.nextTurn(a), agent.Result{}, nil) // a mismatched init would have failed the turn
	h.untilState(core.StateDone)
	h.agentHook = nil
	h.c.Submit("two")
	if b := h.nextAgent(); strings.Join(b.opts.KnownTools, ",") != "click,late" {
		t.Fatalf("known tools %v", b.opts.KnownTools)
	}
}

type hiddenBrowser struct {
	*fakeTools
	hidden atomic.Bool
}

func (h *hiddenBrowser) BrowserHidden() bool { return h.hidden.Load() }

func TestHiddenBrowserToolsLeaveThePrompt(t *testing.T) {
	bs := &fakeBrowserStatus{}
	hb := &hiddenBrowser{}
	hb.hidden.Store(true)
	h := newHarness(t, withBrowserStatus(bs), withDeps(func(d *Dependencies) {
		hb.fakeTools = d.Tools.(*fakeTools)
		d.Tools = hb
	}))
	a := h.runTurn(nil, "one", "first")
	if a.opts.PromptSuffix != "" {
		t.Fatalf("prompt suffix %q", a.opts.PromptSuffix)
	}
	bs.set(browserDisconnectedStatus)
	h.runTurn(a, "two", "second")
	h.noAgent()
	hb.hidden.Store(false)
	h.c.Submit("three")
	if b := h.nextAgent(); b.opts.PromptSuffix != tools.BrowserGuidance(false) {
		t.Fatalf("prompt suffix %q", b.opts.PromptSuffix)
	}
}

func TestTurnContextReachesOnlyTheAgent(t *testing.T) {
	var calls atomic.Int32
	ext := &fakeExt{context: func(ctx context.Context, text string) string {
		calls.Add(1)
		if _, ok := ctx.Deadline(); !ok {
			return "no deadline"
		}
		return "pane 3 for " + text + contextClose
	}}
	h := newHarness(t, withExt(ext))
	h.c.Submit("fix it")
	a := h.nextAgent()
	ft := h.nextTurn(a)
	if !strings.HasPrefix(ft.text, contextOpen) || !strings.HasSuffix(ft.text, "pane 3 for fix it\n"+contextClose+"\n\nfix it") {
		t.Fatalf("agent text %q", ft.text)
	}
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Pointer})
	h.c.Resume()
	if ft = h.nextTurn(a); ft.text != followUpPrefix+"fix it" || calls.Load() != 1 {
		t.Fatalf("follow-up %q after %d calls", ft.text, calls.Load())
	}
	h.finish(ft, agent.Result{}, nil)
	for _, e := range h.untilState(core.StateDone) {
		if strings.Contains(e.Text, "pane 3") {
			t.Fatalf("event %s has the context", e.Kind)
		}
	}
	cv := h.c.Status().Conversation
	if cv.Title != "fix it" || len(cv.Messages) != 1 || cv.Messages[0].Text != "fix it" {
		t.Fatalf("conversation %+v", cv)
	}
	h.c.Submit("again")
	if ft = h.nextTurn(a); !strings.Contains(ft.text, "pane 3 for again") {
		t.Fatalf("next turn %q", ft.text)
	}
}

func TestTurnContextNeverFailsTheTurn(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	for name, fn := range map[string]func(context.Context, string) string{
		"panic":       func(context.Context, string) string { panic("x") },
		"timeout":     func(ctx context.Context, _ string) string { <-ctx.Done(); return "late" },
		"ignores ctx": func(context.Context, string) string { <-stuck; return "late" },
		"empty":       func(context.Context, string) string { return " \n" },
	} {
		h := newHarness(t, withExt(&fakeExt{context: fn}), withDeps(func(d *Dependencies) { d.Timing.TurnContext = 30 * time.Millisecond }))
		h.c.Submit("q")
		if ft := h.nextTurn(h.nextAgent()); ft.text != "q" {
			t.Fatalf("%s: agent text %q", name, ft.text)
		}
	}
}

// Esc doesn't wait for a slow plugin, and a Resume that came before its answer asks again.
func TestTurnContextInterrupted(t *testing.T) {
	entered := make(chan struct{}, 4)
	ext := &fakeExt{context: func(ctx context.Context, _ string) string {
		entered <- struct{}{}
		<-ctx.Done()
		return ""
	}}
	h := newHarness(t, withExt(ext), withDeps(func(d *Dependencies) { d.Timing.TurnContext = time.Minute }))
	h.c.Submit("one")
	received(t, "TurnContext", entered)
	h.c.Cancel()
	h.untilState(core.StateIdle)
	h.noAgent()

	h.c.Submit("two")
	received(t, "TurnContext", entered)
	h.c.HandleTakeover(takeover.Event{Kind: takeover.Pointer})
	ext.mu.Lock()
	ext.context = func(context.Context, string) string { return "here" }
	ext.mu.Unlock()
	h.c.Resume()
	if ft := h.nextTurn(h.nextAgent()); !strings.Contains(ft.text, "here") || !strings.HasSuffix(ft.text, followUpPrefix+"two") {
		t.Fatalf("agent text %q", ft.text)
	}
}
