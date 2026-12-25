package plugin

import (
	"maps"
	"strings"
	"testing"
	"time"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, text string
		want          map[string]string
		ok            bool
	}{
		{"próximo", "PROXIMO!", nil, true},
		{"proximo", "Próximo.", nil, true},
		{"next one", "  Next,   one… ", nil, true},
		{"next", "next one", nil, false},
		{"what's next", "Whats next?", nil, true},
		{"what's next", "What’s next?", nil, true},
		{"ação", "a\u0063\u0327a\u0303o", nil, true},
		{"open project {name}", "Open project São Paulo, v2.5.", map[string]string{"name": "São Paulo, v2.5"}, true},
		{"open {name}", "open C++", map[string]string{"name": "C++"}, true},
		{"open {name}", "open “~/notes/a.md”", map[string]string{"name": "~/notes/a.md"}, true},
		{"open {name}", "open", nil, false},
		{"open {name}", "open ~", map[string]string{"name": "~"}, true},
		{"open {name}", "Open ~.", map[string]string{"name": "~"}, true},
		{"show {a} in {b}", "show cats in ~/x", map[string]string{"a": "cats", "b": "~/x"}, true},
		{"open {name} now", "open ~/ now", map[string]string{"name": "~/"}, true},
		{"open x", "open x~", nil, true},
		{"{a} to {b}", "go to a to b", map[string]string{"a": "go", "b": "a to b"}, true},
		{"move {a} to {b} now", "move x to y to z now", map[string]string{"a": "x", "b": "y to z"}, true},
		{"{x} please", "Do it, please", map[string]string{"x": "Do it"}, true},
	} {
		p, err := parsePattern(c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		words, err := requestWords(c.text)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := p.match(c.text, words)
		if ok != c.ok || !maps.Equal(got, c.want) {
			t.Errorf("%q on %q: %v %q", c.pattern, c.text, ok, got)
		}
	}
	for _, bad := range []string{"", "{all}", "{a}{b} x", "x {a} {b}", "x {a} y {a}", "x {a", "x a}", "x {}", "x {a b}", "...", strings.Repeat("a ", 40), "a\x1bb"} {
		if _, err := parsePattern(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestMatchIsFastOnHostileInput(t *testing.T) {
	p, err := parsePattern("{a} x {b} x {c} x {d} x {e} x {f} x {g} x {h} y")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(strings.Repeat("x ", maxRequestWords))
	words, err := requestWords(text)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for range 1000 {
		if _, ok := p.match(text, words); ok {
			t.Fatal("matched")
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("1000 matches took %s", d)
	}
}

func FuzzPattern(f *testing.F) {
	f.Add("open {name} now", "open that thing now")
	f.Add("{a} b", "\xff b")
	f.Fuzz(func(t *testing.T, pat, text string) {
		p, err := parsePattern(pat)
		if err != nil {
			return
		}
		words, err := requestWords(text)
		if err != nil {
			return
		}
		if got, ok := p.match(text, words); ok {
			for k, v := range got {
				if v == "" || !strings.Contains(text, v) {
					t.Errorf("capture %s = %q isn't in %q", k, v, text)
				}
			}
		}
	})
}
