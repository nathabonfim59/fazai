//go:build linux

package stage

import (
	"errors"
	"log/slog"
	"math"
	"sync"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
)

const (
	// maxEnlarge is how far a small bitmap grows to fill its box. Past it there is only blur.
	maxEnlarge = 4
	// The board under see-through images is mid gray, so black and white drawings both show.
	checkSize  = 16
	checkDark  = 0x767676
	checkLight = 0x828282
)

// bigDecode lets one large image at a time hold its full-size copy.
var bigDecode sync.Mutex

// loaders are the formats gdk-pixbuf can decode here. PNG, JPEG and GIF always work; WebP and
// SVG need their loader installed (webp-pixbuf-loader and librsvg, or glycin).
var loaders = sync.OnceValue(func() map[string]bool {
	m := make(map[string]bool)
	for _, f := range gdkpixbuf.PixbufGetFormats() {
		m[f.Name()] = !f.IsDisabled()
	}
	return m
})

// decodeImage reads the image at k.path, scaled to fit k's box. It runs on a worker: gdk-pixbuf
// and memory textures are free of GTK's thread, and everything but the texture is released here.
func decodeImage(k imageKey) *picture {
	pic, err := decode(k)
	if err != nil {
		slog.Debug("ui: a view's image isn't shown", "err", err)
		pic.err = err
	}
	return pic
}

func decode(k imageKey) (*picture, error) {
	h, err := readHeader(k.path)
	pic := &picture{stamp: h.stamp}
	if err != nil {
		return pic, err
	}
	if !loaders()[h.format] {
		return pic, noLoaderError{h.format}
	}
	if h.w*h.h > bigImage {
		bigDecode.Lock()
		defer bigDecode.Unlock()
	}
	var src *gdkpixbuf.Pixbuf
	if h.format == formatSVG {
		src, err = gdkpixbuf.NewPixbufFromFileAtScale(k.path, k.w, k.h, true)
	} else {
		src, err = gdkpixbuf.NewPixbufFromFile(k.path)
	}
	if err != nil || src == nil {
		return pic, errors.Join(errBroken, err)
	}
	defer coreglib.Destroy(src)
	if up := src.ApplyEmbeddedOrientation(); up != nil && up.Native() != src.Native() {
		defer coreglib.Destroy(up)
		src = up
	}

	w, ht := src.Width(), src.Height()
	pic.ratio = float64(w) / float64(ht)
	outW, outH := fitImage(w, ht, k.w, k.h)
	pic.small = outW == w*maxEnlarge && w < outW
	if !pic.small {
		// Never more pixels than the file has: GTK stretches them as well.
		outW, outH = min(outW, w), min(outH, ht)
	}
	out := src
	switch {
	case src.HasAlpha():
		out = src.CompositeColorSimple(outW, outH, gdkpixbuf.InterpBilinear, 255, checkSize, checkDark, checkLight)
	case outW != w || outH != ht:
		out = src.ScaleSimple(outW, outH, gdkpixbuf.InterpBilinear)
	}
	if out == nil {
		return pic, errTooLarge // gdk-pixbuf had no memory for it
	}
	if out != src {
		defer coreglib.Destroy(out)
	}
	pic.tex = gdk.NewTextureForPixbuf(out)
	pic.w, pic.h = outW, outH
	return pic, nil
}

// fitImage is the largest size with w:h's proportions inside the box, at most maxEnlarge times
// the image.
func fitImage(w, h, boxW, boxH int) (int, int) {
	s := min(float64(boxW)/float64(w), float64(boxH)/float64(h), maxEnlarge)
	return max(1, int(math.Round(float64(w)*s))), max(1, int(math.Round(float64(h)*s)))
}
