package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/lua"
	"github.com/nathabonfim59/fazai/internal/mcp"
)

const (
	maxTools       = 64
	maxParams      = 32
	maxChoices     = 200
	maxToolName    = 48 // agents add "mcp__fazai__", and some providers stop at 64
	maxDescription = 4000
	maxPhrases     = 200
	maxPhraseText  = 2000 // strings of all phrases together
	maxHandlers    = 32
	maxTimers      = 8
	maxGuidance    = 2 << 10
	maxArgsSize    = 3 << 20 // a page of 2 MB and what goes with it
)

// fields reads a table a plugin passes as named options. It remembers the first problem, and
// done reports it or an option that doesn't exist, which is nearly always a typo.
type fields struct {
	t     *lua.Table
	what  string
	known []string
	err   error
}

func (f *fields) fail(format string, args ...any) {
	if f.err == nil {
		f.err = fmt.Errorf("%s: %s", f.what, fmt.Sprintf(format, args...))
	}
}

func (f *fields) get(name string) lua.Value {
	f.known = append(f.known, name)
	return f.t.Get(name)
}

func (f *fields) str(name string) string {
	v := f.get(name)
	if v == nil {
		return ""
	}
	s, ok := textOf(v)
	if !ok {
		f.fail("%s must be text, not %s", name, typeName(v))
	}
	return s
}

func (f *fields) function(name string) *lua.Function {
	v := f.get(name)
	if v == nil {
		return nil
	}
	fn, ok := v.(*lua.Function)
	if !ok {
		f.fail("%s must be a function, not %s", name, typeName(v))
	}
	return fn
}

func (f *fields) table(name string) *lua.Table {
	v := f.get(name)
	if v == nil {
		return nil
	}
	t, ok := v.(*lua.Table)
	if !ok {
		f.fail("%s must be a table, not %s", name, typeName(v))
	}
	return t
}

func (f *fields) boolean(name string) bool {
	switch v := f.get(name).(type) {
	case nil:
		return false
	case bool:
		return v
	default:
		f.fail("%s must be true or false, not %s", name, typeName(v))
		return false
	}
}

func (f *fields) number(name string, def float64) float64 {
	v := f.get(name)
	if v == nil {
		return def
	}
	n, ok := numberOf(v)
	if !ok {
		f.fail("%s must be a number, not %s", name, typeName(v))
	}
	return n
}

func (f *fields) oneOf(name, def string, allowed ...string) string {
	s := f.str(name)
	if s == "" {
		return def
	}
	if !slices.Contains(allowed, s) {
		f.fail("%s must be one of %s, not %q", name, strings.Join(allowed, ", "), clip(s, 40))
	}
	return s
}

func (f *fields) done() error {
	if f.err != nil {
		return f.err
	}
	for k, _, ok := f.t.Next(nil); ok; k, _, ok = f.t.Next(k) {
		if s, _ := k.(string); !slices.Contains(f.known, s) {
			name, _ := textOf(k)
			return fmt.Errorf("%s: there is no option %q; it has %s", f.what, clip(name, 40), strings.Join(f.known, ", "))
		}
	}
	return nil
}

func typeName(v lua.Value) string {
	switch v.(type) {
	case nil:
		return "nil"
	case bool:
		return "a boolean"
	case int64, float64:
		return "a number"
	case string:
		return "text"
	case *lua.Table:
		return "a table"
	}
	return "a function"
}

// textOf is v as text when it is a string or a number, as Lua itself converts them.
func textOf(v lua.Value) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, true
	case int64:
		return strconv.FormatInt(v, 10), true
	case float64:
		return strconv.FormatFloat(v, 'g', 14, 64), true
	}
	return "", false
}

func numberOf(v lua.Value) (float64, bool) {
	switch v := v.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, !math.IsNaN(v)
	}
	return 0, false
}

// strList reads a list of texts.
func strList(t *lua.Table, max int) ([]string, error) {
	n := t.Len()
	if n > max {
		return nil, fmt.Errorf("a list has more than %d entries", max)
	}
	out := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		s, ok := textOf(t.Get(int64(i)))
		if !ok {
			return nil, fmt.Errorf("entry %d must be text, not %s", i, typeName(t.Get(int64(i))))
		}
		out = append(out, s)
	}
	return out, nil
}

// toolParam is one argument of a tool.
type toolParam struct {
	name     string
	typ      string
	desc     string
	required bool
	choices  []string // of a string
}

// toolDef is a tool as registered. It doesn't change after the plugin loaded.
type toolDef struct {
	full      string // what the agent calls
	desc      string
	params    []toolParam
	schema    json.RawMessage
	title     string
	titleFn   *lua.Function
	approval  string // "never", "consequential" or "always"
	detail    *lua.Function
	run       *lua.Function
	paramByID map[string]toolParam
	needsHTML bool // listed only while HTML pages can be shown
}

