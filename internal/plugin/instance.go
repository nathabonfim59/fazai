package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/tools"
)

const (
	maxSteps  = 50_000_000
	maxMemory = 64 << 20

	loadTimeout    = 5 * time.Second
	contextTimeout = time.Second
	eventTimeout   = 10 * time.Second
	matchTimeout   = time.Second
	pureTimeout    = 2 * time.Second // titles and approval texts
	// stopGrace is how long code that was told to stop may take before it is given up on.
	stopGrace = 2 * time.Second

	maxQueued      = 256
	maxResult      = 64 << 10
	maxSay         = 2000
	maxAsk         = 8 << 10
	maxContextText = 8 << 10
	maxMessage     = 1 << 20
	maxTitle       = 120
	maxDetail      = 8000
	maxErrorText   = 2000
	// maxFailures in a row end a timer or the context function until the plugin is loaded again.
	maxFailures = 5
)

// mode is what a call into a plugin is for, which decides what it may use.
type mode uint8

const (
	modeLoad    mode = iota // main.lua itself
	modeTool                // a tool's run
	modePhrase              // a phrase's run
	modeContext             // fazai.context
	modeEvent               // fazai.on and fazai.every
	modePure                // title, detail and match: nothing may happen before the user said yes
)

var (
	errStopped = errors.New("the plugin was turned off")
	// errReentered: the plugin waits in fazai.call for a tool that, directly or through another
	// plugin, uses this one again. Waiting for its lock would never end.
	errReentered = errors.New("this plugin is waiting for another tool; it can't be used from inside that call")
	errHung      = errors.New("it stopped responding; turn it off and on to try again")
)

// stopError is errStopped with a better reason.
type stopError struct{ why string }

func (e *stopError) Error() string        { return e.why }
func (e *stopError) Is(target error) bool { return target == errStopped }

// stopErr says why the plugin was stopped.
func (in *instance) stopErr() error {
	if e := in.stopWhy.Load(); e != nil {
		return e
	}
	return errStopped
}

// callState is the call that is running; it belongs to the holder of the plugin's lock.
type callState struct {
	mode    mode
	killErr error // a program that could not be stopped, see tools.GroupKillError
	page    bool  // in an event a page's message caused
	mayAsk  bool  // in an event of the plugin's own view that the user caused
	logged  int
}

// instance is one loaded plugin: a Lua state of its own that one goroutine at a time may use.
// Nothing outside waits for that lock except calls into this very plugin, so a stuck plugin
// only holds up itself.
type instance struct {
	id      string
	b       *bundle
	host    hostHooks
	log     *slog.Logger
	dry     bool // checking a plugin: nothing reaches the outside
	st      *lua.State
	setMeta lua.Value
	codec   *codec
	files   *fileAccess
	runner  *runner
	fetcher *fetcher
	kv      *kvStore
	secret  func(name string) (string, bool, error)
	// settings are replaced as a whole when the user changes one.
	settings atomic.Pointer[[]core.PluginSetting]

	ctx    context.Context // ends when the plugin is stopped
	cancel context.CancelFunc
	lock   chan struct{} // holds one token while a call runs
	// stopWhy is set before ctx ends when there is more to say than "turned off".
	stopWhy atomic.Pointer[stopError]

	// Set while main.lua runs, read-only afterwards.
	tools    []*toolDef
	phrases  []*phraseDef
	context  *lua.Function
	guidance string
	handlers map[string][]*lua.Function

	// Used by the holder of the lock only.
	cur          *callState
	timers       int
	pending      []func() // timers to start once the plugin has loaded
	loaded       bool
	badContext   int
	posts, shows pace
	lastPageAsk  time.Time
	notified     []time.Time
	lang         string // of the last phrase that says its language

	matches  atomic.Pointer[[]phraseMatch] // phrases as they are now
	calling  atomic.Bool                   // inside fazai.call, waiting for another tool
	hung     atomic.Bool
	events   chan event
	viewMu   sync.Mutex // orders showing and closing a view against stop
	viewID   string
	viewHTML bool // the open view is a page
	viewOpen atomic.Bool
	viewSeq  atomic.Uint64 // from hostHooks.opened: the last plugin to open a view has the highest
	stopped  bool

	pageMu    sync.Mutex // page messages waiting, and their bytes
	pageCount int
	pageBytes int
	lastDrop  atomic.Int64 // when a lost event was last logged

	secretsMu sync.Mutex
	secrets   []string // values handed out, to keep them out of logs and errors
}

