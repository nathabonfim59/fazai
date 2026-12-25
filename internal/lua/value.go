package lua

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
)

// cell holds a local variable that a closure captured.
type cell struct {
	v    Value
	mark uint32
}

// Function is a Lua or Go function.
type Function struct {
	name    string
	goFn    GoFunc
	builtin bool // may use the pooled Call and argument slices
	iter    iterKind
	proto   *proto
	cells   []*cell
	mark    uint32
}

// iterKind marks the iterators that generic for runs without calling them.
type iterKind uint8

const (
	iterNone iterKind = iota
	iterNext
	iterIpairs
)

// normalize turns Go numbers from the host into Lua ones and nil pointers into nil.
func normalize(v Value) Value {
	switch x := v.(type) {
	case nil, bool, int64, float64, string:
		return v
	case *Table:
		if x == nil {
			return nil
		}
		return v
	case *Function:
		if x == nil {
			return nil
		}
		return v
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case uint8:
		return int64(x)
	case uint32:
		return int64(x)
	case float32:
		return float64(x)
	case []byte:
		return string(x)
	}
	return v
}

func hashable(v Value) bool {
	return reflect.ValueOf(v).Comparable()
}

func typeName(v Value) string {
	switch v.(type) {
	case nil:
		return "nil"
	case bool:
		return "boolean"
	case int64, float64:
		return "number"
	case string:
		return "string"
	case *Table:
		return "table"
	case *Function:
		return "function"
	}
	return "userdata"
}

// kindName is typeName, or the __name of a table that has one.
func kindName(v Value) string {
	if t, ok := v.(*Table); ok && t.meta != nil {
		if n, ok := t.meta.getStr("__name").(string); ok {
			return clip(n, 100)
		}
	}
	return typeName(v)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n-3] + "..."
	}
	return s
}

func truthy(v Value) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	}
	return true
}

func formatFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case f != f:
		return "nan" // C shows a sign too, which depends on the processor
	}
	var buf [32]byte
	b := strconv.AppendFloat(buf[:0], f, 'g', 15, 64)
	if back, _ := strconv.ParseFloat(string(b), 64); back != f {
		b = strconv.AppendFloat(buf[:0], f, 'g', 17, 64)
	}
	for _, c := range b {
		if c != '-' && (c < '0' || c > '9') {
			return string(b)
		}
	}
	return string(append(b, '.', '0'))
}

// rawString is tostring without metamethods.
func rawString(v Value) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return formatFloat(x)
	case string:
		return x
	case *Table:
		return fmt.Sprintf("table: %p", x)
	case *Function:
		return fmt.Sprintf("function: %p", x)
	}
	return fmt.Sprintf("userdata: %T", v)
}

// concatString is the string a number or string has in a concatenation.
func concatString(v Value) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return formatFloat(x), true
	}
	return "", false
}

// floatToInt converts a float with an exact integer value.
func floatToInt(f float64) (int64, bool) {
	if f >= -0x1p63 && f < 0x1p63 {
		if i := int64(f); float64(i) == f {
			return i, true
		}
	}
	return 0, false
}

// toInt converts numbers, and strings that hold one, to an integer.
func toInt(v Value) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case float64:
		return floatToInt(x)
	case string:
		if n, ok := parseNumber(x); ok {
			return toInt(n)
		}
	}
	return 0, false
}

func toFloat(v Value) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case string:
		if n, ok := parseNumber(x); ok {
			return toFloat(n)
		}
	}
	return 0, false
}

// toNumber is the arithmetic coercion: numbers stay, strings are parsed.
func toNumber(v Value) (Value, bool) {
	switch x := v.(type) {
	case int64, float64:
		return v, true
	case string:
		return parseNumber(x)
	}
	return nil, false
}
