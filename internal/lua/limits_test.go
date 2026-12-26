package lua

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// endless scripts never finish on their own. Each is a different way to hold on.
var endless = map[string]string{
	"while":          `while true do end`,
	"repeat":         `repeat until false`,
	"goto":           `::a:: goto a`,
	"goto continue":  `for i = 1, math.huge do goto c ::c:: end`,
	"numeric for":    `for i = 1, math.huge do end`,
	"float for":      `for i = 1.0, math.huge, 1e-9 do end`,
	"tail call":      `local function f() return f() end f()`,
	"tail __call":    `local t = setmetatable({}, {}) getmetatable(t).__call = function(self) return self() end t()`,
	"pcall loop":     `while true do pcall(error) end`,
	"pcall inside":   `local function f() while true do end end while true do pcall(f) end`,
	"xpcall handler": `while true do xpcall(error, function() while true do end end) end`,
	"pcall tree":     `local function f() pcall(f) pcall(f) end f()`,
	"error tree":     `local function f() local ok = pcall(f) ok = pcall(f) error("x") end f()`,
	"close":          `while true do local x <close> = setmetatable({}, {__close = function() end}) end`,
	"close loops":    `local x <close> = setmetatable({}, {__close = function() while true do end end}) error("x")`,
	"close catches":  `while true do pcall(function() local x <close> = setmetatable({}, {__close = function() error("again") end}) error("x") end) end`,
	"index function": `local t = setmetatable({}, {__index = function() while true do end end}) return t.x`,
	"index chain":    `local t = {} for i = 1, 1000 do t = setmetatable({}, {__index = t}) end while true do local _ = t.x end`,
	"newindex":       `local t = setmetatable({}, {__newindex = function(t, k, v) end}) while true do t.x = 1 end`,
	"iterator":       `for _ in function() return 1 end do end`,
	"pairs":          `local t = {1,2,3} while true do for k, v in pairs(t) do end end`,
	"pairs growing":  `local t = {1} for k, v in pairs(t) do t[k + 1] = 1 t[k] = nil end while true do end`,
	"next holes":     `local t = {} for i = 1, 1e5 do t[i] = 1 end for i = 1, 1e5 do t[i] = nil end while true do next(t) end`,
	"ipairs":         `for i in ipairs(setmetatable({}, {__index = function(t, i) return i end})) do end`,
	"rep":            `while true do local s = ("x"):rep(1e7) end`,
	"rep empty":      `while true do local s = (""):rep(1e9) end`,
	"concat op":      `local s = ("x"):rep(1e6) while true do local t = s .. s end`,
	"concat list":    `local t = {} for i = 1, 1e5 do t[i] = "x" end while true do table.concat(t, ",") end`,
	"concat fake":    `table.concat(setmetatable({}, {__index = function() return "" end}), "", 1, math.maxinteger)`,
	"format":         `local s = ("x"):rep(1e6) while true do local t = ("%s%q"):format(s, s) end`,
	"gsub":           `local s = ("x"):rep(1e6) while true do s:gsub("x", "y") end`,
	"gsub function":  `(("x"):rep(1e6)):gsub("x", function() while true do end end)`,
	"gsub no match":  `local s = ("x"):rep(1e6) while true do s:gsub("y", "z") end`,
	"backtracking":   `(("a"):rep(5000)):find((".-"):rep(20) .. "b")`,
	"greedy":         `(("a"):rep(1e5)):find((".*"):rep(8) .. "b")`,
	"big set":        `local p = "[" .. ("b"):rep(1e6) .. "]" (("a"):rep(1e6)):find(p)`,
	"balance":        `local s = ("("):rep(1e5) while true do s:find("%b()") end`,
	"backreference":  `local s = ("a"):rep(1e5) s:find("^(a*).*%1b")`,
	"gmatch":         `while true do for w in (("a "):rep(1000)):gmatch("%a") do end end`,
	"plain find":     `local s = ("a"):rep(1e7) while true do s:find("b", 1, true) end`,
	"sort":           `local t = {} for i = 1, 1e5 do t[i] = i end while true do table.sort(t) end`,
	"sort function":  `table.sort({3, 2, 1}, function() while true do end end)`,
	"sort caught":    `while true do pcall(table.sort, {3, 2, 1, 5, 4}, function() return true end) end`,
	"move":           `table.move({}, 1, math.maxinteger - 1, 2)`,
	"insert front":   `local t = {} for i = 1, 1e5 do t[i] = i end while true do table.insert(t, 1, 0) table.remove(t, 1) end`,
	"unpack":         `local t = {} t[1e5] = 1 while true do table.unpack(t, 1, 1e5) end`,
	"select":         `local function f(...) while true do local n = select(-1, ...) end end f(table.unpack({}, 1, 1e5))`,
	"tostring":       `while true do tostring({}) end`,
	"__tostring":     `tostring(setmetatable({}, {__tostring = function() while true do end end}))`,
	"compare":        `local a = ("x"):rep(1e7) local b = ("x"):rep(1e7) while true do local _ = a < b, a == b end`,
	"long key":       `local k = ("x"):rep(1e7) local t = {} while true do local _ = t[k] end`,
	"long number":    `local n = ("1"):rep(1e6) while true do local _ = tonumber(n), n + 1 end`,
	"utf8":           `local s = ("é"):rep(1e6) while true do utf8.len(s) end`,
	"date":           `while true do os.date(("%c"):rep(1000)) end`,
	"random":         `while true do math.random(0) end`,
	"close iterator": `for _ in function() return 1 end, nil, nil, setmetatable({}, {__close = function() while true do end end}) do end`,
	"and or":         `while true and 1 or 2 do local _ = 1 and 2 or 3 end`,
	"require":        `while true do pcall(require, "m") end`,
	"load loop":      `while true do local f = function(a) return function() return a end end f(1)() end`,
	"string upper":   `local s = ("x"):rep(1e7) while true do s:upper() end`,
	"length chain":   `local t = setmetatable({}, {__len = function(t) return #t end}) while true do pcall(function() return #t end) end`,
	"concat meta":    `local t = setmetatable({}, {__concat = function(a, b) return a end}) while true do local _ = t .. "x" .. "y" end`,
	"big constant":   `local s <const> = "` + strings.Repeat("k", 1<<19) + `" local t = {} while true do local _ = t[s], s == s end`,
}

