package lua

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const oracle = "lua5.5"

// newOracleState is a State with what the comparison scripts need on top.
func newOracleState(out *bytes.Buffer) *State {
	s := New(Options{Print: func(line string) { out.WriteString(line + "\n") }})
	s.SetGlobal("load", NewFunction("load", func(c *Call) ([]Value, error) {
		src, err := c.String(0)
		if err != nil {
			return nil, err
		}
		chunk, _ := c.Arg(1).(string)
		fn, err := s.Load(strings.TrimPrefix(chunk, "="), src)
		if err != nil {
			return []Value{nil, err.Error()}, nil
		}
		return []Value{fn}, nil
	}))
	return s
}

var addresses = regexp.MustCompile(`(table|function): (builtin: )?0x[0-9a-f]+`)

// compare runs the same script here and in the real Lua.
func compare(t *testing.T, script string) {
	t.Helper()
	bin, err := exec.LookPath(oracle)
	if err != nil {
		t.Skip(oracle + " isn't installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	file := filepath.Join(t.TempDir(), "t.lua")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, bin, "t.lua")
	cmd.Dir = filepath.Dir(file)
	want, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", oracle, err, want)
	}
	var out bytes.Buffer
	s := newOracleState(&out)
	fn, err := s.Load("t.lua", script)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call(ctx, fn); err != nil {
		t.Fatalf("%v\n%s", err, out.Bytes())
	}
	clean := func(s string) []string {
		return strings.Split(addresses.ReplaceAllString(s, "$1: PTR"), "\n")
	}
	w, g := clean(string(want)), clean(out.String())
	bad := 0
	for i := range max(len(w), len(g)) {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b && !sameError(a, b) {
			t.Errorf("line %d:\n want %s\n  got %s", i+1, a, b)
			if bad++; bad > 15 {
				t.Fatal("too many differences")
			}
		}
	}
}

var operandName = regexp.MustCompile(` \((local|field|constant|global) '[^']*'\)`)

// sameError allows some differences: NaN has no sign here, the real Lua leaves out the
// position when strings are converted, because C code does it there, and names
// operands that its compiler has folded out of "and" and "or".
func sameError(want, got string) bool {
	want = strings.Replace(want, " => false attempt to", " => false c:1: attempt to", 1)
	want = strings.ReplaceAll(want, "-nan", "nan")
	if strings.Contains(want, " and ") || strings.Contains(want, " or ") {
		want, got = operandName.ReplaceAllString(want, ""), operandName.ReplaceAllString(got, "")
	}
	if strings.Contains(want, "bad argument #2 to 'format'") && strings.Contains(got, "invalid conversion specification") {
		return true // both are wrong, and only the first gets told
	}
	return want == got
}

// runner evaluates each snippet on its own and shows what came of it.
const runner = `
local show = function(v)
  local s = tostring(v)
  return (s:gsub("[\0-\31]", function(c) return "\\" .. c:byte() end))
end
local G = {}
for k, v in pairs(_G) do G[k] = v end
local function run(src)
  for k in pairs(_G) do if G[k] == nil then _G[k] = nil end end
  for k, v in pairs(G) do _G[k] = v end
  local f, m = load(src, "=c")
  local r = f and table.pack(pcall(f)) or { "syntax", m, n = 2 }
  for i = 1, r.n do r[i] = show(r[i]) end
  print(show(src:gsub("^local t, s, i, f = .-return 3 end}%) ", "")) .. " => " .. table.concat(r, " ", 1, r.n))
end
`

func luaQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&b, "\\x%02x", s[i])
	}
	return b.String() + `"`
}

func TestSnippetsMatchLua(t *testing.T) {
	data, err := os.ReadFile("testdata/snippets.txt")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString(runner)
	for line := range strings.Lines(string(data)) {
		b.WriteString("run(" + luaQuote(strings.TrimSuffix(line, "\n")) + ")\n")
	}
	compare(t, b.String())
}

func TestProgramsMatchLua(t *testing.T) {
	files, err := filepath.Glob("testdata/*.lua")
	if err != nil || len(files) == 0 {
		t.Fatal("no programs", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			compare(t, string(src))
		})
	}
}

// generator writes random expressions over a few variables.
type generator struct{ r *rand.Rand }

var genAtoms = []string{
	"0", "1", "2", "3", "-1", "7", "10", "255", "math.maxinteger", "math.mininteger", "0.0", "-0.0", "0.5", "1.5", "-2.5",
	"3.0", "1e15", "1e100", "2^53", "2^63", "1/0", "-1/0", "nil", "true", "false", `""`, `"a"`, `"b"`, `"10"`, `"0x10"`, `" 7 "`,
	`"1.5"`, `"abc"`, "t", "t.x", "t[1]", "t[2]", "t.y.z", "s", "i", "f", "g(1, 2)", "(g(3))", "#t", "#s", "u", "o", "o.x", "o + 1",
	"{}", "select('#', g())", "tostring(i)", "math.type(i)", "s:upper()", "s:sub(2, 3)",
}

var genBinary = []string{
	"+", "-", "*", "/", "//", "%", "..", "==", "~=", "<", "<=", ">", ">=", "and", "or", "&", "|", "~", "<<", ">>",
}

