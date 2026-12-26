package lua

import (
	"math"
	"math/bits"
)

var mathLib = []builtin{
	{"abs", mathAbs}, {"ceil", rounding(math.Ceil)}, {"floor", rounding(math.Floor)},
	{"sqrt", mathFn(math.Sqrt)}, {"exp", mathFn(math.Exp)},
	{"sin", mathFn(math.Sin)}, {"cos", mathFn(math.Cos)}, {"tan", mathFn(math.Tan)},
	{"asin", mathFn(math.Asin)}, {"acos", mathFn(math.Acos)}, {"atan", mathAtan},
	{"deg", mathFn(func(x float64) float64 { return x * (180 / math.Pi) })},
	{"rad", mathFn(func(x float64) float64 { return x * (math.Pi / 180) })},
	{"log", mathLog}, {"fmod", mathFmod}, {"modf", mathModf}, {"frexp", mathFrexp}, {"ldexp", mathLdexp},
	{"max", mathMax}, {"min", mathMin}, {"tointeger", mathTointeger}, {"type", mathType}, {"ult", mathUlt},
	{"random", mathRandom}, {"randomseed", mathRandomseed},
}

func mathConstants(t *Table) {
	_ = t.Set("pi", math.Pi)
	_ = t.Set("huge", math.Inf(1))
	_ = t.Set("maxinteger", int64(math.MaxInt64))
	_ = t.Set("mininteger", int64(math.MinInt64))
}

func mathFn(f func(float64) float64) GoFunc {
	return func(c *Call) ([]Value, error) {
		x, err := c.Float(0)
		if err != nil {
			return nil, err
		}
		return c.ret(f(x)), nil
	}
}

// intOrFloat gives whole numbers that fit as integers.
func intOrFloat(f float64) Value {
	if i, ok := floatToInt(f); ok {
		return i
	}
	return f
}

func rounding(f func(float64) float64) GoFunc {
	return func(c *Call) ([]Value, error) {
		n, err := c.number(0)
		if err != nil {
			return nil, err
		}
		if x, ok := n.(float64); ok {
			n = intOrFloat(f(x))
		}
		return c.ret(n), nil
	}
}

func mathAbs(c *Call) ([]Value, error) {
	n, err := c.number(0)
	if err != nil {
		return nil, err
	}
	switch x := n.(type) {
	case int64:
		if x < 0 {
			n = -x
		}
	case float64:
		n = math.Abs(x)
	}
	return c.ret(n), nil
}

func mathAtan(c *Call) ([]Value, error) {
	y, err := c.Float(0)
	if err != nil {
		return nil, err
	}
	x := 1.0
	if c.Arg(1) != nil {
		if x, err = c.Float(1); err != nil {
			return nil, err
		}
	}
	return c.ret(math.Atan2(y, x)), nil
}

func mathLog(c *Call) ([]Value, error) {
	x, err := c.Float(0)
	if err != nil {
		return nil, err
	}
	if c.Arg(1) == nil {
		return c.ret(math.Log(x)), nil
	}
	base, err := c.Float(1)
	if err != nil {
		return nil, err
	}
	switch base {
	case 2:
		return c.ret(math.Log2(x)), nil
	case 10:
		return c.ret(math.Log10(x)), nil
	}
	return c.ret(math.Log(x) / math.Log(base)), nil
}

func mathFmod(c *Call) ([]Value, error) {
	a, err := c.number(0)
	if err != nil {
		return nil, err
	}
	b, err := c.number(1)
	if err != nil {
		return nil, err
	}
	x, ok1 := a.(int64)
	y, ok2 := b.(int64)
	if ok1 && ok2 {
		if y == 0 {
			return nil, c.ArgError(1, "zero")
		}
		return c.ret(x % y), nil
	}
	fx, _ := numFloat(a)
	fy, _ := numFloat(b)
	return c.ret(math.Mod(fx, fy)), nil
}

func mathModf(c *Call) ([]Value, error) {
	n, err := c.number(0)
	if err != nil {
		return nil, err
	}
	x, ok := n.(float64)
	if !ok {
		return c.ret(n, 0.0), nil
	}
	if math.IsInf(x, 0) {
		return c.ret(x, 0.0), nil
	}
	whole := math.Trunc(x)
	return c.ret(intOrFloat(whole), x-whole), nil
}

