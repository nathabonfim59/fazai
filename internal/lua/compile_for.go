package lua

import "math"

func (c *compiler) numForStmt(st *stm) stmt {
	bounds := st.rhs
	if len(bounds) == 2 {
		bounds = append(bounds[:2:2], &exp{op: eConst, k: int64(1)})
	}
	exact := make([]*exp, 3) // each cut to one value
	for i, e := range bounds {
		exact[i] = &exp{op: eParen, a: e}
	}
	eval := c.pushList(exact)
	v, body, at := st.locals[0], c.block(st.bodies[0]), &site{line: st.line}
	return func(f *frame) (ctl, error) {
		s, base := f.s, f.s.top
		if err := eval(f); err != nil {
			return 0, err
		}
		a, b, by := s.stack[base], s.stack[base+1], s.stack[base+2]
		s.popTo(base)
		i, ok1 := a.(int64)
		inc, ok2 := by.(int64)
		if !ok1 || !ok2 {
			return floatLoop(f, a, b, by, v, body, at)
		}
		n, run, err := loopCount(f.s, i, b, inc, at)
		if err != nil || !run {
			return ctlNext, err
		}
		for {
			setLocal(f, v, i)
			r, err := body(f)
			if err != nil {
				return 0, err
			}
			if r != ctlNext {
				if r == ctlBreak {
					return ctlNext, nil
				}
				return r, nil
			}
			if n == 0 {
				return ctlNext, nil
			}
			n--
			i += inc
		}
	}
}

// loopCount returns how often an integer loop repeats after its first run.
// Counting ahead means the variable never overflows.
func loopCount(s *State, i int64, limit Value, inc int64, at *site) (uint64, bool, error) {
	if inc == 0 {
		return 0, false, s.fail(at, "'for' step is zero")
	}
	var end int64
	if _, ok := limit.(string); ok {
		if f, ok := toFloat(limit); ok {
			limit = f
		}
	}
	switch x := limit.(type) {
	case int64:
		end = x
	case float64:
		switch {
		case x >= 0x1p63:
			if inc < 0 {
				return 0, false, nil
			}
			end = math.MaxInt64
		case x < -0x1p63 || x != x:
			if inc > 0 {
				return 0, false, nil
			}
			end = math.MinInt64
		case inc > 0:
			end = int64(math.Floor(x))
		default:
			end = int64(math.Ceil(x))
		}
	default:
		return 0, false, s.forError(at, "limit", limit)
	}
	if inc > 0 {
		if i > end {
			return 0, false, nil
		}
		return (uint64(end) - uint64(i)) / uint64(inc), true, nil
	}
	if i < end {
		return 0, false, nil
	}
	return (uint64(i) - uint64(end)) / (uint64(-(inc + 1)) + 1), true, nil
}

func (s *State) forError(at *site, what string, v Value) error {
	return s.fail(at, "bad 'for' %s (number expected, got %s)", what, kindName(v))
}

func floatLoop(f *frame, a, b, by Value, v *local, body stmt, at *site) (ctl, error) {
	s := f.s
	limit, ok := toFloat(b)
	if !ok {
		return 0, s.forError(at, "limit", b)
	}
	inc, ok := toFloat(by)
	if !ok {
		return 0, s.forError(at, "step", by)
	}
	i, ok := toFloat(a)
	if !ok {
		return 0, s.forError(at, "initial value", a)
	}
	if inc == 0 {
		return 0, s.fail(at, "'for' step is zero")
	}
	// NaN gets one run, as in Lua: the first test asks for less, the rest for "not more".
	if inc > 0 && limit < i || inc < 0 && i < limit {
		return ctlNext, nil
	}
	for first := true; first || inc > 0 && i <= limit || inc < 0 && limit <= i; i += inc {
		first = false
		setLocal(f, v, i)
		r, err := body(f)
		if err != nil {
			return 0, err
		}
		if r != ctlNext {
			if r == ctlBreak {
				break
			}
			return r, nil
		}
	}
	return ctlNext, nil
}

