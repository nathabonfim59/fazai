package lua

import "strings"

func stringFind(c *Call) ([]Value, error)  { return findOrMatch(c, true) }
func stringMatch(c *Call) ([]Value, error) { return findOrMatch(c, false) }

func (c *Call) twoStrings() (a, b string, err error) {
	if a, err = c.String(0); err != nil {
		return
	}
	b, err = c.String(1)
	return
}

// startAt reads an optional initial position as an offset.
func (c *Call) startAt(i, size int) (int64, error) {
	at, err := c.optInt(i, 1)
	if err != nil {
		return 0, err
	}
	switch {
	case at > 0:
		return at - 1, nil
	case at == 0 || at < -int64(size):
		return 0, nil
	}
	return int64(size) + at, nil
}

func findOrMatch(c *Call, find bool) ([]Value, error) {
	str, pat, err := c.twoStrings()
	if err != nil {
		return nil, err
	}
	init, err := c.startAt(2, len(str))
	if err != nil {
		return nil, err
	}
	if init > int64(len(str)) {
		return c.ret(nil), nil
	}
	at := int(init)
	if find && (truthy(c.Arg(3)) || !strings.ContainsAny(pat, "^$*+?.([%-")) {
		if err := c.s.work(len(str) - at + len(pat)); err != nil {
			return nil, err
		}
		i := strings.Index(str[at:], pat)
		if i < 0 {
			return c.ret(nil), nil
		}
		return c.ret(int64(at+i)+1, int64(at+i+len(pat))), nil
	}
	p := 0
	if strings.HasPrefix(pat, "^") {
		p = 1
	}
	m := &matcher{s: c.s, src: str, pat: pat}
	for ; at <= len(str); at++ {
		if e := m.start(at, p); e >= 0 {
			if !find {
				return m.captures(nil, at, e)
			}
			out := []Value{int64(at) + 1, int64(e)}
			if m.level == 0 {
				return out, nil
			}
			return m.captures(out, at, e)
		}
		if m.err != nil {
			return nil, m.err
		}
		if p == 1 {
			break
		}
		if err := c.s.tick(1); err != nil {
			return nil, err
		}
	}
	return c.ret(nil), nil
}

func stringGmatch(c *Call) ([]Value, error) {
	str, pat, err := c.twoStrings()
	if err != nil {
		return nil, err
	}
	init, err := c.startAt(2, len(str))
	if err != nil {
		return nil, err
	}
	at, last := int(min(init, int64(len(str))+1)), -1
	// The strings are kept in cells too, where the memory count finds them.
	next := &Function{name: "for iterator", builtin: true, cells: []*cell{{v: str}, {v: pat}}}
	next.goFn = func(c *Call) ([]Value, error) {
		m := &matcher{s: c.s, src: str, pat: pat}
		for ; at <= len(str); at++ {
			if e := m.start(at, 0); e >= 0 && e != last {
				from := at
				at, last = e, e
				return m.captures(nil, from, e)
			}
			if m.err != nil {
				return nil, m.err
			}
			if err := c.s.tick(1); err != nil {
				return nil, err
			}
		}
		return c.ret(nil), nil
	}
	if err := c.s.alloc(functionBytes * 2); err != nil {
		return nil, err
	}
	return c.ret(next), nil
}

func stringGsub(c *Call) ([]Value, error) {
	str, pat, err := c.twoStrings()
	if err != nil {
		return nil, err
	}
	repl := c.Arg(2)
	switch repl.(type) {
	case *Table, *Function:
	default:
		text, ok := concatString(repl)
		if !ok {
			return nil, c.typeError(2, "string/function/table")
		}
		repl = text
	}
	limit, err := c.optInt(3, int64(len(str))+1)
	if err != nil {
		return nil, err
	}
	p := 0
	if strings.HasPrefix(pat, "^") {
		p = 1
	}
	m := &matcher{s: c.s, src: str, pat: pat}
	out := &output{s: c.s}
	defer out.done()
	at, copied, last, n, same := 0, 0, -1, int64(0), true
	for n < limit {
		e := m.start(at, p)
		if m.err != nil {
			return nil, m.err
		}
		switch {
		case e >= 0 && e != last:
			n++
			if err := out.add(str[copied:at]); err != nil {
				return nil, err
			}
			kept, err := m.replace(out, repl, at, e)
			if err != nil {
				return nil, err
			}
			same = same && kept
			at, copied, last = e, e, e
		case at < len(str):
			at++
		default:
			limit = n
		}
		if p == 1 || at > len(str) {
			break
		}
		if err := c.s.tick(1); err != nil {
			return nil, err
		}
	}
	if same {
		return c.ret(str, n), nil
	}
	if err := out.add(str[copied:]); err != nil {
		return nil, err
	}
	res, err := out.string()
	return c.ret(res, n), err
}

// replace adds what the match s..e turns into. kept means it stays as it was.
func (m *matcher) replace(out *output, repl Value, s, e int) (kept bool, err error) {
	var v Value
	switch r := repl.(type) {
	case string:
		return false, m.expand(out, r, s, e)
	case *Table:
		if v, err = m.capture(0, s, e); err == nil {
			v, err = m.s.index(r, v, nil)
		}
	default:
		var args []Value
		if args, err = m.captures(nil, s, e); err == nil {
			v, err = m.s.call1(nil, r, args...)
		}
	}
	if err != nil {
		return false, err
	}
	if !truthy(v) {
		return true, out.add(m.src[s:e])
	}
	text, ok := concatString(v)
	if !ok {
		return false, errf("invalid replacement value (a %s)", typeName(v))
	}
	return false, out.add(text)
}

func (m *matcher) expand(out *output, repl string, s, e int) error {
	for {
		i := strings.IndexByte(repl, '%')
		if i < 0 {
			return out.add(repl)
		}
		if err := out.add(repl[:i]); err != nil {
			return err
		}
		var next byte
		if i+1 < len(repl) {
			next = repl[i+1]
		}
		var err error
		switch {
		case next == '%':
			err = out.add("%")
		case next == '0':
			err = out.add(m.src[s:e])
		case isDigit(next):
			var v Value
			if v, err = m.capture(int(next-'1'), s, e); err == nil {
				text, _ := concatString(v)
				err = out.add(text)
			}
		default:
			err = errf("invalid use of '%%' in replacement string")
		}
		if err != nil {
			return err
		}
		repl = repl[i+2:]
		if err := m.s.tick(1); err != nil {
			return err
		}
	}
}
