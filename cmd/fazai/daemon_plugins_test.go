package main

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nathabonfim59/fazai/internal/agent"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/plugin"
)

// testPlugins is a plugin that uses each way the daemon is wired to the host.
func testPlugins(t *testing.T) *plugin.Options {
	return &plugin.Options{
		StateDir: t.TempDir(), ConfigDir: t.TempDir(), Home: t.TempDir(),
		BuiltIn: fstest.MapFS{
			"wired/plugin.json": {Data: []byte(`{"id":"wired","name":"Wired","version":"1.0.0","api":1,"permissions":{"tools":["run_command"]}}`)},
			"wired/main.lua": {Data: []byte(`
fazai.guidance("Wired guidance")
fazai.context(function(r) return "Context for " .. r end)
fazai.tool { name = "greet", description = "Greets", params = { who = { type = "string", description = "Who", required = true } },
  run = function(a) return "hello " .. a.who end }
fazai.phrase { match = "ping", run = function() return "pong" end }
fazai.phrase { match = "list files", run = function()
  return fazai.call("run_command", { command = "ls" })
end }
fazai.phrase { match = "hand over {x}", run = function(c) return { ask = "Do " .. c.x } end }
`)},
		},
	}
}

func (h *harness) hasTool(name string) bool {
	for _, tl := range h.core.ctl.ListTools() {
		if tl.Name == name {
			return true
		}
	}
	return false
}

// Every agent gets the plugin's tool, guidance and context, through the same socket and checks.
func TestPluginsReachEveryAgent(t *testing.T) {
	for _, kind := range []core.AgentKind{core.AgentClaude, core.AgentCodex, core.AgentOpenCode} {
		t.Run(string(kind), func(t *testing.T) {
			set := core.DefaultSettings()
			set.Agent = kind
			var got toolOut
			m := newM2(t, m2Opts{settings: &set, tune: func(d *coreDeps) { d.Plugins = testPlugins(t) }},
				func(ctx context.Context, call callFn) { got = call(ctx, "wired_greet", `{"who":"Ana"}`) })
			m.waitFor("the plugin's tool", func() bool { return m.hasTool("wired_greet") })
			script, texts := m.claude.script, make(chan string, 1)
			m.claude.script = func(ctx context.Context, s *fakeSession, text string, fn func(agent.Event)) error {
				texts <- text
				return script(ctx, s, text, fn)
			}
			c := m.subscribe()
			m.ctl.Submit("say hi")
			c.untilState(core.StateDone)
			if got.err != nil || got.res.IsError || len(got.res.Content) != 1 || got.res.Content[0].Text != "hello Ana" {
				t.Errorf("wired_greet = %+v, %v", got.res, got.err)
			}
			if s := m.claude.last(); !strings.Contains(s.opts.PromptSuffix, "Wired guidance") {
				t.Errorf("the prompt lacks the guidance: %q", s.opts.PromptSuffix)
			}
			if text := <-texts; !strings.Contains(text, "Context for say hi") || !strings.HasSuffix(text, "say hi") {
				t.Errorf("agent got %q", text)
			}
		})
	}
}

func TestPluginPhraseNeedsNoAgent(t *testing.T) {
	m := newM2(t, m2Opts{tune: func(d *coreDeps) { d.Plugins = testPlugins(t) }}, nil)
	m.waitFor("the plugin", func() bool { return m.hasTool("wired_greet") })
	c := m.subscribe()
	m.ctl.Submit("Ping!")
	if ev := c.untilKind(core.EvAssistantMessage); ev.Text != "pong" {
		t.Errorf("reply = %q", ev.Text)
	}
	c.untilState(core.StateDone)
	if m.claude.last() != nil {
		t.Error("an agent was started for a phrase")
	}
}

// A phrase can't run a command without the approval the agent would need.
func TestPluginPhraseCommandAsks(t *testing.T) {
	m := newM2(t, m2Opts{tune: func(d *coreDeps) { d.Plugins = testPlugins(t) }}, nil)
	m.waitFor("the plugin", func() bool { return m.hasTool("wired_greet") })
	c := m.subscribe()
	m.ctl.Submit("list files")
	ev := c.untilKind(core.EvApprovalRequested)
	if n := len(m.run.runs()); n != 0 {
		t.Fatalf("%d commands ran before the answer", n)
	}
	m.ctl.Answer(ev.Approval.ID, false)
	c.until("the end", func(e core.Event) bool {
		return e.Kind == core.EvState && (e.State == core.StateDone || e.State == core.StateError)
	})
	if n := len(m.run.runs()); n != 0 {
		t.Errorf("%d commands ran after a refusal", n)
	}
}

func TestPluginPhraseHandsOver(t *testing.T) {
	m := newM2(t, m2Opts{tune: func(d *coreDeps) { d.Plugins = testPlugins(t) }}, nil)
	m.waitFor("the plugin", func() bool { return m.hasTool("wired_greet") })
	script, texts := m.claude.script, make(chan string, 1)
	m.claude.script = func(ctx context.Context, s *fakeSession, text string, fn func(agent.Event)) error {
		texts <- text
		return script(ctx, s, text, fn)
	}
	c := m.subscribe()
	m.ctl.Submit("hand over the report")
	c.untilState(core.StateDone)
	if text := <-texts; !strings.HasSuffix(text, "Do the report") {
		t.Errorf("agent got %q", text)
	}
}

func TestSubmitIfIdle(t *testing.T) {
	hold := make(chan struct{})
	m := newM2(t, m2Opts{}, func(ctx context.Context, _ callFn) {
		select {
		case <-hold:
		case <-ctx.Done():
		}
	})
	c := m.subscribe()
	if m.core.ctl.SubmitIfIdle("  ") {
		t.Error("blank text started a turn")
	}
	if !m.core.ctl.SubmitIfIdle("one") {
		t.Fatal("an idle controller refused")
	}
	if m.core.ctl.SubmitIfIdle("two") {
		t.Error("a busy controller accepted")
	}
	close(hold)
	c.untilState(core.StateDone)
}
