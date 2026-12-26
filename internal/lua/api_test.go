package lua

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

var bg = context.Background()

func eval(t *testing.T, s *State, src string) []Value {
	t.Helper()
	rets, err := s.Call(bg, load(t, s, src))
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return rets
}

func evalError(t *testing.T, s *State, src string) *Error {
	t.Helper()
	_, err := s.Call(bg, load(t, s, src))
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("%s: got %v", src, err)
	}
	return e
}

func TestCallPassesValues(t *testing.T) {
	s := New(Options{})
	fn := load(t, s, `return ...`)
	tab := NewTable()
	got, err := s.Call(bg, fn, nil, true, 7, int64(8), 1.5, "x", tab, []byte("raw"), (*Table)(nil))
	want := []Value{nil, true, int64(7), int64(8), 1.5, "x", tab, "raw", nil}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := s.Call(bg, "not a function"); err == nil || !strings.Contains(err.Error(), "attempt to call a string value") {
		t.Fatal(err)
	}
	if got, err := s.Call(bg, load(t, s, `x = 1`)); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

func TestGlobals(t *testing.T) {
	s := New(Options{})
	s.SetGlobal("n", 3)
	if got := eval(t, s, `n = n + 1 return n`); got[0] != int64(4) || s.Global("n") != int64(4) || s.Global("nope") != nil {
		t.Fatal(got, s.Global("n"))
	}
	for _, name := range []string{"io", "load", "loadfile", "loadstring", "dofile", "debug", "package", "coroutine", "collectgarbage"} {
		if s.Global(name) != nil {
			t.Errorf("%s is there", name)
		}
	}
	for _, name := range []string{"execute", "exit", "getenv", "remove", "rename", "tmpname", "setlocale"} {
		if s.Global("os").(*Table).Get(name) != nil {
			t.Errorf("os.%s is there", name)
		}
	}
	if s.Global("string").(*Table).Get("dump") != nil {
		t.Error("string.dump is there")
	}
}

func TestGoFunctions(t *testing.T) {
	s := New(Options{})
	lib := NewTable()
	set := func(name string, f GoFunc) { _ = lib.Set(name, NewFunction(name, f)) }
	set("str", func(c *Call) ([]Value, error) { v, err := c.String(0); return []Value{v}, err })
	set("int", func(c *Call) ([]Value, error) { v, err := c.Int(1); return []Value{v}, err })
	set("tab", func(c *Call) ([]Value, error) { v, err := c.Table(0); return []Value{v}, err })
	set("fun", func(c *Call) ([]Value, error) { v, err := c.Function(0); return []Value{v}, err })
	set("fail", func(c *Call) ([]Value, error) { return nil, fmt.Errorf("wrapped: %w", errSample) })
	set("table_error", func(c *Call) ([]Value, error) { return nil, &Error{Value: lib} })
	set("map", func(c *Call) ([]Value, error) {
		var out []Value
		for _, v := range c.Args[1:] {
			r, err := c.Invoke(c.Args[0], v)
			if err != nil {
				return nil, err
			}
			out = append(out, r...)
		}
		return out, nil
	})
	set("give", func(c *Call) ([]Value, error) { return []Value{5, []byte("b"), float32(0.5)}, nil })
	s.SetGlobal("lib", lib)

	if got := eval(t, s, `return lib.str(12), lib.int(0, "7"), lib.int(0, 3.0), lib.tab(lib) == lib, lib.fun(print) == print`); !reflect.DeepEqual(got, []Value{"12", int64(7), int64(3), true, true}) {
		t.Error(got)
	}
	if got := eval(t, s, `return lib.map(function(x) return x, x * x end, 1, 2)`); !reflect.DeepEqual(got, []Value{int64(1), int64(1), int64(2), int64(4)}) {
		t.Error(got)
	}
	if got := eval(t, s, `return lib.give()`); !reflect.DeepEqual(got, []Value{int64(5), "b", 0.5}) {
		t.Error(got)
	}
	for src, want := range map[string]string{
		`lib.str()`:                       "test:1: bad argument #1 to 'str' (string expected, got no value)",
		`lib.str(nil)`:                    "test:1: bad argument #1 to 'str' (string expected, got nil)",
		`lib.str({})`:                     "test:1: bad argument #1 to 'str' (string expected, got table)",
		"\nlib.int(1, 2.5)":               "test:2: bad argument #2 to 'int' (number has no integer representation)",
		`lib.int(1, "x")`:                 "test:1: bad argument #2 to 'int' (number expected, got string)",
		`lib.tab(1)`:                      "test:1: bad argument #1 to 'tab' (table expected, got number)",
		`lib:fun()`:                       "test:1: calling 'fun' on bad self (function expected, got table)",
		`lib.fail()`:                      "test:1: wrapped: sample",
		`lib.table_error()`:               "(error object is a table value)",
		`lib.map(function(x) x() end, 1)`: "test:1: attempt to call a number value (local 'x')",
	} {
		if e := evalError(t, s, src); e.Error() != want {
			t.Errorf("%s:\n got %s\nwant %s", src, e, want)
		}
	}
	if e := evalError(t, s, `lib.fail()`); !errors.Is(e, errSample) || e.Fatal() {
		t.Error("the cause is lost")
	}
	if got := eval(t, s, `local ok, e = pcall(lib.table_error) return e == lib`); got[0] != true {
		t.Error(got)
	}
}

var errSample = errors.New("sample")

func TestCallIsOverAfterReturn(t *testing.T) {
	s := New(Options{})
	var kept *Call
	s.SetGlobal("f", NewFunction("f", func(c *Call) ([]Value, error) { kept = c; return nil, nil }))
	eval(t, s, `f("a", "b") local x = {1, 2, 3}`)
	if len(kept.Args) != 2 || kept.Args[1] != "b" {
		t.Error("the arguments changed", kept.Args)
	}
	if _, err := kept.Invoke(s.Global("print")); err == nil {
		t.Error("Invoke worked after the call")
	}
}

func TestContextReachesGoFunctions(t *testing.T) {
	type key struct{}
	s := New(Options{MaxSteps: 1000})
	ctx, cancel := context.WithCancel(context.WithValue(bg, key{}, "v"))
	defer cancel()
	s.SetGlobal("f", NewFunction("f", func(c *Call) ([]Value, error) {
		if c.Context().Value(key{}) != "v" {
			t.Error("another context")
		}
		cancel()
		return nil, c.Context().Err()
	}))
	// The function's own error could be caught, the cancelled context can't.
	if _, err := s.Call(ctx, load(t, s, `pcall(f) return 1`)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := s.Call(nil, load(t, s, `return 1`)); err != nil { //nolint:staticcheck // allowed
		t.Fatal(err)
	}
}

func TestInvokeSharesTheLimits(t *testing.T) {
	s := New(Options{MaxSteps: 100_000})
	swallowed := 0
	s.SetGlobal("quiet", NewFunction("quiet", func(c *Call) ([]Value, error) {
		_, err := c.Invoke(c.Arg(0))
		if err != nil {
			swallowed++
		}
		return nil, nil // hides the error, which must not help
	}))
	_, err := s.Call(bg, load(t, s, `while true do quiet(function() while true do end end) end`))
	if !errors.Is(err, ErrSteps) || swallowed != 1 {
		t.Fatal(err, swallowed)
	}
	// State.Call from inside a function goes on with the running limits too.
	s.SetGlobal("again", NewFunction("again", func(c *Call) ([]Value, error) { return s.Call(bg, c.Arg(0)) }))
	if _, err := s.Call(bg, load(t, s, `again(function() while true do end end)`)); !errors.Is(err, ErrSteps) {
		t.Fatal(err)
	}
	if got := eval(t, s, `return again(function() return 1, 2 end)`); len(got) != 2 {
		t.Fatal(got)
	}
}

func TestPanicInGoFunction(t *testing.T) {
	s := New(Options{})
	s.SetGlobal("f", NewFunction("f", func(*Call) ([]Value, error) { panic("oops") }))
	if e := evalError(t, s, `pcall(f)`); !strings.Contains(e.Error(), "internal error: oops") {
		t.Fatal(e)
	}
	if got := eval(t, s, `return 1`); got[0] != int64(1) {
		t.Fatal(got)
	}
}

func TestHostTablesCountAsMemory(t *testing.T) {
	s := New(Options{MaxMemory: 1 << 20})
	s.SetGlobal("big", NewFunction("big", func(*Call) ([]Value, error) {
		t := NewTable()
		for i := range 1000 {
			t.Append(strings.Repeat("x", 100) + fmt.Sprint(i))
		}
		return []Value{t}, nil
	}))
	eval(t, s, `for i = 1, 100 do local t = big() end`)
	if e := evalError(t, s, `local all = {} for i = 1, 100 do all[i] = big() end`); !errors.Is(e, ErrMemory) {
		t.Fatal(e)
	}
}

func TestTraceback(t *testing.T) {
	s := New(Options{})
	e := evalError(t, s, `local M = {}
function M.inner(x)
  return x.y.z
end
local function outer()
  local v = M.inner({})
  return v
end
table.sort({2, 1}, function() outer() end)
`)
	want := `stack traceback:
	test:3: in function 'M.inner'
	test:6: in function 'outer'
	test:9: in function <test:9>
	[Go]: in function 'table.sort'
	test:9: in main chunk`
	if e.Error() != "test:3: attempt to index a nil value (field 'y')" || e.Traceback != want {
		t.Fatalf("%s\n%s", e, e.Traceback)
	}
}

func TestErrorValues(t *testing.T) {
	s := New(Options{})
	e := evalError(t, s, `error({code = 5})`)
	if tab, ok := e.Value.(*Table); !ok || tab.Get("code") != int64(5) {
		t.Fatal(e.Value)
	}
	if e := evalError(t, s, `error(setmetatable({}, {__tostring = function() return "nice" end}))`); e.Error() != "nice" {
		t.Fatal(e)
	}
	if e := evalError(t, s, `error("plain", 0)`); e.Error() != "plain" {
		t.Fatal(e)
	}
	if e := evalError(t, s, `error(12)`); e.Error() != "12" {
		t.Fatal(e)
	}
	_, err := s.Load("chunk.lua", "x = = 1")
	if err == nil || err.Error() != "chunk.lua:1: unexpected symbol near '='" {
		t.Fatal(err)
	}
}

func TestPrintAndRequire(t *testing.T) {
	var lines, asked []string
	s := New(Options{
		Print: func(l string) { lines = append(lines, l) },
		Require: func(name string) (string, error) {
			asked = append(asked, name)
			switch name {
			case "lib.util":
				return `local name, path = ... return {name = name, path = path}`, nil
			case "none":
				return `loaded_none = true`, nil
			case "loop":
				return `return require("loop")`, nil
			case "bad":
				return `x = `, nil
			case "fails":
				return "\nerror('no luck')", nil
			}
			return "", errors.New("no such file")
		},
	})
	eval(t, s, `
		local a, b = require("lib.util"), require "lib.util"
		print(a == b, a.name, a.path)
		print(require("none"), loaded_none)
		print(require("string") == string)
		print()
		print(pcall(require, "loop"))
		print(pcall(require, "bad"))
		print(pcall(require, "fails"))
		print(pcall(require, "fails"))
		print(pcall(require, "gone"))`)
	want := []string{
		"true\tlib.util\tlib/util.lua",
		"true\ttrue",
		"true",
		"",
		"false\tloop.lua:1: loop in require of 'loop'",
		"false\terror loading module 'bad':\n\tbad.lua:1: unexpected symbol near <eof>",
		"false\tfails.lua:2: no luck",
		"false\tfails.lua:2: no luck",
		"false\tmodule 'gone' not found: no such file",
	}
	if fmt.Sprint(asked) != "[lib.util none loop bad fails fails gone]" {
		t.Error(asked)
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %q\nwant %q", lines, want)
	}
	if _, err := New(Options{}).Call(bg, load(t, s, `return 1`)); err != nil {
		t.Error(err)
	}
	if e := evalError(t, New(Options{}), `require("x")`); !strings.Contains(e.Error(), "require isn't available") {
		t.Error(e)
	}
}

func TestStatesAreSeparate(t *testing.T) {
	a, b := New(Options{}), New(Options{})
	eval(t, a, `getmetatable("").__index = {upper = function() return "hacked" end}
		string.lower = nil math.pi = 3 getmetatable("").__add = function() return "x" end`)
	if got := eval(t, a, `return ("x"):upper()`); got[0] != "hacked" {
		t.Error(got)
	}
	if got := eval(t, b, `return ("x"):upper(), string.lower("X"), math.pi > 3, pcall(function() return "x" + 1 end)`); got[0] != "X" || got[1] != "x" || got[2] != true || got[3] != false {
		t.Error(got)
	}
}

// Under -race, this shows that States share nothing they write to.
func TestStatesInParallel(t *testing.T) {
	src := `
		local t = {}
		for i = 1, 20000 do t[i % 100] = {i, "s" .. i, function() return i end} end
		for p, c in utf8.codes("añb") do t[p] = c end
		for i, v in ipairs({1, 2, 3}) do t[i] = v end
		table.sort(t) pcall(error, {}) require("m")
		return ("x"):rep(10)`
	for range 8 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			s := newTestState(Options{MaxMemory: 1 << 20})
			for range 5 {
				if _, err := s.Call(bg, load(t, s, src)); err != nil && !strings.Contains(err.Error(), "compare") {
					t.Error(err)
				}
			}
		})
	}
}

