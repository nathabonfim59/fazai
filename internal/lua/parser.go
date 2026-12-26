package lua

import (
	"fmt"
	"strings"
)

const (
	maxSource = 1 << 20 // bytes in one file
	maxNest   = 200     // blocks, functions and brackets inside each other
	maxHeight = 1000    // operators in one expression tree
)

type parser struct {
	lex     *lexer
	tok     token
	ahead   token
	peeked  bool
	last    int // line of the token before tok
	fs      *funcScope
	nest    int
	usesEnv bool
}

// parse turns source text into the main function's tree.
func parse(chunk, src string) (*funcDef, *Error) {
	if len(src) > maxSource {
		return nil, &Error{Value: fmt.Sprintf("%s:1: the source is too big (%d bytes, at most %d)", chunk, len(src), maxSource)}
	}
	p := &parser{lex: newLexer(chunk, src), usesEnv: strings.Contains(src, "_ENV")}
	def := &funcDef{name: "main chunk", line: 1, vararg: true}
	p.fs = &funcScope{def: def}
	p.advance()
	def.body = p.openBlock(false)
	if p.usesEnv {
		env := p.newLocal("_ENV", attrNone)
		p.activate(env)
		def.body.list = append(def.body.list, &stm{op: sLocal, locals: []*local{env},
			rhs: []*exp{p.node(&exp{op: eGlobal})}})
	}
	p.statements()
	if p.tok.kind != tEOF {
		p.unexpected("<eof> expected")
	}
	p.closeBlock()
	if p.lex.err != nil {
		return nil, p.lex.err
	}
	return def, nil
}

func (p *parser) advance() {
	p.last = p.tok.line
	if p.peeked {
		p.tok, p.peeked = p.ahead, false
		return
	}
	p.tok = p.lex.next()
}

func (p *parser) lookahead() token {
	if !p.peeked {
		p.ahead, p.peeked = p.lex.next(), true
	}
	return p.ahead
}

func (p *parser) failed() bool { return p.lex.err != nil }

// fail keeps the first error and makes everything after it the end of file, so
// parsing winds down on its own.
func (p *parser) fail(line int, format string, args ...any) {
	p.lex.fail(line, format, args...)
	p.tok = token{kind: tEOF, text: "<eof>", line: line}
	p.peeked = false
}

func (p *parser) unexpected(what string) {
	near := "<eof>"
	if p.tok.kind != tEOF {
		near = "'" + clip(p.tok.text, 80) + "'"
	}
	p.fail(p.tok.line, "%s near %s", what, near)
}

func (p *parser) op(s string) bool { return p.tok.kind == tOp && p.tok.text == s }
func (p *parser) kw(s string) bool { return p.tok.kind == tKeyword && p.tok.text == s }

func (p *parser) accept(s string) bool {
	if (p.tok.kind == tOp || p.tok.kind == tKeyword) && p.tok.text == s {
		p.advance()
		return true
	}
	return false
}

func (p *parser) expect(s string) {
	if !p.accept(s) {
		p.unexpected("'" + s + "' expected")
	}
}

// closing expects the token that ends what was opened at line.
func (p *parser) closing(s, open string, line int) {
	if p.accept(s) {
		return
	}
	if line == p.tok.line {
		p.unexpected("'" + s + "' expected")
		return
	}
	p.unexpected(fmt.Sprintf("'%s' expected (to close '%s' at line %d)", s, open, line))
}

func (p *parser) nameTok() string {
	if p.tok.kind != tName {
		p.unexpected("<name> expected")
		return ""
	}
	s := p.tok.text
	p.advance()
	return s
}

func (p *parser) enter() bool {
	p.nest++
	if p.nest > maxNest {
		p.fail(p.tok.line, "the code is nested too deeply (limit is %d levels)", maxNest)
		return false
	}
	return true
}

func (p *parser) leave() { p.nest-- }

func (p *parser) blockEnds(withUntil bool) bool {
	if p.tok.kind == tEOF {
		return true
	}
	if p.tok.kind != tKeyword {
		return false
	}
	switch p.tok.text {
	case "else", "elseif", "end":
		return true
	case "until":
		return withUntil
	}
	return false
}

