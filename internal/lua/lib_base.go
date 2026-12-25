package lua

import "strings"

var baseLib = []builtin{
	{"assert", baseAssert}, {"error", baseError}, {"getmetatable", baseGetmetatable},
	{"setmetatable", baseSetmetatable}, {"ipairs", baseIpairs}, {"next", baseNext}, {"pairs", basePairs},
	{"pcall", basePcall}, {"xpcall", baseXpcall}, {"print", basePrint}, {"rawequal", baseRawequal},
	{"rawget", baseRawget}, {"rawlen", baseRawlen}, {"rawset", baseRawset}, {"require", baseRequire},
	{"select", baseSelect}, {"tonumber", baseTonumber}, {"tostring", baseTostring}, {"type", baseType},
}

func baseAssert(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	if truthy(c.Args[0]) {
		return c.ret(c.Args...), nil
	}
	if len(c.Args) < 2 {
		return nil, errf("assertion failed!")
	}
	if msg, ok := c.Args[1].(string); ok {
		return nil, &Error{Value: c.s.where(1) + msg}
	}
	return nil, &Error{Value: noError(c.Args[1])}
}

// noError is what Lua 5.5 raises in place of nil.
func noError(v Value) Value {
	if v == nil {
		return "<no error object>"
	}
	return v
}

func baseError(c *Call) ([]Value, error) {
	level, err := c.optInt(1, 1)
	if err != nil {
		return nil, err
	}
	if msg, ok := c.Arg(0).(string); ok && level > 0 && level <= maxDepth {
		if err := c.s.allocString(len(msg)); err != nil {
			return nil, err
		}
		return nil, &Error{Value: c.s.where(int(level)) + msg}
	}
	return nil, &Error{Value: noError(c.Arg(0))}
}

func baseGetmetatable(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	mt := c.s.metatable(c.Args[0])
	if mt == nil {
		return c.ret(nil), nil
	}
	if v := mt.getStr("__metatable"); v != nil {
		return c.ret(v), nil
	}
	return c.ret(mt), nil
}

func baseSetmetatable(c *Call) ([]Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	mt, ok := c.Arg(1).(*Table)
	if !ok && (len(c.Args) < 2 || c.Args[1] != nil) {
		return nil, c.typeError(1, "nil or table")
	}
	if t.meta != nil && t.meta.getStr("__metatable") != nil {
		return nil, errf("cannot change a protected metatable")
	}
	t.meta = mt
	return c.ret(t), nil
}

func ipairsNext(c *Call) ([]Value, error) {
	i, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	i++
	v, err := c.s.index(c.Arg(0), i, nil)
	if err != nil || v == nil {
		return c.ret(nil), err
	}
	return c.ret(i, v), nil
}

func baseIpairs(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	return c.ret(c.s.ipairs, c.Args[0], int64(0)), nil
}

func baseNext(c *Call) ([]Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	at, ok := t.cursorAfter(c.Arg(1))
	if !ok {
		return nil, &Error{Value: "invalid key to 'next'"}
	}
	from := at.arr + at.ent
	k, v := at.next(t)
	if err := c.s.tick(int64(at.arr+at.ent-from) / 8); err != nil {
		return nil, err
	}
	if k == nil {
		return c.ret(nil), nil
	}
	return c.ret(k, v), nil
}

func basePairs(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	v := c.Args[0]
	mm := c.s.metamethod(v, "__pairs")
	if mm == nil {
		return c.ret(c.s.next, v, nil, nil), nil
	}
	rets, err := c.s.callMeta(nil, "__pairs", mm, v)
	if err != nil {
		return nil, err
	}
	out := c.ret(nil, nil, nil, nil)
	copy(out, rets)
	return out, nil
}

func basePcall(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	rets, err := c.s.callValue(nil, c.Args[0], c.Args[1:]...)
	if err != nil {
		if isFatal(err) {
			return nil, err
		}
		return c.ret(false, err.(*Error).Value), nil
	}
	return c.okRets(rets)
}

func (c *Call) okRets(rets []Value) ([]Value, error) {
	if len(rets) > 64 {
		if err := c.s.alloc(int64(len(rets)) * 16); err != nil {
			return nil, err
		}
		return append([]Value{true}, rets...), nil
	}
	c.buf = append(append(c.buf[:0], true), rets...)
	return c.buf, nil
}

// baseXpcall runs the handler after the call has ended, which only a debug
// library could tell from doing it before.
func baseXpcall(c *Call) ([]Value, error) {
	handler, err := c.Function(1)
	if err != nil {
		return nil, err
	}
	rets, err := c.s.callValue(nil, c.Args[0], c.Args[2:]...)
	if err == nil {
		return c.okRets(rets)
	}
	// An error in the handler goes to the handler again, for a while.
	base := c.s.top
	defer func() { c.s.popTo(base) }()
	for range 200 {
		if isFatal(err) {
			return nil, err
		}
		c.s.popTo(base)
		if err := c.s.push(err.(*Error).Value); err != nil { // keeps it counted as in use
			return nil, err
		}
		if rets, err = c.s.callValue(nil, handler, err.(*Error).Value); err == nil {
			break
		}
	}
	if err != nil {
		if isFatal(err) {
			return nil, err
		}
		if rets, err = c.s.callValue(nil, handler, "C stack overflow"); err != nil {
			if isFatal(err) {
				return nil, err
			}
			return c.ret(false, "error in error handling"), nil
		}
	}
	rets, err = c.okRets(rets)
	if err == nil {
		rets[0] = false
	}
	return rets, err
}