func (d *toolDef) descriptor() mcp.Tool {
	return mcp.Tool{Name: d.full, Description: d.desc, InputSchema: append(json.RawMessage(nil), d.schema...)}
}

var (
	toolName  = regexp.MustCompile(`^[a-z0-9_]+$`)
	paramName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)
)

func fullToolName(id, name string) string {
	prefix := strings.ReplaceAll(id, "-", "_") + "_"
	if strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
		return name
	}
	return prefix + name
}

func parseTool(id string, t *lua.Table) (*toolDef, error) {
	f := &fields{t: t, what: "fazai.tool"}
	name := f.str("name")
	if f.err == nil && !toolName.MatchString(name) {
		f.fail("name must be a-z, 0-9 and _, not %q", clip(name, 40))
	}
	f.what = fmt.Sprintf("fazai.tool %q", clip(name, 40))
	d := &toolDef{full: fullToolName(id, name), desc: strings.TrimSpace(f.str("description")), paramByID: map[string]toolParam{}}
	if len(d.full) > maxToolName {
		f.fail("its full name %s has %d characters; with the plugin's id in front it can have %d at most", d.full, len(d.full), maxToolName)
	}
	if d.desc == "" || utf8.RuneCountInString(d.desc) > maxDescription {
		f.fail("description is missing or longer than %d characters", maxDescription)
	}
	switch v := f.get("title").(type) {
	case nil:
	case *lua.Function:
		d.titleFn = v
	default:
		s, ok := textOf(v)
		if !ok {
			f.fail("title must be text or a function, not %s", typeName(v))
		}
		d.title = s
	}
	d.approval = f.oneOf("approval", "never", "always", "consequential", "never")
	d.needsHTML = f.oneOf("needs", "", "html") == "html"
	d.detail = f.function("detail")
	d.run = f.function("run")
	if d.run == nil {
		f.fail("run is missing")
	}
	if d.approval != "never" && d.detail == nil {
		f.fail("detail is required with approval = %q: it is what the user reads before saying yes", d.approval)
	}
	if params := f.table("params"); params != nil {
		for k, v, ok := params.Next(nil); ok; k, v, ok = params.Next(k) {
			pn, _ := k.(string)
			pt, _ := v.(*lua.Table)
			if !paramName.MatchString(pn) || pt == nil {
				f.fail("params must be a table of name = { type = …, description = … }")
				break
			}
			pf := &fields{t: pt, what: fmt.Sprintf("%s, parameter %q", f.what, pn)}
			p := toolParam{name: pn, desc: pf.str("description"), required: pf.boolean("required")}
			p.typ = pf.oneOf("type", "", "string", "number", "integer", "boolean", "array", "object")
			if p.typ == "" {
				pf.fail("type is missing")
			}
			if c := pf.table("choices"); c != nil {
				var err error
				switch p.choices, err = strList(c, maxChoices); {
				case p.typ != "string":
					pf.fail("only a string has choices")
				case err != nil:
					pf.fail("choices: %s", err)
				case len(p.choices) == 0:
					pf.fail("choices is empty")
				}
			}
			if utf8.RuneCountInString(p.desc) > maxDescription {
				pf.fail("description is longer than %d characters", maxDescription)
			}
			if err := pf.done(); err != nil {
				return nil, err
			}
			d.params = append(d.params, p)
			d.paramByID[pn] = p
		}
	}
	if len(d.params) > maxParams {
		f.fail("more than %d parameters", maxParams)
	}
	if err := f.done(); err != nil {
		return nil, err
	}
	slices.SortFunc(d.params, func(a, b toolParam) int { return strings.Compare(a.name, b.name) })
	var err error
	d.schema, err = buildSchema(d.params)
	return d, err
}

func buildSchema(params []toolParam) (json.RawMessage, error) {
	props := map[string]any{}
	required := []string{}
	for _, p := range params {
		s := map[string]any{"type": p.typ}
		if p.desc != "" {
			s["description"] = p.desc
		}
		switch {
		case p.typ == "array":
			s["items"] = map[string]any{"type": "string"}
		case p.typ == "object":
			// Any JSON is taken. An object or a list is what it is for, and some agents need a type.
			s["type"], s["items"] = []string{"object", "array"}, map[string]any{}
		case len(p.choices) > 0:
			s["enum"] = p.choices
		}
		props[p.name] = s
		if p.required {
			required = append(required, p.name)
		}
	}
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return json.Marshal(schema)
}