func newTestState(o Options) *State {
	o.Require = func(string) (string, error) { return "return {}", nil }
	return New(o)
}

func load(t testing.TB, s *State, src string) *Function {
	t.Helper()
	fn, err := s.Load("test", src)
	if err != nil {
		t.Fatal(err)
	}
	return fn
}

func TestStepLimitStopsEverything(t *testing.T) {
	for name, src := range endless {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newTestState(Options{MaxSteps: 500_000})
			fn := load(t, s, src)
			start := time.Now()
			_, err := s.Call(context.Background(), fn)
			var e *Error
			if !errors.Is(err, ErrSteps) && !errors.Is(err, ErrMemory) || !errors.As(err, &e) || !e.Fatal() {
				t.Fatalf("got %v", err)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %v", d)
			}
			// The State is as good as new.
			rets, err := s.Call(context.Background(), load(t, s, `return pcall(function() return 7 end)`))
			if err != nil || len(rets) != 2 || rets[1] != int64(7) {
				t.Errorf("afterwards: %v, %v", rets, err)
			}
		})
	}
}

func TestCancelStopsEverything(t *testing.T) {
	for name, src := range endless {
		t.Run(name, func(t *testing.T) {
			s := newTestState(Options{MaxSteps: 1 << 60})
			fn := load(t, s, src)
			ctx, cancel := context.WithCancel(context.Background())
			var at time.Time
			time.AfterFunc(20*time.Millisecond, func() { at = time.Now(); cancel() })
			_, err := s.Call(ctx, fn)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v", err)
			}
			if d := time.Since(at); d > 300*time.Millisecond {
				t.Errorf("stopped %v after the cancel", d)
			}
		})
	}
}

