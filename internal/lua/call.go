package lua

// site is a place in the source that can call or fail.
type site struct {
	line   int
	name   string // what the called or used value is called there, if anything
	kind   string // "global", "local", "field", …
	method bool
}

// describe is " (global 'x')", or nothing for a value without a name.
func (st *site) describe() string {
	if st == nil || st.kind == "" {
		return ""
	}
	return " (" + st.kind + " '" + clip(st.name, 80) + "')"
}

// frame is one running function. Frames are reused by depth.
type frame struct {
	s      *State
	fn     *Function
	regs   []Value // a window of the stack; moves when the stack grows
	base   int
	varAt  int // the extra arguments on the stack
	varN   int
	site   *site // of the last call or failure
	target *label
	ret    []Value
	buf    []Value
	tail   int // where a tail call's function and arguments start
	tailSt *site
	call   Call
}

func (f *frame) varargs() []Value { return f.s.stack[f.varAt : f.varAt+f.varN] }

// setRet1 and setRet keep results in the frame until the caller has read them,
// which it does before it calls anything else.
func (f *frame) setRet1(v Value) {
	f.buf = append(f.buf[:0], v)
	f.ret = f.buf
}

func (f *frame) setRet(vs []Value) {
	if len(vs) > 64 {
		f.ret = append([]Value(nil), vs...)
		return
	}
	f.buf = append(f.buf[:0], vs...)
	f.ret = f.buf
}

func (s *State) push(v Value) error {
	if s.top == len(s.stack) {
		if err := s.grow(1); err != nil {
			return err
		}
	}
	s.stack[s.top] = v
	s.top++
	return nil
}

func (s *State) pushAll(vs []Value) error {
	if s.top+len(vs) > len(s.stack) {
		if err := s.grow(len(vs)); err != nil {
			return err
		}
	}
	if len(vs) > 16 {
		if err := s.tick(int64(len(vs)) / 8); err != nil {
			return err
		}
	}
	copy(s.stack[s.top:], vs)
	s.top += len(vs)
	return nil
}

func (s *State) popTo(n int) {
	if n < s.top {
		clear(s.stack[n:s.top])
		s.top = n
	}
}

// grow makes room for n more values and moves the windows of running frames.
func (s *State) grow(n int) error {
	need := s.top + n
	if need > maxStack {
		return s.fail(nil, "stack overflow")
	}
	size := min(max(need, 2*len(s.stack)), maxStack)
	if err := s.alloc(int64(size) * 16); err != nil {
		return err
	}
	old := s.stack
	s.stack = make([]Value, size)
	copy(s.stack, old[:s.top])
	for _, f := range s.frames[:s.depth] {
		if f.regs != nil {
			end := f.base + len(f.regs)
			f.regs = s.stack[f.base:end:end]
		}
	}
	return nil
}

// callAt calls the function at stack[base] with the arguments above it. It
// always takes them off the stack again. The results are only valid until the
// next call.
func (s *State) callAt(base int, st *site) ([]Value, error) {
	fn, ok := s.stack[base].(*Function)
	if !ok {
		var err error
		if fn, err = s.resolveCall(base, st); err != nil {
			s.popTo(base)
			return nil, err
		}
	}
	if s.depth >= s.maxDepth {
		s.popTo(base)
		return nil, s.fail(st, "stack overflow")
	}
	if err := s.tick(1); err != nil {
		s.popTo(base)
		return nil, err
	}
	if s.depth == len(s.frames) {
		s.frames = append(s.frames, &frame{s: s})
	}
	f := s.frames[s.depth]
	s.depth++
	f.regs, f.site = nil, nil

	var rets []Value
	var err error
	for {
		f.fn = fn
		if fn.proto == nil {
			rets, err = s.callGo(f, base, st)
			break
		}
		if err = s.enterLua(f, base); err != nil {
			break
		}
		var c ctl
		if c, err = fn.proto.body(f); err != nil {
			break
		}
		if c != ctlTail {
			if c == ctlReturn {
				rets = f.ret
			}
			break
		}
		// A tail call takes the place of this one.
		n := copy(s.stack[base:], s.stack[f.tail:s.top])
		s.popTo(base + n)
		f.regs = nil
		st = f.tailSt
		fn = s.stack[base].(*Function)
		if err = s.tick(1); err != nil {
			break
		}
	}
	s.popTo(base)
	f.regs = nil
	s.depth--
	if err != nil {
		e, ok := err.(*Error)
		if !ok {
			e = &Error{Value: err.Error(), cause: err}
		}
		e.addTrace(f)
		return nil, e
	}
	return rets, nil
}

