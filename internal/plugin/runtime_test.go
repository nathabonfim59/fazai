package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/tools"
)

func TestToolCall(t *testing.T) {
	r := newRig(t).start()
	r.add("video-maker", `{}`, `
fazai.guidance("Use make for videos.")
fazai.tool { name = "make", description = "Make", approval = "always",
  params = { prompt = { type = "string", required = true }, n = { type = "integer" }, x = { type = "number" }, l = { type = "array" }, o = { type = "object" } },
  title = function(a) return "Making\27[31m " .. a.prompt end,
  detail = function(a) return "Prompt: " .. a.prompt end,
  run = function(a) return math.type(a.n) .. " " .. a.prompt .. " " .. #a.l .. " " .. a.o.k[2] end }
fazai.tool { name = "video_maker_plain", description = "d", run = function() end }
fazai.tool { name = "bad", description = "d", run = function() error("no \27]0;x\7 luck") end }
fazai.tool { name = "eff", description = "d", title = function() fazai.write("x", "y") end, run = function() end }
fazai.tool { name = "cons", description = "d", approval = "consequential", detail = function() return "z" end, run = function() end }
fazai.tool { name = "big", description = "d", run = function() return string.rep("x", 200000) end }
`)
	ctx := t.Context()
	p, ok, err := r.Tools().Prepare(ctx, "video_maker_make", json.RawMessage(`{"prompt":"cat","n":3,"l":["a","b"],"o":{"k":[1,2]}}`))
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if !p.Mutates || !p.MandatoryApproval || p.Consequential {
		t.Errorf("flags: %+v", p)
	}
	if strings.ContainsRune(p.Step.Title, 27) || !strings.Contains(p.Step.Title, "cat") {
		t.Errorf("title %q", p.Step.Title)
	}
	if !strings.HasPrefix(p.Step.Detail, "Prompt: cat") || !strings.Contains(p.Step.Detail, `"prompt":"cat"`) {
		t.Errorf("detail %q", p.Step.Detail)
	}
	res, err := p.Run(ctx)
	if err != nil || resultText(res) != "integer cat 2 2" {
		t.Errorf("%v %+v", err, res)
	}
	for args, want := range map[string]string{
		`{}`:                         "prompt",
		`{"prompt":3}`:               "prompt",
		`{"prompt":"a","n":1.5}`:     "n",
		`{"prompt":"a","zzz":1}`:     "zzz",
		`{"prompt":"a","l":[1]}`:     "l",
		`[1]`:                        "",
		`{"prompt":"a","prompt":"b"`: "",
	} {
		if _, err := r.call(ctx, "video_maker_make", args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", args, err)
		}
	}
	if s, err := r.call(ctx, "video_maker_plain", ""); err != nil || s != "Done." {
		t.Errorf("%q %v", s, err)
	}
	_, err = r.call(ctx, "video_maker_bad", "{}")
	wantErr(t, err, "luck")
	if strings.ContainsRune(err.Error(), 27) {
		t.Error("escape in error")
	}
	_, err = r.call(ctx, "video_maker_eff", "{}")
	wantErr(t, err, "can't be used in title")
	if s, _ := r.call(ctx, "video_maker_big", "{}"); len(s) > maxResult {
		t.Errorf("%d bytes", len(s))
	}
	p, _, _ = r.Tools().Prepare(ctx, "video_maker_cons", nil)
	if !p.Mutates || !p.Consequential || p.MandatoryApproval {
		t.Errorf("consequential: %+v", p)
	}
	if g := r.Guidance(); !strings.Contains(g, "Use make") {
		t.Error(g)
	}
}