func mathFrexp(c *Call) ([]Value, error) {
	x, err := c.Float(0)
	if err != nil {
		return nil, err
	}
	m, e := math.Frexp(x)
	return c.ret(m, int64(e)), nil
}

func mathLdexp(c *Call) ([]Value, error) {
	m, err := c.Float(0)
	if err != nil {
		return nil, err
	}
	e, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	return c.ret(math.Ldexp(m, int(max(-5000, min(5000, e))))), nil
}

func mathPick(c *Call, better func(a, b Value) bool) ([]Value, error) {
	if len(c.Args) == 0 {
		return nil, c.ArgError(0, "value expected")
	}
	var best Value
	for i := range c.Args {
		n, err := c.number(i)
		if err != nil {
			return nil, err
		}
		if i == 0 || better(n, best) {
			best = n
		}
	}
	return c.ret(best), nil
}

func mathMax(c *Call) ([]Value, error) {
	return mathPick(c, func(a, b Value) bool { less, _ := c.s.less(b, a, nil); return less })
}

func mathMin(c *Call) ([]Value, error) {
	return mathPick(c, func(a, b Value) bool { less, _ := c.s.less(a, b, nil); return less })
}

func mathTointeger(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	if n, ok := toInt(c.Args[0]); ok {
		return c.ret(n), nil
	}
	return c.ret(nil), nil
}

func mathType(c *Call) ([]Value, error) {
	if err := c.need(0); err != nil {
		return nil, err
	}
	switch c.Args[0].(type) {
	case int64:
		return c.ret("integer"), nil
	case float64:
		return c.ret("float"), nil
	}
	return c.ret(nil), nil
}

func mathUlt(c *Call) ([]Value, error) {
	a, err := c.Int(0)
	if err != nil {
		return nil, err
	}
	b, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	return c.ret(uint64(a) < uint64(b)), nil
}

// xoshiro is xoshiro256**, as in Lua, so a seed gives the same numbers there.
type xoshiro [4]uint64

func (x *xoshiro) seed(a, b uint64) {
	*x = xoshiro{a, 0xff, b, 0}
	for range 16 {
		x.next()
	}
}

func (x *xoshiro) next() uint64 {
	r := bits.RotateLeft64(x[1]*5, 7) * 9
	t := x[1] << 17
	x[2] ^= x[0]
	x[3] ^= x[1]
	x[1] ^= x[2]
	x[0] ^= x[3]
	x[2] ^= t
	x[3] = bits.RotateLeft64(x[3], 45)
	return r
}

// below projects r into [0, n].
func (x *xoshiro) below(r, n uint64) uint64 {
	mask := uint64(math.MaxUint64)
	if n != math.MaxUint64 {
		mask = 1<<bits.Len64(n) - 1
	}
	for r &= mask; r > n; r = x.next() & mask {
	}
	return r
}

func mathRandom(c *Call) ([]Value, error) {
	r := c.s.rng.next()
	lo, hi := int64(1), int64(0)
	var err error
	switch len(c.Args) {
	case 0:
		return c.ret(float64(r>>11) * 0x1p-53), nil
	case 1:
		if hi, err = c.Int(0); err != nil {
			return nil, err
		}
		if hi == 0 {
			return c.ret(int64(r)), nil
		}
	case 2:
		if lo, err = c.Int(0); err != nil {
			return nil, err
		}
		if hi, err = c.Int(1); err != nil {
			return nil, err
		}
	default:
		return nil, errf("wrong number of arguments")
	}
	if lo > hi {
		return nil, c.ArgError(0, "interval is empty")
	}
	return c.ret(int64(c.s.rng.below(r, uint64(hi)-uint64(lo)) + uint64(lo))), nil
}

func mathRandomseed(c *Call) ([]Value, error) {
	var a, b int64
	if len(c.Args) == 0 {
		a, b = int64(c.s.rng.next()), int64(c.s.rng.next())
	} else {
		n, err := c.number(0)
		if err != nil {
			return nil, err
		}
		if f, ok := n.(float64); ok {
			if i, ok := floatToInt(f); ok {
				a = i
			} else {
				a = int64(math.Float64bits(f))
			}
		} else {
			a = n.(int64)
		}
		if b, err = c.optInt(1, 0); err != nil {
			return nil, err
		}
	}
	c.s.rng.seed(uint64(a), uint64(b))
	return c.ret(a, b), nil
}
