package lua

func (c *compiler) expr(e *exp) expr {
	switch e.op {
	case eConst:
		k := e.k
		return func(*frame) (Value, error) { return k, nil }
	case eVararg:
		if e.v != nil {
			return first(c.multi(e))
		}
		return func(f *frame) (Value, error) {
			if f.varN == 0 {
				return nil, nil
			}
			return f.s.stack[f.varAt], nil
		}
	case eFunc:
		return c.closure(e.fn)
	case eLocal:
		slot := e.v.slot
		if e.v.captured {
			return func(f *frame) (Value, error) { return f.regs[slot].(*cell).v, nil }
		}
		return func(f *frame) (Value, error) { return f.regs[slot], nil }
	case eUpval:
		idx := e.idx
		return func(f *frame) (Value, error) { return f.fn.cells[idx].v, nil }
	case eGlobal:
		return c.global(e)
	case eIndex:
		return c.index(e)
	case eCall, eMethod:
		return c.call1(e)
	case eBinary:
		return c.binary(e)
	case eUnary:
		return c.unary(e)
	case eAnd, eOr:
		return c.logic(e)
	case eConcat:
		return c.concat(e)
	case eTable:
		return c.table(e)
	}
	return c.expr(e.a) // eParen
}

// first cuts a list to its first value.
func first(m multi) expr {
	return func(f *frame) (Value, error) {
		vs, err := m(f)
		if err != nil || len(vs) == 0 {
			return nil, err
		}
		return vs[0], nil
	}
}

func (c *compiler) multi(e *exp) multi {
	if e.op == eVararg {
		if e.v == nil {
			return func(f *frame) ([]Value, error) { return f.varargs(), nil }
		}
		return c.varargFrom(e)
	}
	setup, st := c.callSetup(e)
	return func(f *frame) ([]Value, error) {
		base := f.s.top
		if err := setup(f); err != nil {
			return nil, err
		}
		f.site = st
		return f.s.callAt(base, st)
	}
}

// varargFrom is "..." in a function that named its vararg table.
func (c *compiler) varargFrom(e *exp) multi {
	get, at := localGetter(e.v), &site{line: e.line}
	return func(f *frame) ([]Value, error) {
		t := get(f).(*Table) // the name is read-only
		n, ok := t.getStr("n").(int64)
		if !ok || n < 0 || n > maxStack {
			return nil, f.s.fail(at, "vararg table has no proper 'n'")
		}
		if err := f.s.alloc(n * 16); err != nil {
			return nil, err
		}
		vs := make([]Value, n)
		for i := range vs {
			vs[i] = t.getInt(int64(i) + 1)
		}
		return vs, nil
	}
}

func (c *compiler) call1(e *exp) expr {
	setup, st := c.callSetup(e)
	return func(f *frame) (Value, error) {
		base := f.s.top
		if err := setup(f); err != nil {
			return nil, err
		}
		f.site = st
		vs, err := f.s.callAt(base, st)
		if err != nil || len(vs) == 0 {
			return nil, err
		}
		return vs[0], nil
	}
}

func (c *compiler) callStmt(e *exp) stmt {
	setup, st := c.callSetup(e)
	return func(f *frame) (ctl, error) {
		base := f.s.top
		if err := setup(f); err != nil {
			return 0, err
		}
		f.site = st
		_, err := f.s.callAt(base, st)
		return ctlNext, err
	}
}

// callSetup pushes the function and its arguments.
func (c *compiler) callSetup(e *exp) (func(f *frame) error, *site) {
	st := &site{line: e.line}
	args := c.pushList(e.list)
	if e.op == eMethod {
		st.name, st.kind, st.method = e.k.(string), "method", true
		obj, key, at := c.expr(e.a), e.k, siteOf(e.a, e.line)
		return func(f *frame) error {
			s, base := f.s, f.s.top
			o, err := obj(f)
			if err != nil {
				return err
			}
			if err := s.push(nil); err != nil {
				return err
			}
			if err := s.push(o); err != nil {
				return err
			}
			fn, err := s.index(o, key, at)
			if err != nil {
				return err
			}
			s.stack[base] = fn
			return args(f)
		}, st
	}
	st.kind, st.name = nameOf(e.a)
	fn := c.expr(e.a)
	return func(f *frame) error {
		v, err := fn(f)
		if err != nil {
			return err
		}
		if err := f.s.push(v); err != nil {
			return err
		}
		return args(f)
	}, st
}

