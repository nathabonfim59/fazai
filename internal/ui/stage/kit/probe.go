// Package stage draws plugin views (core.View): a full screen or a window for looking at things
// together with fazai, and a small panel in a corner. The host creates one Stage at activation
// and calls it on the GTK main thread; images are read and scaled on workers of their own.
package kit

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // header sizes
	_ "image/jpeg" // header sizes
	_ "image/png"  // header sizes
	"io"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// Limits on what is decoded. A plugin names the files, so a header is read and checked before
// any pixel is: maxPixels keeps the one full-size copy a decode needs under 400 MB.
const (
	maxPixels  = 100_000_000
	maxSide    = 32767
	maxFile    = 256 << 20
	maxSVGFile = 16 << 20
)

// Why an image isn't shown. The UI has one plain sentence for each.
var (
	ErrMissing     = errors.New("no such image")
	ErrUnreadable  = errors.New("can't read the image file")
	ErrUnsupported = errors.New("not a PNG, JPEG, WebP, GIF or SVG image")
	ErrTooLarge    = errors.New("the image is too large")
	ErrBroken      = errors.New("the image is damaged")
)

// NoLoaderError is a format this system's gdk-pixbuf can't decode.
type NoLoaderError struct{ Format string }

func (e NoLoaderError) Error() string { return "no gdk-pixbuf loader for " + e.Format }

// Formats, named as gdk-pixbuf names its loaders.
const (
	FormatPNG  = "png"
	FormatJPEG = "jpeg"
	FormatGIF  = "gif"
	FormatWebP = "webp"
	FormatSVG  = "svg"
)

// Stamp tells one version of a file from another.
type Stamp struct {
	Mod  time.Time
	Size int64
}

// Header is what a file says about itself before it is decoded.
type Header struct {
	Format string
	W, H   int // 0 for an SVG, which has no size of its own that matters
	Stamp  Stamp
}

func StatImage(path string) (Stamp, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Stamp{}, openError(err)
	}
	return Stamp{fi.ModTime(), fi.Size()}, nil
}

func openError(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrMissing
	}
	return fmt.Errorf("%w: %w", ErrUnreadable, err)
}

// ReadHeader identifies an image by its content, never its name, and reads its size.
func ReadHeader(path string) (Header, error) {
	// Nonblocking, so a pipe with that name can't hold the worker; only regular files go on.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Header{}, openError(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Header{}, openError(err)
	}
	h := Header{Stamp: Stamp{fi.ModTime(), fi.Size()}}
	if !fi.Mode().IsRegular() {
		return h, ErrUnreadable
	}
	r := bufio.NewReaderSize(f, 4096)
	head, err := r.Peek(4096)
	if err != nil && !errors.Is(err, io.EOF) {
		return h, openError(err)
	}
	if h.Format, h.W, h.H, err = identify(head, r); err != nil {
		return h, err
	}
	limit := int64(maxFile)
	if h.Format == FormatSVG {
		limit = maxSVGFile
	}
	if h.Stamp.Size > limit || h.W > maxSide || h.H > maxSide || h.W*h.H > maxPixels {
		return h, ErrTooLarge
	}
	return h, nil
}

func identify(head []byte, r io.Reader) (format string, w, h int, err error) {
	if w, h, ok := webpSize(head); ok {
		return FormatWebP, w, h, nil
	}
	if isSVG(head) {
		return FormatSVG, 0, 0, nil
	}
	known := bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")) || bytes.HasPrefix(head, []byte("\xff\xd8")) ||
		bytes.HasPrefix(head, []byte("GIF8")) || isWebP(head)
	cfg, format, err := image.DecodeConfig(r)
	switch {
	case err != nil && known:
		return "", 0, 0, fmt.Errorf("%w: %w", ErrBroken, err)
	case err != nil:
		return "", 0, 0, ErrUnsupported
	case cfg.Width <= 0 || cfg.Height <= 0:
		return "", 0, 0, ErrBroken
	}
	return format, cfg.Width, cfg.Height, nil
}

func isWebP(b []byte) bool {
	return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
}

// webpSize reads the canvas size of the three kinds of WebP file.
func webpSize(b []byte) (w, h int, ok bool) {
	if !isWebP(b) || len(b) < 30 {
		return 0, 0, false
	}
	switch string(b[12:16]) {
	case "VP8X":
		u24 := func(p []byte) int { return int(p[0]) | int(p[1])<<8 | int(p[2])<<16 }
		return u24(b[24:]) + 1, u24(b[27:]) + 1, true
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, false
		}
		v := binary.LittleEndian.Uint32(b[21:])
		return int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1, true
	case "VP8 ":
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, false
		}
		w, h = int(binary.LittleEndian.Uint16(b[26:])&0x3fff), int(binary.LittleEndian.Uint16(b[28:])&0x3fff)
		return w, h, w > 0 && h > 0
	}
	return 0, 0, false
}

// isSVG accepts text that starts with a tag and opens an svg element early on.
func isSVG(head []byte) bool {
	b := bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(b, []byte("<")) && bytes.Contains(b, []byte("<svg"))
}
