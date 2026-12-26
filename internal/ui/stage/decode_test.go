//go:build linux

package stage

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
)

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func encoded(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDecodeScales(t *testing.T) {
	p := write(t, "a.png", encoded(t, 400, 200))
	for _, c := range []struct{ boxW, boxH, w, h int }{{100, 100, 100, 50}, {800, 800, 400, 200}} {
		pic := decodeImage(kit.ImageKey{Path: p, W: c.boxW, H: c.boxH})
		if pic.Err != nil || pic.W != c.w || pic.H != c.h || pic.Ratio != 2 || pic.Small {
			t.Errorf("in %dx%d: %dx%d ratio %v small %v, %v; want %dx%d", c.boxW, c.boxH, pic.W, pic.H, pic.Ratio, pic.Small, pic.Err, c.w, c.h)
		}
		free(pic.Tex)
	}
	tiny := decodeImage(kit.ImageKey{Path: write(t, "t.png", encoded(t, 10, 10)), W: 800, H: 800})
	if !tiny.Small || tiny.W != 10*kit.MaxEnlarge {
		t.Errorf("a tiny image is %dx%d, small %v", tiny.W, tiny.H, tiny.Small)
	}
	free(tiny.Tex)
	if pic := decodeImage(kit.ImageKey{Path: write(t, "b.png", encoded(t, 400, 400)[:80]), W: 100, H: 100}); !errors.Is(pic.Err, kit.ErrBroken) || pic.Tex != nil {
		t.Errorf("a cut file: %v", pic.Err)
	}
	runtime.GC()
}