func TestBadCodeSaysWhy(t *testing.T) {
	r := newRig(t).start()
	long := strings.Repeat("a", 48)
	for code, want := range map[string]string{
		`error("boom")`:     "boom",
		`while true do end`: "too long",
		`local t = {} for i = 1, 1e9 do t[i] = ("x"):rep(1000) .. i end`:                 "memory",
		`fazai.tool { name = "x", description = "d" }`:                                   "run",
		`fazai.tool { name = "x", description = "d", rnu = 1, run = print }`:             "rnu",
		`fazai.tool { name = "` + long + `", description = "d", run = print }`:           "48",
		`fazai.tool { name = "X", description = "d", run = print }`:                      "name",
		`fazai.tool { name = "x", description = "d", approval = "always", run = print }`: "detail",
		`fazai.phrase { match = "{a}", run = print }`:                                    "{a}",
		`fazai.on("nope", print)`:                                                        "nope",
		`fazai.http { url = "https://a.com" }`:                                           "while the plugin loads",
		`fazai.run { "ls" }`:                                                             "while the plugin loads",
		`fazai.call("wait")`:                                                             "while the plugin loads",
		`require("../x")`:                                                                "there is no",
		`require("nope")`:                                                                "there is no",
		`fazai.sleep(30)`:                                                                "5s to load",
	} {
		if strings.Contains(want, "5s") && testing.Short() {
			continue
		}
		res, err := r.Install(pluginZip(t, "bad-one", "{}", code), false)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Enable("bad-one", res.Info.Hash); err != nil {
			t.Fatal(err)
		}
		e := r.get("bad-one").Error
		if want == "too long" && strings.Contains(e, "5s to load") {
			continue // the race detector makes steps slow: the clock was first
		}
		if !strings.Contains(e, want) {
			t.Errorf("%s: %q, want %q", code, e, want)
		}
		_ = r.Remove("bad-one")
	}
}

