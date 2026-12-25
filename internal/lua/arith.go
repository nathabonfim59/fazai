package lua

import "math"

type op uint8

const (
	opAdd op = iota
	opSub
	opMul
	opMod
	opPow
	opDiv
	opIDiv
	opBand
	opBor
	opBxor
	opShl
	opShr
	opUnm
	opBnot
	opEq
	opNe
	opLt
	opLe
	opGt
	opGe
	opConcat
	opAnd
	opOr
	opNot
	opLen
)

var opEvents = [...]string{
	opAdd: "__add", opSub: "__sub", opMul: "__mul", opMod: "__mod", opPow: "__pow", opDiv: "__div",
	opIDiv: "__idiv", opBand: "__band", opBor: "__bor", opBxor: "__bxor", opShl: "__shl", opShr: "__shr",
	opUnm: "__unm", opBnot: "__bnot",
}

// binSite is the place of an operator with what its operands are called.
type binSite struct {
	site
	l, r site // only name and kind are used
}

func floorDiv(a, b int64) int64 {
	q := a / b // MinInt64 / -1 wraps, as in Lua
	if a%b != 0 && (a^b) < 0 {
		q--
	}
	return q
}

func floorMod(a, b int64) int64 {
	m := a % b
	if m != 0 && (m^b) < 0 {
		m += b
	}
	return m
}

func floatMod(a, b float64) float64 {
	m := math.Mod(a, b)
	if m > 0 && b < 0 || m < 0 && b > 0 { // m*b could underflow
		m += b
	}
	return m
}

func power(a, b float64) float64 {
	if b == 2 {
		return a * a
	}
	return math.Pow(a, b)
}

func shiftLeft(a, n int64) int64 {
	switch {
	case n <= -64 || n >= 64:
		return 0
	case n >= 0:
		return int64(uint64(a) << uint(n))
	}
	return int64(uint64(a) >> uint(-n))
}

func isBitwise(o op) bool { return o >= opBand && o <= opShr || o == opBnot }

// intArith does the integer operators; ok is false for / and ^, and for a zero divisor.
func intArith(o op, a, b int64) (int64, bool) {
	switch o {
	case opAdd:
		return a + b, true
	case opSub:
		return a - b, true
	case opMul:
		return a * b, true
	case opMod:
		if b == 0 {
			return 0, false
		}
		return floorMod(a, b), true
	case opIDiv:
		if b == 0 {
			return 0, false
		}
		return floorDiv(a, b), true
	case opUnm:
		return -a, true
	case opBand:
		return a & b, true
	case opBor:
		return a | b, true
	case opBxor:
		return a ^ b, true
	case opShl:
		return shiftLeft(a, b), true
	case opShr:
		if b == math.MinInt64 {
			return 0, true
		}
		return shiftLeft(a, -b), true
	case opBnot:
		return ^a, true
	}
	return 0, false
}

func floatArith(o op, a, b float64) float64 {
	switch o {
	case opAdd:
		return a + b
	case opSub:
		return a - b
	case opMul:
		return a * b
	case opMod:
		return floatMod(a, b)
	case opPow:
		return power(a, b)
	case opDiv:
		return a / b
	case opIDiv:
		return math.Floor(a / b)
	}
	return -a // opUnm
}

// numArith works on two numbers. ok is false when the operator can't.
func numArith(o op, a, b Value) (Value, bool) {
	x, xi := a.(int64)
	y, yi := b.(int64)
	if xi && yi && o != opDiv && o != opPow {
		r, ok := intArith(o, x, y)
		return r, ok
	}
	if isBitwise(o) {
		if x, ok := bitInt(a); ok {
			if y, ok := bitInt(b); ok {
				r, ok := intArith(o, x, y)
				return r, ok
			}
		}
		return nil, false
	}
	fx, ok := numFloat(a)
	if !ok {
		return nil, false
	}
	fy, ok := numFloat(b)
	if !ok {
		return nil, false
	}
	return floatArith(o, fx, fy), true
}

func numFloat(v Value) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func bitInt(v Value) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case float64:
		return floatToInt(x)
	}
	return 0, false
}

// arith does any arithmetic or bitwise operator. Unary ones pass a twice.
func (s *State) arith(o op, a, b Value, st *binSite) (Value, error) {
	if r, ok := numArith(o, a, b); ok {
		return r, nil
	}
	event := opEvents[o]
	if mm := s.binaryMeta(a, b, event); mm != nil {
		return s.meta1(&st.site, event, mm, a, b)
	}
	_, as := a.(string)
	_, bs := b.(string)
	if (as || bs) && !isBitwise(o) {
		if err := s.workOn(a, b); err != nil {
			return nil, err
		}
		x, xok := toNumber(a)
		y, yok := toNumber(b)
		if !xok || !yok {
			return nil, s.fail(&st.site, "attempt to %s a '%s' with a '%s'", opEvents[o][2:], kindName(a), kindName(b))
		}
		if r, ok := numArith(o, x, y); ok {
			return r, nil
		}
		a, b = x, y
	}
	return nil, s.arithError(o, a, b, st)
}

