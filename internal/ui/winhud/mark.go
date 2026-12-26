package winhud

import (
	"math"

	"github.com/nathabonfim59/fazai/internal/ui/hud/dots"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// iconAt is an icon's coverage at one size, kept while the same one is asked for.
type iconAt struct {
	icon icon.Icon
	side int
	m    mask
}

func (c *iconAt) mask(i icon.Icon, side int) (mask, error) {
	if c.icon == i && c.side == side {
		return c.m, nil
	}
	m, err := iconMask(i, side)
	if err != nil {
		return mask{}, err
	}
	*c = iconAt{i, side, m}
	return m, nil
}

// prepareIcons draws the icons f shows, once.
func (p *painter) prepareIcons(f *Frame) (err error) {
	p.mark, p.bolt = mask{}, mask{}
	if f.Mark != "" && !f.Lead.Empty() {
		if p.mark, err = p.icons[0].mask(f.Mark, p.sc.rect(f.Lead).w()); err != nil {
			return err
		}
	}
	if !f.Bolt.Empty() {
		p.bolt, err = p.icons[1].mask(icon.Bolt, p.sc.rect(f.Bolt).w())
	}
	return err
}

// drawMark puts the prepared frame's mark into dst, which holds that frame at rest: its icon, or
// the dots of field, in col. It returns the part of dst it drew, empty for a frame without a
// mark. It never measures, calls the OS or allocates.
func (p *painter) drawMark(dst *canvas, field *dots.Field, col style.RGB) pxRect {
	if p.frame.Empty() || dst.w != p.base.w || dst.h != p.base.h {
		return pxRect{}
	}
	at := p.sc.rect(p.frame.Lead).intersect(dst.bounds())
	if at.empty() {
		return pxRect{}
	}
	for y := at.y0; y < at.y1; y++ {
		i, j := (y*dst.w+at.x0)*4, (y*dst.w+at.x1)*4
		copy(dst.pix[i:j], p.base.pix[i:j])
	}
	if p.frame.Mark != "" {
		dst.stamp(p.mark, at.x0, at.y0, col, at)
		return at
	}
	k := p.sc.devf(1)
	for i, d := range field.Dots() {
		x, y := dots.Center(i%dots.Columns, i/dots.Columns)
		dst.drawDot(float64(at.x0)+x*k, float64(at.y0)+y*k, k, d, col)
	}
	return at
}

// drawDot draws one dot of the field as the GTK HUD does, k device pixels to a logical one.
func (c *canvas) drawDot(x, y, k float64, d dots.Dot, col style.RGB) {
	if d.Power < 0.04 {
		// The unlit grid: a faint texture that keeps the mark's shape at rest.
		c.fillDisc(x, y, 0.6*k, tint(style.HUDLabel, 0.07))
		return
	}
	// Fresh light burns whiter at the core; the trail keeps the state's color.
	lit := mix(col, style.HUDLabel, 0.2+0.6*d.Fresh*d.Power)
	if d.Power > 0.55 {
		c.fillDisc(x, y, 1.9*k, tint(lit, 0.2*(d.Power-0.55)/0.45))
	}
	c.fillDisc(x, y, (0.55+0.6*d.Power)*k, tint(lit, 0.25+0.75*d.Power))
}

// mix is a taken the share k of the way to b.
func mix(a, b style.RGB, k float64) style.RGB {
	at := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*k)) }
	return style.RGB{R: at(a.R, b.R), G: at(a.G, b.G), B: at(a.B, b.B)}
}