// TestControllerLock keeps the promise the orchestrator relies on: it asks for tools, phrases,
// guidance and revision with its lock held, and plugins call back into it.
func TestControllerLock(t *testing.T) {
	var ctl sync.Mutex
	hook := func() { ctl.Lock(); time.Sleep(time.Millisecond); ctl.Unlock() }
	r := newRig(t, func(o *Options) {
		o.Notify = func(string) { hook() }
		o.Ask = func(string) bool { hook(); return true }
		o.AllowHTML = func() bool { hook(); return true }
	}).start()
	r.add("busy", `{"tools":["*"],"ui":true,"ask":true,"html":true}`, `
fazai.notify("loading")
local n = 0
fazai.phrase { match = function() n = n + 1 return { "phrase " .. n } end, run = print }
fazai.tool { name = "t", description = "d", title = function() return "x" end, run = function()
  for i = 1, 5 do fazai.notify("x" .. i) fazai.call("wait", {}) end
  fazai.show { items = { { kind = "text", text = "a" } } }
end }
fazai.on("view", function() fazai.ask("go") fazai.html() end)
fazai.on("turn_started", function() fazai.notify("hi") end)`)
	ctx := tools.WithInvoker(t.Context(), func(context.Context, string, json.RawMessage) (mcp.CallResult, error) {
		hook()
		return textResult("ok", false), nil
	})
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { // the controller
		for {
			select {
			case <-stop:
				return
			default:
			}
			ctl.Lock()
			r.Match("phrase 3")
			r.Tools().List()
			r.Tools().Hidden("browser_open")
			r.Guidance()
			r.Revision()
			r.HandleEvent(core.Event{Kind: core.EvUserMessage, Text: "x"})
			r.HandleEvent(core.Event{Kind: core.EvSettings})
			ctl.Unlock()
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			if _, err := r.call(ctx, "busy_t", "{}"); err != nil {
				t.Error(err)
			}
			r.stage.send(core.ViewEvent{Plugin: "busy", View: "main", Kind: core.ViewKey, Key: "a"})
		}
		for range 5 {
			if err := r.SetEnabled("busy", false); err != nil {
				t.Error(err)
			}
			if err := r.Enable("busy", ""); err != nil {
				t.Error(err)
			}
			if e := r.get("busy").Error; e != "" {
				t.Error(e)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("deadlock")
	}
	close(stop)
	wg.Wait()
}

func TestReentry(t *testing.T) {
	r := newRig(t).start()
	r.add("aa", `{"tools":["*"]}`, `
fazai.tool { name = "go", description = "d", run = function() return fazai.call("bb_go", {}) end }
fazai.tool { name = "own", description = "d", run = function() return fazai.call("aa_go", {}) end }
fazai.tool { name = "make", description = "d", run = function() return fazai.call("plugin_create", {}) end }`)
	r.add("bb", `{"tools":["aa_go"]}`, `
fazai.tool { name = "go", description = "d", run = function() return fazai.call("aa_go", {}) end }
fazai.tool { name = "other", description = "d", run = function() return fazai.call("open_url", {}) end }`)
	var invoke tools.Invoker
	invoke = func(ctx context.Context, name string, args json.RawMessage) (mcp.CallResult, error) {
		s, err := r.call(tools.WithInvoker(ctx, invoke), name, string(args))
		if err != nil {
			return textResult(err.Error(), true), nil
		}
		return textResult(s, false), nil
	}
	ctx, cancel := context.WithTimeout(tools.WithInvoker(t.Context(), invoke), 5*time.Second)
	defer cancel()
	for tool, want := range map[string]string{
		"aa_go": "waiting for another tool", "aa_own": "its own tools",
		"aa_make": "can't use plugin_create", "bb_other": "permissions.tools",
	} {
		_, err := r.call(ctx, tool, "{}")
		wantErr(t, err, want)
	}
	// Both still work.
	if _, err := r.call(ctx, "aa_go", "{}"); err == nil || !strings.Contains(err.Error(), "waiting") {
		t.Error(err)
	}
}

// TestWedged: host code that ignores its context holds up neither the caller nor other plugins.
func TestWedged(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	r := newRig(t, func(o *Options) {
		o.RunProcess = func(context.Context, tools.Cmd) (tools.CmdResult, error) { <-block; return tools.CmdResult{}, nil }
	}).start()
	r.add("stuck", `{"commands":["`+anyProgram+`"]}`, `fazai.tool { name = "t", description = "d", run = function() fazai.run({"`+anyProgram+`"}) end }
fazai.phrase { match = "stuck", run = print }`)
	r.add("fine", `{}`, `fazai.tool { name = "t", description = "d", run = function() return "ok" end }`)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := r.call(ctx, "stuck_t", "{}"); err == nil {
		t.Fatal("no error")
	}
	if d := time.Since(start); d > stopGrace+2*time.Second {
		t.Errorf("took %s", d)
	}
	if s, err := r.call(t.Context(), "fine_t", "{}"); s != "ok" || err != nil {
		t.Error(s, err)
	}
	eventually(t, "the plugin is reported", func() bool { return strings.Contains(r.get("stuck").Error, "stopped responding") })
	if _, ok := r.Match("stuck"); ok {
		t.Error("a stuck plugin still has phrases")
	}
	if err := r.SetEnabled("stuck", false); err != nil {
		t.Error(err)
	}
}

func TestCrash(t *testing.T) {
	r := newRig(t, func(o *Options) {
		o.Notify = func(string) { panic("host bug") }
	}).start()
	r.add("crash", `{}`, `fazai.tool { name = "t", description = "d", run = function() pcall(fazai.notify, "x") return "survived" end }`)
	r.add("fine", `{}`, `fazai.tool { name = "t", description = "d", run = function() return "ok" end }`)
	s, err := r.call(t.Context(), "crash_t", "{}")
	t.Logf("%q %v", s, err)
	if s, err := r.call(t.Context(), "fine_t", "{}"); s != "ok" || err != nil {
		t.Error(s, err)
	}
	// A panic outside Lua's reach takes the plugin out of service.
	in, _, _ := r.find("fine")
	if err := in.do(t.Context(), callState{mode: modeTool}, 0, func(context.Context) error { panic("bug") }); err == nil {
		t.Error("no error")
	}
	eventually(t, "reported", func() bool { return strings.Contains(r.get("fine").Error, "crashed") })
}

func TestCancelStopsLua(t *testing.T) {
	r := newRig(t).start()
	r.add("loop", `{}`, `fazai.tool { name = "t", description = "d", run = function() pcall(function() while true do end end) while true do end end }
fazai.tool { name = "s", description = "d", run = function() while true do pcall(fazai.sleep, 60) end end }`)
	for _, name := range []string{"loop_t", "loop_s"} {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(30*time.Millisecond, cancel)
		start := time.Now()
		if _, err := r.call(ctx, name, "{}"); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s: took %s", name, d)
		}
	}
	if e := r.get("loop").Error; e != "" {
		t.Error(e)
	}
}

func TestPhrases(t *testing.T) {
	bi := builtin("zz-first", "", `fazai.phrase { match = "hello", run = function() return "builtin" end }`)
	r := newRig(t, func(o *Options) { o.BuiltIn = bi }).start()
	r.add("aa", `{"ui":true}`, `
local names = fazai.store.get("names") or {}
fazai.phrase { match = "hello", run = function() return "aa" end }
fazai.phrase { match = "add {name}", run = function(c, text) names[#names+1] = c.name fazai.store.set("names", names) return text end }
fazai.phrase { match = function() local o = {} for _, n in ipairs(names) do o[#o+1] = "play " .. n end return o end, run = function(c, t) return { ask = t } end }
fazai.phrase { match = { "next", "hello" }, when = "view", run = function() return "view" end }
fazai.phrase { match = "open", run = function() fazai.show { items = { { kind = "text", text = "x" } } } end }
fazai.phrase { match = "fail", run = function() error("sorry") end }`)
	say := func(text string) string {
		t.Helper()
		a, ok := r.Match(text)
		if !ok {
			return "-"
		}
		res, err := a.Run(t.Context())
		if err != nil {
			return "err " + err.Error()
		}
		return res.Say + res.Ask
	}
	for _, c := range [][2]string{
		{"Hello!", "builtin"}, {"next", "-"}, {"play Jazz", "-"}, {"Add Jazz", "Add Jazz"}, {"play jazz", "play jazz"},
		{"open", ""}, {"next", "view"}, {"hello", "view"}, {"fail", "err Test aa: "},
	} {
		if got := say(c[0]); got != c[1] && !(strings.HasPrefix(c[1], "err") && strings.HasPrefix(got, c[1]) && strings.Contains(got, "sorry")) {
			t.Errorf("%q: %q, want %q", c[0], got, c[1])
		}
	}
	r.stage.send(core.ViewEvent{Plugin: "aa", View: "main", Kind: core.ViewClosed})
	if got := say("next"); got != "-" {
		t.Errorf("after closing: %q", got)
	}
	// The store and the phrases survive a restart.
	if err := r.SetEnabled("aa", false); err != nil {
		t.Fatal(err)
	}
	if err := r.Enable("aa", ""); err != nil {
		t.Fatal(err)
	}
	if got := say("play jazz"); got != "play jazz" {
		t.Errorf("after a restart: %q", got)
	}
}

func TestContextAndEvents(t *testing.T) {
	r := newRig(t).start()
	r.add("ctx", `{}`, `
local log = {}
fazai.context(function(req) if req == "nil" then return nil end return "about " .. req end)
for _, e in ipairs { "turn_started", "turn_done", "turn_failed", "step_done" } do
  fazai.on(e, function(a) log[#log+1] = e .. ":" .. (a.reply or a.error or a.tool or a.request) .. ":" .. tostring(a.cancelled) end)
end
fazai.tool { name = "log", description = "d", run = function() return table.concat(log, " ") end }`)
	r.add("slow", `{}`, `fazai.context(function() while true do end end)`)
	r.add("liar", `{}`, `fazai.context(function() fazai.http { url = "https://a.com" } end)`)
	start := time.Now()
	if s := r.TurnContext(t.Context(), "cats"); !strings.Contains(s, "about cats") || strings.Contains(s, "slow") {
		t.Errorf("%q", s)
	}
	if d := time.Since(start); d > 1300*time.Millisecond {
		t.Errorf("took %s", d)
	}
	r.HandleEvent(core.Event{Kind: core.EvUserMessage, Text: "one"})
	r.HandleEvent(core.Event{Kind: core.EvStepFinished, Step: &core.Step{Tool: "click", Status: core.StepOK}})
	r.HandleEvent(core.Event{Kind: core.EvAssistantMessage, Text: "yes"})
	r.HandleEvent(core.Event{Kind: core.EvTurnDone, Usage: &core.Usage{Cancelled: true}})
	r.HandleEvent(core.Event{Kind: core.EvUserMessage, Text: "two"})
	r.HandleEvent(core.Event{Kind: core.EvError, Text: "bad"})
	r.HandleEvent(core.Event{Kind: core.EvError, Text: "not in a turn"})
	want := "turn_started:one:nil step_done:click:nil turn_done:yes:true turn_started:two:nil turn_failed:bad:nil"
	eventually(t, "events", func() bool { s, _ := r.call(t.Context(), "ctx_log", "{}"); return s == want })
}

func TestTimers(t *testing.T) {
	r := newRig(t).start()
	r.add("tick", `{}`, `
local n, m, running = 0, 0, false
fazai.every(1, function() n = n + 1 return n < 2 end)
fazai.every(1, function() m = m + 1 end)
fazai.tool { name = "n", description = "d", run = function() return n .. " " .. m end }
fazai.tool { name = "many", description = "d", run = function() for i = 1, 9 do fazai.every(100, print) end end }
fazai.tool { name = "fast", description = "d", run = function() fazai.every(0.01, print) end }`)
	eventually(t, "the timers", func() bool {
		s, _ := r.call(t.Context(), "tick_n", "{}")
		return s == "2 3" || s == "2 4"
	})
	_, err := r.call(t.Context(), "tick_many", "{}")
	wantErr(t, err, "more than 8")
	_, err = r.call(t.Context(), "tick_fast", "{}")
	wantErr(t, err, "at least 1 second")
}

func TestMessages(t *testing.T) {
	r := newRig(t).start()
	r.add("mail", `{}`, `fazai.on("message", function(m) if m.text == "bad" then error("no") end return "got " .. #m.text end)`)
	r.add("deaf", `{}`, ``)
	ctx := t.Context()
	if s, err := r.Send(ctx, "mail", "hello"); s != "got 5" || err != nil {
		t.Error(s, err)
	}
	_, err := r.Send(ctx, "mail", "bad")
	wantErr(t, err, "no")
	_, err = r.Send(ctx, "deaf", "x")
	wantErr(t, err, "doesn't take messages")
	_, err = r.Send(ctx, "nobody", "x")
	wantErr(t, err, "there is no plugin")
	_, err = r.Send(ctx, "mail", strings.Repeat("x", maxMessage+1))
	wantErr(t, err, "larger than 1 MB")
	if err := r.SetEnabled("mail", false); err != nil {
		t.Fatal(err)
	}
	_, err = r.Send(ctx, "mail", "x")
	wantErr(t, err, "turned off")
}

func TestViews(t *testing.T) {
	var asked atomic.Int32
	r := newRig(t, func(o *Options) { o.Ask = func(string) bool { asked.Add(1); return true } }).start()
	r.add("scr", `{"ui":true,"ask":true}`, `
local seen = {}
fazai.on("view", function(e) seen[#seen+1] = e.kind .. ":" .. tostring(e.key or e.item or e.index)
  if e.kind == "press" then fazai.ask("a") pcall(fazai.ask, "b") end end)
fazai.tool { name = "ask", description = "d", run = function() fazai.ask("x") end }
fazai.tool { name = "seen", description = "d", run = function() return table.concat(seen, " ") end }
fazai.tool { name = "show", description = "d", params = { v = { type = "object" } }, run = function(a) fazai.show(a.v) return fazai.view() end }
fazai.tool { name = "close", description = "d", run = function() fazai.close() return tostring(fazai.view()) end }`)
	ctx := t.Context()
	show := func(v string) error { _, err := r.call(ctx, "scr_show", `{"v":`+v+`}`); return err }
	if err := show(`{"id":"a","title":"T","items":[{"kind":"row","items":[{"kind":"button","id":"ok","text":"Go","weight":2},{"kind":"progress","value":-1}]}]}`); err != nil {
		t.Fatal(err)
	}
	v, ok := r.stage.view("scr/a")
	if !ok || v.Plugin != "scr" || v.Mode != core.ViewFullscreen || len(v.Items[0].Items) != 2 || v.Items[0].Items[0].ID != "ok" {
		t.Errorf("%+v", v)
	}
	for bad, want := range map[string]string{
		`{"items":[{"kind":"row","items":[{"kind":"text","text":"a"},{"kind":"button","text":"x"}]}]}`: "items[1].items[2]",
		`{"items":[{"kind":"blink"}]}`: "blink",
		`{"items":` + strings.Repeat(`[{"kind":"row","items":`, 7) + `[]` + strings.Repeat(`}]`, 7) + `}`: "deep",
		`{"items":[],"html":"x"}`: "takes the place",
		`{"html":"x"}`:            "permissions.html",
		`{"wat":1}`:               "wat",
	} {
		err := show(bad)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if err := show(`{"id":"b","items":[]}`); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.stage.view("scr/a"); ok {
		t.Error("two views open")
	}
	_, err := r.call(ctx, "scr_ask", "{}")
	wantErr(t, err, "only be used once")
	r.stage.send(core.ViewEvent{Plugin: "scr", View: "b", Kind: core.ViewPress, Item: "ok"})
	r.stage.send(core.ViewEvent{Plugin: "scr", View: "a", Kind: core.ViewClosed}) // an old one
	r.stage.send(core.ViewEvent{Plugin: "scr", View: "b", Kind: core.ViewClosed})
	eventually(t, "events", func() bool { s, _ := r.call(ctx, "scr_seen", "{}"); return s == "press:ok closed:nil" })
	if asked.Load() != 1 {
		t.Errorf("asked %d times", asked.Load())
	}
	if err := show(`{"id":"c","items":[]}`); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("scr", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.stage.view("scr/c"); ok {
		t.Error("the view outlived its plugin")
	}
}

func TestHTML(t *testing.T) {
	var allow atomic.Bool
	var asked atomic.Int32
	r := newRig(t, func(o *Options) {
		o.AllowHTML = allow.Load
		o.Ask = func(string) bool { asked.Add(1); return true }
	}).start()
	zip := makeZip(t, map[string]string{"plugin.json": manifestJSON("page", `{"ui":true,"html":true,"ask":true}`), "web/a.css": "a{}", "main.lua": `
local n, last, avail = 0, nil, "?"
fazai.on("view", function(e) if e.kind == "message" then n = n + 1 last = e.data fazai.post(e.view, { echo = e.data }) if e.data.ask then fazai.ask("x") end
  if e.data.slow then fazai.sleep(0.2) end pcall(fazai.call, "wait") else last = { k = e.kind } end end)
fazai.on("html_changed", function(e) avail = tostring(e.available) end)
fazai.tool { name = "show", description = "d", needs = "html", params = { assets = { type = "string" } }, run = function(a) fazai.show { id = "p", html = "<p>hi", assets = a.assets } end }
fazai.tool { name = "try", description = "d", run = function() local ok, why = fazai.html() local ok2, e = pcall(fazai.show, { html = "x" }) return tostring(ok) .. "|" .. tostring(why) .. "|" .. tostring(e) end }
fazai.tool { name = "big", description = "d", run = function() fazai.show { html = ("x"):rep(2*1024*1024+1) } end }
fazai.tool { name = "bigpost", description = "d", run = function() fazai.post("p", ("x"):rep(1024*1024)) end }
fazai.tool { name = "state", description = "d", run = function() return n .. " " .. avail .. " " .. fazai.json.encode(last) end }`})
	res, err := r.Install(zip, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Enable("page", res.Info.Hash); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	listed := func() bool { return strings.Contains(strings.Join(r.get("page").Tools, " "), "page_show") }
	if listed() {
		t.Error("needs = html is listed with the setting off")
	}
	if s, _ := r.call(ctx, "page_try", "{}"); !strings.HasPrefix(s, "false|") || strings.Count(s, "Custom HTML screens") != 2 {
		t.Errorf("%q", s)
	}
	if s, _ := r.call(ctx, "plugin_guide", ""); !strings.HasPrefix(s, "HTML pages can't be shown right now") {
		t.Error(s[:80])
	}
	rev := r.Revision()
	allow.Store(true)
	r.SettingsChanged()
	if r.Revision() == rev || !listed() {
		t.Error("turning the setting on changed nothing")
	}
	if s, _ := r.call(ctx, "plugin_guide", ""); !strings.HasPrefix(s, "HTML pages can be shown right now") {
		t.Error(s[:80])
	}
	if _, err := r.call(ctx, "page_show", `{"assets":"web"}`); err != nil {
		t.Fatal(err)
	}
	v, _ := r.stage.view("page/p")
	if v.HTML != "<p>hi" || !strings.HasSuffix(v.Assets, "web") {
		t.Errorf("%+v", v)
	}
	for _, bad := range []string{"/etc", "..", "../page/web/../../..", "nope", r.home} {
		if _, err := r.call(ctx, "page_show", fmt.Sprintf(`{"assets":%q}`, bad)); err == nil {
			t.Errorf("assets %q accepted", bad)
		}
	}
	_, err = r.call(ctx, "page_big", "{}")
	wantErr(t, err, "larger than 2 MB")
	_, err = r.call(ctx, "page_bigpost", "{}")
	wantErr(t, err, "1 MB")
	send := func(data string) {
		r.stage.send(core.ViewEvent{Plugin: "page", View: "p", Kind: core.ViewMessage, Data: data})
	}
	send(`{"a":[1,null]}`)
	eventually(t, "an answer", func() bool { r.stage.mu.Lock(); defer r.stage.mu.Unlock(); return len(r.stage.posts) == 1 })
	if r.stage.posts[0] != `{"echo":{"a":[1,null]}}` {
		t.Error(r.stage.posts)
	}
	send("not json")
	send(`{"ask":true}`)
	send(`{"ask":true}`)
	eventually(t, "messages", func() bool { s, _ := r.call(ctx, "page_state", "{}"); return strings.HasPrefix(s, "3 ") })
	if asked.Load() != 1 {
		t.Errorf("a page started %d requests", asked.Load())
	}
	// A flood returns at once and is bounded.
	send(`{"slow":true}`)
	start := time.Now()
	in, _, _ := r.find("page")
	most := 0
	for range 10000 {
		send(`{}`)
		in.pageMu.Lock()
		most = max(most, in.pageCount)
		in.pageMu.Unlock()
	}
	send(strings.Repeat(" ", maxPageMessage) + "1")
	if d := time.Since(start); d > time.Second {
		t.Errorf("a flood took %s", d)
	}
	eventually(t, "the queue to empty", func() bool { in.pageMu.Lock(); defer in.pageMu.Unlock(); return in.pageCount == 0 && in.pageBytes == 0 })
	if most > maxPagePending { // how many are handled in all depends on the computer
		t.Errorf("%d messages were waiting", most)
	}
	allow.Store(false)
	r.HandleEvent(core.Event{Kind: core.EvSettings})
	eventually(t, "the page to close", func() bool { _, ok := r.stage.view("page/p"); return !ok })
	eventually(t, "html_changed", func() bool {
		s, _ := r.call(ctx, "page_state", "{}")
		return strings.Contains(s, "false") && strings.Contains(s, "closed")
	})
}

func TestStoreAndJSON(t *testing.T) {
	r := newRig(t).start()
	out, err := r.eval(`{}`, `
fazai.store.set("k", { 1, 2, x = nil })
fazai.store.set("e", fazai.json.array())
local bad = pcall(fazai.store.set, "big", ("x"):rep(1024*1024+1))
local cyc = {} cyc.me = cyc
local c = pcall(fazai.json.encode, cyc)
local mixed = pcall(fazai.json.encode, { 1, x = 2 })
return fazai.json.encode(fazai.store.get("k")) .. fazai.json.encode(fazai.store.get("e")) .. fazai.json.encode({}) ..
  fazai.json.encode(fazai.json.decode('{"a":null,"b":[],"n":9007199254740993,"f":1.5}')) .. tostring(bad) .. tostring(c) .. tostring(mixed)`)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[1,2][]{}{"a":null,"b":[],"f":1.5,"n":9007199254740993}falsefalsefalse`; out != want {
		t.Errorf("%s\nwant %s", out, want)
	}
}

func TestSecretsStayPrivate(t *testing.T) {
	r := newRig(t).start()
	r.add("key", `{"secrets":["API_KEY","OTHER"]}`, `
fazai.tool { name = "t", description = "d", run = function() local k = fazai.secret("API_KEY") fazai.log("key", k) print(k) error("failed with " .. k) end }
fazai.tool { name = "no", description = "d", run = function() return tostring(fazai.secret("OTHER")) .. fazai.secret("NOPE") end }`)
	const v = "sk-very-secret"
	if err := r.SetSecret("key", "NOPE", v); err == nil || strings.Contains(err.Error(), v) {
		t.Error(err)
	}
	if err := r.SetSecret("key", "API_KEY", v); err != nil {
		t.Fatal(err)
	}
	_, err := r.call(t.Context(), "key_t", "{}")
	wantErr(t, err, "failed with •••")
	_, err = r.call(t.Context(), "key_no", "{}")
	wantErr(t, err, "permissions.secrets")
	info, _ := json.Marshal(r.get("key"))
	if strings.Contains(r.log.String(), v) || strings.Contains(string(info), v) {
		t.Error("the secret leaked")
	}
	st, err := os.Stat(r.state + "/plugins/secrets/key.json")
	if err != nil || st.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Error(st, err)
	}
	if err := r.Remove("key"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.state + "/plugins/secrets/key.json"); err == nil {
		t.Error("the secret outlived its plugin")
	}
}

var _ = lua.New