func TestTableAPI(t *testing.T) {
	tab := NewTable()
	for i := 1; i <= 5; i++ {
		tab.Append(i)
	}
	must := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	must(tab.Set("a", "x"))
	must(tab.Set(2.0, "two"))
	must(tab.Set(true, 1))
	if tab.Len() != 5 || tab.Get(2) != "two" || tab.Get(int64(2)) != "two" || tab.Get(1.0) != int64(1) || tab.Get(9) != nil {
		t.Error("wrong values")
	}
	if tab.Set(nil, 1) == nil || tab.Set(nan(), 1) == nil || tab.Set([]int{1}, 1) == nil {
		t.Error("a bad key was taken")
	}
	if tab.Get(nil) != nil || tab.Get(nan()) != nil || tab.Get([]int{1}) != nil {
		t.Error("a bad key was found")
	}
	var keys []Value
	for k, _, ok := tab.Next(nil); ok; k, _, ok = tab.Next(k) {
		keys = append(keys, k)
	}
	if want := []Value{int64(1), int64(2), int64(3), int64(4), int64(5), "a", true}; !reflect.DeepEqual(keys, want) {
		t.Error(keys)
	}
	if _, _, ok := tab.Next("nope"); ok {
		t.Error("Next went on from a missing key")
	}
	if _, _, ok := NewTable().Next(nil); ok {
		t.Error("an empty table has a pair")
	}
}

