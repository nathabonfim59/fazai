package plugin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/tools"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// Trying a plugin: `fazai plugin test`. It runs in a Manager of its own, whose state and home
// folder are temporary, with a stage that writes down what would be drawn. There is no controller,
// so nothing can start an agent or act on the desktop: the script gives the user's part, and the
// results of the tools the plugin calls.

// tryScript is the script of a plugin that brings its own.
const tryScript = "test.txt"

const maxTryLine = 4 << 20

// TryOptions says what to try and where the steps come from.
type TryOptions struct {
	Path   string // a plugin's folder or zip
	Script string // a file of the plugin or on disk; "-" is In; "" is the plugin's test.txt, else In
	In     io.Reader
	Out    io.Writer
	Typed  bool // a person types into In: the steps aren't repeated in Out
}

// Try runs a script against a plugin and returns how many problems it found: expectations that
// failed, errors nobody expected, and steps that make no sense. The error is about the plugin or
// the script as a whole.
func Try(ctx context.Context, opt TryOptions) (problems int, err error) {
	b, err := readSource(opt.Path)
	if err != nil {
		return 0, err
	}
	script, typed := opt.In, opt.Typed
	switch data, own := b.files[cmpOr(opt.Script, tryScript)]; {
	case opt.Script == "-":
	case own:
		script, typed = bytes.NewReader(data), false
	case opt.Script != "":
		data, err := os.ReadFile(opt.Script)
		if err != nil {
			return 0, plainPathError(opt.Script, err)
		}
		script, typed = bytes.NewReader(data), false
	}
	dir, err := os.MkdirTemp("", "fazai-test-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	if dir, err = winsys.Resolve(dir); err != nil {
		return 0, err
	}
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return 0, err
	}
	t := &try{ctx: ctx, b: b, id: b.manifest.ID, out: opt.Out, home: home, results: map[string][]scripted{}}
	t.m, err = New(Options{
		StateDir: filepath.Join(dir, "state"), ConfigDir: filepath.Join(dir, "config"), Home: home, only: dir,
		Stage: (*tryStage)(t), Notify: func(s string) { t.say("notify", s) }, Ask: t.ask,
		AllowHTML: func() bool { t.mu.Lock(); defer t.mu.Unlock(); return t.html },
		Language:  func() string { t.mu.Lock(); defer t.mu.Unlock(); return t.lang },
		Logger:    slog.New(tryLog{t}), Environ: func() []string { return tryEnviron(os.Environ(), home) },
	})
	if err != nil {
		return 0, err
	}
	defer t.m.Close()
	if err := t.load(); err != nil {
		return 0, err
	}
	in := bufio.NewScanner(script)
	in.Buffer(nil, maxTryLine)
	steps := 0
	for in.Scan() {
		t.line++
		line := strings.TrimSpace(in.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !typed {
			t.print("> " + line)
		}
		name, rest, _ := strings.Cut(line, " ")
		t.step(name, strings.TrimSpace(rest))
		if err := ctx.Err(); err != nil {
			return t.problems, err
		}
		steps++
	}
	if err := in.Err(); err != nil {
		return t.problems, fmt.Errorf("the script can't be read: %w", err)
	}
	t.finish()
	t.unused()
	if t.problems == 0 && !typed {
		t.print("No problems. Steps: " + strconv.Itoa(steps))
	}
	t.mu.Lock()
	t.out = io.Discard // what closing the plugin does is no step
	t.mu.Unlock()
	return t.problems, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// tryEnviron leaves out where the user's own files, settings and desktop are.
func tryEnviron(environ []string, home string) []string {
	out := []string{"HOME=" + home, "USERPROFILE=" + home}
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		if strings.HasPrefix(k, "XDG_") || strings.HasPrefix(k, "HOME") || slices.Contains([]string{"USERPROFILE", "APPDATA",
			"LOCALAPPDATA", "WAYLAND_DISPLAY", "DISPLAY", "NIRI_SOCKET", "SWAYSOCK", "HYPRLAND_INSTANCE_SIGNATURE", "DBUS_SESSION_BUS_ADDRESS"}, k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// scripted is one thing the script gave in advance, and the line it is on.
type scripted struct {
	line int
	yes  bool   // an answer
	text string // a result
}

// try is one run of a script. Only step's goroutine uses the fields above mu.
type try struct {
	ctx  context.Context
	m    *Manager
	b    *bundle
	id   string
	home string
	line int

	mu       sync.Mutex
	out      io.Writer
	problems int
	html     bool
	lang     string
	refused  bool // the user said no during this run: later calls are refused too
	answers  []scripted
	results  map[string][]scripted
	asks     []string  // of fazai.ask, to run once the plugin is idle
	open     core.View // the view on the screen; ID "" is none
	last     tryOutput // what the last step did
}

// tryOutput is what the last step that wasn't an expectation did.
type tryOutput struct {
	line   int
	text   strings.Builder
	errors []string // each a problem unless an expect names it
}

func (t *try) print(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.printLocked(s)
}

func (t *try) printLocked(s string) { fmt.Fprintln(t.out, Printable(s)) }

// say writes down something the plugin did.
func (t *try) say(what, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sayLocked(what, text)
}

func (t *try) sayLocked(what, text string) {
	s := what
	if text != "" {
		s += ": " + strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "\n    ")
	}
	t.last.text.WriteString(s + "\n")
	t.printLocked("  " + s)
}

// fail is an error the script may have expected.
func (t *try) fail(what, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if slices.ContainsFunc(t.last.errors, func(e string) bool { return strings.Contains(text, e) }) {
		return // told already, by the log
	}
	t.last.errors = append(t.last.errors, text)
	t.sayLocked(what, text)
}

// problem is something no expect can make right.
func (t *try) problem(line int, format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.problems++
	t.printLocked(fmt.Sprintf("PROBLEM, line %d: %s", line, fmt.Sprintf(format, args...)))
}

// finish counts the last step's errors that nothing expected, and starts a new step.
func (t *try) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for range t.last.errors {
		t.problems++
		t.printLocked(fmt.Sprintf("PROBLEM, line %d: the step failed; if it should, add an expect line with the error", t.last.line))
	}
	t.last = tryOutput{line: t.line}
	t.refused = false
}

func (t *try) unused() {
	t.mu.Lock()
	left := slices.Clone(t.answers)
	for _, r := range t.results {
		left = append(left, r...)
	}
	t.mu.Unlock()
	slices.SortFunc(left, func(a, b scripted) int { return a.line - b.line })
	for _, s := range left {
		t.problem(s.line, "nothing asked for this")
	}
}

// load installs the plugin into the temporary state and turns it on.
func (t *try) load() error {
	if err := t.m.Start(t.ctx); err != nil {
		return err
	}
	res, err := t.m.install(t.b, "", nil)
	if err != nil {
		return err
	}
	if err := t.m.Enable(t.id, res.Info.Hash); err != nil {
		return err
	}
	in, info, _ := t.m.find(t.id)
	if in == nil {
		return fmt.Errorf("%s doesn't load: %s", info.Name, info.Error)
	}
	t.settle()
	return nil
}

type tryStep struct {
	usage string
	run   func(t *try, rest string)
}

var tryOrder = []string{"say", "tool", "press", "key", "select", "close", "page", "message", "event", "wait", "restart",
	"html", "language", "answer", "result", "fails", "file", "copy", "secret", "setting", "folder", "expect", "refute", "help"}

// trySteps is filled in by init: help lists it.
var trySteps map[string]tryStep

func init() {
	trySteps = map[string]tryStep{
		"say":      {"say <request>: what the user says or types", (*try).doSay},
		"tool":     {"tool <name> [json]: the agent uses a tool of the plugin", (*try).doTool},
		"press":    {"press <id>: the user presses a button or card", (*try).doPress},
		"key":      {"key <name>: left, right, up, down, space, enter, escape, or a character", (*try).doKey},
		"select":   {"select <number>: the user clicks an item of a grid", (*try).doSelect},
		"close":    {"close: the user closes the view", (*try).doClose},
		"page":     {"page <json>: the open HTML page calls fazai.send", (*try).doPage},
		"message":  {"message <text>: as fazai plugin send", (*try).doMessage},
		"event":    {"event <turn_started, turn_done, turn_failed or step_done> [json]", (*try).doEvent},
		"wait":     {"wait <seconds>: for fazai.every", (*try).doWait},
		"restart":  {"restart: load the plugin again, with what it stored", (*try).doRestart},
		"html":     {"html on|off: the setting for HTML pages, off at first", (*try).doHTML},
		"language": {"language <code>: the user's language", (*try).doLanguage},
		"answer":   {"answer yes|no …: to the next questions, in order; without it the answer is no", (*try).doAnswer},
		"result":   {"result <tool> [text]: what the next fazai.call of that tool returns", (*try).doResult},
		"fails":    {"fails <tool> <text>: the next fazai.call of that tool fails", (*try).doFails},
		"file":     {`file <path> [text]: make a file; \n is a new line`, (*try).doFile},
		"copy":     {"copy <path in the plugin> <path>: copy a file or folder of the plugin", (*try).doCopy},
		"secret":   {"secret <NAME> <value>: set a secret", (*try).doSecret},
		"setting":  {"setting <key> [value]: change a setting; without a value the default; add|remove <path> for a list", (*try).doSetting},
		"folder":   {"folder on|off|add|write|remove <path>: change the folders the plugin may use", (*try).doFolder},
		"expect":   {"expect <text>: the last step's output has this", (*try).doExpect},
		"refute":   {"refute <text>: the last step's output doesn't have this", (*try).doRefute},
		"help":     {"help: this list", (*try).doHelp},
	}
}

func (t *try) step(name, rest string) {
	s, ok := trySteps[name]
	if !ok {
		t.problem(t.line, "there is no step %q; there are %s", clip(name, 40), strings.Join(tryOrder, ", "))
		return
	}
	if name != "expect" && name != "refute" {
		t.finish()
	}
	s.run(t, rest)
}

func (t *try) doHelp(string) {
	for _, n := range tryOrder {
		t.print("  " + trySteps[n].usage)
	}
}

// settle waits until the plugin has handled every event, and then runs what it asked for.
func (t *try) settle() {
	for {
		in, info, _ := t.m.find(t.id)
		if in == nil {
			if info.Enabled {
				t.fail("error", "the plugin isn't running: "+info.Error)
			}
			return
		}
		done := make(chan struct{})
		select {
		case in.events <- event{done: func() { close(done) }}:
			select {
			case <-done:
			case <-in.ctx.Done():
				continue
			case <-t.ctx.Done():
				return
			}
		case <-in.ctx.Done():
			// find answers without it from now on, or with the one that took its place
			if sleep(t.ctx, 10*time.Millisecond) != nil {
				return
			}
			continue
		case <-t.ctx.Done():
			return
		}
		t.mu.Lock()
		asks := t.asks
		t.asks = nil
		t.mu.Unlock()
		if len(asks) == 0 {
			return
		}
		for _, text := range asks {
			t.request(text)
		}
	}
}

// ask is fazai.ask. It runs inside the plugin's call, so the request waits for settle.
func (t *try) ask(text string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.asks) > 0 {
		return false // a request is running already
	}
	t.asks = append(t.asks, text)
	t.sayLocked("fazai.ask", text)
	return true
}

