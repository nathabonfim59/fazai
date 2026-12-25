package stage

import (
	"math"
	"slices"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
)

func nested(depth int) core.ViewItem {
	it := core.ViewItem{Kind: core.ItemText, Text: "deep"}
	for range depth {
		it = core.ViewItem{Kind: core.ItemColumn, Items: []core.ViewItem{it}}
	}
	return it
}

func count(items []core.ViewItem) (n, depth int) {
	for _, it := range items {
		k, d := count(it.Items)
		n, depth = n+1+k, max(depth, d+1)
	}
	return n, depth
}

func TestNormalizeKeepsToTheLimits(t *testing.T) {
	v := core.View{Mode: "sideways", Layout: "circle", Index: 900, Title: "two\nlines \u202eevil",
		Preload: []string{"1", "2", "3", "4", "5"}}
	for range 200 {
		v.Items = append(v.Items, core.ViewItem{Kind: core.ItemRow, Items: make([]core.ViewItem, 4)})
	}
	got := normalize(v)
	if got.Mode != core.ViewWindow || got.Layout != core.LayoutStack {
		t.Errorf("mode %q layout %q, want window and stack", got.Mode, got.Layout)
	}
	if n, _ := count(got.Items); n != maxItems {
		t.Errorf("%d items with the nested ones, want %d", n, maxItems)
	}
	if got.Index != len(got.Items) {
		t.Errorf("index %d of %d", got.Index, len(got.Items))
	}
	if len(got.Preload) != maxPreload {
		t.Errorf("%d images to read ahead, want %d", len(got.Preload), maxPreload)
	}
	for _, r := range got.Title {
		if r == '\n' || r == '\u202e' {
			t.Errorf("title %q keeps %q", got.Title, r)
		}
	}
	if _, d := count(normalize(core.View{Items: []core.ViewItem{nested(20)}}).Items); d != maxDepth+1 {
		t.Errorf("depth %d, want %d", d, maxDepth+1)
	}
	if got := normalize(core.View{HTML: "<p>", Items: make([]core.ViewItem, 3), Index: 2}); len(got.Items) != 0 || got.Index != 0 {
		t.Errorf("a page keeps %d items, index %d", len(got.Items), got.Index)
	}
}

func TestTidyNumbers(t *testing.T) {
	for _, c := range []struct{ value, weight, wantValue, wantWeight float64 }{
		{0.5, 2, 0.5, 2},
		{math.NaN(), math.NaN(), -1, 0},
		{-3, -1, -1, 0},
		{7, math.Inf(1), 1, 1000},
	} {
		left := 1
		got := tidy([]core.ViewItem{{Kind: core.ItemProgress, Value: c.value, Weight: c.weight}}, 0, &left)[0]
		if got.Value != c.wantValue || got.Weight != c.wantWeight {
			t.Errorf("value %v weight %v became %v %v, want %v %v", c.value, c.weight, got.Value, got.Weight, c.wantValue, c.wantWeight)
		}
	}
}

func TestCopyIsDeep(t *testing.T) {
	v := core.View{Preload: []string{"a"}, Items: []core.ViewItem{{Kind: core.ItemRow, Items: []core.ViewItem{{Text: "before"}}}}}
	c := Copy(v)
	v.Preload[0], v.Items[0].Items[0].Text = "b", "after"
	if c.Preload[0] != "a" || c.Items[0].Items[0].Text != "before" {
		t.Errorf("the copy changed with the original: %+v", c)
	}
}

func TestPosition(t *testing.T) {
	items := make([]core.ViewItem, 12)
	v := core.View{Layout: core.LayoutSlides, Items: items, Index: 2}
	want := position(v)
	if want == "" {
		t.Fatal("no position for a slide among twelve")
	}
	if v.Subtitle = want; subtitle(v) != "" {
		t.Error("the position is said twice")
	}
	v.Layout = core.LayoutGrid
	if got := position(v); got != "" {
		t.Errorf("a grid has the position %q", got)
	}
}

