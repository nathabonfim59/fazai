package lua

// funcScope is the parser's view of the function it is in.
type funcScope struct {
	parent *funcScope
	def    *funcDef
	block  *blockScope
	active []*local // names in scope, global declarations included
	nregs  int      // registers in use
	outer  int      // names in scope in the functions around it
}

type blockScope struct {
	parent  *blockScope
	blk     *blk
	loop    bool
	nact    int
	nregs   int
	labels  map[string]*label
	pending []*pendingGoto
}

type pendingGoto struct {
	name string
	line int
	nact int
	stm  *stm
}

const (
	maxLocals = 200  // in one function
	maxScope  = 2000 // in all the functions around a point, so lookups stay short
)

func (p *parser) openBlock(loop bool) *blk {
	fs := p.fs
	b := &blk{}
	fs.block = &blockScope{parent: fs.block, blk: b, loop: loop, nact: len(fs.active), nregs: fs.nregs}
	return b
}

func (p *parser) closeBlock() {
	fs := p.fs
	b := fs.block
	fs.block = b.parent
	fs.active = fs.active[:b.nact]
	fs.nregs = b.nregs
	for _, g := range b.pending {
		if fs.block == nil {
			p.fail(g.line, "no visible label '%s' for <goto> at line %d", g.name, g.line)
			return
		}
		g.nact = min(g.nact, b.nact)
		fs.block.pending = append(fs.block.pending, g)
	}
}

// reserve gives out n registers.
func (p *parser) reserve(n int) int {
	fs := p.fs
	slot := fs.nregs
	fs.nregs += n
	fs.def.nregs = max(fs.def.nregs, fs.nregs)
	return slot
}

func (p *parser) newLocal(name string, attr attrib) *local {
	return &local{name: name, attr: attr}
}

// activate brings declared names into scope and gives locals their registers.
func (p *parser) activate(vars ...*local) {
	for _, v := range vars {
		if !v.global {
			v.slot = p.reserve(1)
		}
		p.fs.active = append(p.fs.active, v)
	}
	if len(p.fs.active) > maxLocals {
		p.fail(p.tok.line, "too many local variables (limit is %d) in %s", maxLocals, p.fs.where())
	}
	if p.fs.outer+len(p.fs.active) > maxScope {
		p.fail(p.tok.line, "too many variables in scope (limit is %d)", maxScope)
	}
}

func (fs *funcScope) where() string {
	if fs.parent == nil {
		return "main function"
	}
	return "function '" + fs.def.name + "'"
}

// found is what a name stands for.
type found struct {
	v     *local // nil when the name has no declaration of its own
	level int    // 0 in this function, 1 in the one around it, …
	idx   int    // the upvalue, for level > 0
	star  *local // the nearest collective declaration
	named bool   // some other global is declared by name in between
}

func (p *parser) resolve(name string) found {
	var f found
	f.v = p.fs.lookup(name, &f)
	return f
}

// lookup finds name from the innermost scope out. Locals of an enclosing
// function become upvalues of every function in between.
func (fs *funcScope) lookup(name string, f *found) *local {
	for i := len(fs.active) - 1; i >= 0; i-- {
		v := fs.active[i]
		if v.name == name {
			return v
		}
		if v.global && f.star == nil {
			if v.name == "*" {
				f.star = v
			} else {
				f.named = true
			}
		}
	}
	for i, u := range fs.def.upvals {
		if u.v.name == name && fs.parent != nil {
			// The same name can mean a newer declaration by now; compare below.
			if v := fs.parent.peek(name); v == u.v {
				f.level, f.idx = 1, i
				return u.v
			}
		}
	}
	if fs.parent == nil {
		return nil
	}
	var outer found
	outer.star, outer.named = f.star, f.named
	v := fs.parent.lookup(name, &outer)
	f.star, f.named = outer.star, outer.named
	if v == nil || v.global {
		return v
	}
	u := upDesc{name: name, v: v}
	if outer.level == 0 {
		v.captured = true
		u.fromLocal, u.slot = true, v.slot
	} else {
		u.slot = outer.idx
	}
	fs.def.upvals = append(fs.def.upvals, u)
	f.level, f.idx = 1, len(fs.def.upvals)-1
	return v
}

// peek is lookup without creating upvalues.
func (fs *funcScope) peek(name string) *local {
	for ; fs != nil; fs = fs.parent {
		for i := len(fs.active) - 1; i >= 0; i-- {
			if fs.active[i].name == name {
				return fs.active[i]
			}
		}
	}
	return nil
}

// variable makes the expression for a name.
func (p *parser) variable(name string, line int) *exp {
	f := p.resolve(name)
	if f.v != nil && !f.v.global {
		if f.level > 0 {
			return p.node(&exp{op: eUpval, idx: f.idx, v: f.v, line: line})
		}
		return p.node(&exp{op: eLocal, v: f.v, line: line})
	}
	decl := f.v
	if decl == nil {
		if f.star == nil && f.named {
			p.fail(line, "variable '%s' not declared", name)
		}
		decl = f.star
	}
	if !p.usesEnv {
		return p.node(&exp{op: eGlobal, k: name, v: decl, line: line})
	}
	env := p.resolve("_ENV")
	if env.v == nil || env.v.global {
		p.fail(line, "_ENV is global when accessing variable '%s'", name)
		return &exp{op: eConst}
	}
	e := p.variable("_ENV", line)
	return p.node(&exp{op: eIndex, a: e, b: p.constant(name, line), v: decl, line: line, global: true})
}

// checkAssign rejects assignments to read-only names.
func (p *parser) checkAssign(e *exp) {
	if e.v != nil && e.v.attr != attrNone && e.op != eVararg {
		name := e.v.name
		switch {
		case e.op == eGlobal:
			name = e.k.(string)
		case e.global:
			name = e.b.k.(string)
		}
		p.fail(e.line, "attempt to assign to const variable '%s'", name)
	}
}

func (p *parser) addLabel(name string, line int) {
	fs := p.fs
	for b := fs.block; b != nil; b = b.parent {
		if old := b.labels[name]; old != nil {
			p.fail(line, "label '%s' already defined on line %d", name, old.line)
			return
		}
	}
	b := fs.block
	l := &label{name: name, line: line, index: len(b.blk.list), nact: len(fs.active)}
	if b.labels == nil {
		b.labels = map[string]*label{}
	}
	b.labels[name] = l
	b.blk.labels = append(b.blk.labels, l)
	// A label at the end of a block counts as outside the scope of its locals,
	// also when only labels and semicolons follow.
	for p.op(";") || p.op("::") {
		if !p.enter() {
			return
		}
		p.statement()
		p.leave()
	}
	if p.blockEnds(false) {
		l.nact = b.nact
	}
	kept := b.pending[:0]
	for _, g := range b.pending {
		if g.name != name {
			kept = append(kept, g)
			continue
		}
		if g.nact < l.nact {
			p.fail(g.line, "<goto %s> at line %d jumps into the scope of '%s'", name, g.line, fs.active[g.nact].name)
			return
		}
		g.stm.label = l
		l.used = true
	}
	b.pending = kept
}

func (p *parser) gotoStm(name string, line int) *stm {
	st := &stm{op: sGoto, line: line}
	for b := p.fs.block; b != nil; b = b.parent {
		if l := b.labels[name]; l != nil {
			st.label = l
			l.used = true
			return st
		}
	}
	b := p.fs.block
	b.pending = append(b.pending, &pendingGoto{name, line, len(p.fs.active), st})
	return st
}
