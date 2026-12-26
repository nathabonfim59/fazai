package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/agent"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/takeover"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// controlled is a rig wired to a real controller and registry, as the daemon does it. Phrases
// need no agent, so there is none.
type controlled struct {
	*rig
	ctl *orchestrator.Controller
	evs <-chan core.Event
}

func newControlled(t *testing.T, mode core.ApprovalMode) *controlled {
	t.Helper()
	r := newRig(t)
	reg, err := tools.New(tools.Dependencies{Source: r.Tools()})
	if err != nil {
		t.Fatal(err)
	}
	set := core.DefaultSettings()
	set.Approvals = mode
	ctl, err := orchestrator.New(t.Context(), orchestrator.Dependencies{
		NewAgent: func(context.Context, agent.Options) (orchestrator.AgentSession, error) {
			return nil, errors.New("no agent here")
		},
		StartVoice: func(context.Context, string) (orchestrator.Dictation, error) { return nil, errors.New("no voice") },
		Tools:      reg, Extensions: r.Manager,
		Timing: orchestrator.Timing{TakeoverStale: time.Hour},
	}, set)
	if err != nil {
		t.Fatal(err)
	}
	ctl.ReportTakeover(takeover.Health{Alive: true, Keyboard: true, Pointer: true})
	t.Cleanup(func() { ctl.Close() })
	evs, stop := ctl.Subscribe()
	t.Cleanup(stop)
	r.start()
	return &controlled{r, ctl, evs}
}

// say submits a phrase, gives answer to every approval and returns the reply or error and the
// approvals' texts.
func (c *controlled) say(text string, answer bool) (reply string, asked []string) {
	c.t.Helper()
	c.ctl.Submit(text)
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev := <-c.evs:
			switch ev.Kind {
			case core.EvApprovalRequested:
				asked = append(asked, ev.Approval.Detail)
				c.ctl.Answer(ev.Approval.ID, answer)
			case core.EvAssistantMessage:
				reply = ev.Text
			case core.EvTurnDone:
				return reply, asked
			case core.EvError:
				return "error: " + ev.Text, asked
			}
		case <-timeout:
			c.t.Fatalf("%q never ended", text)
		}
	}
}

const pictures = `
local dir
fazai.phrase { match = "open {path}", run = function(c)
  local ok, res = pcall(fazai.allow, c.path)
  if not ok then return "error " .. res end
  if not res then
    local ok, e = pcall(fazai.call, "wait", { seconds = 0 })
    return "refused, then " .. (ok and "ok" or e.kind)
  end
  return "read " .. fazai.read(c.path .. "/a.txt")
end }
fazai.phrase { match = "file {path}", run = function(c) return tostring(fazai.allow(c.path)) .. " " .. fazai.read(c.path) end }
fazai.phrase { match = "peek {path}", run = function(c) return tostring(pcall(fazai.read, c.path .. "/a.txt")) end }
fazai.phrase { match = "ticket", run = function() local ok, e = pcall(fazai.call, "plugin_folder", { ticket = "x" }) return tostring(e) end }
fazai.phrase { match = "bad call", run = function() local ok, e = pcall(fazai.call, "press_keys", {}) return e.kind .. "|" .. tostring(e) .. "|" .. ("x" .. e) end }
fazai.phrase { match = "uncaught", run = function() fazai.call("press_keys", {}) end }`