// hostHooks is what an instance asks of its manager.
type hostHooks struct {
	stage    core.Stage
	notify   func(string)
	ask      func(string) bool
	allow    func(context.Context, *instance, userFolder) (mcp.CallResult, bool, error)
	owner    func(tool string) string // id of the plugin a tool belongs to
	opened   func() uint64            // a number that grows with each view opened
	language func() string            // the user's
	htmlOff  func() string            // why pages can't be shown, "" when they can
	changed  func()                   // the phrases changed
	failed   func(*instance, error)
}

// phraseMatch is one phrase a user can say now.
type phraseMatch struct {
	pattern
	def *phraseDef
}

// event is one fazai.on call to make.
type event struct {
	name   string
	fields map[string]any // text, bool or int64
	data   string         // JSON for the field "data" when page is set
	page   bool
	mayAsk bool
	done   func() // called when the event was handled, or nil
	reply  chan<- messageReply
}

type messageReply struct {
	text string
	err  error
}

var requireName = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)

// load runs main.lua. The instance is usable only when it returns nil.
func (in *instance) load(ctx context.Context) error {
	in.st = lua.New(lua.Options{
		MaxSteps: maxSteps, MaxMemory: maxMemory,
		Print: func(s string) { in.logLine(s) },
		Require: func(name string) (string, error) {
			file := strings.ReplaceAll(name, ".", "/") + ".lua"
			src, ok := in.b.files[file]
			if !requireName.MatchString(name) || !ok {
				return "", fmt.Errorf("there is no %s in the plugin", cleanLine(file, 80))
			}
			return string(src), nil
		},
	})
	in.setMeta = in.st.Global("setmetatable") // before the plugin can replace it
	in.st.SetGlobal("fazai", in.api())
	src, ok := in.b.files[in.b.manifest.Main]
	if !ok {
		return nil // only a native plugin gets this far without code
	}
	err := in.do(ctx, callState{mode: modeLoad}, loadTimeout, func(ctx context.Context) error {
		fn, err := in.st.Load(in.b.manifest.Main, string(src))
		if err != nil {
			return err
		}
		_, err = in.st.Call(ctx, fn)
		return err
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("it took more than %s to load", loadTimeout)
	}
	return err
}

// start begins event delivery and timers.
func (in *instance) start() {
	go in.eventLoop()
	in.lock <- struct{}{}
	in.loaded = true
	pending := in.pending
	in.pending = nil
	<-in.lock
	for _, f := range pending {
		f()
	}
}

// stop ends the plugin's calls, timers and view. It gives a running call a moment to end, so
// that a new instance doesn't share the data folder with it, but never more than that.
func (in *instance) stop() {
	in.cancel()
	in.viewMu.Lock()
	in.stopped = true
	if in.viewID != "" && in.host.stage != nil {
		in.host.stage.CloseView(in.id, in.viewID)
	}
	in.viewID = ""
	in.viewOpen.Store(false)
	in.viewMu.Unlock()
	t := time.NewTimer(time.Second)
	defer t.Stop()
	select {
	case in.lock <- struct{}{}:
		<-in.lock
	case <-t.C:
	}
	in.fetcher.close()
}

// do runs fn, which calls into Lua, with the plugin's lock. It returns when fn does, or shortly
// after ctx ended or the time ran out even when fn is stuck: the plugin is then given up on, with
// its lock held for good. timeout counts from the moment the lock is held; 0 is none.
func (in *instance) do(ctx context.Context, cs callState, timeout time.Duration, fn func(context.Context) error) error {
	if in.hung.Load() {
		return errHung
	}
	if in.calling.Load() && cs.mode != modeEvent {
		return errReentered
	}
	select {
	case in.lock <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-in.ctx.Done():
		return in.stopErr()
	}
	if in.ctx.Err() != nil {
		<-in.lock
		return in.stopErr()
	}
	cctx, cancel := context.WithCancel(ctx)
	if timeout > 0 {
		cctx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	defer context.AfterFunc(in.ctx, cancel)()
	done := make(chan error, 1)
	go func() {
		defer func() { <-in.lock }()
		in.cur = &cs
		err := in.guard(func() error { return fn(cctx) })
		if cs.killErr != nil {
			err = errors.Join(err, cs.killErr)
		}
		if cerr := cctx.Err(); cerr != nil && err != nil && cs.killErr == nil {
			err = cerr // Lua reports a stop in its own words
		}
		if cs.mode != modePure {
			in.afterCall()
		}
		in.cur = nil
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-cctx.Done():
		t := time.NewTimer(stopGrace)
		defer t.Stop()
		select {
		case err = <-done:
		case <-t.C:
			if in.hung.CompareAndSwap(false, true) {
				in.host.failed(in, errHung)
			}
			return errHung
		}
	}
	if in.ctx.Err() != nil && err != nil {
		var ke *tools.GroupKillError
		if errors.As(err, &ke) {
			return errors.Join(in.stopErr(), err)
		}
		return in.stopErr()
	}
	return err
}

// guard turns a crash of the interpreter or of a host function into an error, and stops the
// plugin: its state can't be trusted any more.
func (in *instance) guard(fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			in.log.Error("plugin crashed", "panic", in.scrub(fmt.Sprint(p)), "stack", string(debug.Stack()))
			err = errors.New("the plugin crashed")
			in.cancel()
			in.host.failed(in, errors.New("it crashed; turn it off and on to try again"))
		}
	}()
	return fn()
}