func (t *try) doSay(text string) {
	if text == "" {
		t.problem(t.line, "say what?")
		return
	}
	t.request(text)
	t.settle()
}

// request is what the controller does with something the user said, short of starting an agent.
func (t *try) request(text string) {
	t.m.HandleEvent(core.Event{Kind: core.EvUserMessage, Text: text})
	act, ok := t.m.Match(text)
	if !ok {
		t.say("no phrase matched; this would go to the agent", "")
		t.forAgent(text)
		return
	}
	t.say("matched", act.Title)
	res, err := act.Run(tools.WithInvoker(t.ctx, t.invoke))
	switch {
	case err != nil:
		t.fail("error", err.Error())
		t.m.HandleEvent(core.Event{Kind: core.EvError, Text: err.Error()})
		return
	case res.Ask != "":
		t.say("to the agent", res.Ask)
		t.forAgent(res.Ask)
		return
	case res.Say != "":
		t.say("answer", res.Say)
		t.m.HandleEvent(core.Event{Kind: core.EvAssistantMessage, Text: res.Say})
	}
	t.m.HandleEvent(core.Event{Kind: core.EvTurnDone})
}

func (t *try) forAgent(text string) {
	if s := t.m.TurnContext(t.ctx, text); s != "" {
		t.say("context", s)
	}
}