func TestAround(t *testing.T) {
	for _, c := range []struct {
		i, n int
		want []int
	}{{0, 1, []int{0}}, {0, 5, []int{0, 1, 2}}, {2, 5, []int{2, 3, 1, 4}}, {4, 5, []int{4, 3}}} {
		if got := around(c.i, c.n); !slices.Equal(got, c.want) {
			t.Errorf("around(%d, %d) = %v, want %v", c.i, c.n, got, c.want)
		}
	}
}

func TestCells(t *testing.T) {
	items := []core.ViewItem{{Kind: core.ItemImage}, {Kind: core.ItemHeading}, {Kind: core.ItemImage}, {Kind: core.ItemImage}, {Kind: core.ItemImage}}
	want := []cell{{0, 0, 1}, {0, 1, 2}, {0, 2, 1}, {1, 2, 1}, {0, 3, 1}}
	if got := cells(items, 2); !slices.Equal(got, want) {
		t.Errorf("cells %v, want %v", got, want)
	}
	if got := longestRun(items); got != 3 {
		t.Errorf("longest run %d, want 3", got)
	}
}

func TestColumns(t *testing.T) {
	for _, c := range []struct{ width, cards, cols int }{{1500, 50, 5}, {1500, 2, 2}, {200, 9, 1}, {1500, 0, 1}} {
		cols, card := columns(c.width, c.cards, cardMin)
		if cols != c.cols || cols*card+(cols-1)*gridGap > c.width || card > cardMax {
			t.Errorf("columns(%d, %d) = %d of %d, want %d", c.width, c.cards, cols, card, c.cols)
		}
	}
}

func TestShare(t *testing.T) {
	for _, c := range []struct {
		name  string
		w     int
		parts []want
		want  []int
		ok    bool
	}{
		{"by weight", 1024, []want{{weight: 3}, {weight: 1}}, []int{750, 250}, true},
		{"natural first", 1024, []want{{weight: 1}, {natural: 200}}, []int{800, 200}, true},
		{"the widest gives way", 1024, []want{{natural: 100}, {natural: 5000}}, []int{100, 900}, true},
		{"too narrow", 280, []want{{weight: 1}, {weight: 1}}, nil, false},
		{"a small label may be small", 400, []want{{natural: 30}, {weight: 1}}, []int{30, 346}, true},
		{"no room at all", 10, []want{{weight: 1}, {weight: 1}}, nil, false},
	} {
		got, ok := share(c.w, 24, c.parts)
		if ok != c.ok || ok && !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestSlots(t *testing.T) {
	img := func(p string, w float64) core.ViewItem {
		return core.ViewItem{Kind: core.ItemImage, Path: p, Weight: w}
	}
	row := core.ViewItem{Kind: core.ItemRow, Items: []core.ViewItem{
		img("big", 3), {Kind: core.ItemCard, Weight: 1, Items: []core.ViewItem{img("small", 0)}}}}
	want := []slot{{"big", 750, 600}, {"small", 250 - 2*boxInset, 600}}
	if got := slots(row, 1024, 600); !slices.Equal(got, want) {
		t.Errorf("slots %v, want %v", got, want)
	}
	if got := slots(row, 200, 600); len(got) != 2 || got[0] != (slot{"big", 200, 360}) {
		t.Errorf("a folded row has the slots %v", got)
	}
}

func TestKeyNames(t *testing.T) {
	for _, c := range []struct {
		sym  uint
		r    rune
		want string
	}{{0xff53, 0, "right"}, {0xff98, 0, "right"}, {' ', ' ', "space"}, {0xff8d, '\r', "enter"}, {'n', 'n', "n"},
		{0xe7, 'ç', "ç"}, {symEscape, 0x1b, ""}, {0xffe1, 0, ""}} {
		if got := keyName(c.sym, c.r); got != c.want {
			t.Errorf("key %#x is %q, want %q", c.sym, got, c.want)
		}
	}
	if repeats("n") || !repeats("down") {
		t.Error("only arrows repeat")
	}
}