// afterCall saves the store and asks the functions given as match for their phrases again. It
// runs with the lock, after every call into the plugin.
func (in *instance) afterCall() {
	if in.ctx.Err() != nil {
		return
	}
	if err := in.kv.flush(); err != nil {
		in.log.Error("plugin data not saved", "err", err)
	}
	var now []phraseMatch
	size := 0
	for _, d := range in.phrases {
		list := d.fixed
		if d.dynamic != nil {
			ctx, cancel := context.WithTimeout(in.ctx, matchTimeout)
			in.cur = &callState{mode: modePure}
			err := in.guard(func() error {
				out, err := in.st.Call(ctx, d.dynamic)
				if err != nil {
					return err
				}
				list, err = parseMatches(first(out))
				return err
			})
			cancel()
			if err != nil {
				in.logError("phrase", err)
				continue
			}
		}
		for _, p := range list {
			if size++; size > maxPhraseText {
				in.logLine(fmt.Sprintf("more than %d phrases: the rest is left out", maxPhraseText))
				break
			}
			now = append(now, phraseMatch{pattern: p, def: d})
		}
	}
	old := in.matches.Swap(&now)
	if in.loaded && (old == nil || !slices.EqualFunc(*old, now, func(a, b phraseMatch) bool { return a.src == b.src && a.def == b.def })) {
		in.host.changed()
	}
}

func first(v []lua.Value) lua.Value {
	if len(v) == 0 {
		return nil
	}
	return v[0]
}

// errText is what a failed call says to the user or the agent.
func (in *instance) errText(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "it took too long and was stopped"
	}
	var le *lua.Error
	s := err.Error()
	if errors.As(err, &le) {
		if t, ok := textOf(le.Value); ok {
			s = t
		} else if le.Value != nil {
			s = "error value: " + typeName(le.Value)
			if t, ok := le.Value.(*lua.Table); ok {
				if m, ok := t.Get("message").(string); ok { // as fazai.call makes them
					s = m
				} else if b, jerr := in.codec.encode(t, maxErrorText); jerr == nil {
					s = string(b)
				}
			}
		}
	}
	if s = cleanBlock(in.scrub(s), maxErrorText); s == "" {
		s = "the plugin failed without saying why"
	}
	return s
}

func (in *instance) logError(what string, err error) {
	args := []any{"what", what, "err", in.errText(err)}
	var le *lua.Error
	if errors.As(err, &le) && le.Traceback != "" {
		args = append(args, "traceback", clip(in.scrub(le.Traceback), 4000))
	}
	in.log.Warn("plugin error", args...)
}

func (in *instance) logLine(s string) {
	if in.cur != nil {
		if in.cur.logged++; in.cur.logged > 200 {
			return
		}
	}
	in.log.Info("plugin: " + cleanLine(in.scrub(s), 2000))
}

// scrub replaces the values of secrets the plugin read. It keeps a careless error message from
// leaking one; it can't stop a plugin that means to.
func (in *instance) scrub(s string) string {
	in.secretsMu.Lock()
	defer in.secretsMu.Unlock()
	for _, v := range in.secrets {
		s = strings.ReplaceAll(s, v, "•••")
	}
	return s
}

func (in *instance) noteSecret(v string) {
	if len(v) < 4 {
		return // replacing it would garble ordinary text
	}
	in.secretsMu.Lock()
	defer in.secretsMu.Unlock()
	if !slices.Contains(in.secrets, v) {
		in.secrets = append(in.secrets, v)
		slices.SortFunc(in.secrets, func(a, b string) int { return len(b) - len(a) })
	}
}

