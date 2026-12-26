package winhud

import (
	"fmt"
	"math"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/icon"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

type iconOf = icon.Icon

const (
	iconCross   = icon.Cross
	iconLeft    = icon.Left
	iconRight   = icon.Right
	iconPicture = icon.Picture
)

// meterTurn is how long an unknown amount takes from one end to the other and back.
const meterTurn = 2400 * time.Millisecond

// draw paints what changed, hands it to the window and says when the view next needs a step.
func (n *nativeView) draw(now time.Time) (time.Time, error) {
	var next time.Time
	soon := func(d time.Duration) {
		if at := now.Add(d); next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for i := range n.body.inks {
		if k := &n.body.inks[i]; k.kind == inkMeter && k.value < 0 && !n.st.look.reduced && n.inPort(k.box) {
			n.touch(k.box, true)
			soon(meterFrame)
		}
	}
	if n.glide.on {
		soon(frameTime)
	}
	if n.view.Layout == core.LayoutSlides {
		for _, p := range n.pics {
			if !p.done && !p.slow {
				soon(max(minTimer, p.since.Add(slowImage).Sub(now)))
			}
		}
	}
	moved := !n.framed() && (n.x != n.drawnX || n.y != n.drawnY)
	if n.dirty.empty() && !moved && n.shown {
		return next, nil
	}
	dirty := n.dirty
	n.dirty = pxRect{}
	if err := n.paint(dirty, now); err != nil {
		return next, err
	}
	if err := n.win.draw(&n.cv, n.x, n.y, dirty); err != nil {
		return next, err
	}
	n.drawnX, n.drawnY = n.x, n.y
	n.placePage()
	if !n.shown {
		if err := n.ref.setIntended(true); err != nil {
			return next, err
		}
		n.shown = true
	}
	return next, nil
}

// inPort reports a body rectangle at least partly on screen.
func (n *nativeView) inPort(r layout.Rect) bool {
	y := n.sc.logical(n.off)
	return r.Y+r.H >= y && r.Y <= y+n.port.H
}

// paint draws the part of the view inside clip.
func (n *nativeView) paint(clip pxRect, now time.Time) error {
	c := &n.cv
	clip = clip.intersect(c.bounds())
	if clip.empty() {
		return nil
	}
	c.fillRect(c.bounds(), opaque(n.c.base), clip)
	port := n.sc.rect(n.port).intersect(clip)
	if err := n.paintSheet(&n.body, n.sc.dev(n.port.Y)-n.off, port, true, now); err != nil {
		return err
	}
	n.paintScroller(port)
	if err := n.paintSheet(&n.chrome, 0, clip, false, now); err != nil {
		return err
	}
	if n.view.Mode == core.ViewPanel {
		rad := n.sc.devf(style.RadiusCapsule)
		c.strokeBox(c.bounds(), rad, math.Max(1, n.sc.devf(1)), n.c.hairline, clip)
		c.round(rad, clip)
	}
	return nil
}

// paintScroller marks how far down a long body is.
func (n *nativeView) paintScroller(clip pxRect) {
	most := n.maxOff()
	if most == 0 {
		return
	}
	port := n.sc.rect(n.port)
	all := port.h() + most
	h := max(n.sc.dev(style.Space32), port.h()*port.h()/all)
	y := port.y0 + (port.h()-h)*n.off/most
	w, in := n.sc.dev(style.Space4), n.sc.dev(style.Space4)
	n.cv.fillBox(pxRect{port.x1 - in - w, y, port.x1 - in, y + h}, float64(w)/2, false, n.c.edge, clip)
}

// paintSheet draws a sheet's marks dy device pixels down.
func (n *nativeView) paintSheet(s *sheet, dy int, clip pxRect, body bool, now time.Time) error {
	if clip.empty() {
		return nil
	}
	// The place under the pointer and every one around it.
	hot := map[int]bool{}
	for i := range s.hits {
		if &s.hits[i] == n.over {
			for j := i + 1; j > 0; j = s.hits[j-1].up {
				hot[j] = true
			}
		}
	}
	for i := range s.inks {
		k := &s.inks[i]
		at := n.sc.rect(k.box)
		at.y0, at.y1 = at.y0+dy, at.y1+dy
		if at.intersect(clip).empty() {
			continue
		}
		if err := n.paintInk(k, at, clip, k.over > 0 && hot[k.over], now); err != nil {
			return err
		}
	}
	if body && n.tabbed.path != "" {
		at := n.sc.rect(grow(n.tabbed.box, 4))
		at.y0, at.y1 = at.y0+dy, at.y1+dy
		n.cv.strokeBox(at, n.sc.devf(style.RadiusLG+4), n.sc.devf(2), n.c.text, clip)
	}
	return nil
}

func (n *nativeView) paintInk(k *ink, at, clip pxRect, hot bool, now time.Time) error {
	c, rad := &n.cv, n.sc.devf(k.radius)
	switch k.kind {
	case inkBox:
		if at.empty() { // a hairline at least
			at.x1, at.y1 = max(at.x1, at.x0+1), max(at.y1, at.y0+1)
		}
		switch {
		case hot:
			c.fillBox(at, rad, k.top, k.hotFill, clip)
		case k.filled:
			c.fillBox(at, rad, k.top, k.fill, clip)
		}
		if k.edgeW > 0 {
			edge := k.edge
			if hot {
				edge = k.hotEdge
			}
			c.strokeBox(at, rad, math.Max(1, n.sc.devf(k.edgeW)), edge, clip)
		}
	case inkLine:
		m, err := n.t.mask(k.text, k.face)
		if err != nil {
			return err
		}
		col := k.fill
		if hot {
			col = k.hotFill
		}
		c.stamp(m, at.x0, at.y0, col, clip)
	case inkIcon:
		m, err := iconMask(k.icon, at.w())
		if err != nil {
			return fmt.Errorf("winhud: a view's icon: %w", err)
		}
		col := k.fill
		if hot {
			col = k.hotFill
		}
		c.stamp(m, at.x0, at.y0, col, clip)
	case inkMeter:
		c.fillBox(at, rad, false, k.fill, clip)
		bar := at
		if k.value >= 0 {
			bar.x1 = at.x0 + int(math.Round(float64(at.w())*k.value))
			if k.value > 0 {
				bar.x1 = max(bar.x1, at.x0+at.h())
			}
		} else {
			w := at.w() * 3 / 10
			t := 0.5
			if !n.st.look.reduced {
				turn := float64(now.UnixNano()%int64(meterTurn)) / float64(meterTurn)
				t = (1 - math.Cos(2*math.Pi*turn)) / 2
			}
			bar.x0 += int(float64(at.w()-w) * t)
			bar.x1 = bar.x0 + w
		}
		if !bar.empty() {
			c.fillBox(bar, rad, false, k.edge, clip)
		}
	case inkImage:
		return n.paintPicture(k, at, clip)
	}
	return nil
}

func (n *nativeView) paintPicture(k *ink, at, clip pxRect) error {
	p := n.pics[k.pic]
	if p == nil {
		return nil
	}
	switch {
	case p.has && p.pic.Err != nil:
		return n.paintMessage(excuse(p.pic.Err), p, at, clip)
	case p.has && p.pic.Tex != nil:
		img := p.pic.Tex
		w, h := img.w, img.h
		if !p.pic.Small || w > at.w() || h > at.h() {
			s := min(float64(at.w())/float64(w), float64(at.h())/float64(h))
			w, h = max(1, int(math.Round(float64(w)*s))), max(1, int(math.Round(float64(h)*s)))
		}
		if w != img.w || h != img.h {
			if p.fit == nil || p.fit.w != w || p.fit.h != h {
				p.fit = img.stretched(w, h)
			}
			img = p.fit
		}
		shape := roundRect{}
		if k.top { // the lower corners are outside
			low := at
			low.y1 += n.sc.dev(k.radius) + 1
			shape = newRoundRect(low, n.sc.devf(k.radius))
		}
		n.cv.blit(img, at.x0+(at.w()-w)/2, at.y0+(at.h()-h)/2, shape, clip.intersect(at))
	case p.slow:
		return n.paintMessage(copybook.StageLoading, p, at, clip)
	}
	return nil
}

// paintMessage says in place of a picture why it isn't there.
func (n *nativeView) paintMessage(key copybook.Key, p *shownPic, at, clip pxRect) error {
	f := typeScale{full: n.view.Mode == core.ViewFullscreen, cell: p.cell}.message()
	room := n.sc.logicalLen(at.w()) - 2*style.Space16
	lines := n.t.wrap(copybook.Text(key), f, room, 0)
	clip = clip.intersect(at)
	side := n.sc.dev(style.Space24)
	h := side + n.sc.dev(style.Space8) + len(lines)*n.sc.dev(f.line())
	y, mid := at.y0+(at.h()-h)/2, (at.x0+at.x1)/2
	m, err := iconMask(iconPicture, side)
	if err != nil {
		return fmt.Errorf("winhud: a view's icon: %w", err)
	}
	n.cv.stamp(m, mid-side/2, y, n.c.muted, clip)
	y += side + n.sc.dev(style.Space8)
	for _, l := range lines {
		m, err := n.t.mask(l, f)
		if err != nil {
			return err
		}
		n.cv.stamp(m, mid-n.sc.dev(n.t.width(l, f))/2, y, n.c.muted, clip)
		y += n.sc.dev(f.line())
	}
	return nil
}
