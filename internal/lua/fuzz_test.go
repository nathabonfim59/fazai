package lua

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func fuzzSeeds(f *testing.F) {
	data, err := os.ReadFile("testdata/snippets.txt")
	if err != nil {
		f.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		f.Add(strings.TrimSuffix(line, "\n"))
	}
	for _, set := range []map[string]string{endless, hoarders} {
		for _, src := range set {
			if len(src) < 2000 {
				f.Add(src)
			}
		}
	}
	program, err := os.ReadFile("testdata/program.lua")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(string(program))
}

func checkFuzzError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if e, ok := err.(*Error); !ok || strings.Contains(e.Error(), "internal error") {
		t.Fatal(err)
	}
}

// FuzzParse: any input either compiles or gives an ordinary error, quickly.
func FuzzParse(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, src string) {
		start := time.Now()
		_, err := New(Options{}).Load("fuzz", src)
		checkFuzzError(t, err)
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("loading took %v", d)
		}
	})
}

// FuzzRun: whatever runs stops within its limits and leaves a working State.
func FuzzRun(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, src string) {
		s := newTestState(Options{MaxSteps: 50_000, MaxMemory: 1 << 20, MaxDepth: 60})
		fn, err := s.Load("fuzz", src)
		checkFuzzError(t, err)
		if err != nil {
			return
		}
		start := time.Now()
		_, err = s.Call(context.Background(), fn)
		checkFuzzError(t, err)
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("running took %v", d)
		}
		if s.top != 0 || s.depth != 0 || s.pinned != 0 {
			t.Fatalf("left over: top %d, depth %d, pinned %d", s.top, s.depth, s.pinned)
		}
		// A fresh State has to be unaffected by whatever the script did.
		check := New(Options{})
		if fn, err = check.Load("check", `return ("x"):upper() .. #{1, 2}`); err != nil {
			t.Fatal(err)
		}
		if rets, err := check.Call(context.Background(), fn); err != nil || rets[0] != "X2" {
			t.Fatal(rets, err)
		}
	})
}

// FuzzPattern aims at the pattern matcher and string.format.
func FuzzPattern(f *testing.F) {
	f.Add("hello world", "(%w+) (%w+)", "%2 %1")
	f.Add("(a(b)c)", "%b()", "%0")
	f.Add("THE (quick) fox", "%f[%a]%a+", "%5.2f")
	f.Add("aaa", "^(a-)%1$", "%")
	f.Add("a]b", "[]%-a-z]*", "%-10q")
	f.Fuzz(func(t *testing.T, subject, pattern, repl string) {
		s := New(Options{MaxSteps: 50_000, MaxMemory: 1 << 20})
		for _, src := range []string{
			`local s, p, r = ... return s:find(p), s:match(p, -3), s:gsub(p, r)`,
			`local s, p, r = ... local n = 0 for a, b in s:gmatch(p) do n = n + 1 end return n`,
			`local s, p, r = ... return s:gsub(p, string.upper), s:gsub(p, {a = 1}, 2)`,
			`local s, p, r = ... return r:format(s, p, 1, 2.5), r:rep(3, s), s:sub(#p, -#r), utf8.len(s), tonumber(s), os.date(p, 0)`,
		} {
			_, err := s.Call(context.Background(), load(t, s, src), subject, pattern, repl)
			checkFuzzError(t, err)
		}
	})
}