func textResult(s string, failed bool) mcp.CallResult {
	return mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: s}}, IsError: failed}
}

// prepareTool validates a call and works out what the user sees before it runs.
func (in *instance) prepareTool(ctx context.Context, d *toolDef, raw json.RawMessage) (tools.Prepared, error) {
	args, err := d.decodeArgs(raw)
	if err != nil {
		return tools.Prepared{}, err
	}
	if in.calling.Load() {
		return tools.Prepared{}, fmt.Errorf("%s: %w", d.full, errReentered)
	}
	name := in.b.manifest.Name
	title, detail := d.title, ""
	if d.titleFn != nil || d.detail != nil {
		err := in.do(ctx, callState{mode: modePure}, pureTimeout, func(ctx context.Context) error {
			ask := func(what string, fn *lua.Function) (string, error) {
				t, err := d.argsTable(in.codec, args)
				if err != nil {
					return "", err
				}
				out, err := in.st.Call(ctx, fn, t)
				if err != nil {
					return "", err
				}
				s, ok := textOf(first(out))
				if !ok && first(out) != nil {
					return "", fmt.Errorf("%s must return text, not %s", what, typeName(first(out)))
				}
				return s, nil
			}
			var err error
			if d.titleFn != nil {
				if title, err = ask("title", d.titleFn); err != nil {
					return err
				}
			}
			if d.detail != nil {
				detail, err = ask("detail", d.detail)
			}
			return err
		})
		if err != nil {
			if ctx.Err() != nil {
				return tools.Prepared{}, ctx.Err()
			}
			return tools.Prepared{}, fmt.Errorf("%s: %s", d.full, in.errText(err))
		}
	}
	if title = cleanLine(in.scrub(title), maxTitle); title == "" {
		title = "Using " + cleanLine(name, 60)
	}
	detail = cleanBlock(in.scrub(detail), maxDetail)
	if d.approval != "never" {
		if detail == "" {
			return tools.Prepared{}, fmt.Errorf("%s: detail returned nothing to show the user", d.full)
		}
		// The plugin wrote the text above; this line is fazai's own.
		canon, err := json.Marshal(args)
		if err != nil {
			return tools.Prepared{}, err
		}
		detail += fmt.Sprintf("\n\n(%s, from the plugin %s, with %s)", d.full, cleanLine(name, 60), cleanLine(in.scrub(string(canon)), 1000))
	}
	return tools.Prepared{
		Step:              core.Step{Tool: d.full, Title: title, Detail: detail},
		Mutates:           d.approval != "never",
		Consequential:     d.approval == "consequential",
		MandatoryApproval: d.approval == "always",
		Run:               func(ctx context.Context) (mcp.CallResult, error) { return in.runTool(ctx, d, args) },
	}, nil
}

func (in *instance) runTool(ctx context.Context, d *toolDef, args map[string]json.RawMessage) (mcp.CallResult, error) {
	var res mcp.CallResult
	err := in.do(ctx, callState{mode: modeTool}, 0, func(ctx context.Context) error {
		t, err := d.argsTable(in.codec, args)
		if err != nil {
			return err
		}
		out, err := in.st.Call(ctx, d.run, t)
		if err != nil {
			return err
		}
		res, err = in.toolResult(first(out))
		return err
	})
	if err == nil {
		return res, nil
	}
	var ke *tools.GroupKillError
	if ctx.Err() != nil || errors.As(err, &ke) {
		return mcp.CallResult{}, err
	}
	in.logError("tool "+d.full, err)
	return textResult(in.errText(err), true), nil
}

func (in *instance) toolResult(v lua.Value) (mcp.CallResult, error) {
	text, image := "", ""
	switch v := v.(type) {
	case nil:
	case *lua.Table:
		f := &fields{t: v, what: "what run returned"}
		text, image = f.str("text"), f.str("image")
		if err := f.done(); err != nil {
			return mcp.CallResult{}, err
		}
	default:
		s, ok := textOf(v)
		if !ok {
			return mcp.CallResult{}, fmt.Errorf("run must return text, nil or { text = …, image = … }, not %s", typeName(v))
		}
		text = s
	}
	text = clipBytes(strings.ToValidUTF8(in.scrub(text), "\uFFFD"), maxResult)
	if text == "" && image == "" {
		text = "Done."
	}
	var res mcp.CallResult
	if text != "" {
		res.Content = append(res.Content, mcp.Content{Type: "text", Text: text})
	}
	if image != "" {
		c, err := pictureFor(in.files, image)
		if err != nil {
			return mcp.CallResult{}, fmt.Errorf("image: %w", err)
		}
		res.Content = append(res.Content, c)
	}
	return res, nil
}

