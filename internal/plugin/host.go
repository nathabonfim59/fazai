package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/lua"
	"github.com/nathabonfim59/fazai/internal/tools"
)

const (
	maxNotify    = 200
	maxSleep     = 60 * time.Second
	maxCallText  = 1 << 20
	maxStdin     = 8 << 20
	maxJSONBytes = 8 << 20
)

// use is what a host function needs from the running call.
type use uint8

const (
	useAny     use = iota // nothing outside the plugin changes
	useEffect             // changes something: not in title, detail and match
	useOutside            // network and programs: not while loading or in fazai.context either
	useTools              // fazai's own tools: only while a request runs
	useLoad               // registering
)

func (in *instance) allowed(name string, u use) error {
	m := modePure
	if in.cur != nil {
		m = in.cur.mode
	}
	switch {
	case u == useAny:
		return nil
	case u == useLoad && m != modeLoad:
		return fmt.Errorf("%s can only be used while main.lua loads", name)
	case u == useLoad:
		return nil
	case m == modePure:
		return fmt.Errorf("%s can't be used in title, detail or match", name)
	case u == useOutside && (m == modeLoad || m == modeContext),
		u == useTools && m != modeTool && m != modePhrase:
		where := map[mode]string{modeLoad: "while the plugin loads", modeContext: "in fazai.context", modeEvent: "in an event"}[m]
		return fmt.Errorf("%s can't be used %s", name, where)
	}
	return nil
}

// api builds the fazai table. Every plugin gets the same one, with the same checks: nothing here
// may depend on where a plugin came from.
func (in *instance) api() *lua.Table {
	t := lua.NewTable()
	into := func(t *lua.Table, prefix string) func(string, use, lua.GoFunc) {
		return func(name string, u use, fn lua.GoFunc) {
			full := prefix + name
			_ = t.Set(name, lua.NewFunction(full, func(c *lua.Call) ([]lua.Value, error) {
				if err := in.allowed(full, u); err != nil {
					return nil, err
				}
				if err := c.Context().Err(); err != nil {
					return nil, err
				}
				out, err := fn(c)
				if le, ok := err.(*lua.Error); ok {
					return nil, le // has a value of its own
				}
				if err != nil {
					return nil, fmt.Errorf("%s: %w", full, trimWhat(err, full))
				}
				return out, nil
			}))
		}
	}
	def := into(t, "fazai.")
	def("tool", useLoad, in.apiTool)
	def("phrase", useLoad, in.apiPhrase)
	def("context", useLoad, in.apiContext)
	def("guidance", useLoad, in.apiGuidance)
	def("on", useLoad, in.apiOn)
	def("every", useEffect, in.apiEvery)
	def("call", useTools, in.apiCall)
	def("allow", useTools, in.apiAllow)
	def("tool_name", useAny, func(c *lua.Call) ([]lua.Value, error) {
		s, err := c.String(0)
		if err == nil && !toolName.MatchString(s) {
			err = errors.New("a tool's name is a-z, 0-9 and _")
		}
		return []lua.Value{fullToolName(in.id, s)}, err
	})
	def("language", useAny, func(*lua.Call) ([]lua.Value, error) {
		if in.lang != "" {
			return []lua.Value{in.lang}, nil
		}
		return []lua.Value{in.host.language()}, nil
	})
	def("run", useOutside, in.apiRun)
	def("which", useAny, in.apiWhich)
	def("http", useOutside, in.apiHTTP)
	def("secret", useAny, in.apiSecret)
	def("read", useAny, in.apiRead)
	def("write", useEffect, in.apiWrite)
	def("edit", useEffect, in.apiEdit)
	def("list", useAny, in.apiList)
	def("stat", useAny, in.apiStat)
	def("exists", useAny, in.apiExists)
	def("remove", useEffect, in.apiRemove)
	def("show", useEffect, in.apiShow)
	def("close", useEffect, in.apiClose)
	def("view", useAny, func(*lua.Call) ([]lua.Value, error) {
		if id := in.currentView(); id != "" {
			return []lua.Value{id}, nil
		}
		return []lua.Value{nil}, nil
	})
	def("html", useAny, in.apiHTML)
	def("post", useEffect, in.apiPost)
	def("ask", useEffect, in.apiAsk)
	def("notify", useEffect, in.apiNotify)
	def("sleep", useEffect, in.apiSleep)
	def("log", useAny, in.apiLog)

	store := lua.NewTable()
	kv := into(store, "fazai.store.")
	kv("get", useAny, in.apiStoreGet)
	kv("set", useEffect, in.apiStoreSet)
	kv("keys", useAny, in.apiStoreKeys)
	_ = t.Set("store", store)

	settings := lua.NewTable()
	into(settings, "fazai.settings.")("get", useAny, in.apiSettingsGet)
	_ = t.Set("settings", settings)

	js := lua.NewTable()
	j := into(js, "fazai.json.")
	j("encode", useAny, func(c *lua.Call) ([]lua.Value, error) {
		b, err := in.codec.encode(c.Arg(0), maxJSONBytes)
		return []lua.Value{string(b)}, err
	})
	j("decode", useAny, func(c *lua.Call) ([]lua.Value, error) {
		s, err := c.String(0)
		if err != nil {
			return nil, err
		}
		if len(s) > maxJSONBytes {
			return nil, fmt.Errorf("larger than %d MB", maxJSONBytes>>20)
		}
		v, err := in.codec.decode([]byte(s))
		return []lua.Value{v}, err
	})
	j("array", useAny, func(c *lua.Call) ([]lua.Value, error) {
		if c.Arg(0) == nil {
			t := lua.NewTable()
			in.codec.markArray(t)
			return []lua.Value{t}, nil
		}
		t, err := c.Table(0)
		if err != nil {
			return nil, err
		}
		in.codec.markArray(t)
		return []lua.Value{t}, nil
	})
	_ = js.Set("null", in.codec.null)
	_ = t.Set("json", js)

	_ = t.Set("id", in.id)
	_ = t.Set("data_dir", where(in.files.dataDir))
	_ = t.Set("plugin_dir", where(in.files.pluginDir))
	_ = t.Set("home", where(in.files.home))
	_ = t.Set("os", runtime.GOOS)
	return t
}