// decodeArgs checks an agent's arguments. The result is the same call in a canonical form, which
// is turned into a new Lua table for each function that gets it: what detail changes in its copy
// never reaches run.
func (d *toolDef) decodeArgs(raw json.RawMessage) (map[string]json.RawMessage, error) {
	// On its way here "<" may have become "\u003c", which would make a page look larger.
	if n := len(raw) - 5*(bytes.Count(raw, []byte(`\u003c`))+bytes.Count(raw, []byte(`\u003e`))+bytes.Count(raw, []byte(`\u0026`))); n > maxArgsSize {
		return nil, fmt.Errorf("%s: the arguments are larger than %d MB", d.full, maxArgsSize>>20)
	}
	args := map[string]json.RawMessage{}
	if s := strings.TrimSpace(string(raw)); s != "" && s != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("%s: the arguments must be a JSON object", d.full)
		}
	}
	for k, v := range args {
		p, ok := d.paramByID[k]
		if !ok {
			return nil, fmt.Errorf("%s: there is no argument %q", d.full, clip(k, 60))
		}
		if string(v) == "null" {
			delete(args, k)
			continue
		}
		if err := checkArg(p, v); err != nil {
			return nil, fmt.Errorf("%s: %q %w", d.full, k, err)
		}
	}
	for _, p := range d.params {
		if _, ok := args[p.name]; !ok && p.required {
			return nil, fmt.Errorf("%s: %q is required", d.full, p.name)
		}
	}
	return args, nil
}

func checkArg(p toolParam, raw json.RawMessage) error {
	var err error
	switch p.typ {
	case "string":
		var s string
		if err = json.Unmarshal(raw, &s); err == nil && len(p.choices) > 0 && !slices.Contains(p.choices, s) {
			return fmt.Errorf("must be one of %s", clip(strings.Join(p.choices, ", "), 500))
		}
	case "boolean":
		var b bool
		err = json.Unmarshal(raw, &b)
	case "number", "integer":
		var n float64
		if err = json.Unmarshal(raw, &n); err == nil && p.typ == "integer" && (n != math.Trunc(n) || math.Abs(n) > 1<<53) {
			return errors.New("must be a whole number")
		}
	case "array":
		var l []*string
		if err = json.Unmarshal(raw, &l); err == nil && slices.Contains(l, nil) {
			return errors.New("must be a list of texts")
		}
	}
	if err != nil {
		switch p.typ {
		case "array":
			return errors.New("must be a list of texts")
		case "integer":
			return errors.New("must be a whole number")
		}
		return fmt.Errorf("must be of type %s", p.typ)
	}
	return nil
}

// argsTable builds the Lua table for a call.
func (d *toolDef) argsTable(c *codec, args map[string]json.RawMessage) (*lua.Table, error) {
	t := lua.NewTable()
	for k, raw := range args {
		v, err := c.decode(raw)
		if err != nil {
			return nil, err
		}
		if f, ok := v.(float64); ok && d.paramByID[k].typ == "integer" {
			v = int64(f) // 3.0 and 1e3
		}
		if err := t.Set(k, v); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// phraseDef is a phrase as registered.
type phraseDef struct {
	fixed   []pattern
	dynamic *lua.Function
	view    bool   // only while the plugin has a view open
	lang    string // the language it is in, for fazai.language; "" when it doesn't say
	run     *lua.Function
}

func parsePhrase(t *lua.Table) (*phraseDef, error) {
	f := &fields{t: t, what: "fazai.phrase"}
	d := &phraseDef{run: f.function("run")}
	if d.run == nil {
		f.fail("run is missing")
	}
	d.view = f.oneOf("when", "", "view") == "view"
	if s := f.str("language"); s != "" {
		if d.lang = shortLanguage(s); d.lang == "" {
			f.fail("language is a code such as en or pt, not %q", clip(s, 20))
		}
	}
	switch v := f.get("match").(type) {
	case *lua.Function:
		d.dynamic = v
	case nil:
		f.fail("match is missing")
	default:
		var err error
		if d.fixed, err = parseMatches(v); err != nil {
			f.fail("%s", err)
		}
	}
	return d, f.done()
}

// parseMatches reads one phrase or a list of them.
func parseMatches(v lua.Value) ([]pattern, error) {
	var list []string
	switch v := v.(type) {
	case nil:
		return nil, nil
	case string:
		list = []string{v}
	case *lua.Table:
		var err error
		if list, err = strList(v, maxPhraseText); err != nil {
			return nil, fmt.Errorf("match: %w", err)
		}
	default:
		return nil, fmt.Errorf("match must be text or a list of texts, not %s", typeName(v))
	}
	out := make([]pattern, 0, len(list))
	for _, s := range list {
		p, err := parsePattern(s)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}
