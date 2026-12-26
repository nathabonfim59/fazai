package lua

// ctl says how a statement ended.
type ctl uint8

const (
	ctlNext ctl = iota
	ctlBreak
	ctlGoto   // to frame.target
	ctlReturn // frame.ret
	ctlTail   // a call that replaces this one starts at frame.tail
)

type (
	expr  func(f *frame) (Value, error)
	multi func(f *frame) ([]Value, error) // valid until the next call
	cond  func(f *frame) (bool, error)
	stmt  func(f *frame) (ctl, error)
	store func(f *frame, v Value) error
)

// proto is a compiled function.
type proto struct {
	name       string
	chunk      string
	line       int
	main       bool
	nparams    int
	vararg     bool
	varargName *local
	nregs      int
	cells      []int // parameters that closures capture
	upvals     []upDesc
	body       stmt
}

type compiler struct {
	chunk  string
	closes int // to-be-closed variables around the current statement
}

func compile(chunk string, def *funcDef) *proto {
	p := (&compiler{chunk: chunk}).function(def)
	p.main = true
	return p
}

func (c *compiler) function(def *funcDef) *proto {
	p := &proto{name: def.name, chunk: c.chunk, line: def.line, nparams: len(def.params),
		vararg: def.vararg, varargName: def.varargName, nregs: def.nregs, upvals: def.upvals}
	for _, v := range def.params {
		if v.captured {
			p.cells = append(p.cells, v.slot)
		}
	}
	inner := &compiler{chunk: c.chunk}
	p.body = inner.block(def.body)
	return p
}

// stmtList is a compiled block that may be the target of a goto.
type stmtList struct {
	stmts []stmt
	cost  int64
	at    map[*label]int
}

func (l *stmtList) run(f *frame) (ctl, error) {
	i := 0
	for {
		if err := f.s.tick(l.cost); err != nil {
			return 0, err
		}
		jumped := false
		for i < len(l.stmts) {
			r, err := l.stmts[i](f)
			if err != nil {
				return 0, err
			}
			i++
			if r == ctlNext {
				continue
			}
			if r != ctlGoto {
				return r, nil
			}
			to, here := l.at[f.target]
			if !here {
				return r, nil
			}
			i, jumped = to, true
			break
		}
		if !jumped {
			return ctlNext, nil
		}
	}
}

func (c *compiler) block(b *blk) stmt { return c.list(b, 0) }

// list compiles the statements of b from start on. A to-be-closed variable
// makes the rest of its block a list of its own, so that every way out of it
// passes the call of __close.
func (c *compiler) list(b *blk, start int) stmt {
	l := &stmtList{cost: 1}
	end := len(b.list)
	var rest stmt
	for i := start; i < len(b.list); i++ {
		st := b.list[i]
		l.stmts = append(l.stmts, c.statement(st))
		l.cost += stmtCost(st)
		if v := closing(st); v != nil {
			end = i + 1
			c.closes++
			rest = c.closeAfter(v, st, c.list(b, end))
			c.closes--
			l.stmts = append(l.stmts, rest)
			break
		}
	}
	if rest == nil && b.until != nil {
		l.stmts = append(l.stmts, c.until(b.until))
		l.cost += int64(b.until.size) / 8
	}
	for _, lb := range b.labels {
		// Labels behind the variable belong to the rest, which has them itself.
		if lb.used && lb.index >= start && (rest == nil || lb.index < end) {
			if l.at == nil {
				l.at = map[*label]int{}
			}
			l.at[lb] = lb.index - start
		}
	}
	return l.compact()
}

// compact picks a cheaper way to run a list without labels.
func (l *stmtList) compact() stmt {
	if l.at != nil {
		return l.run
	}
	cost, stmts := l.cost, l.stmts
	switch len(stmts) {
	case 0:
		return func(f *frame) (ctl, error) { return ctlNext, f.s.tick(1) }
	case 1:
		a := stmts[0]
		return func(f *frame) (ctl, error) {
			if err := f.s.tick(cost); err != nil {
				return 0, err
			}
			return a(f)
		}
	case 2:
		a, b := stmts[0], stmts[1]
		return func(f *frame) (ctl, error) {
			if err := f.s.tick(cost); err != nil {
				return 0, err
			}
			if r, err := a(f); r != ctlNext || err != nil {
				return r, err
			}
			return b(f)
		}
	}
	return func(f *frame) (ctl, error) {
		if err := f.s.tick(cost); err != nil {
			return 0, err
		}
		for _, st := range stmts {
			if r, err := st(f); r != ctlNext || err != nil {
				return r, err
			}
		}
		return ctlNext, nil
	}
}

// stmtCost charges one step for a statement and more for long expressions.
func stmtCost(st *stm) int64 {
	n := 0
	for _, set := range [][]*exp{st.lhs, st.rhs, st.conds} {
		for _, e := range set {
			n += e.size
		}
	}
	return 1 + int64(n)/8
}

func closing(st *stm) *local {
	if st.op == sLocal {
		for _, v := range st.locals {
			if v.attr == attrClose {
				return v
			}
		}
	}
	return nil
}

func (c *compiler) until(e *exp) stmt {
	test := c.cond(e)
	return func(f *frame) (ctl, error) {
		done, err := test(f)
		if done && err == nil {
			return ctlBreak, nil
		}
		return ctlNext, err
	}
}

func (c *compiler) closeAfter(v *local, st *stm, rest stmt) stmt {
	at := &site{line: st.line, name: "close", kind: "metamethod"}
	get := localGetter(v)
	name := v.name
	return func(f *frame) (ctl, error) {
		s := f.s
		val := get(f)
		if truthy(val) && s.metamethod(val, "__close") == nil {
			return 0, s.fail(at, "variable '%s' got a non-closable value", name)
		}
		return f.closing(val, at, rest)
	}
}

// closing runs body and then closes val, however body ended.
func (f *frame) closing(val Value, at *site, body stmt) (ctl, error) {
	s, top := f.s, f.s.top
	r, err := body(f)
	if err != nil {
		s.popTo(top)
	}
	// The results wait in the frame, where calls made from here don't write.
	target := f.target
	if err := s.closeVar(val, at, err); err != nil {
		return 0, err
	}
	f.target = target
	return r, nil
}

func localGetter(v *local) func(f *frame) Value {
	slot := v.slot
	if v.captured {
		return func(f *frame) Value { return f.regs[slot].(*cell).v }
	}
	return func(f *frame) Value { return f.regs[slot] }
}

// setLocal starts a new variable, with a cell of its own if closures capture it.
func setLocal(f *frame, v *local, val Value) {
	if v.captured {
		f.s.memory -= 48
		f.regs[v.slot] = &cell{v: val}
		return
	}
	f.regs[v.slot] = val
}