// trimWhat keeps "fazai.show: fazai.show: …" from happening.
func trimWhat(err error, full string) error {
	if s, ok := strings.CutPrefix(err.Error(), full+": "); ok {
		return rephrased{s, err}
	}
	return err
}

type rephrased struct {
	text string
	err  error
}

func (r rephrased) Error() string { return r.text }
func (r rephrased) Unwrap() error { return r.err }

func (in *instance) apiTool(c *lua.Call) ([]lua.Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	d, err := parseTool(in.id, t)
	if err != nil {
		return nil, err
	}
	if len(in.tools) >= maxTools {
		return nil, fmt.Errorf("more than %d tools", maxTools)
	}
	for _, o := range in.tools {
		if o.full == d.full {
			return nil, fmt.Errorf("the tool %s is registered twice", d.full)
		}
	}
	in.tools = append(in.tools, d)
	return nil, nil
}

func (in *instance) apiPhrase(c *lua.Call) ([]lua.Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	d, err := parsePhrase(t)
	if err != nil {
		return nil, err
	}
	if len(in.phrases) >= maxPhrases {
		return nil, fmt.Errorf("more than %d phrases", maxPhrases)
	}
	in.phrases = append(in.phrases, d)
	return nil, nil
}

func (in *instance) apiContext(c *lua.Call) ([]lua.Value, error) {
	fn, err := c.Function(0)
	if err != nil {
		return nil, err
	}
	if in.context != nil {
		return nil, errors.New("it can be set once")
	}
	in.context = fn
	return nil, nil
}

func (in *instance) apiGuidance(c *lua.Call) ([]lua.Value, error) {
	s, err := c.String(0)
	if err != nil {
		return nil, err
	}
	s = strings.TrimSpace(cleanRunes(in.guidance+"\n"+s, true))
	if len(s) > maxGuidance {
		return nil, fmt.Errorf("the text is longer than %d KB", maxGuidance>>10)
	}
	in.guidance = s
	return nil, nil
}

var eventNames = []string{"turn_started", "turn_done", "turn_failed", "step_done", "message", "view", "html_changed", "settings"}

func (in *instance) apiOn(c *lua.Call) ([]lua.Value, error) {
	name, err := c.String(0)
	if err != nil {
		return nil, err
	}
	fn, err := c.Function(1)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(eventNames, name) {
		return nil, fmt.Errorf("there is no event %q; there are %s", clip(name, 40), strings.Join(eventNames, ", "))
	}
	if name == "message" && len(in.handlers[name]) > 0 {
		return nil, errors.New("only one function can answer messages")
	}
	if len(in.handlers[name]) >= maxHandlers {
		return nil, fmt.Errorf("more than %d functions for %s", maxHandlers, name)
	}
	in.handlers[name] = append(in.handlers[name], fn)
	return nil, nil
}

