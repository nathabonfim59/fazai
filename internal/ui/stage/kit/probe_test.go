package kit

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func encoded(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	im := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	var err error
	switch format {
	case FormatPNG:
		err = png.Encode(&b, im)
	case FormatJPEG:
		err = jpeg.Encode(&b, im, nil)
	case FormatGIF:
		err = gif.Encode(&b, im, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func webp(kind string, body ...byte) []byte {
	b := append([]byte("RIFF\x00\x00\x00\x00WEBP"+kind+"\x00\x00\x00\x00"), body...)
	return append(b, make([]byte, 40)...)
}

func TestReadHeader(t *testing.T) {
	huge := encoded(t, FormatPNG, 10, 10)
	binary.BigEndian.PutUint32(huge[16:], 40000) // the header's own checksum no longer fits either
	for _, c := range []struct {
		name   string
		data   []byte
		format string
		w, h   int
		err    error
	}{
		{"a.png", encoded(t, FormatPNG, 30, 20), FormatPNG, 30, 20, nil},
		{"wrong-name.png", encoded(t, FormatJPEG, 30, 20), FormatJPEG, 30, 20, nil},
		{"a.gif", encoded(t, FormatGIF, 30, 20), FormatGIF, 30, 20, nil},
		{"a.svg", []byte("\xef\xbb\xbf<?xml version='1.0'?>\n<svg xmlns='http://www.w3.org/2000/svg'/>"), FormatSVG, 0, 0, nil},
		{"x.webp", webp("VP8X", 0, 0, 0, 0, 0x2b, 1, 0, 0xc7, 0, 0), FormatWebP, 300, 200, nil},
		{"l.webp", webp("VP8L", 0x2f, 0x2b, 0xc1, 0x31, 0), FormatWebP, 300, 200, nil},
		{"l.webp", webp("VP8 ", 0, 0, 0, 0x9d, 1, 0x2a, 0x2c, 1, 0xc8, 0), FormatWebP, 300, 200, nil},
		{"cut.png", encoded(t, FormatPNG, 30, 20)[:20], "", 0, 0, ErrBroken},
		{"large.png", huge, "", 0, 0, ErrBroken},
		{"large.webp", webp("VP8X", 0, 0, 0, 0, 0xff, 0x4f, 0, 0xff, 0x4f, 0), FormatWebP, 20480, 20480, ErrTooLarge},
		{"text.png", []byte("hello"), "", 0, 0, ErrUnsupported},
		{"empty.png", nil, "", 0, 0, ErrUnsupported},
	} {
		h, err := ReadHeader(write(t, c.name, c.data))
		if !errors.Is(err, c.err) || h.Format != c.format || h.W != c.w || h.H != c.h {
			t.Errorf("%s: %q %dx%d, %v; want %q %dx%d, %v", c.name, h.Format, h.W, h.H, err, c.format, c.w, c.h, c.err)
		}
	}
	if _, err := ReadHeader(filepath.Join(t.TempDir(), "none")); !errors.Is(err, ErrMissing) {
		t.Errorf("a missing file: %v", err)
	}
	if _, err := ReadHeader(t.TempDir()); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a folder: %v", err)
	}
}