func (t *try) doTool(rest string) {
	name, args, _ := strings.Cut(rest, " ")
	if name == "" {
		t.problem(t.line, "which tool?")
		return
	}
	full := fullToolName(t.id, name)
	p, ok, err := t.m.Tools().Prepare(t.ctx, full, json.RawMessage(strings.TrimSpace(args)))
	switch _, info, _ := t.m.find(t.id); {
	case !ok:
		var names []string
		for _, i := range t.m.List() {
			if i.ID == info.ID {
				names = i.Tools
			}
		}
		t.problem(t.line, "the plugin has no tool %s now; it has %s", full, cmpOr(strings.Join(names, ", "), "none"))
		return
	case err != nil:
		t.fail("error", err.Error())
		return
	}
	t.say("title", p.Step.Title)
	if (p.MandatoryApproval || p.Consequential) && !t.question(p.Step.Text()) {
		return
	}
	res, err := p.Run(tools.WithInvoker(t.ctx, t.invoke))
	switch text := resultLines(res); {
	case err != nil:
		t.fail("error", err.Error())
	case res.IsError:
		t.fail("error", text)
	default:
		t.say("result", text)
		for _, c := range res.Content {
			if c.Type == "image" {
				t.say("result", "a picture, "+c.MimeType)
			}
		}
	}
	t.settle()
}

