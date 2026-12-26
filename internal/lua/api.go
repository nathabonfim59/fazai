// Package lua runs a subset of Lua 5.5 in pure Go, for plugins that fazai
// doesn't trust: every script runs within limits on steps, memory and depth,
// and sees nothing of the computer except what the host gives it.
//
// Source text becomes a tree (lexer, parser), and the tree becomes Go closures
// (compile) that work on a stack of values the State owns.
package lua

import "context"

// Value is nil, bool, int64, float64, string, *Table or *Function. Other Go
// integers and []byte are converted on the way in; anything else is carried
// along as an opaque "userdata".
type Value = any

// GoFunc is a Go function that Lua can call. A returned error becomes a Lua
// error, with the caller's position in front unless it is an *Error.
type GoFunc func(c *Call) ([]Value, error)

// NewFunction wraps f. The name appears in tracebacks and argument errors.
func NewFunction(name string, f GoFunc) *Function { return &Function{name: name, goFn: f} }

// Call is one call of a GoFunc. It is over when the GoFunc returns.
type Call struct {
	Args []Value

	s    *State
	ctx  context.Context
	fn   *Function
	site *site // where the call is; nil when Go made it
	buf  []Value
	over bool
}

// Context is the one given to State.Call.
func (c *Call) Context() context.Context {
	if c.ctx == nil {
		return context.Background()
	}
	return c.ctx
}

// Arg returns argument i, counted from 0, or nil past the end.
func (c *Call) Arg(i int) Value {
	if i < 0 || i >= len(c.Args) {
		return nil
	}
	return c.Args[i]
}

// String returns argument i as a string; numbers are converted.
func (c *Call) String(i int) (string, error) {
	v := c.Arg(i)
	if s, ok := concatString(v); ok {
		return s, nil
	}
	return "", c.typeError(i, "string")
}

// Int returns argument i as an integer; floats and strings are converted if
// they hold one.
func (c *Call) Int(i int) (int64, error) {
	v := c.Arg(i)
	if n, ok := v.(int64); ok {
		return n, nil
	}
	if n, ok := toInt(v); ok {
		return n, nil
	}
	if _, ok := toNumber(v); ok {
		return 0, c.ArgError(i, "number has no integer representation")
	}
	return 0, c.typeError(i, "number")
}

// Float returns argument i as a float; integers and strings are converted.
func (c *Call) Float(i int) (float64, error) {
	if f, ok := toFloat(c.Arg(i)); ok {
		return f, nil
	}
	return 0, c.typeError(i, "number")
}

// Table returns argument i, which must be a table.
func (c *Call) Table(i int) (*Table, error) {
	if t, ok := c.Arg(i).(*Table); ok && t != nil {
		return t, nil
	}
	return nil, c.typeError(i, "table")
}

// Function returns argument i, which must be a function.
func (c *Call) Function(i int) (*Function, error) {
	if f, ok := c.Arg(i).(*Function); ok && f != nil {
		return f, nil
	}
	return nil, c.typeError(i, "function")
}

func (c *Call) typeError(i int, want string) error {
	got := "no value"
	if i < len(c.Args) {
		got = kindName(c.Args[i])
	}
	return c.ArgError(i, want+" expected, got "+got)
}

// ArgError is "bad argument #1 to 'name' (msg)" for argument i, counted from 0.
func (c *Call) ArgError(i int, msg string) error {
	name := c.fn.name
	if c.site != nil && c.site.name != "" {
		name = c.site.name
		if c.site.method {
			if i == 0 {
				return errf("calling '%s' on bad self (%s)", name, msg)
			}
			i--
		}
	}
	return errf("bad argument #%d to '%s' (%s)", i+1, name, msg)
}

// Invoke calls a Lua value within the same limits.
func (c *Call) Invoke(fn Value, args ...Value) ([]Value, error) {
	if c.over {
		return nil, errf("the call of '%s' is over", c.fn.name)
	}
	return c.s.invoke(fn, args)
}
