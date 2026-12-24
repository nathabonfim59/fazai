package icon

import (
	"math"
	"testing"
)

// box records the extent of an outline and how many strokes it has.
type box struct {
	x0, y0, x1, y1 float64
	drawn          int
}

func newBox() *box { return &box{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)} }

func (b *box) at(x, y float64) {
	b.x0, b.y0 = min(b.x0, x), min(b.y0, y)
	b.x1, b.y1 = max(b.x1, x), max(b.y1, y)
}
func (b *box) MoveTo(x, y float64) { b.at(x, y) }
func (b *box) LineTo(x, y float64) { b.at(x, y); b.drawn++ }
func (b *box) Arc(xc, yc, r, from, to float64) {
	for to < from {
		to += 2 * math.Pi // as cairo does
	}
	for i := range 33 {
		a := from + (to-from)*float64(i)/32
		b.at(xc+r*math.Cos(a), yc+r*math.Sin(a))
	}
	b.drawn++
}
func (b *box) ClosePath()  {}
func (b *box) NewSubPath() {}

func TestEveryIconDrawsInsideItsBox(t *testing.T) {
	const x, y, size = 10, 20, 16
	const edge = Stroke / 2 // the line's own width
	for name, i := range All {
		b := newBox()
		if err := i.Trace(b, x, y, size); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if b.drawn == 0 {
			t.Errorf("%s draws nothing", name)
		}
		if b.x0-edge < x || b.y0-edge < y || b.x1+edge > x+size || b.y1+edge > y+size {
			t.Errorf("%s spans %.2f,%.2f..%.2f,%.2f, outside its %d px box at %d,%d", name, b.x0, b.y0, b.x1, b.y1, size, x, y)
		}
	}
}

func TestTraceReportsABrokenIcon(t *testing.T) {
	for _, i := range []Icon{"Z 1 2", "M 1", "L one 2"} {
		if err := i.Trace(newBox(), 0, 0, 16); err == nil {
			t.Errorf("%q draws without an error", i)
		}
	}
}