// question answers for the user, no unless the script says otherwise.
func (t *try) question(detail string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	yes, said := false, "no, since the script has no answer for it"
	if len(t.answers) > 0 {
		yes = t.answers[0].yes
		t.answers = t.answers[1:]
		if said = "no"; yes {
			said = "yes"
		}
	}
	t.sayLocked("question", detail)
	t.sayLocked("answered", said)
	return yes
}

// invoke stands for the controller in fazai.call and fazai.allow.
func (t *try) invoke(ctx context.Context, name string, args json.RawMessage) (mcp.CallResult, error) {
	refused := textResult(refusedTexts[0], true)
	t.mu.Lock()
	before := t.refused
	t.mu.Unlock()
	refuse := func() (mcp.CallResult, error) {
		t.mu.Lock()
		t.refused = true
		t.mu.Unlock()
		return refused, nil
	}
	if name == toolAllow {
		p, ok, err := t.m.Tools().Prepare(ctx, name, args)
		if err != nil || !ok {
			return mcp.CallResult{}, errors.Join(err, errors.New("fazai.allow can't be tried"))
		}
		if before || !t.question(p.Step.Text()) {
			return refuse()
		}
		return p.Run(ctx)
	}
	t.say("fazai.call", name+" "+string(args))
	if before {
		t.say("returned", "refused, like every call after a no")
		return refused, nil
	}
	if err := t.m.checkCall(name, args); err != nil {
		t.say("returned", "failed: "+err.Error())
		return textResult(err.Error(), true), nil
	}
	t.mu.Lock()
	list := t.results[name]
	if len(list) > 0 {
		t.results[name] = list[1:]
	}
	t.mu.Unlock()
	switch {
	case len(list) == 0:
		t.say("returned", fmt.Sprintf("refused, since the script has no “result %s …” before this step", name))
		return refuse()
	case list[0].yes:
		t.say("returned", list[0].text)
	default:
		t.say("returned", "failed: "+list[0].text)
	}
	return textResult(list[0].text, !list[0].yes), nil
}

