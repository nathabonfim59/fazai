package stage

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
	case formatPNG:
		err = png.Encode(&b, im)
	case formatJPEG:
		err = jpeg.Encode(&b, im, nil)
	case formatGIF:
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
	huge := encoded(t, formatPNG, 10, 10)
	binary.BigEndian.PutUint32(huge[16:], 40000) // the header's own checksum no longer fits either
	for _, c := range []struct {
		name   string
		data   []byte
		format string
		w, h   int
		err    error
	}{
		{"a.png", encoded(t, formatPNG, 30, 20), formatPNG, 30, 20, nil},
		{"wrong-name.png", encoded(t, formatJPEG, 30, 20), formatJPEG, 30, 20, nil},
		{"a.gif", encoded(t, formatGIF, 30, 20), formatGIF, 30, 20, nil},
		{"a.svg", []byte("\xef\xbb\xbf<?xml version='1.0'?>\n<svg xmlns='http://www.w3.org/2000/svg'/>"), formatSVG, 0, 0, nil},
		{"x.webp", webp("VP8X", 0, 0, 0, 0, 0x2b, 1, 0, 0xc7, 0, 0), formatWebP, 300, 200, nil},
		{"l.webp", webp("VP8L", 0x2f, 0x2b, 0xc1, 0x31, 0), formatWebP, 300, 200, nil},
		{"l.webp", webp("VP8 ", 0, 0, 0, 0x9d, 1, 0x2a, 0x2c, 1, 0xc8, 0), formatWebP, 300, 200, nil},
		{"cut.png", encoded(t, formatPNG, 30, 20)[:20], "", 0, 0, errBroken},
		{"large.png", huge, "", 0, 0, errBroken},
		{"large.webp", webp("VP8X", 0, 0, 0, 0, 0xff, 0x4f, 0, 0xff, 0x4f, 0), formatWebP, 20480, 20480, errTooLarge},
		{"text.png", []byte("hello"), "", 0, 0, errUnsupported},
		{"empty.png", nil, "", 0, 0, errUnsupported},
	} {
		h, err := readHeader(write(t, c.name, c.data))
		if !errors.Is(err, c.err) || h.format != c.format || h.w != c.w || h.h != c.h {
			t.Errorf("%s: %q %dx%d, %v; want %q %dx%d, %v", c.name, h.format, h.w, h.h, err, c.format, c.w, c.h, c.err)
		}
	}
	if _, err := readHeader(filepath.Join(t.TempDir(), "none")); !errors.Is(err, errMissing) {
		t.Errorf("a missing file: %v", err)
	}
	if _, err := readHeader(t.TempDir()); !errors.Is(err, errUnreadable) {
		t.Errorf("a folder: %v", err)
	}
}
