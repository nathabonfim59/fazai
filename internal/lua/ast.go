package lua

// expOp says what an expression node is.
type expOp uint8

const (
	eConst  expOp = iota // k, also nil, true and false
	eVararg              // v is set for a named vararg table
	eFunc                // fn
	eLocal               // v
	eUpval               // idx
	eGlobal              // k is the name
	eIndex               // a[b]
	eCall                // a(list...)
	eMethod              // a:k(list...)
	eBinary              // a bin b
	eUnary               // un a
	eAnd
	eOr
	eConcat // list[0] .. list[1] .. …
	eTable  // items
	eParen  // (a), which cuts a list to one value
)

type exp struct {
	op     expOp
	bin    op
	line   int
	depth  int // height of the tree, bounded so that running it can't overflow the Go stack
	size   int // nodes, for the step count
	a, b   *exp
	list   []*exp
	items  []tableItem
	k      Value
	v      *local
	idx    int
	fn     *funcDef
	global bool // an index of _ENV that stands for a global name
}

type tableItem struct {
	key *exp // nil for a positional item
	val *exp
}

func (e *exp) multi() bool { return e.op == eCall || e.op == eMethod || e.op == eVararg }

type stmOp uint8

const (
	sLocal     stmOp = iota // locals = rhs
	sAssign                 // lhs = rhs
	sCall                   // cond is the call
	sDo                     // body
	sWhile                  // cond, body
	sRepeat                 // body, whose until is set
	sIf                     // conds, bodies; one more body than conds with an else
	sNumFor                 // locals[0] = rhs[0..2], body
	sGenFor                 // locals = rhs, body
	sReturn                 // rhs
	sBreak                  //
	sGoto                   // label
	sGlobal                 // names = rhs, checked to be new
	sFunction               // lhs[0] = rhs[0]
	sLocalFunc              // locals[0] = rhs[0]
)

type stm struct {
	op     stmOp
	line   int
	locals []*local
	lhs    []*exp
	rhs    []*exp
	conds  []*exp
	bodies []*blk
	label  *label
	hidden int // first of the four slots a generic for keeps its state in
}

type blk struct {
	list   []*stm
	until  *exp
	labels []*label
}

type attrib uint8

const (
	attrNone attrib = iota
	attrConst
	attrClose
)

// local is a declared name: a local variable, or a global declaration, whose
// name is "*" for a collective one.
type local struct {
	name     string
	slot     int
	attr     attrib
	global   bool
	captured bool
}

type label struct {
	name  string
	line  int
	index int // of the statement that follows it
	nact  int // names in scope there
	used  bool
}

type upDesc struct {
	name      string
	fromLocal bool
	slot      int // in the enclosing function: a register or an upvalue
	v         *local
}

// funcDef is a parsed function.
type funcDef struct {
	name       string
	line       int // where it starts
	params     []*local
	vararg     bool
	varargName *local
	body       *blk
	nregs      int
	upvals     []upDesc
}
