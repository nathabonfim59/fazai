package stage

import (
	"slices"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	// partMin is the least width a part of a row is worth having. A row that can't give it to
	// each lays its parts below each other.
	partMin  = 140
	boxInset = style.Space16 + 1 // a card's padding and edge
	wideMax  = 1280              // the widest a column with rows in it gets
)

// want is what one part of a row asks for: a share of the width, or its natural width.
type want struct {
	weight  float64
	natural int
}

// share divides w among the parts of a row with gap between them. ok is false when a part
// would get too little to be read.
func share(w, gap int, parts []want) (widths []int, ok bool) {
	widths = make([]int, len(parts))
	room := w - gap*(len(parts)-1)
	if room <= 0 {
		return widths, false
	}
	total, kept := 0.0, 0
	for _, p := range parts {
		if p.weight > 0 {
			total += p.weight
			kept += partMin
		}
	}
	// Those that take what they need come first; the widest give way when that is too much.
	limit := waterline(max(0, room-kept), parts)
	rest := room
	for i, p := range parts {
		if p.weight == 0 {
			widths[i] = min(p.natural, limit)
			rest -= widths[i]
		}
	}
	given, sum := 0, 0.0
	for i, p := range parts {
		if p.weight > 0 {
			sum += p.weight
			end := int(float64(rest)*sum/total + 0.5)
			widths[i], given = end-given, end
		}
	}
	for i, p := range parts {
		least := partMin
		if p.weight == 0 {
			least = min(least, p.natural)
		}
		if widths[i] < least {
			return widths, false
		}
	}
	return widths, true
}

// waterline is the width that natural parts are cut at so that together they fit in room.
func waterline(room int, parts []want) int {
	var ns []int
	for _, p := range parts {
		if p.weight == 0 {
			ns = append(ns, p.natural)
		}
	}
	slices.Sort(ns)
	for i, n := range ns {
		if n*(len(ns)-i) > room {
			return room / (len(ns) - i)
		}
		room -= n
	}
	return 1 << 30
}

// elastic reports items that have no width of their own. In a row they take one share when they
// ask for none.
func elastic(it core.ViewItem) bool {
	return it.Kind == core.ItemImage || it.Kind == core.ItemProgress || slices.ContainsFunc(it.Items, elastic)
}

func weight(it core.ViewItem) float64 {
	if it.Weight == 0 && elastic(it) {
		return 1
	}
	return it.Weight
}

// rowGap is the space between the parts of a row; buttons sit closer.
func rowGap(items []core.ViewItem) int {
	if slices.ContainsFunc(items, func(it core.ViewItem) bool { return it.Kind != core.ItemButton }) {
		return style.Space24
	}
	return style.Space8
}

// folded is the height an image may have in a row whose parts are below each other.
func folded(maxH int) int { return max(1, maxH*6/10) }

// hasRow reports items that make use of more width than prose.
func hasRow(it core.ViewItem) bool {
	return it.Kind == core.ItemRow || slices.ContainsFunc(it.Items, hasRow)
}

// slot is the room one image has.
type slot struct {
	path string
	w, h int
}

// slots lists the room each image of a slide will have, so the next slide's can be read ahead
// at the right size. Rows with parts that must be measured first are left out.
func slots(it core.ViewItem, w, maxH int) []slot {
	switch it.Kind {
	case core.ItemImage:
		return []slot{{it.Path, w, maxH}}
	case core.ItemCard:
		w = max(1, w-2*boxInset)
	case core.ItemRow:
		parts := make([]want, len(it.Items))
		for i, k := range it.Items {
			if parts[i].weight = weight(k); parts[i].weight == 0 {
				return nil
			}
		}
		widths, ok := share(w, rowGap(it.Items), parts)
		var out []slot
		for i, k := range it.Items {
			if ok {
				out = append(out, slots(k, widths[i], maxH)...)
			} else {
				out = append(out, slots(k, w, folded(maxH))...)
			}
		}
		return out
	}
	var out []slot
	for _, k := range it.Items {
		out = append(out, slots(k, w, maxH)...)
	}
	return out
}