// checkCall finds the mistakes in a call of one of fazai's own tools that need no desktop.
func (m *Manager) checkCall(name string, raw json.RawMessage) error {
	schema, ok := m.schemas[name]
	if !ok {
		return nil // a tool of another plugin, which isn't here
	}
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	args := map[string]json.RawMessage{}
	if json.Unmarshal(schema, &s) != nil || json.Unmarshal(raw, &args) != nil {
		return fmt.Errorf("%s: the arguments must be named", name)
	}
	for k := range args {
		if _, ok := s.Properties[k]; !ok {
			return fmt.Errorf("%s has no argument %q", name, clip(k, 60))
		}
	}
	for _, k := range s.Required {
		if _, ok := args[k]; !ok {
			return fmt.Errorf("%s needs the argument %q", name, k)
		}
	}
	return nil
}

// view is what is on the screen, or a problem.
func (t *try) view() (core.View, bool) {
	t.mu.Lock()
	v := t.open
	t.mu.Unlock()
	if v.ID == "" {
		t.problem(t.line, "no view is open")
	}
	return v, v.ID != ""
}

// did sends what the user did in the view.
func (t *try) did(v core.View, ev core.ViewEvent) {
	ev.Plugin, ev.View = v.Plugin, v.ID
	if v.HTML == "" && ev.Kind != core.ViewClosed {
		ev.Columns = 1
		if v.Layout == core.LayoutGrid {
			ev.Columns = min(3, max(1, len(v.Items)))
		}
	}
	t.m.viewEvent(ev)
	t.settle()
}

func (t *try) doPress(id string) {
	v, ok := t.view()
	if !ok {
		return
	}
	var ids []string
	walkItems(v.Items, func(it core.ViewItem, _ int) {
		if it.ID != "" && (it.Kind == core.ItemButton || it.Kind == core.ItemCard) {
			ids = append(ids, it.ID)
		}
	})
	if !slices.Contains(ids, id) {
		t.problem(t.line, "there is no button or card %q in the view; there are %s", clip(id, 60), cmpOr(strings.Join(ids, ", "), "none"))
		return
	}
	t.did(v, core.ViewEvent{Kind: core.ViewPress, Item: id})
}

var viewKeys = []string{"left", "right", "up", "down", "space", "enter"}

func (t *try) doKey(key string) {
	v, ok := t.view()
	r, n := utf8.DecodeRuneInString(key)
	switch {
	case !ok:
	case v.Mode == core.ViewPanel:
		t.problem(t.line, "a panel gets no keys")
	case key == "escape":
		t.doClose("")
	case v.HTML != "":
		t.problem(t.line, "an HTML page gets the keys itself; use a page step for what it then sends")
	case !slices.Contains(viewKeys, key) && (key == "" || n != len(key) || !unicode.IsPrint(r)):
		t.problem(t.line, "there is no key %q; there are %s, escape and single characters", clip(key, 40), strings.Join(viewKeys, ", "))
	default:
		t.did(v, core.ViewEvent{Kind: core.ViewKey, Key: key})
	}
}