func (s *State) arithError(o op, a, b Value, st *binSite) error {
	bad, where := a, &st.l
	if _, ok := numFloat(a); ok {
		bad, where = b, &st.r
	}
	if _, ok := numFloat(bad); !ok {
		what := "perform arithmetic on"
		if isBitwise(o) {
			what = "perform bitwise operation on"
		}
		return s.fail(&st.site, "attempt to %s a %s value%s", what, kindName(bad), where.describe())
	}
	switch o {
	case opMod:
		return s.fail(&st.site, "attempt to perform 'n%%0'")
	case opIDiv:
		return s.fail(&st.site, "attempt to divide by zero")
	}
	where = &st.l
	if _, ok := bitInt(a); ok {
		where = &st.r
	}
	return s.fail(&st.site, "number%s has no integer representation", where.describe())
}

// workOn spends steps for reading long strings.
func (s *State) workOn(a, b Value) error {
	n := 0
	if x, ok := a.(string); ok {
		n += len(x)
	}
	if x, ok := b.(string); ok {
		n += len(x)
	}
	if n < longString {
		return nil
	}
	return s.work(n)
}

// intLess and friends compare an integer with a float exactly.
func intLessFloat(i int64, f float64) bool {
	if f >= 0x1p63 {
		return true
	}
	if f > -0x1p63 {
		return i < int64(math.Ceil(f))
	}
	return false // also NaN
}

func intLeFloat(i int64, f float64) bool {
	if f >= 0x1p63 {
		return true
	}
	if f >= -0x1p63 {
		return i <= int64(math.Floor(f))
	}
	return false
}

func floatLessInt(f float64, i int64) bool { return f == f && !intLeFloat(i, f) }
func floatLeInt(f float64, i int64) bool   { return f == f && !intLessFloat(i, f) }

func (s *State) less(a, b Value, st *site) (bool, error) {
	switch x := a.(type) {
	case int64:
		switch y := b.(type) {
		case int64:
			return x < y, nil
		case float64:
			return intLessFloat(x, y), nil
		}
	case float64:
		switch y := b.(type) {
		case float64:
			return x < y, nil
		case int64:
			return floatLessInt(x, y), nil
		}
	case string:
		if y, ok := b.(string); ok {
			err := s.workOn(a, b)
			return x < y, err
		}
	}
	return s.compareMeta(a, b, "__lt", st)
}

func (s *State) lessEq(a, b Value, st *site) (bool, error) {
	switch x := a.(type) {
	case int64:
		switch y := b.(type) {
		case int64:
			return x <= y, nil
		case float64:
			return intLeFloat(x, y), nil
		}
	case float64:
		switch y := b.(type) {
		case float64:
			return x <= y, nil
		case int64:
			return floatLeInt(x, y), nil
		}
	case string:
		if y, ok := b.(string); ok {
			err := s.workOn(a, b)
			return x <= y, err
		}
	}
	return s.compareMeta(a, b, "__le", st)
}

func (s *State) compareMeta(a, b Value, event string, st *site) (bool, error) {
	if mm := s.binaryMeta(a, b, event); mm != nil {
		v, err := s.meta1(st, event, mm, a, b)
		return truthy(v), err
	}
	x, y := kindName(a), kindName(b)
	if x == y {
		return false, s.fail(st, "attempt to compare two %s values", x)
	}
	return false, s.fail(st, "attempt to compare %s with %s", x, y)
}

// rawEqual is == without metamethods.
func rawEqual(a, b Value) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case int64:
		switch y := b.(type) {
		case int64:
			return x == y
		case float64:
			i, ok := floatToInt(y)
			return ok && i == x
		}
		return false
	case float64:
		switch y := b.(type) {
		case float64:
			return x == y
		case int64:
			i, ok := floatToInt(x)
			return ok && i == y
		}
		return false
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case *Table:
		y, ok := b.(*Table)
		return ok && x == y
	case *Function:
		y, ok := b.(*Function)
		return ok && x == y
	}
	return hashable(a) && hashable(b) && a == b
}

func (s *State) equal(a, b Value, st *site) (bool, error) {
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		if !ok || len(x) != len(y) {
			return false, nil
		}
		err := s.workOn(a, b)
		return x == y, err
	case *Table:
		y, ok := b.(*Table)
		if !ok || x == y {
			return ok, nil
		}
		if x.meta == nil && y.meta == nil {
			return false, nil
		}
		mm := s.binaryMeta(a, b, "__eq")
		if mm == nil {
			return false, nil
		}
		v, err := s.meta1(st, "__eq", mm, a, b)
		return truthy(v), err
	}
	return rawEqual(a, b), nil
}