// hoarders fill memory in different ways.
var hoarders = map[string]string{
	"table":           `local t = {} for i = 1, math.huge do t[i] = i end`,
	"fields":          `local t = {} for i = 1, math.huge do t["k" .. i] = true end`,
	"float keys":      `local t = {} for i = 1, math.huge do t[i + 0.5] = true end`,
	"doubling":        `local s = "x" while true do s = s .. s end`,
	"strings":         `local t = {} while true do t[#t + 1] = ("x"):rep(1e5) .. #t end`,
	"rep":             `return ("x"):rep(1e12)`,
	"rep sep":         `return ("x"):rep(1e6, ("y"):rep(1e6))`,
	"closures":        `local f while true do local g = f f = function() return g end end`,
	"nested tables":   `local t = {} while true do t = {t} end`,
	"caught":          `local t = {} while true do pcall(function() while true do t[#t + 1] = {} end end) end`,
	"varargs":         `local function f(...) return f(1, 2, 3, 4, 5, 6, 7, 8, ...) end f()`,
	"pack":            `local t = {} while true do t[#t + 1] = table.pack(table.unpack({}, 1, 1e5)) end`,
	"create":          `table.create(1e9)`,
	"create hash":     `table.create(0, 1e9)`,
	"gsub":            `(("x"):rep(1e6)):gsub("x", ("y"):rep(1e6))`,
	"gsub closures":   `(("x"):rep(1e6)):gsub("x", function() return ("y"):rep(1e4) end)`,
	"concat":          `local t = {} for i = 1, 1e4 do t[i] = ("x"):rep(100) end table.concat(t, ("y"):rep(1e6))`,
	"format":          `local s = ("x"):rep(1e7) return ("%s"):rep(20):format(s,s,s,s,s,s,s,s,s,s,s,s,s,s,s,s,s,s,s,s)`,
	"temporaries":     `local function f(n) return ("x"):rep(1e6) .. n .. f(n + 1) end f(1)`,
	"temporary args":  `local function f(n) return select("#", ("x"):rep(1e6) .. n, f(n + 1)) end f(1)`,
	"temporary table": `local function f(n) return {("x"):rep(1e6) .. n, f(n + 1)} end f(1)`,
	"temporary index": `local function f(n) return ({("x"):rep(1e6) .. n})[f(n + 1)] end f(1)`,
	"temporary for":   `local function f(n) for i = ("x"):rep(1e6) .. n, f(n + 1) do end end f(1)`,
	"temporary eq":    `local function f(n) return ("x"):rep(1e6) .. n == f(n + 1) end f(1)`,
	"small pieces":    `local t = {} while true do local s = ("x"):rep(5e6) .. #t t[#t + 1] = s:sub(1, 200) t[#t + 1] = s end`,
	"long errors":     `local t = {} while true do local _, e = pcall(error, ("x"):rep(1e5) .. #t) t[#t + 1] = e end`,
	"globals":         `for i = 1, math.huge do _G["v" .. i] = i end`,
	"upper":           `local t = {} local s = ("x"):rep(1e6) while true do t[#t + 1] = s:upper() end`,
	"captures":        `local t = {} local s = ("x"):rep(1e6) while true do t[#t + 1] = s:match("(.+)x") end`,
	"utf8":            `return utf8.codepoint(("x"):rep(2e7), 1, -1)`,
	"unpack fake":     `table.unpack(setmetatable({}, {__index = function(_, i) return ("x"):rep(1e6) .. i end}), 1, 1e5)`,
	"print":           `local t = setmetatable({}, {__tostring = function() return ("x"):rep(1e6) end}) print(table.unpack(setmetatable({}, {__index = function() return t end}), 1, 1000))`,
	"many captures":   `local s = ("x"):rep(6e6) s:match(("("):rep(20) .. ".*" .. (")"):rep(20) .. "x")`,
	"closing errors":  `local function f() local x <close> = setmetatable({}, {__close = function(_, e) e = nil f() end}) error(("x"):rep(1e6)) end f()`,
	"iterators":       `local t = {} while true do t[#t + 1] = ("x"):rep(1e5):upper():gmatch("x") end`,
	"queue":           `local q, n = {}, 0 while true do n = n + 1 q[n] = {} if n % 2 == 0 then q[n // 2] = nil end end`,
}

func TestMemoryLimit(t *testing.T) {
	for name, src := range hoarders {
		t.Run(name, func(t *testing.T) {
			const limit = 32 << 20
			s := New(Options{MaxMemory: limit})
			fn := load(t, s, src)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			peak := make(chan uint64)
			stop := make(chan struct{})
			go func() {
				var most uint64
				for {
					select {
					case <-stop:
						peak <- most
						return
					case <-time.After(2 * time.Millisecond):
						runtime.ReadMemStats(&after)
						most = max(most, after.HeapInuse)
					}
				}
			}()
			_, err := s.Call(context.Background(), fn)
			close(stop)
			most := <-peak
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("got %v", err)
			}
			if !e.Fatal() && !strings.Contains(e.Error(), "stack overflow") {
				t.Fatalf("got %v", err)
			}
			// Garbage waits for the collector, so the heap can be a few times the limit.
			if grown := int64(most) - int64(before.HeapInuse); grown > 6*limit {
				t.Errorf("the heap grew by %d MiB", grown>>20)
			}
		})
	}
}

