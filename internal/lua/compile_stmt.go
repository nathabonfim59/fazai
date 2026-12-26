package lua

func (c *compiler) statement(st *stm) stmt {
	switch st.op {
	case sLocal:
		return c.localStmt(st)
	case sAssign:
		return c.assignStmt(st)
	case sCall:
		return c.callStmt(st.conds[0])
	case sDo:
		return c.block(st.bodies[0])
	case sWhile:
		return c.whileStmt(st)
	case sRepeat:
		return c.repeatStmt(st)
	case sIf:
		return c.ifStmt(st)
	case sNumFor:
		return c.numForStmt(st)
	case sGenFor:
		return c.genForStmt(st)
	case sReturn:
		return c.returnStmt(st)
	case sBreak:
		return func(*frame) (ctl, error) { return ctlBreak, nil }
	case sGoto:
		target := st.label
		return func(f *frame) (ctl, error) {
			f.target = target
			return ctlGoto, nil
		}
	case sGlobal:
		return c.globalStmt(st)
	case sFunction:
		set, val := c.store(st.lhs[0]), c.expr(st.rhs[0])
		return func(f *frame) (ctl, error) {
			v, err := val(f)
			if err != nil {
				return 0, err
			}
			return ctlNext, set(f, v)
		}
	}
	// sLocalFunc: the function can refer to itself.
	v, val := st.locals[0], c.expr(st.rhs[0])
	return func(f *frame) (ctl, error) {
		setLocal(f, v, nil)
		fn, err := val(f)
		if err != nil {
			return 0, err
		}
		if v.captured {
			f.regs[v.slot].(*cell).v = fn
		} else {
			f.regs[v.slot] = fn
		}
		return ctlNext, nil
	}
}

func (c *compiler) localStmt(st *stm) stmt {
	vars := st.locals
	if len(vars) == 1 && len(st.rhs) == 1 {
		v, val := vars[0], c.expr(st.rhs[0])
		if !v.captured {
			slot := v.slot
			return func(f *frame) (ctl, error) {
				x, err := val(f)
				if err != nil {
					return 0, err
				}
				f.regs[slot] = x
				return ctlNext, nil
			}
		}
		return func(f *frame) (ctl, error) {
			x, err := val(f)
			if err != nil {
				return 0, err
			}
			setLocal(f, v, x)
			return ctlNext, nil
		}
	}
	if len(st.rhs) == 0 {
		return func(f *frame) (ctl, error) {
			for _, v := range vars {
				setLocal(f, v, nil)
			}
			return ctlNext, nil
		}
	}
	eval := c.pushExact(st.rhs, len(vars))
	return func(f *frame) (ctl, error) {
		s, base := f.s, f.s.top
		if err := eval(f); err != nil {
			return 0, err
		}
		for i, v := range vars {
			setLocal(f, v, s.stack[base+i])
		}
		s.popTo(base)
		return ctlNext, nil
	}
}

func (c *compiler) assignStmt(st *stm) stmt {
	if len(st.lhs) == 1 && len(st.rhs) == 1 {
		return c.assign1(st.lhs[0], st.rhs[0])
	}
	// Objects and keys first, then the values, then the stores from the right.
	type target struct {
		set      store
		obj, key expr
		at       *site
	}
	targets := make([]target, len(st.lhs))
	for i, e := range st.lhs {
		if e.op == eIndex {
			targets[i] = target{obj: c.expr(e.a), key: c.expr(e.b), at: indexSite(e)}
		} else {
			targets[i] = target{set: c.store(e)}
		}
	}
	eval := c.pushExact(st.rhs, len(targets))
	return func(f *frame) (ctl, error) {
		s, base := f.s, f.s.top
		for i := range targets {
			t := &targets[i]
			if t.set != nil {
				continue
			}
			for _, part := range [2]expr{t.obj, t.key} {
				v, err := part(f)
				if err == nil {
					err = s.push(v)
				}
				if err != nil {
					return 0, err
				}
			}
		}
		keys, vals := s.top, s.top
		if err := eval(f); err != nil {
			return 0, err
		}
		for i := len(targets) - 1; i >= 0; i-- {
			t, v := &targets[i], s.stack[vals+i]
			var err error
			if t.set != nil {
				err = t.set(f, v)
			} else {
				keys -= 2
				err = s.setIndex(s.stack[keys], s.stack[keys+1], v, t.at)
			}
			if err != nil {
				return 0, err
			}
		}
		s.popTo(base)
		return ctlNext, nil
	}
}