// genForStmt keeps the iterator, state, control and closing values in four
// hidden registers.
func (c *compiler) genForStmt(st *stm) stmt {
	eval := c.pushExact(st.rhs, 4)
	c.closes++ // a return inside may still have to close the fourth value
	body := c.block(st.bodies[0])
	c.closes--
	vars, slot := st.locals, st.hidden
	at := &site{line: st.line, name: "for iterator", kind: "for iterator"}
	loop := func(f *frame) (ctl, error) {
		if fn, ok := f.regs[slot].(*Function); ok && fn.iter != iterNone {
			if t, ok := f.regs[slot+1].(*Table); ok {
				if fn.iter == iterNext && f.regs[slot+2] == nil {
					return nextLoop(f, t, vars, body)
				}
				if n, ok := f.regs[slot+2].(int64); ok && fn.iter == iterIpairs {
					return ipairsLoop(f, t, n, vars, body, at)
				}
			}
		}
		return callLoop(f, slot, vars, body, at)
	}
	return func(f *frame) (ctl, error) {
		s, base := f.s, f.s.top
		if err := eval(f); err != nil {
			return 0, err
		}
		copy(f.regs[slot:slot+4], s.stack[base:base+4])
		s.popTo(base)
		if val := f.regs[slot+3]; val != nil {
			if truthy(val) && s.metamethod(val, "__close") == nil {
				return 0, s.fail(at, "variable '(for state)' got a non-closable value")
			}
			return f.closing(val, at, loop)
		}
		return loop(f)
	}
}

func callLoop(f *frame, slot int, vars []*local, body stmt, at *site) (ctl, error) {
	s := f.s
	for {
		base := s.top
		for i := range 3 {
			if err := s.push(f.regs[slot+i]); err != nil {
				return 0, err
			}
		}
		f.site = at
		rets, err := s.callAt(base, at)
		if err != nil {
			return 0, err
		}
		if len(rets) == 0 || rets[0] == nil {
			return ctlNext, nil
		}
		f.regs[slot+2] = rets[0]
		for i, v := range vars {
			var val Value
			if i < len(rets) {
				val = rets[i]
			}
			setLocal(f, v, val)
		}
		if r, err := body(f); err != nil || r != ctlNext {
			if r == ctlBreak {
				r = ctlNext
			}
			return r, err
		}
	}
}

func setPair(f *frame, vars []*local, k, v Value) {
	setLocal(f, vars[0], k)
	for i, x := range vars[1:] {
		if i > 0 {
			v = nil
		}
		setLocal(f, x, v)
	}
}

// nextLoop is a loop over pairs(t) without the calls.
func nextLoop(f *frame, t *Table, vars []*local, body stmt) (ctl, error) {
	var c cursor
	for {
		before := c.arr + c.ent
		k, v := c.next(t)
		if err := f.s.tick(int64(c.arr+c.ent-before) / 8); err != nil {
			return 0, err
		}
		if k == nil {
			return ctlNext, nil
		}
		setPair(f, vars, k, v)
		if r, err := body(f); err != nil || r != ctlNext {
			if r == ctlBreak {
				r = ctlNext
			}
			return r, err
		}
	}
}

func ipairsLoop(f *frame, t *Table, i int64, vars []*local, body stmt, at *site) (ctl, error) {
	for {
		i++
		v := t.getInt(i)
		if v == nil && t.meta != nil {
			var err error
			if v, err = f.s.index(t, i, at); err != nil {
				return 0, err
			}
		}
		if v == nil {
			return ctlNext, nil
		}
		setPair(f, vars, i, v)
		if r, err := body(f); err != nil || r != ctlNext {
			if r == ctlBreak {
				r = ctlNext
			}
			return r, err
		}
	}
}
