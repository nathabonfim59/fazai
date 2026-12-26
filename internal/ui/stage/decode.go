//go:build linux

package stage

import (
	"errors"
	"log/slog"
	"sync"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"

	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
)

type (
	picture = kit.Picture[*gdk.Texture]
	loader  = kit.Loader[*gdk.Texture]
)

// free drops a texture's pixels. The collector does not see how large they are.
func free(t *gdk.Texture) { coreglib.Destroy(t) }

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

// decodeImage reads the image at k.Path, scaled to fit k's box. It runs on a worker: gdk-pixbuf
// and memory textures are free of GTK's thread, and everything but the texture is released here.
func decodeImage(k kit.ImageKey) *picture {
	pic, err := decode(k)
	if err != nil {
		slog.Debug("ui: a view's image isn't shown", "err", err)
		pic.Err = err
	}
	return pic
}

func decode(k kit.ImageKey) (*picture, error) {
	h, err := kit.ReadHeader(k.Path)
	pic := &picture{Stamp: h.Stamp}
	if err != nil {
		return pic, err
	}
	if !loaders()[h.Format] {
		return pic, kit.NoLoaderError{Format: h.Format}
	}
	if h.W*h.H > kit.BigImage {
		bigDecode.Lock()
		defer bigDecode.Unlock()
	}
	var src *gdkpixbuf.Pixbuf
	if h.Format == kit.FormatSVG {
		src, err = gdkpixbuf.NewPixbufFromFileAtScale(k.Path, k.W, k.H, true)
	} else {
		src, err = gdkpixbuf.NewPixbufFromFile(k.Path)
	}
	if err != nil || src == nil {
		return pic, errors.Join(kit.ErrBroken, err)
	}
	defer coreglib.Destroy(src)
	if up := src.ApplyEmbeddedOrientation(); up != nil && up.Native() != src.Native() {
		defer coreglib.Destroy(up)
		src = up
	}

	w, ht := src.Width(), src.Height()
	pic.Ratio = float64(w) / float64(ht)
	outW, outH := kit.FitImage(w, ht, k.W, k.H)
	pic.Small = outW == w*kit.MaxEnlarge && w < outW
	if !pic.Small {
		// Never more pixels than the file has: GTK stretches them as well.
		outW, outH = min(outW, w), min(outH, ht)
	}
	out := src
	switch {
	case src.HasAlpha():
		out = src.CompositeColorSimple(outW, outH, gdkpixbuf.InterpBilinear, 255, kit.CheckSize, kit.CheckDark, kit.CheckLight)
	case outW != w || outH != ht:
		out = src.ScaleSimple(outW, outH, gdkpixbuf.InterpBilinear)
	}
	if out == nil {
		return pic, kit.ErrTooLarge // gdk-pixbuf had no memory for it
	}
	if out != src {
		defer coreglib.Destroy(out)
	}
	pic.Tex = gdk.NewTextureForPixbuf(out)
	pic.W, pic.H = outW, outH
	return pic, nil
}