// pushList pushes the values of a list, however many the last one gives.
func (c *compiler) pushList(list []*exp) func(f *frame) error {
	n := len(list)
	if n == 0 {
		return func(*frame) error { return nil }
	}
	var last multi
	if list[n-1].multi() {
		last = c.multi(list[n-1])
		list = list[:n-1]
	}
	vals := c.exprs(list)
	if len(vals) == 1 && last == nil {
		val := vals[0]
		return func(f *frame) error {
			v, err := val(f)
			if err != nil {
				return err
			}
			return f.s.push(v)
		}
	}
	return func(f *frame) error {
		for _, val := range vals {
			v, err := val(f)
			if err != nil {
				return err
			}
			if err := f.s.push(v); err != nil {
				return err
			}
		}
		if last == nil {
			return nil
		}
		vs, err := last(f)
		if err != nil {
			return err
		}
		return f.s.pushAll(vs)
	}
}

// pushExact pushes exactly want values: nil for the missing ones, and nothing
// for the rest, which are still evaluated.
func (c *compiler) pushExact(list []*exp, want int) func(f *frame) error {
	push := c.pushList(list)
	return func(f *frame) error {
		s, end := f.s, f.s.top+want
		if err := push(f); err != nil {
			return err
		}
		s.popTo(end)
		for s.top < end {
			if err := s.push(nil); err != nil {
				return err
			}
		}
		return nil
	}
}

func (c *compiler) exprs(list []*exp) []expr {
	out := make([]expr, len(list))
	for i, e := range list {
		out[i] = c.expr(e)
	}
	return out
}

// nameOf is how error messages call the value of an expression.
func nameOf(e *exp) (kind, name string) {
	switch e.op {
	case eParen:
		if !e.a.multi() {
			return nameOf(e.a)
		}
	case eLocal:
		return "local", e.v.name
	case eUpval:
		return "upvalue", e.v.name
	case eGlobal:
		name, _ := e.k.(string)
		return "global", name
	case eIndex:
		switch k := e.b.k.(type) {
		case string:
			if e.b.op == eConst {
				if e.global {
					return "global", k
				}
				return "field", k
			}
		case int64:
			return "field", "integer index"
		}
		return "field", "?"
	case eConst:
		if s, ok := e.k.(string); ok {
			return "constant", s
		}
	}
	return "", ""
}

func siteOf(e *exp, line int) *site {
	st := &site{line: line}
	st.kind, st.name = nameOf(e)
	return st
}

func indexSite(e *exp) *site { return siteOf(e.a, e.line) }

// pure says that evaluating e can't run other code.
func pure(e *exp) bool {
	switch e.op {
	case eConst, eLocal, eUpval, eFunc:
		return true
	case eVararg:
		return e.v == nil
	case eParen:
		return pure(e.a)
	}
	return false
}

func (c *compiler) closure(def *funcDef) expr {
	p := c.function(def)
	ups := p.upvals
	return func(f *frame) (Value, error) {
		if err := f.s.alloc(functionBytes + int64(len(ups))*8); err != nil {
			return nil, err
		}
		fn := &Function{name: p.name, proto: p}
		if len(ups) > 0 {
			fn.cells = make([]*cell, len(ups))
			for i := range ups {
				if ups[i].fromLocal {
					fn.cells[i] = f.regs[ups[i].slot].(*cell)
				} else {
					fn.cells[i] = f.fn.cells[ups[i].slot]
				}
			}
		}
		return fn, nil
	}
}

func (c *compiler) global(e *exp) expr {
	if e.k == nil { // the globals table itself, for _ENV
		return func(f *frame) (Value, error) { return f.s.globals, nil }
	}
	name, key := e.k.(string), e.k
	at, hint := &site{line: e.line}, 0
	return func(f *frame) (Value, error) {
		g := f.s.globals
		if v := g.hinted(name, &hint); v != nil {
			return v, nil
		}
		return f.s.index(g, key, at)
	}
}

// hinted is getStr that first looks where the name was the last time.
func (t *Table) hinted(name string, hint *int) Value {
	if i := *hint; i < len(t.ents) {
		if k, ok := t.ents[i].key.(string); ok && k == name {
			return t.ents[i].val
		}
	}
	if i := t.findStr(name); i >= 0 {
		*hint = i
		return t.ents[i].val
	}
	return nil
}