func (c *compiler) assign1(to, from *exp) stmt {
	val := c.expr(from)
	if to.op == eIndex {
		obj, key, at := c.expr(to.a), c.expr(to.b), indexSite(to)
		freeKey, free := pure(to.b), pure(from)
		return func(f *frame) (ctl, error) {
			s, base := f.s, f.s.top
			o, err := obj(f)
			if err != nil {
				return 0, err
			}
			var k Value
			if freeKey {
				k, err = key(f)
			} else {
				k, err = f.keep(o, key)
			}
			if err != nil {
				return 0, err
			}
			if !free {
				if err := s.push(o); err != nil {
					return 0, err
				}
				if err := s.push(k); err != nil {
					return 0, err
				}
			}
			v, err := val(f)
			if err != nil {
				return 0, err
			}
			s.popTo(base)
			if t, ok := o.(*Table); ok && v != nil {
				if i, ok := k.(int64); ok && uint64(i)-1 < uint64(len(t.arr)) && (t.meta == nil || t.arr[i-1] != nil) {
					t.arr[i-1] = v
					return ctlNext, nil
				}
			}
			return ctlNext, s.setIndex(o, k, v, at)
		}
	}
	if to.op == eLocal && !to.v.captured {
		slot := to.v.slot
		return func(f *frame) (ctl, error) {
			v, err := val(f)
			if err != nil {
				return 0, err
			}
			f.regs[slot] = v
			return ctlNext, nil
		}
	}
	set := c.store(to)
	return func(f *frame) (ctl, error) {
		v, err := val(f)
		if err != nil {
			return 0, err
		}
		return ctlNext, set(f, v)
	}
}

// store compiles an assignment target.
func (c *compiler) store(e *exp) store {
	switch e.op {
	case eLocal:
		slot := e.v.slot
		if e.v.captured {
			return func(f *frame, v Value) error {
				f.regs[slot].(*cell).v = v
				return nil
			}
		}
		return func(f *frame, v Value) error {
			f.regs[slot] = v
			return nil
		}
	case eUpval:
		idx := e.idx
		return func(f *frame, v Value) error {
			f.fn.cells[idx].v = v
			return nil
		}
	case eGlobal:
		name := e.k
		at := &site{line: e.line}
		return func(f *frame, v Value) error {
			s := f.s
			return s.setIndex(s.globals, name, v, at)
		}
	}
	obj, key, at := c.expr(e.a), c.expr(e.b), indexSite(e)
	return func(f *frame, v Value) error {
		s, base := f.s, f.s.top
		if err := s.push(v); err != nil {
			return err
		}
		o, err := obj(f)
		if err != nil {
			return err
		}
		k, err := key(f)
		if err != nil {
			return err
		}
		s.popTo(base)
		return s.setIndex(o, k, v, at)
	}
}

func (c *compiler) globalStmt(st *stm) stmt {
	eval := c.pushExact(st.rhs, len(st.lhs))
	gets := make([]expr, len(st.lhs))
	sets := make([]store, len(st.lhs))
	names := make([]string, len(st.lhs))
	for i, e := range st.lhs {
		gets[i], sets[i] = c.expr(e), c.store(e)
		if e.op == eGlobal {
			names[i] = e.k.(string)
		} else {
			names[i], _ = e.b.k.(string)
		}
	}
	at := &site{line: st.line}
	return func(f *frame) (ctl, error) {
		s, base := f.s, f.s.top
		if err := eval(f); err != nil {
			return 0, err
		}
		for i := len(gets) - 1; i >= 0; i-- {
			old, err := gets[i](f)
			if err != nil {
				return 0, err
			}
			if old != nil {
				return 0, s.fail(at, "global '%s' already defined", names[i])
			}
			if err := sets[i](f, s.stack[base+i]); err != nil {
				return 0, err
			}
		}
		s.popTo(base)
		return ctlNext, nil
	}
}