// statements fills the current block up to the token that ends it.
func (p *parser) statements() {
	b := p.fs.block.blk
	for !p.blockEnds(true) {
		if p.kw("return") {
			b.list = append(b.list, p.returnStm())
			return
		}
		if !p.enter() {
			return
		}
		if st := p.statement(); st != nil {
			b.list = append(b.list, st)
		}
		p.leave()
	}
}

// block parses a nested block; the caller expects its end.
func (p *parser) nested(loop bool, vars ...*local) *blk {
	b := p.openBlock(loop)
	p.activate(vars...)
	p.statements()
	p.closeBlock()
	return b
}

func (p *parser) statement() *stm {
	line := p.tok.line
	if p.tok.kind == tOp {
		switch p.tok.text {
		case ";":
			p.advance()
			return nil
		case "::":
			p.advance()
			name := p.nameTok()
			p.expect("::")
			p.addLabel(name, line)
			return nil
		}
	}
	if p.tok.kind == tName && p.tok.text == "global" {
		n := p.lookahead()
		if n.kind == tName || n.kind == tOp && (n.text == "<" || n.text == "*") ||
			n.kind == tKeyword && n.text == "function" {
			p.advance()
			return p.globalStm(line)
		}
	}
	if p.tok.kind != tKeyword {
		return p.exprStm()
	}
	switch p.tok.text {
	case "if":
		return p.ifStm(line)
	case "while":
		p.advance()
		st := &stm{op: sWhile, line: line, conds: []*exp{p.expr()}}
		p.expect("do")
		st.bodies = []*blk{p.nested(true)}
		p.closing("end", "while", line)
		return st
	case "do":
		p.advance()
		st := &stm{op: sDo, line: line, bodies: []*blk{p.nested(false)}}
		p.closing("end", "do", line)
		return st
	case "for":
		return p.forStm(line)
	case "repeat":
		return p.repeatStm(line)
	case "function":
		return p.functionStm(line)
	case "local":
		p.advance()
		if p.accept("function") {
			v := p.newLocal(p.nameTok(), attrNone)
			p.activate(v)
			return &stm{op: sLocalFunc, line: line, locals: []*local{v}, rhs: []*exp{p.funcBody(v.name, false, line)}}
		}
		return p.localStm(line)
	case "goto":
		p.advance()
		return p.gotoStm(p.nameTok(), line)
	case "break":
		b := p.fs.block
		for b != nil && !b.loop {
			b = b.parent
		}
		if b == nil {
			p.unexpected("break outside loop")
			return nil
		}
		p.advance()
		return &stm{op: sBreak, line: line}
	}
	return p.exprStm()
}

func (p *parser) returnStm() *stm {
	st := &stm{op: sReturn, line: p.tok.line}
	p.advance()
	if !p.blockEnds(true) && !p.op(";") {
		st.rhs = p.exprList()
	}
	p.accept(";") // whatever follows, the end of the block has to come next
	return st
}

func (p *parser) ifStm(line int) *stm {
	st := &stm{op: sIf, line: line}
	for {
		p.advance() // if or elseif
		st.conds = append(st.conds, p.expr())
		p.expect("then")
		st.bodies = append(st.bodies, p.nested(false))
		if !p.kw("elseif") {
			break
		}
	}
	if p.accept("else") {
		st.bodies = append(st.bodies, p.nested(false))
	}
	p.closing("end", "if", line)
	return st
}

func (p *parser) repeatStm(line int) *stm {
	p.advance()
	b := p.openBlock(true)
	p.statements()
	p.closing("until", "repeat", line)
	b.until = p.expr()
	p.closeBlock()
	return &stm{op: sRepeat, line: line, bodies: []*blk{b}}
}

