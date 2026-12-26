package winhud

import (
	"math"

	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// morph draws the capsule on its way to a frame: the plate as large as now, see-through to alpha,
// with as much of the frame as it covers. rest is the frame as it will be and at its place in c,
// so nothing on it moves while the plate around it does.
func (c *canvas) morph(rest *canvas, at, now pxRect, rad, lw, alpha float64) {
	clear(c.pix)
	clip := now.intersect(c.bounds())
	if clip.empty() || !(alpha > 0) {
		return
	}
	c.fillBox(now, rad, false, style.HUDPlate, clip)
	c.uncover(rest, at, now, rad, lw)
	c.strokeBox(now, rad, lw, style.HUDHairline, clip)
	if alpha < 1 {
		c.fade(uint32(alpha*0xff+0.5), clip)
	}
}

// uncover copies what rest shows inside its own outline at at, as far as now covers it.
func (c *canvas) uncover(rest *canvas, at, now pxRect, rad, lw float64) {
	edge := int(math.Ceil(lw))
	inset := func(r pxRect) pxRect { return pxRect{r.x0 + edge, r.y0 + edge, r.x1 - edge, r.y1 - edge} }
	clip := inset(at).intersect(inset(now)).intersect(c.bounds())
	end, plate, r := newRoundRect(at, rad), newRoundRect(now, rad), int(math.Ceil(rad))
	// Outside both shapes' corners whole rows are copied.
	left := min(max(clip.x0, at.x0+r, now.x0+r), clip.x1)
	right := max(min(clip.x1, at.x1-r, now.x1-r), left)
	top, bottom := max(at.y0, now.y0)+r, min(at.y1, now.y1)-r
	for y := clip.y0; y < clip.y1; y++ {
		row := func(x0, x1 int) {
			i, j := (y*c.w+x0)*4, ((y-at.y0)*rest.w+x0-at.x0)*4
			copy(c.pix[i:i+(x1-x0)*4], rest.pix[j:])
		}
		if y >= top && y < bottom {
			row(clip.x0, clip.x1)
			continue
		}
		row(left, right)
		for x := clip.x0; x < clip.x1; x++ {
			if x == left {
				x = right
				if x >= clip.x1 {
					break
				}
			}
			px, py := float64(x)+0.5, float64(y)+0.5
			if max(end.dist(px, py), plate.dist(px, py)) <= -lw-0.5 {
				row(x, x+1)
			}
		}
	}
}

// fade makes the part of c inside clip see-through, to a of 255.
func (c *canvas) fade(a uint32, clip pxRect) {
	for y := clip.y0; y < clip.y1; y++ {
		row := c.pix[(y*c.w+clip.x0)*4 : (y*c.w+clip.x1)*4]
		for i, v := range row {
			row[i] = uint8(div255(uint32(v) * a))
		}
	}
}