func (in *instance) apiEvery(c *lua.Call) ([]lua.Value, error) {
	d, err := seconds(c.Arg(0), 0, 7*24*time.Hour)
	if err != nil {
		return nil, err
	}
	if d < time.Second {
		return nil, errors.New("at least 1 second")
	}
	fn, err := c.Function(1)
	if err != nil {
		return nil, err
	}
	return nil, in.addTimer(d, fn)
}

// seconds reads a duration, with def for nil and at most max.
func seconds(v lua.Value, def, max time.Duration) (time.Duration, error) {
	if v == nil && def > 0 {
		return def, nil
	}
	n, ok := numberOf(v)
	if !ok || n < 0 {
		return 0, fmt.Errorf("the seconds must be a number, not %s", typeName(v))
	}
	if n > max.Seconds() {
		return 0, fmt.Errorf("at most %d seconds", int(max.Seconds()))
	}
	return time.Duration(n * float64(time.Second)), nil
}

func (in *instance) apiCall(c *lua.Call) ([]lua.Value, error) {
	name, err := c.String(0)
	if err != nil {
		return nil, err
	}
	allowed := in.b.manifest.Permissions.Tools
	switch {
	case name == toolCreate:
		// Otherwise a plugin could install another one with more permissions than it has.
		return nil, fmt.Errorf("%w: a plugin can't use %s", errDenied, toolCreate)
	case slices.ContainsFunc(in.tools, func(d *toolDef) bool { return d.full == name }):
		return nil, errors.New("a plugin can't call its own tools; use a Lua function for what they share")
	case name == toolAllow:
		return nil, fmt.Errorf("%w: use fazai.allow", errDenied)
	case !slices.Contains(allowed, name) && !slices.Contains(allowed, "*") && !in.mayUsePluginOf(name):
		return nil, fmt.Errorf("%w: %s is not in permissions.tools", errDenied, cleanLine(name, 60))
	}
	args := []byte("{}")
	if c.Arg(1) != nil {
		t, err := c.Table(1)
		if err != nil {
			return nil, err
		}
		if args, err = in.codec.encode(t, maxArgsSize); err != nil {
			return nil, err
		}
	}
	if name == "open_file" {
		if err := in.files.checkOpened(args); err != nil {
			return nil, err
		}
	}
	in.calling.Store(true)
	defer in.calling.Store(false)
	res, err := tools.Invoke(c.Context(), name, json.RawMessage(args))
	if err != nil {
		in.noteKill(err)
		return nil, err
	}
	text := clipBytes(resultLines(res), maxCallText)
	if res.IsError {
		return nil, in.callError(c, callKind(res), text)
	}
	return []lua.Value{text}, nil
}

// mayUsePluginOf reports whether name is a tool of a plugin listed as plugin:<id>.
func (in *instance) mayUsePluginOf(name string) bool {
	for _, s := range in.b.manifest.Permissions.Tools {
		if id, ok := strings.CutPrefix(s, pluginTools); ok && in.host.owner != nil && in.host.owner(name) == id {
			return true
		}
	}
	return false
}

func (in *instance) noteKill(err error) {
	var ke *tools.GroupKillError
	if errors.As(err, &ke) && in.cur != nil {
		in.cur.killErr = ke
	}
}

func (in *instance) apiRun(c *lua.Call) ([]lua.Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	argv, err := strList(t, maxArgs)
	if err != nil {
		return nil, err
	}
	req := runRequest{argv: argv, timeout: defaultRunTimeout}
	if c.Arg(1) != nil {
		opts, err := c.Table(1)
		if err != nil {
			return nil, err
		}
		f := &fields{t: opts, what: "options"}
		if req.timeout, err = seconds(f.get("timeout"), defaultRunTimeout, maxRunTimeout); err != nil {
			f.fail("timeout: %s", err)
		}
		req.stdin, req.cwd = f.str("stdin"), f.str("cwd")
		if len(req.stdin) > maxStdin {
			f.fail("stdin is larger than %d MB", maxStdin>>20)
		}
		if err := f.done(); err != nil {
			return nil, err
		}
	}
	res, err := in.runner.start(c.Context(), req)
	if err != nil {
		in.noteKill(err)
		return nil, err
	}
	out := lua.NewTable()
	err = setAll(out, "code", int64(res.ExitCode), "stdout", string(res.Stdout), "stderr", string(res.Stderr))
	if err == nil && len(res.Ended) > 0 {
		err = setAll(out, "ended", strings.Join(res.Ended, ", "))
	}
	if err == nil && (res.StdoutDropped > 0 || res.StderrDropped > 0 || res.OutputIncomplete) {
		err = out.Set("truncated", true)
	}
	return []lua.Value{out}, err
}