func (g generator) expr(depth int) string {
	if depth == 0 || g.r.Intn(5) == 0 {
		return genAtoms[g.r.Intn(len(genAtoms))]
	}
	switch g.r.Intn(8) {
	case 0:
		return []string{"-", "not ", "~", "#"}[g.r.Intn(4)] + "(" + g.expr(depth-1) + ")"
	case 1:
		return "g(" + g.expr(depth-1) + ", " + g.expr(depth-1) + ")"
	case 2:
		return "(" + g.expr(depth-1) + ")"
	}
	return g.expr(depth-1) + " " + genBinary[g.r.Intn(len(genBinary))] + " " + g.expr(depth-1)
}

func (g generator) pick(from []string) string { return from[g.r.Intn(len(from))] }

var genSubjects = []string{"", "a", "abc", "aabbcc", "a.b-c", "(a(b)c)", "  a b ", "12ab34", "abab", "aXbYc", "[]%^$", "x=1, y=2"}

func (g generator) pattern() string {
	var b strings.Builder
	if g.r.Intn(5) == 0 {
		b.WriteByte('^')
	}
	for range g.r.Intn(5) + 1 {
		b.WriteString(g.pick([]string{"a", "b", "c", ".", "%a", "%d", "%s", "%w", "%S", "%p", "%.", "[ab]", "[^a]", "[%a_]", "[a-c]",
			"(a)", "(.-)", "(%w+)", "()", "%b()", "%f[%w]", "%1", "(", ")", "[", "%", "=", "(%d*)", "[]]", "[^]]", "[a-]"}))
		b.WriteString(g.pick([]string{"", "", "", "*", "+", "-", "?"}))
	}
	if g.r.Intn(5) == 0 {
		b.WriteByte('$')
	}
	return b.String()
}

func (g generator) numeral() string {
	var b strings.Builder
	for range g.r.Intn(6) + 1 {
		b.WriteString(g.pick([]string{"0", "1", "9", "12", ".", "e", "E5", "x", "0x", "a", "F", "p", "p-3", "-", "+", " ", "_", "inf", "nan", "99999999999"}))
	}
	return b.String()
}

func (g generator) program() string {
	pre := `local t, s, i, f = {5, "x", x = 2.5, y = {z = "9"}}, "hello", 42, 0.25 ` +
		`local function g(a, b) return b, a end local o = setmetatable({x = 1}, {__add = function(a, b) return type(a) .. type(b) end, ` +
		`__lt = function() return true end, __concat = function() return "cat" end, __eq = function() return true end, __len = function() return 3 end}) `
	switch g.r.Intn(7) {
	case 4:
		subject, pat := g.pick(genSubjects), g.pattern()
		return fmt.Sprintf("local s, p = %q, %q local a = table.pack(s:find(p)) local b = table.pack(s:match(p, %d)) "+
			"return table.concat(a, ','), b[1], b[2], s:gsub(p, %q), s:gsub(p, '<%%0>', 2), s:gsub(p, {a = 1, b = false})",
			subject, pat, g.r.Intn(7)-3, g.pick([]string{"x", "%0%0", "%1", "%2", "%%", "%"}))
	case 5:
		spec := "%" + g.pick([]string{"", "", "-", "0", "+", " ", "#", "-+", "0 "}) + g.pick([]string{"", "", "3", "12"}) +
			g.pick([]string{"", "", ".0", ".3", ".", ".12"}) + g.pick(strings.Split("d i u o x X c s q e E f g G y", " "))
		return fmt.Sprintf("return string.format(%q, %s)", spec, g.pick([]string{
			"0", "1", "-1", "65", "255", "3.0", "0.1", "-2.5", "1e15", "123456.789", "1e-7", "1/0", "'a\\nb'", "'12'", "nil", "math.mininteger", "2^53", "100000"}))
	case 6:
		return fmt.Sprintf("return tonumber(%q), pcall(math.floor, %q), %q + 1", g.numeral(), g.numeral(), g.numeral())
	case 0:
		return pre + "local r = " + g.expr(3) + " return r, " + g.expr(2)
	case 1:
		return pre + "local n = 0 for k = " + g.expr(1) + ", " + g.expr(1) + ", " + g.expr(0) +
			" do n = n + 1 if n > 5 then break end end return n"
	case 2:
		return pre + "if " + g.expr(3) + " then return " + g.expr(1) + " else return " + g.expr(2) + " end"
	}
	return pre + "return " + g.expr(3) + ", " + g.expr(3)
}

// TestRandomMatchesLua compares results and error messages of random code.
func TestRandomMatchesLua(t *testing.T) {
	n := 4000
	if testing.Short() {
		n = 400
	}
	g := generator{rand.New(rand.NewSource(seed()))}
	for n > 0 {
		var b strings.Builder
		b.WriteString(runner)
		for range min(n, 400) {
			b.WriteString("run(" + luaQuote(g.program()) + ")\n")
		}
		compare(t, b.String())
		n -= 400
	}
}

func seed() int64 {
	var n int64 = 1
	_, _ = fmt.Sscan(os.Getenv("LUA_TEST_SEED"), &n)
	return n
}