func (t *try) doSelect(rest string) {
	v, ok := t.view()
	if !ok {
		return
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 1 || n > len(v.Items) {
		t.problem(t.line, "the view has the items 1 to %d", len(v.Items))
		return
	}
	t.did(v, core.ViewEvent{Kind: core.ViewSelect, Index: n})
}

func (t *try) doClose(string) {
	v, ok := t.view()
	if !ok {
		return
	}
	t.mu.Lock()
	t.open = core.View{}
	t.mu.Unlock()
	t.did(v, core.ViewEvent{Kind: core.ViewClosed})
}

func (t *try) doPage(data string) {
	v, ok := t.view()
	switch {
	case !ok:
	case v.HTML == "":
		t.problem(t.line, "the open view isn't an HTML page")
	case !json.Valid([]byte(data)):
		t.problem(t.line, "what a page sends is JSON, such as {\"want\": \"clips\"}")
	default:
		t.did(v, core.ViewEvent{Kind: core.ViewMessage, Data: data})
	}
}

func (t *try) doMessage(text string) {
	reply, err := t.m.Send(t.ctx, t.id, text)
	if err != nil {
		t.fail("error", err.Error())
	} else {
		t.say("reply", reply)
	}
	t.settle()
}

func (t *try) doEvent(rest string) {
	name, raw, _ := strings.Cut(rest, " ")
	if !slices.Contains([]string{"turn_started", "turn_done", "turn_failed", "step_done"}, name) {
		t.problem(t.line, "the events are turn_started, turn_done, turn_failed and step_done")
		return
	}
	f := map[string]any{}
	if raw = strings.TrimSpace(raw); raw != "" && json.Unmarshal([]byte(raw), &f) != nil {
		t.problem(t.line, "the event's fields must be a JSON object")
		return
	}
	for k, v := range f {
		switch v.(type) {
		case string, bool:
		default:
			t.problem(t.line, "%s must be text, true or false", clip(k, 40))
			return
		}
	}
	t.m.broadcast(name, f)
	t.settle()
}

func (t *try) doWait(rest string) {
	n, err := strconv.ParseFloat(rest, 64)
	if err != nil || !(n >= 0 && n <= 600) {
		t.problem(t.line, "wait takes 0 to 600 seconds")
		return
	}
	_ = sleep(t.ctx, time.Duration(n*float64(time.Second)))
	t.settle()
}

func (t *try) doRestart(string) {
	t.m.opMu.Lock()
	err := t.m.refresh(t.id, "its files")
	t.m.opMu.Unlock()
	if err != nil {
		t.fail("error", err.Error())
	}
	t.settle()
}

func (t *try) doHTML(rest string) {
	if rest != "on" && rest != "off" {
		t.problem(t.line, "say html on or html off")
		return
	}
	t.mu.Lock()
	t.html = rest == "on"
	t.mu.Unlock()
	t.m.SettingsChanged()
	t.settle()
}

func (t *try) doLanguage(rest string) {
	if shortLanguage(rest) == "" {
		t.problem(t.line, "a language is a code such as en or pt")
		return
	}
	t.mu.Lock()
	t.lang = rest
	t.mu.Unlock()
}

func (t *try) doAnswer(rest string) {
	words := strings.Fields(rest)
	if len(words) == 0 || slices.ContainsFunc(words, func(w string) bool { return w != "yes" && w != "no" }) {
		t.problem(t.line, "an answer is yes or no")
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, w := range words {
		t.answers = append(t.answers, scripted{line: t.line, yes: w == "yes"})
	}
}

func (t *try) doResult(rest string) { t.scriptCall(rest, true) }
func (t *try) doFails(rest string)  { t.scriptCall(rest, false) }

func (t *try) scriptCall(rest string, ok bool) {
	name, text, _ := strings.Cut(rest, " ")
	if !toolName.MatchString(name) {
		t.problem(t.line, "which tool?")
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.results[name] = append(t.results[name], scripted{line: t.line, yes: ok, text: unescape(strings.TrimSpace(text))})
}

func unescape(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\t`, "\t").Replace(s)
}

// tryWord cuts the first word off s; one with spaces is in quotes.
func tryWord(s string) (word, rest string) {
	if strings.HasPrefix(s, `"`) {
		if word, rest, ok := strings.Cut(s[1:], `"`); ok {
			return word, strings.TrimSpace(rest)
		}
	}
	word, rest, _ = strings.Cut(s, " ")
	return word, strings.TrimSpace(rest)
}

// write makes a file in the test's home folder or the plugin's data folder, and nowhere else.
func (t *try) write(name string, data []byte) error {
	base, rel := t.m.disk.data(t.id), filepath.FromSlash(name)
	if s, ok := strings.CutPrefix(name, "~/"); ok {
		base, rel = t.home, filepath.FromSlash(s)
	}
	if !filepath.IsLocal(rel) {
		return errors.New("the path must start with ~/, or be one in the plugin's data folder")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return err
	}
	return root.WriteFile(rel, data, 0o644)
}

func (t *try) doFile(rest string) {
	name, text := tryWord(rest)
	if err := t.write(name, []byte(unescape(text))); err != nil {
		t.problem(t.line, "%s", err)
	}
}

func (t *try) doCopy(rest string) {
	from, to := tryWord(rest)
	to, _ = tryWord(to)
	from = path.Clean(from)
	n := 0
	for _, name := range t.b.names() {
		target := to
		if name != from {
			rel, ok := strings.CutPrefix(name, from+"/")
			if !ok {
				continue
			}
			target = strings.TrimSuffix(to, "/") + "/" + rel
		}
		if err := t.write(target, t.b.files[name]); err != nil {
			t.problem(t.line, "%s", err)
			return
		}
		n++
	}
	if n == 0 {
		t.problem(t.line, "the plugin has no file or folder %q", clip(from, 80))
	}
}

func (t *try) doSecret(rest string) {
	name, value, _ := strings.Cut(rest, " ")
	if err := t.m.SetSecret(t.id, name, strings.TrimSpace(value)); err != nil {
		t.problem(t.line, "%s", err)
	}
}

func (t *try) doSetting(rest string) {
	key, text, _ := strings.Cut(rest, " ")
	text = strings.TrimSpace(text)
	_, info, _ := t.m.find(t.id)
	i := slices.IndexFunc(info.Settings, func(s core.PluginSetting) bool { return s.Key == key })
	if i < 0 {
		t.problem(t.line, "plugin.json declares no setting %q", clip(key, 40))
		return
	}
	var value any
	var err error
	if text != "" {
		if text == `""` {
			text = ""
		}
		value, err = ParseSetting(info.Settings[i], text)
	}
	if err == nil {
		err = t.m.SetSetting(t.id, key, value)
	}
	if err != nil {
		t.problem(t.line, "%s", err)
		return
	}
	t.settle()
}

func (t *try) doFolder(rest string) {
	what, path, _ := strings.Cut(rest, " ")
	if !slices.Contains([]string{"on", "off", "add", "write", "remove"}, what) || path == "" {
		t.problem(t.line, "say on, off, add, write or remove, and a folder")
		return
	}
	path = strings.TrimSpace(path)
	write := what == "write"
	if full, ok := expandHome(t.home, path); ok && what == "on" {
		_, info, _ := t.m.find(t.id)
		write = slices.ContainsFunc(info.Folders, func(f core.PluginFolder) bool { return f.Path == tilde(t.home, full) && f.Write })
	}
	if err := t.m.SetFolder(t.id, path, what != "off" && what != "remove", write); err != nil {
		t.problem(t.line, "%s", err)
		return
	}
	t.settle()
}

func (t *try) doExpect(want string) { t.compare(want, true) }
func (t *try) doRefute(want string) { t.compare(want, false) }

// compare looks for want in what the last step did. Line ends and indentation don't count, nor how
// this system writes the paths: a script is the same on all of them.
func (t *try) compare(want string, has bool) {
	flat := func(s string) string { return filepath.ToSlash(strings.Join(strings.Fields(Printable(s)), " ")) }
	w := flat(want)
	if w == "" {
		t.problem(t.line, "expect what?")
		return
	}
	t.mu.Lock()
	found := strings.Contains(flat(t.last.text.String()), w)
	if found && has {
		t.last.errors = slices.DeleteFunc(t.last.errors, func(e string) bool {
			return strings.Contains(flat(e), w) || strings.Contains(w, flat(e))
		})
	}
	t.mu.Unlock()
	switch {
	case has && !found:
		t.problem(t.line, "the step's output doesn't have “%s”", want)
	case !has && found:
		t.problem(t.line, "the step's output has “%s”", want)
	}
}

// tryStage is the screen: it keeps the open view and writes down what it shows.
type tryStage try

func (s *tryStage) ShowView(v core.View) error {
	t := (*try)(s)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.open = v
	t.sayLocked("view", outline(v, t.home))
	return nil
}

func (s *tryStage) CloseView(_, id string) {
	t := (*try)(s)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open.ID == id {
		t.open = core.View{}
		t.sayLocked("closed", id)
	}
}

func (s *tryStage) PostToView(_, _, data string) { (*try)(s).say("to the page", data) }
func (s *tryStage) HTMLStatus() string           { return "" }
func (s *tryStage) SetViewEvents(func(core.ViewEvent)) {
	// try calls the Manager itself.
}

func walkItems(items []core.ViewItem, fn func(it core.ViewItem, depth int)) {
	var walk func([]core.ViewItem, int)
	walk = func(items []core.ViewItem, depth int) {
		for _, it := range items {
			fn(it, depth)
			walk(it.Items, depth+1)
		}
	}
	walk(items, 0)
}

// outline is a view as text, one line per item.
func outline(v core.View, home string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s", v.ID, v.Mode)
	if v.HTML != "" {
		fmt.Fprintf(&b, ", an HTML page of %d bytes", len(v.HTML))
		if v.Assets != "" {
			fmt.Fprintf(&b, " with the files of %s", filepath.Base(v.Assets))
		}
	} else {
		fmt.Fprintf(&b, ", %s", v.Layout)
		if v.Index > 0 {
			fmt.Fprintf(&b, ", item %d of %d", v.Index, len(v.Items))
		}
	}
	b.WriteString(")")
	for _, l := range [][2]string{{"title", v.Title}, {"subtitle", v.Subtitle}, {"hint", v.Hint}} {
		if l[1] != "" {
			fmt.Fprintf(&b, "\n%s: %s", l[0], l[1])
		}
	}
	walkItems(v.Items, func(it core.ViewItem, depth int) {
		fmt.Fprintf(&b, "\n%s- %s", strings.Repeat("  ", depth), it.Kind)
		if it.ID != "" {
			fmt.Fprintf(&b, " [%s]", it.ID)
		}
		if it.Tone != "" {
			fmt.Fprintf(&b, " (%s)", it.Tone)
		}
		if it.Kind == core.ItemProgress {
			fmt.Fprintf(&b, " %g", it.Value)
		}
		var parts []string
		for _, s := range []string{tilde(home, it.Path), it.Title, it.Text, it.Caption} {
			if s != "" {
				parts = append(parts, strings.ReplaceAll(s, "\n", "\n"+strings.Repeat("  ", depth+1)))
			}
		}
		if len(parts) > 0 {
			b.WriteString(" " + strings.Join(parts, " | "))
		}
	})
	return b.String()
}

// tryLog turns the host's log into output: fazai.log, and the errors nobody else tells about.
type tryLog struct{ t *try }

var luaPlace = regexp.MustCompile(`[\w./-]+\.lua:\d+`)

func (tryLog) Enabled(context.Context, slog.Level) bool { return true }
func (l tryLog) WithAttrs([]slog.Attr) slog.Handler     { return l }
func (l tryLog) WithGroup(string) slog.Handler          { return l }

func (l tryLog) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]string{}
	r.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.String(); return true })
	if s, ok := strings.CutPrefix(r.Message, "plugin: "); ok {
		l.t.say("log", s)
		return nil
	}
	if r.Message == "plugin error" {
		text := attrs["err"]
		what := "error in " + attrs["what"]
		if at := luaPlace.FindString(attrs["traceback"]); at != "" && !luaPlace.MatchString(text) {
			what += ", " + at
		}
		l.t.fail(what, text)
		return nil
	}
	if r.Level >= slog.LevelWarn {
		l.t.fail(r.Message, attrs["err"]+attrs["why"])
	}
	return nil
}