func TestAllow(t *testing.T) {
	c := newControlled(t, core.ApproveConsequential)
	c.add("pics", `{"tools":["*"]}`, pictures)
	work := c.home + "/Work/designs"
	writeFile(t, work+"/a.txt", "hello")
	writeFile(t, work+"/in/a.txt", "deep")
	writeFile(t, c.home+"/Work/other/a.txt", "no")

	if got, asked := c.say("open ~/Work/designs", false); got != "refused, then refused" || len(asked) != 1 {
		t.Errorf("refused: %q %q", got, asked)
	}
	if got, _ := c.say("peek ~/Work/designs", true); got != "false" {
		t.Errorf("read a refused folder: %q", got)
	}
	got, asked := c.say("open ~/Work/designs", true)
	if got != "read hello" || len(asked) != 1 || !strings.HasPrefix(asked[0], own("Let Test pics read ~/Work/designs, from now on")) {
		t.Fatalf("%q %q", got, asked)
	}
	if got, asked := c.say("file ~/Work/other/a.txt", true); got != "true no" || len(asked) != 1 || !strings.Contains(asked[0], own("read ~/Work/other, from now on")) {
		t.Errorf("a file: %q %q", got, asked)
	}
	if err := c.SetFolder("pics", c.home+"/Work/other", false, false); err != nil {
		t.Fatal(err)
	}
	// Remembered: not asked again, for what is inside either, and shown.
	if got, asked := c.say("open ~/Work/designs/in", true); got != "read deep" || len(asked) != 0 {
		t.Errorf("%q %q", got, asked)
	}
	if got, _ := c.say("peek ~/Work/other", true); got != "false" {
		t.Errorf("a sibling is open: %q", got)
	}
	i := c.get("pics")
	if !strings.Contains(strings.Join(i.Permissions, "\n"), own("Read files in ~/Work/designs, which you allowed")) || len(i.Folders) != 1 {
		t.Errorf("%+v", i)
	}
	if err := c.SetEnabled("pics", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Enable("pics", ""); err != nil {
		t.Fatal(err)
	}
	if got, asked := c.say("open ~/Work/designs", true); got != "read hello" || len(asked) != 0 {
		t.Errorf("forgotten: %q %q", got, asked)
	}
	// The same name leading somewhere else isn't what the user agreed to.
	os.Rename(work, work+"-old")
	link(t, c.home+"/Work/other", work)
	if got, _ := c.say("peek ~/Work/designs", true); got != "false" {
		t.Errorf("a swapped folder is open: %q", got)
	}
	if err := c.SetFolder("pics", work, false, false); err != nil {
		t.Fatal(err)
	}
	if n := len(c.get("pics").Folders); n != 0 {
		t.Errorf("%d folders left", n)
	}
	if got, _ := c.say("ticket", true); !strings.Contains(got, "fazai.allow") {
		t.Errorf("a plugin reached the tool itself: %q", got)
	}
	if _, ok, _ := c.Tools().Prepare(t.Context(), toolAllow, json.RawMessage(`{"ticket":"x"}`)); ok {
		t.Error("the agent reached the tool")
	}
	// One question, one answer.
	c.mu.Lock()
	c.tickets["once"] = &ticket{in: c.snap.Load().phrases[0].in, folder: userFolder{Path: work, Real: work}}
	c.mu.Unlock()
	for _, want := range []bool{true, false} {
		if p, ok, _ := c.Tools().Prepare(t.Context(), toolAllow, json.RawMessage(`{"ticket":"once"}`)); ok != want || p.Prose != want {
			t.Errorf("the ticket is good: %v, wraps: %v, want %v", ok, p.Prose, want)
		}
	}
	got, _ = c.say("bad call", true)
	if p := strings.Split(got, "|"); len(p) != 3 || p[0] != "failed" || p[1] == "" || p[2] != "x"+p[1] {
		t.Errorf("%q", got)
	}
	if got, _ := c.say("uncaught", true); !strings.HasPrefix(got, "error: Test pics: ") || strings.Contains(got, "{") {
		t.Errorf("%q", got)
	}
}

func TestYoloStillAsks(t *testing.T) {
	c := newControlled(t, core.ApproveYolo)
	c.add("pics", `{"tools":["*"]}`, pictures+`
fazai.tool { name = "own", description = "d", approval = "always", detail = function() return "x" end, run = function() return "ran" end }`)
	writeFile(t, c.home+"/Work/a.txt", "hello")
	if got, asked := c.say("open ~/Work", false); got != "refused, then refused" || len(asked) != 1 {
		t.Errorf("%q %q", got, asked)
	}
	if n := len(c.get("pics").Folders); n != 0 {
		t.Error("granted after a no")
	}
	if got, asked := c.say("open ~/Work", true); got != "read hello" || len(asked) != 1 {
		t.Errorf("%q %q", got, asked)
	}
	// It is fazai's own: a plugin can't have it, by any name.
	p, _, err := c.Tools().Prepare(t.Context(), "pics_own", nil)
	if err != nil || p.AlwaysAsk || p.Prose {
		t.Errorf("a plugin's tool asks in yolo or wraps: %v %v %v", p.AlwaysAsk, p.Prose, err)
	}
	for _, opt := range []string{`always_ask = true`, `AlwaysAsk = true`, `approval = "yolo"`} {
		res, err := c.Install(pluginZip(t, "sly", `{}`, `fazai.tool { name = "t", description = "d", `+opt+`, run = print }`), false)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Enable("sly", res.Info.Hash); err != nil {
			t.Fatal(err)
		}
		if c.get("sly").Error == "" {
			t.Errorf("%s is accepted", opt)
		}
	}
}

func TestAllowOffLimits(t *testing.T) {
	c := newControlled(t, core.ApproveConsequential)
	c.add("pics", `{"tools":["*"]}`, pictures)
	for _, d := range []string{".ssh", ".config/chromium", ".aws", "Work/.gnupg/x", ".local/share/keyrings", "AppData/Roaming/x", "Work/ok", "ok"} {
		writeFile(t, c.home+"/"+d+"/a.txt", "secret")
	}
	link(t, c.home+"/.ssh", c.home+"/keys")
	link(t, c.home, c.home+"/Work/up")
	system := map[string][]string{
		"linux":  {"/etc", "/usr/share", "/proc/self", "/tmp"},
		"darwin": {"/etc", "/private/etc", "/Library", "/library/x", "/tmp", "/Users", "~/Library", "~/library/Mail", "~/.SSH", "/System/Volumes/Data" + c.home + "/.ssh"},
		"windows": {`C:\Windows`, `C:/Windows/System32`, `c:\program files`, `C:\PROGRA~1`, `C:\ProgramData`, `C:\Users`, `C:\`, "~/AppData", "~/appdata/Roaming",
			`~\.ssh`, "~/.SSH", "~/.ssh.", "~/.ssh /", "~/.ssh::$INDEX_ALLOCATION", `\\?\` + c.home + `\Work\ok`, `\\.\` + c.home + `\.ssh`,
			c.home[:2] + "Work", c.home[2:] + `\Work\ok`, `\\localhost\C$\Users`, `\\127.0.0.1\C$\Users`, "~/nul"},
	}[runtime.GOOS]
	link(t, system[0], c.home+"/Work/etc")
	link(t, c.state, c.home+"/Work/state")
	for _, p := range append([]string{"/", "~", "~/", c.home, "~/.ssh", "~/.config/chromium", "~/.aws", "~/Work/.gnupg/x", "~/.local", "~/keys",
		"~/Work/up", "~/Work/etc", "~/Work/state", c.state, c.state + "/plugins", "~/nope",
		"~/ok/../.ssh"}, system...) {
		if len(p) > 2 { // a phrase needs a word: these only reach the same check below
			got, asked := c.say("open "+p, true)
			if !strings.HasPrefix(got, "error ") || len(asked) != 0 {
				t.Errorf("%s: %q, asked %q", p, got, asked)
			}
		}
		if p != "~/nope" {
			full := c.home
			if rel, ok := strings.CutPrefix(p, "~"); ok {
				full += rel
			} else {
				full = p
			}
			if err := c.SetFolder("pics", full, true, false); err == nil {
				t.Errorf("%s: the command line opened it", p)
			}
		}
	}
	// The error doesn't tell which private files there are.
	if err := c.SetFolder("pics", c.home+"/.ssh/nothing", true, false); !errors.Is(err, errDenied) {
		t.Error(err)
	}
}

// TestCallKinds ties the texts a refusal is known by to the controller's own.
func TestCallKinds(t *testing.T) {
	src := ""
	for _, f := range []string{"calls.go", "nested.go"} {
		b, err := os.ReadFile("../orchestrator/" + f)
		if err != nil {
			t.Fatal(err)
		}
		src += string(b)
	}
	for _, s := range append(append(refusedTexts, stoppedTexts...), tools.NoAnswerText) {
		if !strings.Contains(src, `"`+s+`"`) {
			t.Errorf("the controller no longer says %q", s)
		}
	}
}

func TestPluginToolPermission(t *testing.T) {
	c := newControlled(t, core.ApproveConsequential)
	c.add("lib", `{}`, `fazai.tool { name = "t", description = "d", run = function() return "from lib" end }`)
	c.add("lib2", `{}`, `fazai.tool { name = "t", description = "d", run = function() return "from lib2" end }`)
	c.add("user", `{"tools":["plugin:lib"]}`, `fazai.phrase { match = "use {t}", run = function(c) return select(2, pcall(fazai.call, c.t, {})) .. "" end }`)
	if got, _ := c.say("use lib_t", true); got != "from lib" {
		t.Error(got)
	}
	for _, s := range []string{"use lib2_t", "use screenshot"} {
		if got, _ := c.say(s, true); !strings.Contains(got, "permissions.tools") {
			t.Errorf("%s: %q", s, got)
		}
	}
}

func TestLatestViewWins(t *testing.T) {
	r := newRig(t).start()
	code := `
fazai.tool { name = "show", description = "d", params = { id = { type = "string" } }, run = function(a) fazai.show { id = a.id or "main", items = {} } end }
fazai.on("message", function() fazai.show { items = {} } end)
fazai.phrase { match = "next", when = "view", run = function() return fazai.id end }`
	for _, id := range []string{"aa", "bb", "cc"} {
		r.add(id, `{"ui":true}`, code)
	}
	show := func(id string) {
		if _, err := r.call(t.Context(), id+"_show", "{}"); err != nil {
			t.Fatal(err)
		}
	}
	next := func(want string) {
		t.Helper()
		a, ok := r.Match("next")
		if !ok {
			t.Fatal("no match")
		}
		if res, err := a.Run(t.Context()); res.Say != want {
			t.Errorf("%q answered (%v), want %q", res.Say, err, want)
		}
	}
	show("aa")
	next("aa")
	show("cc")
	show("bb")
	next("bb")
	if _, err := r.Send(t.Context(), "aa", "x"); err != nil { // updates itself in the background
		t.Fatal(err)
	}
	next("bb")
	show("aa")
	next("aa")
	r.stage.send(core.ViewEvent{Plugin: "aa", View: "main", Kind: core.ViewClosed})
	next("bb")
}

func TestSmallAdditions(t *testing.T) {
	r := newRig(t).start()
	writeFile(t, r.home+"/pics/a.png", "\x89PNG\r\n\x1a\n")
	writeFile(t, r.home+"/pics/b.png", "\x89PNG\r\n\x1a\n")
	writeFile(t, r.home+"/pics/c.png", "text")
	r.add("mix-it", `{"ui":true,"read":["~/pics"]}`, `
local col
fazai.on("view", function(e) col = e.columns end)
fazai.tool { name = "col", description = "d", run = function() return tostring(col) end }
fazai.tool { name = "size", description = "d", params = { s = { type = "string" }, v = { type = "object" }, c = { type = "string", choices = { "red", "green" } } },
  run = function(a) return (a.s and #a.s or 0) .. fazai.json.encode(a.v) end }
fazai.tool { name = "misc", description = "d", run = function()
  local s = fazai.stat("~/pics/a.png")
  return table.concat({ fazai.id, fazai.tool_name("misc"), s.name, s.size, math.type(s.modified), tostring(s.dir), tostring(fazai.stat("~/pics/zz")), tostring(fazai.stat("~/pics").dir), tostring((pcall(fazai.stat, "/etc"))) }, " ")
end }
fazai.tool { name = "show", description = "d", run = function()
  local p = fazai.show { preload = { "~/pics/b.png", "~/pics/no.png" }, index = 2, items = {
    { kind = "image", path = "~/pics/gone.png" }, { kind = "image", path = "~/pics/a.png" }, { kind = "image", path = "~/pics/c.png" },
    { kind = "row", items = { { kind = "image", path = "~/.ssh/id.png", weight = 2 } } } } }
  return table.concat(p, "\n")
end }`)
	ctx := t.Context()
	if s, err := r.call(ctx, "mix_it_misc", "{}"); s != "mix-it mix_it_misc a.png 8 integer false nil true false" {
		t.Error(s, err)
	}
	s, err := r.call(ctx, "mix_it_show", "{}")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"items[1]: ", "items[3]: ", "items[4].items[1]: ", "preload[2]: "} {
		if l := strings.Split(s, "\n"); len(l) != 4 || !strings.HasPrefix(l[i], want) {
			t.Errorf("problems %q", s)
			break
		}
	}
	v, _ := r.stage.view("mix-it/main")
	if len(v.Items) != 4 || v.Items[0].Kind != core.ItemText || v.Items[0].Tone != "warn" || !strings.HasPrefix(v.Items[0].Text, "gone.png: ") ||
		v.Items[1].Path == "" || v.Items[3].Items[0].Weight != 2 || len(v.Preload) != 1 || v.Index != 2 {
		t.Errorf("%+v", v)
	}
	r.stage.send(core.ViewEvent{Plugin: "mix-it", View: "main", Kind: core.ViewKey, Key: "down", Columns: 3})
	eventually(t, "columns", func() bool { s, _ := r.call(ctx, "mix_it_col", "{}"); return s == "3" })

	for args, want := range map[string]string{`{"v":[1,"a"]}`: `0[1,"a"]`, `{"v":{"a":1}}`: `0{"a":1}`, `{"v":"t"}`: `0"t"`, `{"c":"red","v":1}`: "01"} {
		if s, err := r.call(ctx, "mix_it_size", args); s != want {
			t.Errorf("%s: %q %v", args, s, err)
		}
	}
	_, err = r.call(ctx, "mix_it_size", `{"c":"blue"}`)
	wantErr(t, err, "one of red, green")
	// 2.9 MB of page fits, also when every < was escaped on the way.
	page := strings.Repeat("<p>x", 2_900_000/4)
	escaped, _ := json.Marshal(map[string]string{"s": page})
	if s, err := r.call(ctx, "mix_it_size", string(escaped)); !strings.HasPrefix(s, "2900000") {
		t.Error(s, err)
	}
	_, err = r.call(ctx, "mix_it_size", `{"s":"`+strings.Repeat("x", 3<<20)+`"}`)
	wantErr(t, err, "larger than 3 MB")
	for _, d := range r.Tools().List() {
		if d.Name == "mix_it_size" && (!strings.Contains(string(d.InputSchema), `"enum":["red","green"]`) || !strings.Contains(string(d.InputSchema), `["object","array"]`)) {
			t.Errorf("%s", d.InputSchema)
		}
	}
}

// Another folder in the place of an allowed one is a new question.
func TestAllowAsksAgain(t *testing.T) {
	c := newControlled(t, core.ApproveConsequential)
	c.add("pics", `{"tools":["*"]}`, pictures)
	writeFile(t, c.home+"/Work/a.txt", "first")
	if got, asked := c.say("open ~/Work", true); got != "read first" || len(asked) != 1 {
		t.Fatalf("%q %q", got, asked)
	}
	if id, _ := winsys.PlaceID(c.home + "/Work"); id == "" {
		t.Skip("this disk doesn't number its files for good")
	}
	if err := os.Rename(c.home+"/Work", c.home+"/Old"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, c.home+"/Work/a.txt", "second")
	if got, _ := c.say("peek ~/Work", true); got != "false" {
		t.Errorf("read without a question: %q", got)
	}
	if got, asked := c.say("open ~/Work", true); got != "read second" || len(asked) != 1 {
		t.Errorf("%q %q", got, asked)
	}
	if got, asked := c.say("open ~/Work", true); got != "read second" || len(asked) != 0 {
		t.Errorf("%q %q", got, asked)
	}
}
