package kit

import (
	"slices"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

const (
	// PartMin is the least width a part of a row is worth having. A row that can't give it to
	// each lays its parts below each other.
	PartMin  = 140
	BoxInset = style.Space16 + 1 // a card's padding and edge
	WideMax  = 1280              // the widest a column with rows in it gets
)

// Want is what one part of a row asks for: a share of the width, or its natural width.
type Want struct {
	Weight  float64
	Natural int
}

// Share divides w among the parts of a row with gap between them. ok is false when a part
// would get too little to be read.
func Share(w, gap int, parts []Want) (widths []int, ok bool) {
	widths = make([]int, len(parts))
	room := w - gap*(len(parts)-1)
	if room <= 0 {
		return widths, false
	}
	total, kept := 0.0, 0
	for _, p := range parts {
		if p.Weight > 0 {
			total += p.Weight
			kept += PartMin
		}
	}
	// Those that take what they need come first; the widest give way when that is too much.
	limit := waterline(max(0, room-kept), parts)
	rest := room
	for i, p := range parts {
		if p.Weight == 0 {
			widths[i] = min(p.Natural, limit)
			rest -= widths[i]
		}
	}
	given, sum := 0, 0.0
	for i, p := range parts {
		if p.Weight > 0 {
			sum += p.Weight
			end := int(float64(rest)*sum/total + 0.5)
			widths[i], given = end-given, end
		}
	}
	for i, p := range parts {
		least := PartMin
		if p.Weight == 0 {
			least = min(least, p.Natural)
		}
		if widths[i] < least {
			return widths, false
		}
	}
	return widths, true
}

// waterline is the width that natural parts are cut at so that together they fit in room.
func waterline(room int, parts []Want) int {
	var ns []int
	for _, p := range parts {
		if p.Weight == 0 {
			ns = append(ns, p.Natural)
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

// Elastic reports items that have no width of their own. In a row they take one share when they
// ask for none.
func Elastic(it core.ViewItem) bool {
	return it.Kind == core.ItemImage || it.Kind == core.ItemProgress || slices.ContainsFunc(it.Items, Elastic)
}

func Weight(it core.ViewItem) float64 {
	if it.Weight == 0 && Elastic(it) {
		return 1
	}
	return it.Weight
}

// RowGap is the space between the parts of a row; buttons sit closer.
func RowGap(items []core.ViewItem) int {
	if slices.ContainsFunc(items, func(it core.ViewItem) bool { return it.Kind != core.ItemButton }) {
		return style.Space24
	}
	return style.Space8
}

// Folded is the height an image may have in a row whose parts are below each other.
func Folded(maxH int) int { return max(1, maxH*6/10) }

// HasRow reports items that make use of more width than prose.
func HasRow(it core.ViewItem) bool {
	return it.Kind == core.ItemRow || slices.ContainsFunc(it.Items, HasRow)
}

// Slot is the room one image has.
type Slot struct {
	Path string
	W, H int
}

// Slots lists the room each image of a slide will have, so the next slide's can be read ahead
// at the right size. Rows with parts that must be measured first are left out.
func Slots(it core.ViewItem, w, maxH int) []Slot {
	switch it.Kind {
	case core.ItemImage:
		return []Slot{{it.Path, w, maxH}}
	case core.ItemCard:
		w = max(1, w-2*BoxInset)
	case core.ItemRow:
		parts := make([]Want, len(it.Items))
		for i, k := range it.Items {
			if parts[i].Weight = Weight(k); parts[i].Weight == 0 {
				return nil
			}
		}
		widths, ok := Share(w, RowGap(it.Items), parts)
		var out []Slot
		for i, k := range it.Items {
			if ok {
				out = append(out, Slots(k, widths[i], maxH)...)
			} else {
				out = append(out, Slots(k, w, Folded(maxH))...)
			}
		}
		return out
	}
	var out []Slot
	for _, k := range it.Items {
		out = append(out, Slots(k, w, maxH)...)
	}
	return out
}