func basePrint(c *Call) ([]Value, error) {
	out := &output{s: c.s}
	defer out.done()
	for i, v := range c.Args {
		str, err := c.s.tostring(v)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			str = "\t" + str
		}
		if err := out.add(str); err != nil {
			return nil, err
		}
	}
	line, err := out.string()
	if err == nil && c.s.opts.Print != nil {
		c.s.opts.Print(line)
	}
	return nil, err
}

func baseRawequal(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	if err := c.need(1); err != nil {
		return nil, err
	}
	if err := c.s.workOn(c.Args[0], c.Args[1]); err != nil {
		return nil, err
	}
	return c.ret(rawEqual(c.Args[0], c.Args[1])), nil
}

func baseRawget(c *Call) ([]Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	if err := c.need(1); err != nil {
		return nil, err
	}
	if err := c.s.workOn(c.Args[1], nil); err != nil {
		return nil, err
	}
	return c.ret(t.get(c.Args[1])), nil
}

func baseRawset(c *Call) ([]Value, error) {
	t, err := c.Table(0)
	if err != nil {
		return nil, err
	}
	for i := 1; i <= 2; i++ {
		if err := c.need(i); err != nil {
			return nil, err
		}
	}
	if err := c.s.workOn(c.Args[1], nil); err != nil {
		return nil, err
	}
	if err := c.s.rawSet(t, c.Args[1], c.Args[2], nil); err != nil {
		return nil, err
	}
	return c.ret(t), nil
}

func baseRawlen(c *Call) ([]Value, error) {
	switch v := c.Arg(0).(type) {
	case *Table:
		return c.ret(int64(v.Len())), nil
	case string:
		return c.ret(int64(len(v))), nil
	}
	return nil, c.typeError(0, "table or string")
}

func baseRequire(c *Call) ([]Value, error) {
	s := c.s
	name, err := c.String(0)
	if err != nil {
		return nil, err
	}
	switch v := s.loaded.getStr(name); v {
	case nil:
	case Value(s.loading):
		return nil, errf("loop in require of '%s'", clip(name, 80))
	default:
		return c.ret(v), nil
	}
	if s.opts.Require == nil {
		return nil, errf("require isn't available")
	}
	src, err := s.opts.Require(name)
	if err != nil {
		return nil, &Error{Value: s.where(1) + "module '" + clip(name, 80) + "' not found: " + err.Error(), cause: err}
	}
	// A tree takes far more room than its source, for as long as parsing lasts.
	if err := s.alloc(int64(len(src)) * 16); err != nil {
		return nil, err
	}
	path := strings.ReplaceAll(name, ".", "/") + ".lua"
	fn, err := s.Load(path, src)
	if err != nil {
		return nil, &Error{Value: s.where(1) + "error loading module '" + clip(name, 80) + "':\n\t" + err.Error()}
	}
	if err := s.rawSet(s.loaded, name, s.loading, nil); err != nil {
		return nil, err
	}
	rets, err := s.callValue(nil, fn, name, path)
	if err != nil {
		_, _ = s.loaded.set(name, nil)
		return nil, err
	}
	var v Value = true
	if len(rets) > 0 && rets[0] != nil {
		v = rets[0]
	}
	if err := s.rawSet(s.loaded, name, v, nil); err != nil {
		return nil, err
	}
	return c.ret(v, path), nil
}

func baseSelect(c *Call) ([]Value, error) {
	if c.Arg(0) == Value("#") {
		return c.ret(int64(len(c.Args) - 1)), nil
	}
	n, err := c.Int(0)
	if err != nil {
		return nil, err
	}
	count := int64(len(c.Args))
	if n < 0 {
		n += count
	} else if n > count {
		n = count
	}
	if n < 1 {
		return nil, c.ArgError(0, "index out of range")
	}
	if err := c.s.alloc((count - n) * 16); err != nil {
		return nil, err
	}
	return c.ret(c.Args[n:]...), nil
}

func baseTonumber(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	if c.Arg(1) == nil {
		if err := c.s.workOn(c.Args[0], nil); err != nil {
			return nil, err
		}
		n, _ := toNumber(c.Args[0])
		return c.ret(n), nil
	}
	base, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	str, ok := c.Args[0].(string)
	if !ok {
		return nil, c.typeError(0, "string")
	}
	if base < 2 || base > 36 {
		return nil, c.ArgError(1, "base out of range")
	}
	if err := c.s.work(len(str)); err != nil {
		return nil, err
	}
	return c.ret(parseBase(str, base)), nil
}

func parseBase(str string, base int64) Value {
	str = strings.Trim(str, spaces)
	neg := strings.HasPrefix(str, "-")
	if neg || strings.HasPrefix(str, "+") {
		str = str[1:]
	}
	if str == "" {
		return nil
	}
	var n int64
	for i := 0; i < len(str); i++ {
		ch, d := str[i]|0x20, int64(0)
		switch {
		case isDigit(str[i]):
			d = int64(str[i] - '0')
		case ch >= 'a' && ch <= 'z':
			d = int64(ch-'a') + 10
		default:
			return nil
		}
		if d >= base {
			return nil
		}
		n = n*base + d
	}
	if neg {
		n = -n
	}
	return n
}

func baseTostring(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	if str, ok := c.Args[0].(string); ok {
		return c.ret(str), nil
	}
	str, err := c.s.tostring(c.Args[0])
	if err != nil {
		return nil, err
	}
	if err := c.s.allocString(len(str)); err != nil {
		return nil, err
	}
	return c.ret(str), nil
}

func baseType(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	return c.ret(typeName(c.Args[0])), nil
}