func (c *compiler) index(e *exp) expr {
	obj, at := c.expr(e.a), indexSite(e)
	if name, ok := e.b.k.(string); ok && e.b.op == eConst {
		key, hint := e.b.k, 0
		return func(f *frame) (Value, error) {
			o, err := obj(f)
			if err != nil {
				return nil, err
			}
			if t, ok := o.(*Table); ok {
				if v := t.hinted(name, &hint); v != nil || t.meta == nil {
					return v, nil
				}
			}
			return f.s.index(o, key, at)
		}
	}
	key, free := c.expr(e.b), pure(e.b)
	return func(f *frame) (Value, error) {
		o, err := obj(f)
		if err != nil {
			return nil, err
		}
		var k Value
		if free {
			k, err = key(f)
		} else {
			k, err = f.keep(o, key)
		}
		if err != nil {
			return nil, err
		}
		if t, ok := o.(*Table); ok {
			if i, ok := k.(int64); ok && uint64(i)-1 < uint64(len(t.arr)) {
				if v := t.arr[i-1]; v != nil {
					return v, nil
				}
			}
		}
		return f.s.index(o, k, at)
	}
}

// keep evaluates next with v on the stack, where the memory count sees it.
func (f *frame) keep(v Value, next expr) (Value, error) {
	switch v.(type) {
	case int64, float64, bool, nil:
		return next(f)
	}
	s, base := f.s, f.s.top
	if err := s.push(v); err != nil {
		return nil, err
	}
	r, err := next(f)
	if err != nil {
		return nil, err
	}
	s.popTo(base)
	return r, nil
}

func (c *compiler) logic(e *exp) expr {
	a, b, and := c.expr(e.a), c.expr(e.b), e.op == eAnd
	return func(f *frame) (Value, error) {
		v, err := a(f)
		if err != nil || truthy(v) != and {
			return v, err
		}
		return b(f)
	}
}

func (c *compiler) concat(e *exp) expr {
	vals := c.exprs(e.list)
	names := make([]site, len(e.list))
	for i, x := range e.list {
		names[i] = *siteOf(x, x.line)
	}
	at := &site{line: e.line}
	return func(f *frame) (Value, error) {
		for _, val := range vals {
			v, err := val(f)
			if err != nil {
				return nil, err
			}
			if err := f.s.push(v); err != nil {
				return nil, err
			}
		}
		return f.s.concat(len(vals), at, names)
	}
}

func (c *compiler) table(e *exp) expr {
	type item struct {
		key, val expr
		name     string
		boxed    Value
	}
	at := &site{line: e.line}
	var items []item
	var last multi
	narr, nhash, plain := 0, 0, true
	for i, it := range e.items {
		if it.key == nil {
			if i == len(e.items)-1 && it.val.multi() {
				last = c.multi(it.val)
				break
			}
			narr++
			items = append(items, item{val: c.expr(it.val)})
			continue
		}
		nhash++
		x := item{val: c.expr(it.val)}
		if name, ok := it.key.k.(string); ok && it.key.op == eConst {
			x.name, x.boxed = name, it.key.k
		} else {
			x.key, plain = c.expr(it.key), false
		}
		items = append(items, x)
	}
	if len(items) == 0 && last == nil {
		return func(f *frame) (Value, error) {
			t, err := f.s.newTable(0, 0)
			if err != nil {
				return nil, err
			}
			return t, nil
		}
	}
	return func(f *frame) (Value, error) {
		s, base := f.s, f.s.top
		t, err := s.newTable(narr, nhash)
		if err != nil {
			return nil, err
		}
		if err := s.push(t); err != nil {
			return nil, err
		}
		n := int64(0)
		add := func(v Value) {
			n++
			if plain { // no other key can be an integer, so holes may stay in arr
				t.arr = append(t.arr, v)
			} else {
				t.setInt(n, v)
			}
		}
		for i := range items {
			it := &items[i]
			var k Value
			if it.key != nil {
				if k, err = it.key(f); err != nil {
					return nil, err
				}
				if err := s.push(k); err != nil {
					return nil, err
				}
			}
			v, err := it.val(f)
			if err != nil {
				return nil, err
			}
			switch {
			case it.boxed != nil:
				t.setStr(it.name, it.boxed, v)
			case it.key != nil:
				s.popTo(base + 1)
				if err := s.rawSet(t, k, v, at); err != nil {
					return nil, err
				}
			default:
				add(v)
			}
		}
		if last != nil {
			vs, err := last(f)
			if err != nil {
				return nil, err
			}
			if err := s.alloc(int64(len(vs)) * slotBytes); err != nil {
				return nil, err
			}
			for _, v := range vs {
				add(v)
			}
		}
		s.popTo(base)
		return t, nil
	}
}
