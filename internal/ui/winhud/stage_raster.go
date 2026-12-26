package winhud

import (
	"math"

	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Drawing for views. Unlike a capsule a view can fill a 4K screen, so everything here takes the
// part to draw, and only edges and corners are computed pixel by pixel.

// maxViewSide and maxViewBytes bound the pixels of what can fill a screen, a view or the markers:
// an 8K screen fits.
const (
	maxViewSide  = 16384
	maxViewBytes = 7680 * 4320 * 4
)

func fitsView(w, h int) bool {
	return w > 0 && h > 0 && w <= maxViewSide && h <= maxViewSide && w <= maxViewBytes/4/h
}

// resizeView is resize within a view's bounds.
func (c *canvas) resizeView(w, h int) bool {
	if !fitsView(w, h) {
		return false
	}
	n := w * h * 4
	if cap(c.pix) < n {
		c.pix = make([]byte, n)
	}
	c.pix, c.w, c.h = c.pix[:n], w, h
	return true
}

// span fills one row's pixels x0 to x1 with an opaque color.
func (c *canvas) span(y, x0, x1 int, p premul) {
	if x1 <= x0 {
		return
	}
	row := c.pix[(y*c.w+x0)*4 : (y*c.w+x1)*4]
	copy(row, p[:])
	for n := 4; n < len(row); n *= 2 {
		copy(row[n:], row[:n])
	}
}

func (c *canvas) fillRect(r pxRect, p premul, clip pxRect) {
	r = r.intersect(clip).intersect(c.bounds())
	for y := r.y0; y < r.y1; y++ {
		c.span(y, r.x0, r.x1, p)
	}
}

// fillBox fills r with rounded corners; with top set only the upper two are round.
func (c *canvas) fillBox(r pxRect, rad float64, top bool, col style.RGB, clip pxRect) {
	p := opaque(col)
	if rad <= 0 {
		c.fillRect(r, p, clip)
		return
	}
	shape := newRoundRect(r, rad)
	if top { // the lower corners are outside r
		low := r
		low.y1 += int(math.Ceil(rad)) + 1
		shape = newRoundRect(low, rad)
	}
	in := int(math.Ceil(shape.rad))
	clip = clip.intersect(r).intersect(c.bounds())
	for y := clip.y0; y < clip.y1; y++ {
		if y >= r.y0+in && (top || y < r.y1-in) {
			c.span(y, clip.x0, clip.x1, p)
			continue
		}
		left, right := min(max(clip.x0, r.x0+in), clip.x1), max(min(clip.x1, r.x1-in), clip.x0)
		right = max(left, right)
		c.edgeSpan(shape, y, clip.x0, left, p)
		c.span(y, left, right, p)
		c.edgeSpan(shape, y, right, clip.x1, p)
	}
}

func (c *canvas) edgeSpan(s roundRect, y, x0, x1 int, p premul) {
	i := (y*c.w + x0) * 4
	for x := x0; x < x1; x, i = x+1, i+4 {
		c.over(i, p, coverage(0.5-s.dist(float64(x)+0.5, float64(y)+0.5)))
	}
}

// strokeBox draws r's outline lw pixels wide just inside its rounded edge.
func (c *canvas) strokeBox(r pxRect, rad, lw float64, col style.RGB, clip pxRect) {
	p := opaque(col)
	outer := newRoundRect(r, rad)
	inner := outer.inset(lw)
	band := int(math.Ceil(max(outer.rad, lw)))
	clip = clip.intersect(r).intersect(c.bounds())
	edge := func(y, x0, x1 int) {
		i := (y*c.w + x0) * 4
		for x := x0; x < x1; x, i = x+1, i+4 {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			out, in := coverage(0.5-outer.dist(fx, fy)), coverage(0.5-inner.dist(fx, fy))
			if out > in {
				c.over(i, p, out-in)
			}
		}
	}
	for y := clip.y0; y < clip.y1; y++ {
		if y < r.y0+band || y >= r.y1-band {
			edge(y, clip.x0, clip.x1)
			continue
		}
		left := min(max(clip.x0, r.x0+band), clip.x1)
		edge(y, clip.x0, left)
		edge(y, max(left, r.x1-band), clip.x1)
	}
}

// stamp composites col through m with its top left at (x, y).
func (c *canvas) stamp(m mask, x, y int, col style.RGB, clip pxRect) {
	p := opaque(col)
	clip = clip.intersect(pxRect{x, y, x + m.w, y + m.h}).intersect(c.bounds())
	for py := clip.y0; py < clip.y1; py++ {
		row := m.cov[(py-y)*m.w : (py-y+1)*m.w]
		i := (py*c.w + clip.x0) * 4
		for px := clip.x0; px < clip.x1; px, i = px+1, i+4 {
			c.over(i, p, uint32(row[px-x]))
		}
	}
}

// blit copies an opaque image with its top left at (x, y). in, when it has a radius, is the
// shape whose corners it must not cover.
func (c *canvas) blit(img *canvas, x, y int, in roundRect, clip pxRect) {
	clip = clip.intersect(pxRect{x, y, x + img.w, y + img.h}).intersect(c.bounds())
	for py := clip.y0; py < clip.y1; py++ {
		s := ((py-y)*img.w + clip.x0 - x) * 4
		d := (py*c.w + clip.x0) * 4
		if in.rad <= 0 || float64(py) >= in.cy-in.hh+in.rad && float64(py) < in.cy+in.hh-in.rad {
			copy(c.pix[d:d+clip.w()*4], img.pix[s:])
			continue
		}
		for px := clip.x0; px < clip.x1; px, s, d = px+1, s+4, d+4 {
			cov := coverage(0.5 - in.dist(float64(px)+0.5, float64(py)+0.5))
			c.over(d, premul(img.pix[s:s+4]), cov)
		}
	}
}

// round makes everything outside a rounded rectangle over the whole canvas see-through.
func (c *canvas) round(rad float64, clip pxRect) {
	shape := newRoundRect(c.bounds(), rad)
	in := int(math.Ceil(rad))
	clip = clip.intersect(c.bounds())
	for y := clip.y0; y < clip.y1; y++ {
		if y >= in && y < c.h-in {
			continue
		}
		for x := clip.x0; x < clip.x1; x++ {
			if x >= in && x < c.w-in {
				continue
			}
			cov := coverage(0.5 - shape.dist(float64(x)+0.5, float64(y)+0.5))
			px := c.pix[(y*c.w+x)*4:][:4]
			for k := range px {
				px[k] = uint8(div255(uint32(px[k]) * cov))
			}
		}
	}
}

// strokes collects an icon's outline as line segments.
type strokes struct {
	segs         [][4]float64
	x, y, sx, sy float64
	open         bool
}

var _ icon.Pen = (*strokes)(nil)

func (s *strokes) MoveTo(x, y float64) { s.x, s.y, s.sx, s.sy, s.open = x, y, x, y, true }
func (s *strokes) NewSubPath()         { s.open = false }
func (s *strokes) ClosePath()          { s.LineTo(s.sx, s.sy) }

func (s *strokes) LineTo(x, y float64) {
	if !s.open {
		s.MoveTo(x, y)
		return
	}
	s.segs = append(s.segs, [4]float64{s.x, s.y, x, y})
	s.x, s.y = x, y
}

func (s *strokes) Arc(xc, yc, r, from, to float64) {
	for to < from {
		to += 2 * math.Pi
	}
	n := max(4, int(math.Ceil((to-from)*max(r, 1))))
	for i := range n + 1 {
		a := from + (to-from)*float64(i)/float64(n)
		s.LineTo(xc+r*math.Cos(a), yc+r*math.Sin(a))
	}
}

// iconMask is i's coverage in a square of side device pixels.
func iconMask(i icon.Icon, side int) (mask, error) {
	m := mask{cov: make([]byte, side*side), w: side, h: side}
	var s strokes
	if err := i.Trace(&s, 0, 0, float64(side)); err != nil {
		return mask{}, err
	}
	half := icon.Stroke * float64(side) / 32
	for y := range side {
		for x := range side {
			px, py, best := float64(x)+0.5, float64(y)+0.5, math.Inf(1)
			for _, g := range s.segs {
				best = min(best, strokeDist(px, py, g))
			}
			m.cov[y*side+x] = uint8(coverage(half + 0.5 - best))
		}
	}
	return m, nil
}

func strokeDist(px, py float64, g [4]float64) float64 {
	dx, dy := g[2]-g[0], g[3]-g[1]
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = min(1, max(0, ((px-g[0])*dx+(py-g[1])*dy)/l))
	}
	return math.Hypot(px-g[0]-t*dx, py-g[1]-t*dy)
}
