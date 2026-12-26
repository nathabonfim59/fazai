package kit

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// What docs/plugins-api.md promises authors; more would only be cut here.
const (
	MaxItems   = 500 // nested ones count
	MaxDepth   = 6   // rows, columns and cards inside each other
	MaxPreload = 4
)

// ID names a view: a plugin's id says nothing about another plugin's.
type ID struct{ Plugin, ID string }

func IDOf(v core.View) ID { return ID{v.Plugin, v.ID} }

// Normalize is v as it is drawn: unknown modes and layouts fall back to the documented defaults,
// the index is inside the list, and every text has the characters that draw nothing or reorder
// their neighbors made visible. It copies the items, so the caller may reuse its slice.
func Normalize(v core.View) core.View {
	switch v.Mode {
	case core.ViewFullscreen, core.ViewWindow, core.ViewPanel:
	default:
		v.Mode = core.ViewWindow
	}
	switch v.Layout {
	case core.LayoutSlides, core.LayoutGrid, core.LayoutStack:
	default:
		v.Layout = core.LayoutStack
	}
	v.Title, v.Subtitle, v.Hint = OneLine(v.Title), OneLine(v.Subtitle), OneLine(v.Hint)
	v.Preload = slices.Clone(v.Preload[:min(len(v.Preload), MaxPreload)])
	if v.HTML != "" {
		v.Items = nil
	}
	left := MaxItems
	v.Items = tidy(v.Items, 0, &left)
	v.Index = min(max(v.Index, 0), len(v.Items))
	return v
}

// tidy copies items as they are drawn, left of them at most.
func tidy(items []core.ViewItem, depth int, left *int) []core.ViewItem {
	out := make([]core.ViewItem, 0, min(len(items), *left))
	for _, it := range items {
		if *left == 0 {
			break
		}
		*left--
		it.Title, it.Caption = OneLine(it.Title), layout.VisibleProse(it.Caption)
		switch it.Kind {
		case core.ItemCode:
			it.Text = layout.VisibleCommand(it.Text)
		case core.ItemButton:
			it.Text = OneLine(it.Text)
		default:
			it.Text = layout.VisibleProse(it.Text)
		}
		if !(it.Weight > 0) { // NaN too
			it.Weight = 0
		}
		it.Weight = min(it.Weight, 1000)
		if !(it.Value >= 0) {
			it.Value = -1
		}
		it.Value = min(it.Value, 1)
		if Holds(it.Kind) && depth < MaxDepth {
			it.Items = tidy(it.Items, depth+1, left)
		} else {
			it.Items = nil
		}
		out = append(out, it)
	}
	return out
}

// Copy is v with items of its own at every depth, so the caller may go on changing v.
func Copy(v core.View) core.View {
	v.Items, v.Preload = copyItems(v.Items, 0), slices.Clone(v.Preload)
	return v
}

func copyItems(items []core.ViewItem, depth int) []core.ViewItem {
	if len(items) == 0 || depth > MaxDepth {
		return nil
	}
	out := slices.Clone(items)
	for i := range out {
		out[i].Items = copyItems(out[i].Items, depth+1)
	}
	return out
}

// Same reports items that are drawn alike, apart from what they hold.
func Same(a, b core.ViewItem) bool {
	return a.Kind == b.Kind && a.Title == b.Title && a.Caption == b.Caption && a.Text == b.Text && a.Path == b.Path &&
		a.Tone == b.Tone && a.ID == b.ID && a.Value == b.Value && a.Weight == b.Weight
}

// Holds reports the kinds that arrange other items.
func Holds(k core.ViewItemKind) bool {
	return k == core.ItemRow || k == core.ItemColumn || k == core.ItemCard
}

func OneLine(s string) string {
	return layout.VisibleProse(strings.Join(strings.Fields(s), " "))
}

// Current is the 0-based item in focus; an index of 0 means the first.
func Current(v core.View) int { return max(v.Index, 1) - 1 }

// Position is the quiet "2 of 12", or "" with nothing to count.
func Position(v core.View) string {
	if v.HTML != "" || v.Layout != core.LayoutSlides || len(v.Items) < 2 {
		return ""
	}
	return copybook.StagePosition(Current(v)+1, len(v.Items))
}

// Subtitle leaves out one that only repeats the position beside it.
func Subtitle(v core.View) string {
	if v.Subtitle == Position(v) {
		return ""
	}
	return v.Subtitle
}

// Around lists the items worth having ready while i is shown, most urgent first: the next, the
// previous, then the one after next.
func Around(i, n int) []int {
	out := []int{i}
	for _, j := range []int{i + 1, i - 1, i + 2} {
		if j >= 0 && j < n {
			out = append(out, j)
		}
	}
	return out
}

// Spans reports items that take a whole row of a grid.
func Spans(k core.ViewItemKind) bool { return k == core.ItemHeading || k == core.ItemDivider }

// Cell is where an item sits in the grid.
type Cell struct{ Col, Row, Width int }

// Cells lays items out in cols columns, headings and dividers on rows of their own.
func Cells(items []core.ViewItem, cols int) []Cell {
	out := make([]Cell, len(items))
	col, row := 0, 0
	for i, it := range items {
		if Spans(it.Kind) {
			if col > 0 {
				col, row = 0, row+1
			}
			out[i] = Cell{0, row, cols}
			row++
			continue
		}
		out[i] = Cell{col, row, 1}
		if col++; col == cols {
			col, row = 0, row+1
		}
	}
	return out
}

const (
	CardMin = 280 // a card on a screen or in a window
	CardMax = 520
	GridGap = style.Space16
)

// Columns is how many cards fit side by side in width, never more than there are, and how wide
// each is.
func Columns(width, cards, minCard int) (cols, card int) {
	cols = max(1, (width+GridGap)/(minCard+GridGap))
	cols = min(cols, max(1, cards))
	return cols, min(CardMax, (width-(cols-1)*GridGap)/cols)
}

// LongestRun is the most cards any row could need: the longest stretch between spanning items.
func LongestRun(items []core.ViewItem) int {
	best, run := 0, 0
	for _, it := range items {
		if Spans(it.Kind) {
			run = 0
			continue
		}
		run++
		best = max(best, run)
	}
	return best
}

// ThumbHeight is a card's picture area, 16:10.
func ThumbHeight(card int) int { return card * 10 / 16 }

// Printable is the ViewKey for a typed character, or "".
func Printable(r rune) string {
	if r == 0 || r == ' ' || r == utf8.RuneError || !unicode.IsPrint(r) {
		return ""
	}
	return string(r)
}