// enterLua sets up the registers of a Lua function from its arguments.
func (s *State) enterLua(f *frame, base int) error {
	p := f.fn.proto
	args := base + 1
	n := s.top - args
	f.base = args
	if p.vararg {
		f.base = s.top
		f.varAt, f.varN = args+p.nparams, n-p.nparams
		if f.varN < 0 {
			f.varAt, f.varN = args, 0
		}
	}
	end := f.base + p.nregs
	if end > len(s.stack) {
		if err := s.grow(end - s.top); err != nil {
			return err
		}
	}
	if p.vararg {
		copy(s.stack[f.base:f.base+p.nparams], s.stack[args:args+min(n, p.nparams)])
	}
	s.top = max(s.top, end)
	f.regs = s.stack[f.base:end:end]
	for _, slot := range p.cells {
		f.regs[slot] = &cell{v: f.regs[slot]}
	}
	if len(p.cells) > 0 {
		if err := s.alloc(int64(len(p.cells)) * 48); err != nil {
			return err
		}
	}
	if p.varargName != nil {
		return s.varargTable(f, p.varargName)
	}
	return nil
}

// varargTable makes the table of a named vararg parameter.
func (s *State) varargTable(f *frame, v *local) error {
	extra := f.varargs()
	t, err := s.newTable(len(extra), 1)
	if err != nil {
		return err
	}
	t.arr = append(t.arr, extra...)
	t.setStr("n", "n", int64(len(extra)))
	setLocal(f, v, t)
	return nil
}

func (s *State) callGo(f *frame, base int, st *site) ([]Value, error) {
	fn := f.fn
	args := s.stack[base+1 : s.top : s.top]
	if fn.builtin {
		c := &f.call
		c.Args, c.s, c.ctx, c.fn, c.site = args, s, s.ctx, fn, st
		rets, err := fn.goFn(c)
		if err != nil {
			return nil, s.goError(err)
		}
		return rets, nil
	}
	c := &Call{Args: append([]Value(nil), args...), s: s, ctx: s.ctx, fn: fn, site: st}
	rets, err := fn.goFn(c)
	c.over = true
	if err != nil {
		err = s.goError(err)
	}
	if e := s.refuel(); e != nil { // the function may have taken long
		return nil, e
	}
	if err != nil {
		return nil, err
	}
	for i, v := range rets {
		v = normalize(v)
		rets[i] = v
		if err := s.adopt(v); err != nil {
			return nil, err
		}
	}
	return rets, nil
}

// ret returns values from a builtin without allocating.
func (c *Call) ret(vs ...Value) []Value {
	if len(vs) > 64 {
		return append([]Value(nil), vs...)
	}
	c.buf = append(c.buf[:0], vs...)
	return c.buf
}

// resolveCall follows __call, putting the called value in front of the arguments.
func (s *State) resolveCall(base int, st *site) (*Function, error) {
	for range 100 {
		v := s.stack[base]
		mm := s.metamethod(v, "__call")
		if mm == nil {
			return nil, s.fail(st, "attempt to call a %s value%s", kindName(v), st.describe())
		}
		if err := s.push(nil); err != nil {
			return nil, err
		}
		copy(s.stack[base+1:s.top], s.stack[base:s.top-1])
		s.stack[base] = mm
		if err := s.tick(int64(s.top-base) / 8); err != nil {
			return nil, err
		}
		if fn, ok := mm.(*Function); ok {
			return fn, nil
		}
	}
	return nil, s.fail(st, "'__call' chain too long")
}

// callMeta calls a metamethod for the operation at st.
func (s *State) callMeta(st *site, event string, mm Value, args ...Value) ([]Value, error) {
	if fn, ok := mm.(*Function); !ok || fn.proto == nil {
		// Its name can come up in an error message.
		line := 0
		if st != nil {
			line = st.line
		}
		st = &site{line: line, name: event[2:], kind: "metamethod"}
	}
	return s.callValue(st, mm, args...)
}

// meta1 is callMeta for one result.
func (s *State) meta1(st *site, event string, mm Value, args ...Value) (Value, error) {
	rets, err := s.callMeta(st, event, mm, args...)
	if err != nil || len(rets) == 0 {
		return nil, err
	}
	return rets[0], nil
}

// callValue calls fn for an operator or a builtin.
func (s *State) callValue(st *site, fn Value, args ...Value) ([]Value, error) {
	base := s.top
	if err := s.push(fn); err != nil {
		return nil, err
	}
	if err := s.pushAll(args); err != nil {
		s.popTo(base)
		return nil, err
	}
	if s.depth > 0 {
		if f := s.frames[s.depth-1]; f.fn.proto != nil {
			f.site = st
		}
	}
	return s.callAt(base, st)
}

// call1 is callValue for one result.
func (s *State) call1(st *site, fn Value, args ...Value) (Value, error) {
	rets, err := s.callValue(st, fn, args...)
	if err != nil || len(rets) == 0 {
		return nil, err
	}
	return rets[0], nil
}