func TestMemoryIsLiveNotTotal(t *testing.T) {
	s := New(Options{MaxMemory: 8 << 20})
	src := `
		local keep = {}
		for i = 1, 2000 do
			local s = ("x"):rep(1e5) .. i  -- 200 MB in all
			keep[i % 10] = s
		end
		local t = {}
		for i = 1, 3e5 do t[i % 100] = {i, tostring(i)} end
		local q, first, last = {}, 1, 0
		for i = 1, 3e5 do
			last = last + 1 q[last] = i
			if last - first > 50 then q[first] = nil first = first + 1 end
		end
		return "ok"`
	for range 3 {
		rets, err := s.Call(context.Background(), load(t, s, src))
		if err != nil || rets[0] != "ok" {
			t.Fatal(rets, err)
		}
	}
}

func TestLimitErrorsPassEveryHandler(t *testing.T) {
	src := `
		local caught = false
		local mt = {__close = function() caught = true end}
		done = function() return caught end
		local x <close> = setmetatable({}, mt)
		pcall(function()
			local y <close> = setmetatable({}, mt)
			xpcall(function() while true do end end, function() caught = true end)
			caught = true
		end)
		caught = true`
	s := New(Options{MaxSteps: 100_000})
	if _, err := s.Call(context.Background(), load(t, s, src)); !errors.Is(err, ErrSteps) {
		t.Fatal(err)
	}
	rets, err := s.Call(context.Background(), s.Global("done"))
	if err != nil || rets[0] != false {
		t.Fatal("the script went on after the limit", rets, err)
	}
}

func TestDeepRecursion(t *testing.T) {
	for name, src := range map[string]string{
		"plain":     `local function f() return 1 + f() end f()`,
		"index":     `local t = setmetatable({}, {}) getmetatable(t).__index = function(t, k) return t[k .. "x"] end return t.x`,
		"tostring":  `local t = setmetatable({}, {}) getmetatable(t).__tostring = function(t) return tostring(t) end tostring(t)`,
		"pcall":     `local function f() local ok, e = pcall(f) if not ok then error(e, 0) end end f()`,
		"gsub":      `local function f() return ("x"):gsub("x", f) end f()`,
		"sort":      `local function f() table.sort({1, 2, 3}, f) end f()`,
		"close":     `local function f() local x <close> = setmetatable({}, {__close = f}) end f()`,
		"iterator":  `local function f() for _ in f do end end f()`,
		"call":      `local t = setmetatable({}, {}) getmetatable(t).__call = function(t) t() end t()`,
		"operators": `local mt = {} local t = setmetatable({}, mt) mt.__add = function(a, b) return a + b .. 1 end return t + t`,
		"eq":        `local mt = {} mt.__eq = function(a, b) return not (a == b) end return setmetatable({}, mt) == setmetatable({}, mt)`,
		"require":   `return require("self")`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, depth := range []int{0, 5000} {
				s := New(Options{MaxDepth: depth, Require: func(string) (string, error) { return `return require("self" .. ...)`, nil }})
				_, err := s.Call(context.Background(), load(t, s, src))
				if err == nil || !strings.Contains(err.Error(), "stack overflow") {
					t.Fatalf("got %.200v", err)
				}
			}
		})
	}
	// Unlike the other limits, this is an ordinary error, as in Lua.
	s := New(Options{})
	rets, err := s.Call(context.Background(), load(t, s, `local function f() return 1 + f() end return pcall(f)`))
	if err != nil || rets[0] != false {
		t.Fatal(rets, err)
	}
}