func setAll(t *lua.Table, kv ...lua.Value) error {
	for i := 0; i < len(kv); i += 2 {
		if err := t.Set(kv[i], kv[i+1]); err != nil {
			return err
		}
	}
	return nil
}

func (in *instance) apiWhich(c *lua.Call) ([]lua.Value, error) {
	name, err := c.String(0)
	if err != nil {
		return nil, err
	}
	if p := in.runner.which(name); p != "" {
		return []lua.Value{p}, nil
	}
	return []lua.Value{nil}, nil
}

func (in *instance) apiHTTP(c *lua.Call) ([]lua.Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	f := &fields{t: t, what: "options"}
	req := httpRequest{url: f.str("url"), method: strings.ToUpper(f.str("method")), headers: map[string]string{}}
	if req.timeout, err = seconds(f.get("timeout"), defaultHTTPTimeout, maxHTTPTimeout); err != nil {
		f.fail("timeout: %s", err)
	}
	if h := f.table("headers"); h != nil {
		if err := eachText(h, func(k, v string) { req.headers[k] = v }); err != nil {
			f.fail("headers: %s", err)
		}
	}
	bodies := 0
	contentType := ""
	if f.get("body") != nil {
		bodies++
		req.body = []byte(f.str("body"))
	}
	if v := f.get("json"); v != nil {
		bodies++
		contentType = "application/json"
		b, err := in.codec.encode(v, maxHTTPBody)
		if err != nil {
			f.fail("%s", err)
		}
		req.body = b
	}
	if form := f.table("form"); form != nil {
		bodies++
		contentType = "application/x-www-form-urlencoded"
		vals := url.Values{}
		if err := eachText(form, func(k, v string) { vals.Set(k, v) }); err != nil {
			f.fail("form: %s", err)
		}
		req.body = []byte(vals.Encode())
	}
	saveTo := f.str("save_to")
	switch {
	case bodies > 1:
		f.fail("body, json and form can't be used together")
	case len(req.body) > maxHTTPBody:
		f.fail("the body is larger than %d MB", maxHTTPBody>>20)
	case req.url == "":
		f.fail("url is missing")
	}
	if err := f.done(); err != nil {
		return nil, err
	}
	if req.method == "" {
		req.method = "GET"
		if bodies > 0 {
			req.method = "POST"
		}
	}
	if contentType != "" && !hasHeader(req.headers, "content-type") {
		req.headers["Content-Type"] = contentType
	}
	saved := ""
	if saveTo != "" {
		// Before anything is sent: a request whose answer can't be kept shouldn't happen.
		root, _, err := in.files.open(saveTo, true)
		if err != nil {
			return nil, fmt.Errorf("save_to: %w", err)
		}
		root.Close()
		req.save = func(r io.Reader) error {
			var err error
			saved, err = in.files.writeFile(saveTo, func(w io.Writer) error {
				_, err := io.Copy(w, r)
				return err
			})
			return err
		}
	}
	resp, err := in.fetcher.do(c.Context(), req)
	if err != nil {
		return nil, err
	}
	headers := lua.NewTable()
	for k, v := range resp.headers {
		if err := headers.Set(k, v); err != nil {
			return nil, err
		}
	}
	out := lua.NewTable()
	if err := setAll(out, "status", int64(resp.status), "headers", headers); err != nil {
		return nil, err
	}
	if saveTo != "" {
		err = out.Set("path", saved)
	} else {
		err = out.Set("body", string(resp.body))
	}
	return []lua.Value{out}, err
}