func (p *parser) forStm(line int) *stm {
	p.advance()
	first := p.newLocal(p.nameTok(), attrConst)
	st := &stm{line: line, locals: []*local{first}}
	p.openBlock(false)
	if p.accept("=") {
		st.op = sNumFor
		st.rhs = append(st.rhs, p.expr())
		p.expect(",")
		st.rhs = append(st.rhs, p.expr())
		if p.accept(",") {
			st.rhs = append(st.rhs, p.expr())
		}
	} else {
		st.op = sGenFor
		for p.accept(",") {
			st.locals = append(st.locals, p.newLocal(p.nameTok(), attrNone))
		}
		if !p.kw("in") {
			p.unexpected("'=' or 'in' expected")
			return st
		}
		p.advance()
		st.line = p.tok.line // the iterator is called from here
		st.rhs = p.exprList()
		st.hidden = p.reserve(4)
	}
	p.expect("do")
	st.bodies = []*blk{p.nested(true, st.locals...)}
	p.closing("end", "for", line)
	p.closeBlock()
	return st
}

func (p *parser) functionStm(line int) *stm {
	p.advance()
	name := p.nameTok()
	target := p.variable(name, line)
	method := false
	for p.op(".") || p.op(":") {
		sep := p.tok.text
		p.advance()
		field := p.nameTok()
		name += sep + field
		target = p.node(&exp{op: eIndex, a: target, b: p.constant(field, line), line: line})
		if sep == ":" {
			method = true
			break
		}
	}
	p.checkAssign(target)
	return &stm{op: sFunction, line: line, lhs: []*exp{target}, rhs: []*exp{p.funcBody(name, method, line)}}
}

func (p *parser) attribute(def attrib) attrib {
	if !p.accept("<") {
		return def
	}
	line := p.tok.line
	name := p.nameTok()
	p.expect(">")
	switch name {
	case "const":
		return attrConst
	case "close":
		return attrClose
	}
	if !p.failed() {
		p.fail(line, "unknown attribute '%s'", name)
	}
	return def
}

func (p *parser) localStm(line int) *stm {
	st := &stm{op: sLocal, line: line}
	def := p.attribute(attrNone)
	closing := 0
	for {
		name := p.nameTok()
		v := p.newLocal(name, p.attribute(def))
		if v.attr == attrClose {
			if closing++; closing > 1 {
				p.fail(p.last, "multiple to-be-closed variables in local list")
			}
		}
		st.locals = append(st.locals, v)
		if !p.accept(",") {
			break
		}
	}
	if p.accept("=") {
		st.rhs = p.exprList()
	}
	p.activate(st.locals...)
	return st
}

func (p *parser) globalAttribute(def attrib) attrib {
	a := p.attribute(def)
	if a == attrClose {
		p.fail(p.last, "global variables cannot be to-be-closed")
	}
	return a
}

func (p *parser) globalStm(line int) *stm {
	if p.accept("function") {
		name := p.nameTok()
		p.activate(&local{name: name, global: true})
		st := &stm{op: sGlobal, line: line, lhs: []*exp{p.variable(name, line)}}
		st.rhs = []*exp{p.funcBody(name, false, line)}
		return st
	}
	def := p.globalAttribute(attrNone)
	if p.accept("*") {
		p.activate(&local{name: "*", global: true, attr: def})
		return nil
	}
	var vars []*local
	for {
		name := p.nameTok()
		vars = append(vars, &local{name: name, global: true, attr: p.globalAttribute(def)})
		if !p.accept(",") {
			break
		}
	}
	var st *stm
	if p.accept("=") {
		st = &stm{op: sGlobal, line: line, rhs: p.exprList()}
	}
	p.activate(vars...)
	if st != nil {
		for _, v := range vars {
			st.lhs = append(st.lhs, p.variable(v.name, line))
		}
	}
	return st
}

func (p *parser) exprStm() *stm {
	line := p.tok.line
	e := p.suffixed()
	if !p.op("=") && !p.op(",") {
		if e.op != eCall && e.op != eMethod {
			p.unexpected("syntax error")
		}
		return &stm{op: sCall, line: line, conds: []*exp{e}}
	}
	st := &stm{op: sAssign, line: line, lhs: []*exp{e}}
	for p.accept(",") {
		st.lhs = append(st.lhs, p.suffixed())
	}
	for _, t := range st.lhs {
		switch t.op {
		case eLocal, eUpval, eGlobal, eIndex:
			p.checkAssign(t)
		default:
			p.unexpected("syntax error")
		}
	}
	p.expect("=")
	st.rhs = p.exprList()
	return st
}