func (c *compiler) whileStmt(st *stm) stmt {
	test, body := c.cond(st.conds[0]), c.block(st.bodies[0])
	cost := int64(st.conds[0].size) / 8
	return func(f *frame) (ctl, error) {
		for {
			if err := f.s.tick(cost); err != nil {
				return 0, err
			}
			ok, err := test(f)
			if err != nil {
				return 0, err
			}
			if !ok {
				return ctlNext, nil
			}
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
		}
	}
}

func (c *compiler) repeatStmt(st *stm) stmt {
	body := c.block(st.bodies[0])
	return func(f *frame) (ctl, error) {
		for {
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
		}
	}
}

func (c *compiler) ifStmt(st *stm) stmt {
	tests := make([]cond, len(st.conds))
	bodies := make([]stmt, len(st.bodies))
	for i, e := range st.conds {
		tests[i] = c.cond(e)
	}
	for i, b := range st.bodies {
		bodies[i] = c.block(b)
	}
	if len(tests) == 1 {
		test, then := tests[0], bodies[0]
		var other stmt
		if len(bodies) > 1 {
			other = bodies[1]
		}
		return func(f *frame) (ctl, error) {
			ok, err := test(f)
			if err != nil {
				return 0, err
			}
			if ok {
				return then(f)
			}
			if other != nil {
				return other(f)
			}
			return ctlNext, nil
		}
	}
	return func(f *frame) (ctl, error) {
		for i, test := range tests {
			ok, err := test(f)
			if err != nil {
				return 0, err
			}
			if ok {
				return bodies[i](f)
			}
		}
		if len(bodies) > len(tests) {
			return bodies[len(tests)](f)
		}
		return ctlNext, nil
	}
}

func (c *compiler) returnStmt(st *stm) stmt {
	switch {
	case len(st.rhs) == 0:
		return func(f *frame) (ctl, error) {
			f.ret = nil
			return ctlReturn, nil
		}
	case len(st.rhs) == 1 && !st.rhs[0].multi():
		val := c.expr(st.rhs[0])
		return func(f *frame) (ctl, error) {
			v, err := val(f)
			if err != nil {
				return 0, err
			}
			f.setRet1(v)
			return ctlReturn, nil
		}
	case len(st.rhs) == 1 && st.rhs[0].op != eVararg:
		return c.returnCall(st.rhs[0])
	}
	eval := c.pushList(st.rhs)
	return func(f *frame) (ctl, error) {
		s, base := f.s, f.s.top
		if err := eval(f); err != nil {
			return 0, err
		}
		if s.top-base > 64 {
			if err := s.alloc(int64(s.top-base) * 16); err != nil {
				return 0, err
			}
		}
		f.setRet(s.stack[base:s.top])
		s.popTo(base)
		return ctlReturn, nil
	}
}

func (c *compiler) returnCall(e *exp) stmt {
	setup, st := c.callSetup(e)
	tail := c.closes == 0
	return func(f *frame) (ctl, error) {
		s, base := f.s, f.s.top
		if err := setup(f); err != nil {
			return 0, err
		}
		f.site = st
		if _, ok := s.stack[base].(*Function); !ok {
			if _, err := s.resolveCall(base, st); err != nil {
				return 0, err
			}
		}
		if fn := s.stack[base].(*Function); tail && fn.proto != nil {
			f.tail, f.tailSt = base, st
			return ctlTail, nil
		}
		rets, err := s.callAt(base, st)
		if err != nil {
			return 0, err
		}
		f.setRet(rets)
		return ctlReturn, nil
	}
}