// runPhrase runs a phrase the user said.
func (in *instance) runPhrase(ctx context.Context, d *phraseDef, captures map[string]string, text string) (orchestrator.LocalResult, error) {
	var res orchestrator.LocalResult
	err := in.do(ctx, callState{mode: modePhrase}, 0, func(ctx context.Context) error {
		if d.lang != "" {
			in.lang = d.lang
		}
		t := lua.NewTable()
		for k, v := range captures {
			if err := t.Set(k, v); err != nil {
				return err
			}
		}
		out, err := in.st.Call(ctx, d.run, t, text)
		if err != nil {
			return err
		}
		switch v := first(out).(type) {
		case nil:
		case *lua.Table:
			f := &fields{t: v, what: "what run returned"}
			res.Ask = strings.TrimSpace(f.str("ask"))
			if res.Ask == "" {
				f.fail("ask is missing")
			}
			if len(res.Ask) > maxAsk {
				f.fail("ask is longer than %d KB", maxAsk>>10)
			}
			res.Ask = cleanRunes(in.scrub(res.Ask), true)
			return f.done()
		default:
			s, ok := textOf(v)
			if !ok {
				return fmt.Errorf("run must return text, nil or { ask = … }, not %s", typeName(v))
			}
			res.Say = cleanBlock(in.scrub(s), maxSay)
		}
		return nil
	})
	if err == nil {
		return res, nil
	}
	var ke *tools.GroupKillError
	if ctx.Err() != nil || errors.As(err, &ke) {
		return orchestrator.LocalResult{}, err
	}
	in.logError("phrase", err)
	return orchestrator.LocalResult{}, fmt.Errorf("%s: %s", in.b.manifest.Name, in.errText(err))
}

// turnContext is what fazai.context adds to a request.
func (in *instance) turnContext(ctx context.Context, request string) string {
	var text string
	err := in.do(ctx, callState{mode: modeContext}, contextTimeout, func(ctx context.Context) error {
		if in.badContext >= maxFailures {
			return nil
		}
		out, err := in.st.Call(ctx, in.context, request)
		if err == nil {
			if v := first(out); v != nil {
				s, ok := textOf(v)
				if !ok {
					err = fmt.Errorf("must return text or nil, not %s", typeName(v))
				}
				text = s
			}
		}
		if err != nil {
			if in.badContext++; in.badContext == maxFailures {
				in.log.Warn("plugin context failed too often; it is off until the plugin loads again")
			}
			return err
		}
		in.badContext = 0
		return nil
	})
	if err != nil {
		in.logError("context", err)
		return ""
	}
	return strings.TrimSpace(clipBytes(cleanRunes(in.scrub(text), true), maxContextText))
}

// queue hands an event to the plugin without waiting. A plugin that doesn't keep up loses events.
func (in *instance) queue(ev event) bool {
	if len(in.handlers[ev.name]) == 0 && ev.name != "settings" {
		return false
	}
	select {
	case in.events <- ev:
		return true
	default:
		in.dropped("the plugin is too slow for " + ev.name)
		return false
	}
}

func (in *instance) settingsChanged(keys []string) {
	for _, k := range keys {
		in.queue(event{name: "settings", fields: map[string]any{"key": k}})
	}
}

func (in *instance) eventLoop() {
	for {
		select {
		case <-in.ctx.Done():
			return
		case ev := <-in.events:
			if ev.name == "settings" && len(in.handlers[ev.name]) == 0 {
				// Phrases may depend on a setting, and are asked for again after a call.
				_ = in.do(in.ctx, callState{mode: modeEvent}, eventTimeout, func(context.Context) error { return nil })
			}
			for _, fn := range in.handlers[ev.name] {
				out, err := in.runEvent(in.ctx, ev, fn)
				if ev.reply != nil { // message has one handler
					ev.reply <- messageReply{text: out, err: err}
				} else if err != nil && in.ctx.Err() == nil {
					in.logError("event "+ev.name, err)
				}
			}
			if ev.done != nil {
				ev.done()
			}
		}
	}
}

