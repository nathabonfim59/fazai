//go:build windows

package winhud

import "errors"

// gdiFaces draws views' text at one DPI: gdiText with a font for each size and weight a view
// asks for, made when it first does.
type gdiFaces struct {
	t     *gdiText
	fonts map[face]uintptr
}

var _ faces = (*gdiFaces)(nil)

func newGDIFaces(sc scale) (*gdiFaces, error) {
	t, err := newGDIText(sc)
	if err != nil {
		return nil, err
	}
	return &gdiFaces{t: t, fonts: map[face]uintptr{}}, nil
}

func (g *gdiFaces) scale() scale { return g.t.sc }

func (g *gdiFaces) font(f face) (uintptr, error) {
	f.digits = false // every digit of these faces is equally wide already
	if h := g.fonts[f]; h != 0 {
		return h, nil
	}
	names := uiFaces
	if f.mono {
		names = monoFaces
	}
	h, _, err := g.t.makeFont(f.size, f.weight, false, names, f.mono)
	if err != nil {
		return 0, err
	}
	g.fonts[f] = h
	return h, nil
}

func (g *gdiFaces) width(s string, f face) (int, error) {
	h, err := g.font(f)
	if err != nil {
		return 0, err
	}
	u, err := utf16Of(s)
	if err != nil {
		return 0, err
	}
	sz, err := g.t.extent(u, h)
	if err != nil {
		return 0, err
	}
	return int((int64(sz.cx)*baseDPI + int64(g.t.sc.dpi) - 1) / int64(g.t.sc.dpi)), nil
}

func (g *gdiFaces) draw(m mask, s string, f face) error {
	h, err := g.font(f)
	if err != nil {
		return err
	}
	return g.t.drawIn(m, s, h)
}

func (g *gdiFaces) close() error {
	var errs []error
	for _, h := range g.fonts {
		errs = append(errs, g.t.deleteFont(h))
	}
	clear(g.fonts)
	return errors.Join(append(errs, g.t.close())...)
}
