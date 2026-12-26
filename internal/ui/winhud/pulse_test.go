package winhud

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/ui/scene"
)

// lit is the box of the pixels c shows.
func lit(c *canvas) pxRect {
	b := pxRect{c.w, c.h, 0, 0}
	for y := range c.h {
		for x := range c.w {
			if pixelAt(c, x, y)[3] > 0 {
				b = pxRect{min(b.x0, x), min(b.y0, y), max(b.x1, x+1), max(b.y1, y+1)}
			}
		}
	}
	return b
}

// With the system's animations off a click's ring stands at its full size and then fades. The
// setting is read for each click.
func TestReducedMotionStillsTheRings(t *testing.T) {
	r := drawRig(t, 96)
	for _, reduced := range []bool{true, false, true} {
		r.reduced = reduced
		r.o.Pulse(desktop.Point{X: 400, Y: 300}, core.PulseClick)
		start := r.clock.now()
		sizes := map[int]bool{}
		for el := pulseFrame; el < scene.PulseDuration-pulseFrame; el += pulseFrame {
			r.clock.set(start.Add(el))
			r.tickNow(t)
			sizes[lit(&r.passives[0].frame).w()] = true
		}
		if still := len(sizes) <= 2; still != reduced { // its edge can fade away first
			t.Errorf("reduced %v: the ring had the widths %v", reduced, sizes)
		}
		r.clock.set(start.Add(scene.PulseDuration))
		if next := r.tickNow(t); !next.IsZero() || r.passives[0].visible {
			t.Errorf("reduced %v: the ring outlived its time, next %v", reduced, next)
		}
	}
}
