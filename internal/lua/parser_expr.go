package lua

// node fills in the size and height of an expression from its parts.
func (p *parser) node(e *exp) *exp {
	e.size = 1
	add := func(c *exp) {
		if c != nil {
			e.size += c.size
			e.depth = max(e.depth, c.depth)
		}
	}
	add(e.a)
	add(e.b)
	for _, c := range e.list {
		add(c)
	}
	for _, it := range e.items {
		add(it.key)
		add(it.val)
	}
	if s, ok := e.k.(string); ok {
		e.size += len(s) / 64
	}
	if e.depth++; e.depth > maxHeight && !p.failed() {
		p.fail(p.tok.line, "the expression is too complex (limit is %d levels)", maxHeight)
	}
	return e
}

func (p *parser) constant(v Value, line int) *exp {
	return p.node(&exp{op: eConst, k: v, line: line})
}

func (p *parser) exprList() []*exp {
	list := []*exp{p.expr()}
	for p.accept(",") {
		list = append(list, p.expr())
	}
	return list
}

func (p *parser) expr() *exp { return p.binary(0) }

type priority struct {
	op          op
	left, right int
}

var priorities = map[string]priority{
	"+": {opAdd, 10, 10}, "-": {opSub, 10, 10}, "*": {opMul, 11, 11}, "%": {opMod, 11, 11},
	"^": {opPow, 14, 13}, "/": {opDiv, 11, 11}, "//": {opIDiv, 11, 11},
	"&": {opBand, 6, 6}, "|": {opBor, 4, 4}, "~": {opBxor, 5, 5}, "<<": {opShl, 7, 7}, ">>": {opShr, 7, 7},
	"..": {opConcat, 9, 8}, "==": {opEq, 3, 3}, "<": {opLt, 3, 3}, "<=": {opLe, 3, 3},
	"~=": {opNe, 3, 3}, ">": {opGt, 3, 3}, ">=": {opGe, 3, 3}, "and": {opAnd, 2, 2}, "or": {opOr, 1, 1},
}

const unaryPriority = 12

func (p *parser) binary(limit int) *exp {
	if !p.enter() {
		return &exp{op: eConst}
	}
	defer p.leave()
	var left *exp
	if u, ok := p.unaryOp(); ok {
		line := p.tok.line
		p.advance()
		left = p.unary(u, p.binary(unaryPriority), line)
	} else {
		left = p.simple()
	}
	for p.tok.kind == tOp || p.tok.kind == tKeyword {
		pr, ok := priorities[p.tok.text]
		if !ok || pr.left <= limit {
			break
		}
		line := p.tok.line
		p.advance()
		left = p.combine(pr.op, left, p.binary(pr.right), line)
	}
	return left
}

func (p *parser) unaryOp() (op, bool) {
	switch {
	case p.op("-"):
		return opUnm, true
	case p.op("#"):
		return opLen, true
	case p.op("~"):
		return opBnot, true
	case p.kw("not"):
		return opNot, true
	}
	return 0, false
}

func (p *parser) unary(u op, a *exp, line int) *exp {
	if u == opUnm && a.op == eConst {
		switch x := a.k.(type) {
		case int64:
			return p.constant(-x, line)
		case float64:
			return p.constant(-x, line)
		}
	}
	return p.node(&exp{op: eUnary, bin: u, a: a, line: line})
}

func (p *parser) combine(o op, a, b *exp, line int) *exp {
	switch o {
	case opAnd:
		return p.node(&exp{op: eAnd, a: a, b: b, line: line})
	case opOr:
		return p.node(&exp{op: eOr, a: a, b: b, line: line})
	case opConcat:
		if b.op == eConcat {
			list := make([]*exp, 0, len(b.list)+1)
			return p.node(&exp{op: eConcat, list: append(append(list, a), b.list...), line: line})
		}
		return p.node(&exp{op: eConcat, list: []*exp{a, b}, line: line})
	}
	return p.node(&exp{op: eBinary, bin: o, a: a, b: b, line: line})
}

