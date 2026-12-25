package lua

import "strings"

type builtin struct {
	name string
	fn   GoFunc
}

func (s *State) openLibs() {
	g := s.globals
	register(g, "", baseLib)
	str := s.library("string", stringLib)
	s.library("table", tableLib)
	mathT := s.library("math", mathLib)
	mathConstants(mathT)
	u := s.library("utf8", utf8Lib)
	_ = u.Set("charpattern", "[\x00-\x7F\xC2-\xFD][\x80-\xBF]*")
	s.library("os", osLib)

	_ = g.Set("_G", g)
	_ = g.Set("_VERSION", "Lua 5.5")
	s.next = g.Get("next").(*Function)
	s.next.iter = iterNext
	s.ipairs = &Function{name: "for iterator", goFn: ipairsNext, builtin: true, iter: iterIpairs}

	// Nothing that can end up in a script is shared between States.
	s.loading = NewTable()
	for i := range s.codes {
		s.codes[i] = &Function{name: "for iterator", goFn: codesNext(i == 1), builtin: true}
	}

	// Each State has its own metatable for strings, so what a script does to it
	// stays there.
	s.stringMeta = NewTable()
	_ = s.stringMeta.Set("__index", str)
}

func (s *State) library(name string, fns []builtin) *Table {
	t := NewTable()
	register(t, name+".", fns)
	_ = s.globals.Set(name, t)
	_ = s.loaded.Set(name, t) // require("string") works too
	return t
}

func register(t *Table, prefix string, fns []builtin) {
	for _, b := range fns {
		_ = t.Set(b.name, &Function{name: prefix + b.name, goFn: b.fn, builtin: true})
	}
}

// need checks that argument i is there at all.
func (c *Call) need(i int) error {
	if i >= len(c.Args) {
		return c.ArgError(i, "value expected")
	}
	return nil
}

// optInt is Int with a default for nil and missing arguments.
func (c *Call) optInt(i int, def int64) (int64, error) {
	if c.Arg(i) == nil {
		return def, nil
	}
	return c.Int(i)
}

func (c *Call) optString(i int, def string) (string, error) {
	if c.Arg(i) == nil {
		return def, nil
	}
	return c.String(i)
}

// number returns argument i as an int64 or float64.
func (c *Call) number(i int) (Value, error) {
	if n, ok := toNumber(c.Arg(i)); ok {
		return n, nil
	}
	return nil, c.typeError(i, "number")
}

// calledAs is the name in the source, for messages without an argument number.
func (c *Call) calledAs() string {
	if c.site != nil && c.site.name != "" {
		return c.site.name
	}
	return c.fn.name[strings.LastIndexByte(c.fn.name, '.')+1:]
}