func hasHeader(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func eachText(t *lua.Table, fn func(k, v string)) error {
	for k, v, ok := t.Next(nil); ok; k, v, ok = t.Next(k) {
		ks, ok := k.(string)
		if !ok {
			return errors.New("the names must be text")
		}
		vs, ok := textOf(v)
		if b, isBool := v.(bool); isBool {
			vs, ok = fmt.Sprint(b), true
		}
		if !ok {
			return fmt.Errorf("%s must be text, not %s", clip(ks, 60), typeName(v))
		}
		fn(ks, vs)
	}
	return nil
}

func (in *instance) apiSecret(c *lua.Call) ([]lua.Value, error) {
	name, err := c.String(0)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(in.b.manifest.Permissions.Secrets, name) {
		return nil, fmt.Errorf("%w: %s is not in permissions.secrets", errDenied, cleanLine(name, 60))
	}
	v, ok, err := in.secret(name)
	if err != nil || !ok {
		return []lua.Value{nil}, err
	}
	in.noteSecret(v)
	return []lua.Value{v}, nil
}

func (in *instance) apiRead(c *lua.Call) ([]lua.Value, error) {
	path, err := c.String(0)
	if err != nil {
		return nil, err
	}
	b, err := in.files.readFile(path, maxReadFile)
	if err != nil {
		return nil, err
	}
	return []lua.Value{string(b)}, nil
}

func (in *instance) write(path, text string) error {
	if len(text) > maxReadFile {
		return fmt.Errorf("the text is larger than %d MB", maxReadFile>>20)
	}
	_, err := in.files.writeFile(path, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
	return err
}

func (in *instance) apiWrite(c *lua.Call) ([]lua.Value, error) {
	path, err := c.String(0)
	if err != nil {
		return nil, err
	}
	text, err := c.String(1)
	if err != nil {
		return nil, err
	}
	return nil, in.write(path, text)
}

func (in *instance) apiEdit(c *lua.Call) ([]lua.Value, error) {
	var s [3]string
	for i := range s {
		var err error
		if s[i], err = c.String(i); err != nil {
			return nil, err
		}
	}
	path, old, new := s[0], s[1], s[2]
	if old == "" {
		return nil, errors.New("the text to replace is empty")
	}
	b, err := in.files.readFile(path, maxReadFile)
	if err != nil {
		return nil, err
	}
	at := bytes.Index(b, []byte(old))
	if at < 0 {
		return nil, fmt.Errorf("the text to replace is not in %s", path)
	}
	if bytes.Contains(b[at+1:], []byte(old)) {
		return nil, fmt.Errorf("the text to replace is in %s more than once", path)
	}
	return nil, in.write(path, string(b[:at])+new+string(b[at+len(old):]))
}

func (in *instance) apiList(c *lua.Call) ([]lua.Value, error) {
	path, err := c.String(0)
	if err != nil {
		return nil, err
	}
	list, err := in.files.list(path)
	if err != nil {
		return nil, err
	}
	out := lua.NewTable()
	in.codec.markArray(out)
	for i, f := range list {
		e, err := fileTable(f)
		if err != nil {
			return nil, err
		}
		if err := out.Set(int64(i+1), e); err != nil {
			return nil, err
		}
	}
	return []lua.Value{out}, nil
}

func (in *instance) apiStat(c *lua.Call) ([]lua.Value, error) {
	path, err := c.String(0)
	if err != nil {
		return nil, err
	}
	f, err := in.files.stat(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return []lua.Value{nil}, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := fileTable(f)
	return []lua.Value{t}, err
}

func fileTable(f listedFile) (*lua.Table, error) {
	t := lua.NewTable()
	return t, setAll(t, "name", f.name, "dir", f.dir, "size", f.size, "modified", f.modified)
}

func (in *instance) apiExists(c *lua.Call) ([]lua.Value, error) {
	path, err := c.String(0)
	if err != nil {
		return nil, err
	}
	ok, err := in.files.exists(path)
	return []lua.Value{ok}, err
}

func (in *instance) apiRemove(c *lua.Call) ([]lua.Value, error) {
	path, err := c.String(0)
	if err != nil {
		return nil, err
	}
	return nil, in.files.remove(path)
}

func (in *instance) apiShow(c *lua.Call) ([]lua.Value, error) {
	if !in.b.manifest.Permissions.UI {
		return nil, fmt.Errorf("%w: permissions.ui is not set", errDenied)
	}
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	v, problems, err := parseView(in.files, in.id, t)
	if err != nil {
		return nil, err
	}
	list := lua.NewTable()
	in.codec.markArray(list)
	for i, s := range problems {
		if err := list.Set(int64(i+1), s); err != nil {
			return nil, err
		}
	}
	if v.HTML != "" {
		if !in.b.manifest.Permissions.HTML {
			return nil, fmt.Errorf("%w: permissions.html is not set", errDenied)
		}
		if why := in.pagesOff(); why != "" && !in.dry {
			return nil, fmt.Errorf("HTML pages can't be shown: %s", why)
		}
	}
	if in.dry {
		return []lua.Value{list}, nil
	}
	if in.host.stage == nil {
		return nil, errors.New("views can't be drawn here")
	}
	if err := in.shows.wait(c.Context(), len(v.HTML)); err != nil {
		return nil, err
	}
	return []lua.Value{list}, in.showView(v)
}

func (in *instance) apiClose(c *lua.Call) ([]lua.Value, error) {
	id := ""
	if c.Arg(0) != nil {
		var err error
		if id, err = c.String(0); err != nil {
			return nil, err
		}
	}
	in.closeView(id)
	return nil, nil
}

func (in *instance) apiAsk(c *lua.Call) ([]lua.Value, error) {
	text, err := c.String(0)
	if err != nil {
		return nil, err
	}
	switch text = strings.TrimSpace(cleanRunes(text, true)); {
	case !in.b.manifest.Permissions.Ask:
		return nil, fmt.Errorf("%w: permissions.ask is not set", errDenied)
	case !in.cur.mayAsk:
		return nil, errors.New("it can only be used once, while handling something the user did in this plugin's view")
	case text == "":
		return nil, errors.New("the text is empty")
	case len(text) > maxAsk:
		return nil, fmt.Errorf("the text is longer than %d KB", maxAsk>>10)
	case in.host.ask == nil, in.cur.page && time.Since(in.lastPageAsk) < pageAskPause:
		return []lua.Value{false}, nil
	}
	// The hook takes the controller's lock, which is never held by someone waiting for this
	// plugin: Match and Guidance answer from a snapshot and TurnContext runs unlocked.
	started := in.host.ask(text)
	in.cur.mayAsk = !started
	if started && in.cur.page {
		in.lastPageAsk = time.Now()
	}
	return []lua.Value{started}, nil
}

func (in *instance) apiNotify(c *lua.Call) ([]lua.Value, error) {
	text, err := c.String(0)
	if err != nil {
		return nil, err
	}
	text = cleanRunes(in.scrub(text), false)
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > maxNotify {
		text = string([]rune(text)[:maxNotify-1]) + "…"
	}
	if text == "" || in.dry || in.host.notify == nil {
		return nil, nil
	}
	// Notices are never dropped on their way to the capsule, so a runaway loop is stopped here.
	now := time.Now()
	in.notified = slices.DeleteFunc(in.notified, func(t time.Time) bool { return now.Sub(t) > 10*time.Second })
	if len(in.notified) >= 20 {
		return nil, nil
	}
	in.notified = append(in.notified, now)
	in.host.notify(text)
	return nil, nil
}

func (in *instance) apiSleep(c *lua.Call) ([]lua.Value, error) {
	d, err := seconds(c.Arg(0), 0, maxSleep)
	if err != nil {
		return nil, err
	}
	return nil, sleep(c.Context(), d)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (in *instance) apiLog(c *lua.Call) ([]lua.Value, error) {
	parts := make([]string, len(c.Args))
	for i, v := range c.Args {
		switch v := v.(type) {
		case nil:
			parts[i] = "nil"
		case bool:
			parts[i] = fmt.Sprint(v)
		case *lua.Table:
			b, err := in.codec.encode(v, 4<<10)
			if parts[i] = string(b); err != nil {
				parts[i] = "a table"
			}
		default:
			s, ok := textOf(v)
			if parts[i] = s; !ok {
				parts[i] = "a function"
			}
		}
	}
	in.logLine(strings.Join(parts, " "))
	return nil, nil
}

func (in *instance) apiStoreGet(c *lua.Call) ([]lua.Value, error) {
	key, err := c.String(0)
	if err != nil {
		return nil, err
	}
	raw, ok := in.kv.get(key)
	if !ok {
		return []lua.Value{nil}, nil
	}
	v, err := in.codec.decode(raw)
	return []lua.Value{v}, err
}

func (in *instance) apiStoreSet(c *lua.Call) ([]lua.Value, error) {
	key, err := c.String(0)
	if err != nil {
		return nil, err
	}
	if c.Arg(1) == nil {
		return nil, in.kv.set(key, nil)
	}
	b, err := in.codec.encode(c.Arg(1), maxStore)
	if err != nil {
		return nil, err
	}
	return nil, in.kv.set(key, b)
}

func (in *instance) apiStoreKeys(*lua.Call) ([]lua.Value, error) {
	t := lua.NewTable()
	in.codec.markArray(t)
	for i, k := range in.kv.keys() {
		if err := t.Set(int64(i+1), k); err != nil {
			return nil, err
		}
	}
	return []lua.Value{t}, nil
}