func nan() float64 { z := 0.0; return z / z }

// TestTableModel checks the table against a plain map through random changes.
func TestTableModel(t *testing.T) {
	for seed := range uint64(300) {
		var x xoshiro
		x.seed(seed, 1)
		tab, model := NewTable(), map[Value]Value{}
		for step := range 600 {
			var k Value
			switch r := x.next() % 10; {
			case r < 6:
				k = int64(x.next()%40) + 1
			case r < 8:
				k = fmt.Sprint("k", x.next()%30)
			case r < 9:
				k = float64(x.next()%20) + 0.5
			default:
				k = int64(x.next()%5) - 3
			}
			var v Value
			if x.next()%3 != 0 {
				v = int64(step)
			}
			if err := tab.Set(k, v); err != nil {
				t.Fatal(err)
			}
			if model[k] = v; v == nil {
				delete(model, k)
			}
			if n := tab.Len(); n != 0 && model[int64(n)] == nil || model[int64(n)+1] != nil {
				t.Fatalf("seed %d step %d: %d is no border", seed, step, n)
			}
		}
		seen := map[Value]Value{}
		for k, v, ok := tab.Next(nil); ok; k, v, ok = tab.Next(k) {
			if _, twice := seen[k]; twice {
				t.Fatalf("seed %d: %v twice", seed, k)
			}
			seen[k] = v
			_ = tab.Set(k, nil) // removing while going on is allowed
			_ = tab.Set(k, v)
		}
		if !reflect.DeepEqual(seen, model) {
			t.Fatalf("seed %d: got %v want %v", seed, seen, model)
		}
	}
}

func TestPairsOrder(t *testing.T) {
	src := `
		local t = {}
		for i = 1, 30 do t["k" .. i] = i end
		t.k3 = nil t.k5 = nil t.new = 0
		local out = {}
		for k in pairs(t) do out[#out + 1] = k end
		return table.concat(out, " ")`
	first := eval(t, New(Options{}), src)[0].(string)
	if !strings.HasPrefix(first, "k1 k2 k4 k6 k7") || !strings.HasSuffix(first, "k30 new") {
		t.Error(first)
	}
	for range 5 {
		if again := eval(t, New(Options{}), src)[0]; again != first {
			t.Error(again)
		}
	}
}