func (in *instance) runEvent(ctx context.Context, ev event, fn *lua.Function) (reply string, err error) {
	err = in.do(ctx, callState{mode: modeEvent, mayAsk: ev.mayAsk, page: ev.page}, eventTimeout, func(ctx context.Context) error {
		t := lua.NewTable()
		for k, v := range ev.fields {
			if err := t.Set(k, v); err != nil {
				return err
			}
		}
		if ev.page {
			v, err := in.codec.decode([]byte(ev.data))
			if err != nil {
				return fmt.Errorf("the page sent something that isn't JSON: %w", err)
			}
			if err := t.Set("data", v); err != nil {
				return err
			}
		}
		out, err := in.st.Call(ctx, fn, t)
		if err != nil || ev.reply == nil {
			return err
		}
		if v := first(out); v != nil {
			s, ok := textOf(v)
			switch {
			case !ok:
				return fmt.Errorf("the message handler must return text or nil, not %s", typeName(v))
			case len(s) > maxMessage:
				return fmt.Errorf("the answer is larger than %d MB", maxMessage>>20)
			}
			reply = strings.ToValidUTF8(in.scrub(s), "\uFFFD")
		}
		return nil
	})
	return reply, err
}

// addTimer starts a fazai.every. It runs with the lock.
func (in *instance) addTimer(every time.Duration, fn *lua.Function) error {
	if in.timers >= maxTimers {
		return fmt.Errorf("more than %d timers at a time", maxTimers)
	}
	in.timers++
	loop := func() {
		t := time.NewTimer(every)
		defer t.Stop()
		for failures := 0; ; {
			select {
			case <-in.ctx.Done():
				return
			case <-t.C:
			}
			again := true
			err := in.do(in.ctx, callState{mode: modeEvent}, eventTimeout, func(ctx context.Context) error {
				out, err := in.st.Call(ctx, fn)
				if first(out) == false && err == nil || err != nil && failures+1 >= maxFailures {
					again = false
					in.timers--
				}
				return err
			})
			if errors.Is(err, errStopped) || errors.Is(err, errHung) {
				return
			}
			if failures++; err == nil {
				failures = 0
			} else {
				in.logError("timer", err)
			}
			if !again {
				return
			}
			t.Reset(every) // from the end of this run: a slow one never overlaps the next
		}
	}
	if in.loaded {
		go loop()
	} else {
		in.pending = append(in.pending, func() { go loop() })
	}
	return nil
}

// showView draws v unless the plugin was stopped meanwhile.
func (in *instance) showView(v core.View) error {
	in.viewMu.Lock()
	defer in.viewMu.Unlock()
	if in.stopped {
		return errStopped
	}
	if in.viewID != "" && in.viewID != v.ID {
		in.host.stage.CloseView(in.id, in.viewID)
		in.viewID = ""
		in.viewOpen.Store(false)
	}
	if err := in.host.stage.ShowView(v); err != nil {
		return err
	}
	// Drawing the same view again counts only when the user made it happen: a panel that updates
	// itself every second must not take "next" away from the pictures on the screen.
	byUser := in.cur != nil && (in.cur.mode == modeTool || in.cur.mode == modePhrase)
	if (in.viewID != v.ID || byUser) && in.host.opened != nil {
		in.viewSeq.Store(in.host.opened())
	}
	in.viewID, in.viewHTML = v.ID, v.HTML != ""
	in.viewOpen.Store(true)
	return nil
}

// closeView closes the open view if it is id, or whichever it is with "".
func (in *instance) closeView(id string) {
	in.viewMu.Lock()
	defer in.viewMu.Unlock()
	if in.viewID == "" || id != "" && id != in.viewID {
		return
	}
	if in.host.stage != nil {
		in.host.stage.CloseView(in.id, in.viewID)
	}
	in.viewID = ""
	in.viewOpen.Store(false)
}

// viewClosed notes that the user closed a view; false when it isn't the open one.
func (in *instance) viewClosed(id string) bool {
	in.viewMu.Lock()
	defer in.viewMu.Unlock()
	if id != in.viewID {
		return false
	}
	in.viewID = ""
	in.viewOpen.Store(false)
	return true
}

func (in *instance) currentView() string {
	in.viewMu.Lock()
	defer in.viewMu.Unlock()
	return in.viewID
}

// where is a folder as a plugin sees it, or nil.
func where(dir string) lua.Value {
	if dir == "" {
		return nil
	}
	return filepath.Clean(dir)
}