func TestDeepSource(t *testing.T) {
	r := strings.Repeat
	const n = 100_000
	for name, src := range map[string]string{
		"parentheses": "return " + r("(", n) + "1" + r(")", n),
		"tables":      "return " + r("{", n) + r("}", n),
		"unary":       "return " + r("- ", n) + "1",
		"not":         "return " + r("not ", n) + "1",
		"power":       "return 1" + r("^1", n),
		"concat":      "return 1" + r("..1", n),
		"add":         "return 1" + r("+1", n),
		"and":         "return x" + r(" and x", n),
		"fields":      "return x" + r(".x", n),
		"indexes":     "return " + r("x[", n) + "1" + r("]", n),
		"calls":       "x" + r("()", n),
		"methods":     "x" + r(":x()", n),
		"arguments":   r("x(", n) + r(")", n),
		"functions":   r("function f() ", n) + r("end ", n),
		"lambdas":     "return " + r("function() return ", n) + r("end ", n),
		"blocks":      r("do ", n) + r("end ", n),
		"ifs":         r("if x then ", n) + r("end ", n),
		"elses":       r("if x then else ", n) + r("end ", n),
		"loops":       r("while x do ", n) + r("end ", n),
		"repeats":     r("repeat ", n) + r("until x ", n),
		"labels":      r("::a", 1) + "::" + r("::b::", n),
		"unclosed":    "return " + r("{[", n),
		"locals":      "local a" + r(",a", n),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := New(Options{}).Load("deep", src); err == nil {
				t.Fatal("it loaded")
			} else if len(err.Error()) > 300 {
				t.Fatalf("a message of %d bytes", len(err.Error()))
			}
		})
	}
	for name, src := range map[string]string{
		"elseifs":    "if x then " + r("elseif x then ", n/2) + "end",
		"statements": r("x=1 ", n),
		"items":      "return {" + r("1,", n) + "}",
		"fields":     "return {" + r("a=1,", n) + "}",
		"digits":     "return " + r("9", 5*n),
		"hex":        "return 0x" + r("f", 5*n) + "p" + r("9", n),
		"fraction":   "return 0." + r("0", 5*n) + "1e" + r("9", n),
		"string":     "return '" + r("\\65", n) + "'",
		"comments":   r("--[[x]]", n),
		"arguments":  "return type(" + r("1,", n) + "1)",
		"adds":       "return 1" + r("+1", 900),
	} {
		t.Run(name, func(t *testing.T) {
			s := New(Options{})
			if _, err := s.Call(context.Background(), load(t, s, src)); err != nil {
				t.Fatalf("%.300v", err)
			}
		})
	}
	if _, err := New(Options{}).Load("big", r(" ", maxSource+1)); err == nil {
		t.Fatal("a huge source loaded")
	}
}

// The tallest expressions in the deepest recursion still fit the Go stack.
func TestDeepRecursionThroughTallCode(t *testing.T) {
	r := strings.Repeat
	for name, src := range map[string]string{
		"operators":  "function f() return f()" + r("+1", 990) + " end f()",
		"conditions": "function f() if f()" + r(" and x", 990) + " then end end f()",
		"indexes":    "function f() return f()" + r(".x", 990) + " end f()",
		"blocks": "function f() " + r("do local x <close> = nil ", 95) + "for i = 1, 1 do while true do repeat f()" + r(" .x", 800) + " = 1 until true end end " +
			r("end ", 95) + " end f()",
		"handlers": "function f() pcall(f)" + r(".x", 900) + " = 1 end f()",
	} {
		t.Run(name, func(t *testing.T) {
			s := New(Options{MaxDepth: maxDepth})
			_, err := s.Call(context.Background(), load(t, s, src))
			if err == nil {
				t.Fatal("it ended")
			}
			checkFuzzError(t, err)
		})
	}
}

func TestDeadline(t *testing.T) {
	s := New(Options{MaxSteps: 1 << 60})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err := s.Call(ctx, load(t, s, `while true do end`))
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "ran out of time") {
		t.Fatal(err)
	}
	// An expired context doesn't run anything.
	if _, err := s.Call(ctx, load(t, s, `ran = true`)); err == nil || s.Global("ran") != nil {
		t.Fatal(err, s.Global("ran"))
	}
}

func BenchmarkLoop(b *testing.B) {
	benchmark(b, fmt.Sprintf(`local x = 0 for i = 1, %d do x = x + i %% 7 end`, 1_000_000))
}

func BenchmarkFib(b *testing.B) {
	benchmark(b, `local function fib(n) if n < 2 then return n end return fib(n - 1) + fib(n - 2) end fib(24)`)
}

func BenchmarkTables(b *testing.B) {
	benchmark(b, `local t = {} for i = 1, 1e5 do t[i] = {x = i} end local n = 0 for _, v in ipairs(t) do n = n + v.x end`)
}

func benchmark(b *testing.B, src string) {
	s := New(Options{MaxSteps: 1 << 60})
	fn := load(b, s, src)
	for b.Loop() {
		if _, err := s.Call(context.Background(), fn); err != nil {
			b.Fatal(err)
		}
	}
}