func (p *parser) simple() *exp {
	t := p.tok
	switch t.kind {
	case tNumber, tString:
		p.advance()
		return p.constant(t.val, t.line)
	case tKeyword:
		switch t.text {
		case "nil", "true", "false":
			p.advance()
			var v Value
			if t.text != "nil" {
				v = t.text == "true"
			}
			return p.constant(v, t.line)
		case "function":
			p.advance()
			return p.funcBody("", false, t.line)
		}
	case tOp:
		switch t.text {
		case "...":
			if !p.fs.def.vararg {
				p.unexpected("cannot use '...' outside a vararg function")
			}
			p.advance()
			return p.node(&exp{op: eVararg, v: p.fs.def.varargName, line: t.line})
		case "{":
			return p.tableExpr()
		}
	}
	return p.suffixed()
}

// suffixed parses a name or parenthesis with its fields, indexes and calls.
func (p *parser) suffixed() *exp {
	line := p.tok.line
	var e *exp
	switch {
	case p.tok.kind == tName:
		e = p.variable(p.nameTok(), line)
	case p.op("("):
		p.advance()
		e = p.node(&exp{op: eParen, a: p.expr(), line: line})
		p.closing(")", "(", line)
	default:
		p.unexpected("unexpected symbol")
		return &exp{op: eConst}
	}
	for {
		line = p.tok.line
		switch {
		case p.op("."):
			p.advance()
			e = p.node(&exp{op: eIndex, a: e, b: p.constant(p.nameTok(), line), line: line})
		case p.op("["):
			p.advance()
			k := p.expr()
			p.expect("]")
			e = p.node(&exp{op: eIndex, a: e, b: k, line: line})
		case p.op(":"):
			p.advance()
			name := p.nameTok()
			e = p.node(&exp{op: eMethod, a: e, k: name, list: p.args(), line: line})
		case p.op("("), p.op("{"), p.tok.kind == tString:
			e = p.node(&exp{op: eCall, a: e, list: p.args(), line: line})
		default:
			return e
		}
	}
}

func (p *parser) args() []*exp {
	line := p.tok.line
	switch {
	case p.tok.kind == tString:
		e := p.constant(p.tok.val, line)
		p.advance()
		return []*exp{e}
	case p.op("{"):
		return []*exp{p.tableExpr()}
	case p.accept("("):
		if p.accept(")") {
			return nil
		}
		list := p.exprList()
		p.closing(")", "(", line)
		return list
	}
	p.unexpected("function arguments expected")
	return nil
}

func (p *parser) tableExpr() *exp {
	line := p.tok.line
	e := &exp{op: eTable, line: line}
	if !p.enter() {
		return e
	}
	defer p.leave()
	p.advance()
	for !p.op("}") && !p.failed() {
		var it tableItem
		switch {
		case p.op("["):
			p.advance()
			it.key = p.expr()
			p.expect("]")
			p.expect("=")
		case p.tok.kind == tName:
			if n := p.lookahead(); n.kind == tOp && n.text == "=" {
				it.key = p.constant(p.nameTok(), p.tok.line)
				p.advance()
			}
		}
		it.val = p.expr()
		e.items = append(e.items, it)
		if !p.accept(",") && !p.accept(";") {
			break
		}
	}
	p.closing("}", "{", line)
	return p.node(e)
}

// funcBody parses parameters and body, up to end.
func (p *parser) funcBody(name string, method bool, line int) *exp {
	def := &funcDef{name: name, line: line}
	p.fs = &funcScope{parent: p.fs, def: def, outer: p.fs.outer + len(p.fs.active)}
	def.body = p.openBlock(false)
	if method {
		def.params = append(def.params, p.newLocal("self", attrNone))
	}
	p.expect("(")
	for !p.op(")") && !p.failed() {
		if p.accept("...") {
			def.vararg = true
			if p.tok.kind == tName {
				def.varargName = p.newLocal(p.nameTok(), attrConst)
			}
			break
		}
		if p.tok.kind != tName {
			p.unexpected("<name> or '...' expected")
			break
		}
		def.params = append(def.params, p.newLocal(p.nameTok(), attrNone))
		if !p.accept(",") {
			break
		}
		if p.op(")") {
			p.unexpected("<name> or '...' expected")
		}
	}
	p.expect(")")
	p.activate(def.params...)
	if def.varargName != nil {
		p.activate(def.varargName)
	}
	p.statements()
	p.closeBlock()
	p.closing("end", "function", line)
	p.fs = p.fs.parent
	return p.node(&exp{op: eFunc, fn: def, line: line})
}
