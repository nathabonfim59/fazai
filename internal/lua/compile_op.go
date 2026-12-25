package lua

// pair evaluates the two operands of an operator. Plain registers are read
// without a call.
type pair struct {
	l, r         expr // nil for a register
	lslot, rslot int
	guard        bool // evaluating r can run other code
}

func (c *compiler) pair(a, b *exp) *pair {
	p := &pair{guard: !pure(b)}
	if a.op == eLocal && !a.v.captured {
		p.lslot = a.v.slot
	} else {
		p.l = c.expr(a)
	}
	if b.op == eLocal && !b.v.captured {
		p.rslot = b.v.slot
	} else {
		p.r = c.expr(b)
	}
	return p
}

func (p *pair) eval(f *frame) (a, b Value, err error) {
	if p.l == nil {
		a = f.regs[p.lslot]
	} else if a, err = p.l(f); err != nil {
		return nil, nil, err
	}
	switch {
	case p.r == nil:
		return a, f.regs[p.rslot], nil
	case p.guard:
		b, err = f.keep(a, p.r)
	default:
		b, err = p.r(f)
	}
	return a, b, err
}

func binSiteOf(a, b *exp, line int) *binSite {
	return &binSite{site: site{line: line}, l: *siteOf(a, line), r: *siteOf(b, line)}
}

func (c *compiler) binary(e *exp) expr {
	if e.bin >= opEq && e.bin <= opGe {
		return boolExpr(c.compare(e))
	}
	st, o := binSiteOf(e.a, e.b, e.line), e.bin
	if k, ok := e.b.k.(int64); ok && e.b.op == eConst && (o == opAdd || o == opSub) {
		return c.addConst(e.a, k, o, st)
	}
	p := c.pair(e.a, e.b) // compile operands only once, or nesting doubles the work each time
	switch o {
	case opAdd:
		return func(f *frame) (Value, error) {
			a, b, err := p.eval(f)
			if err != nil {
				return nil, err
			}
			switch x := a.(type) {
			case int64:
				if y, ok := b.(int64); ok {
					return x + y, nil
				}
			case float64:
				if y, ok := b.(float64); ok {
					return x + y, nil
				}
			}
			return f.s.arith(opAdd, a, b, st)
		}
	case opSub:
		return func(f *frame) (Value, error) {
			a, b, err := p.eval(f)
			if err != nil {
				return nil, err
			}
			switch x := a.(type) {
			case int64:
				if y, ok := b.(int64); ok {
					return x - y, nil
				}
			case float64:
				if y, ok := b.(float64); ok {
					return x - y, nil
				}
			}
			return f.s.arith(opSub, a, b, st)
		}
	case opMul:
		return func(f *frame) (Value, error) {
			a, b, err := p.eval(f)
			if err != nil {
				return nil, err
			}
			switch x := a.(type) {
			case int64:
				if y, ok := b.(int64); ok {
					return x * y, nil
				}
			case float64:
				if y, ok := b.(float64); ok {
					return x * y, nil
				}
			}
			return f.s.arith(opMul, a, b, st)
		}
	}
	return func(f *frame) (Value, error) {
		a, b, err := p.eval(f)
		if err != nil {
			return nil, err
		}
		return f.s.arith(o, a, b, st)
	}
}

func (c *compiler) addConst(e *exp, k int64, o op, st *binSite) expr {
	val, boxed, n := c.expr(e), Value(k), k
	if o == opSub {
		n = -k // wraps for the smallest integer, which still adds up right
	}
	return func(f *frame) (Value, error) {
		a, err := val(f)
		if err != nil {
			return nil, err
		}
		if x, ok := a.(int64); ok {
			return x + n, nil
		}
		return f.s.arith(o, a, boxed, st)
	}
}

func boolExpr(test cond) expr {
	return func(f *frame) (Value, error) {
		ok, err := test(f)
		if err != nil {
			return nil, err
		}
		return ok, nil
	}
}

// compare compiles == ~= < <= > >=; the last two swap their operands after
// evaluating them.
func (c *compiler) compare(e *exp) cond {
	p, st, o := c.pair(e.a, e.b), &site{line: e.line}, e.bin
	switch o {
	case opEq, opNe:
		want := o == opEq
		return func(f *frame) (bool, error) {
			a, b, err := p.eval(f)
			if err != nil {
				return false, err
			}
			if x, ok := a.(int64); ok {
				if y, ok := b.(int64); ok {
					return (x == y) == want, nil
				}
			}
			eq, err := f.s.equal(a, b, st)
			return eq == want, err
		}
	case opLt:
		return func(f *frame) (bool, error) {
			a, b, err := p.eval(f)
			if err != nil {
				return false, err
			}
			if x, ok := a.(int64); ok {
				if y, ok := b.(int64); ok {
					return x < y, nil
				}
			}
			return f.s.less(a, b, st)
		}
	case opLe:
		return func(f *frame) (bool, error) {
			a, b, err := p.eval(f)
			if err != nil {
				return false, err
			}
			if x, ok := a.(int64); ok {
				if y, ok := b.(int64); ok {
					return x <= y, nil
				}
			}
			return f.s.lessEq(a, b, st)
		}
	case opGt:
		return func(f *frame) (bool, error) {
			a, b, err := p.eval(f)
			if err != nil {
				return false, err
			}
			return f.s.less(b, a, st)
		}
	}
	return func(f *frame) (bool, error) {
		a, b, err := p.eval(f)
		if err != nil {
			return false, err
		}
		return f.s.lessEq(b, a, st)
	}
}

// cond compiles an expression of which only the truth matters.
func (c *compiler) cond(e *exp) cond {
	switch {
	case e.op == eBinary && e.bin >= opEq && e.bin <= opGe:
		return c.compare(e)
	case e.op == eUnary && e.bin == opNot:
		test := c.cond(e.a)
		return func(f *frame) (bool, error) {
			ok, err := test(f)
			return !ok, err
		}
	case e.op == eAnd || e.op == eOr:
		a, b, and := c.cond(e.a), c.cond(e.b), e.op == eAnd
		return func(f *frame) (bool, error) {
			ok, err := a(f)
			if err != nil || ok != and {
				return ok, err
			}
			return b(f)
		}
	case e.op == eParen:
		return c.cond(e.a)
	}
	val := c.expr(e)
	return func(f *frame) (bool, error) {
		v, err := val(f)
		return truthy(v), err
	}
}

func (c *compiler) unary(e *exp) expr {
	if e.bin == opNot {
		return boolExpr(c.cond(e))
	}
	val := c.expr(e.a)
	if e.bin == opLen {
		at := siteOf(e.a, e.line)
		return func(f *frame) (Value, error) {
			v, err := val(f)
			if err != nil {
				return nil, err
			}
			if t, ok := v.(*Table); ok && t.meta == nil {
				return int64(t.Len()), nil
			}
			return f.s.length(v, at)
		}
	}
	o, st := e.bin, binSiteOf(e.a, e.a, e.line)
	return func(f *frame) (Value, error) {
		v, err := val(f)
		if err != nil {
			return nil, err
		}
		switch x := v.(type) {
		case int64:
			if o == opUnm {
				return -x, nil
			}
			return ^x, nil
		case float64:
			if o == opUnm {
				return -x, nil
			}
		}
		return f.s.arith(o, v, v, st)
	}
}
