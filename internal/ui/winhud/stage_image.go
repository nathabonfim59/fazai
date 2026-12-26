package winhud

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"os"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/svg"
)

// Images of views, decoded in Go: neither Windows' nor macOS's own decoders are given a file a
// plugin chose, and every system shows the same.

type picture = kit.Picture[*canvas]

// bigDecode lets one large image at a time hold its full-size copy.
var bigDecode sync.Mutex

// decodeFile is what decodeView guards. Variable for tests.
var decodeFile = decodeInto

// decodeView reads the image at k.Path, scaled to fit k's box. It runs on a worker.
func decodeView(k kit.ImageKey) (pic *picture) {
	pic = &picture{}
	defer func() {
		// A file a plugin chose must never end fazai, whatever a decoder makes of it.
		if r := recover(); r != nil {
			slog.Warn("winhud: a view's image could not be decoded", "panic", r)
			*pic = picture{Stamp: pic.Stamp, Err: kit.ErrBroken}
		}
	}()
	if err := decodeFile(pic, k); err != nil {
		slog.Debug("winhud: a view's image isn't shown", "err", err)
		pic.Err = err
	}
	return pic
}

func decodeInto(pic *picture, k kit.ImageKey) error {
	h, err := kit.ReadHeader(k.Path)
	pic.Stamp = h.Stamp
	if err != nil {
		return err
	}
	if h.Format == kit.FormatSVG {
		return decodeSVG(pic, k)
	}
	if h.W*h.H > kit.BigImage {
		bigDecode.Lock()
		defer bigDecode.Unlock()
	}
	f, err := os.Open(k.Path)
	if err != nil {
		return errors.Join(kit.ErrUnreadable, err)
	}
	defer f.Close()
	src, turn, err := readImage(f, h.Format)
	if err != nil {
		return err
	}
	b := src.Bounds()
	// The header was checked against the size limit; the file may have changed since.
	if b.Empty() || b.Dx() != h.W || b.Dy() != h.H {
		return fmt.Errorf("%w: it is %v, its header says %d×%d", kit.ErrBroken, b, h.W, h.H)
	}
	w, ht := b.Dx(), b.Dy()
	if turn >= 5 { // on its side
		w, ht = ht, w
	}
	pic.Ratio = float64(w) / float64(ht)
	outW, outH := kit.FitImage(w, ht, k.W, k.H)
	pic.Small = outW == w*kit.MaxEnlarge && w < outW
	if !pic.Small {
		// Never more pixels than the file has: the painter stretches them as well.
		outW, outH = min(outW, w), min(outH, ht)
	}
	if outW > maxViewSide || outH > maxViewSide || outW > maxViewBytes/4/outH {
		return kit.ErrTooLarge
	}
	inW, inH := outW, outH
	if turn >= 5 {
		inW, inH = outH, outW
	}
	img := orient(shrink(src, inW, inH), turn)
	pic.Tex = onBoard(img)
	pic.W, pic.H = outW, outH
	return nil
}

// decodeSVG draws the file for k's box, at whatever size the renderer finds quick enough.
func decodeSVG(pic *picture, k kit.ImageKey) error {
	f, err := os.Open(k.Path)
	if err != nil {
		return errors.Join(kit.ErrUnreadable, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, pic.Stamp.Size)) // checked against the limit
	if err != nil {
		return errors.Join(kit.ErrUnreadable, err)
	}
	img, err := svg.Render(context.Background(), data, k.W, k.H)
	switch {
	case errors.Is(err, svg.ErrSlow):
		return errors.Join(kit.ErrTooLarge, err)
	case err != nil:
		return errors.Join(kit.ErrBroken, err)
	}
	pic.W, pic.H = img.Rect.Dx(), img.Rect.Dy()
	pic.Ratio = float64(pic.W) / float64(pic.H)
	pic.Tex = onBoard(img)
	return nil
}

// readImage decodes the first frame of f and says how a camera held it, 1 to 8 as in EXIF.
func readImage(f io.ReadSeeker, format string) (img image.Image, turn int, err error) {
	turn = 1
	r := bufio.NewReader(f)
	switch format {
	case kit.FormatPNG:
		img, err = png.Decode(r)
	case kit.FormatGIF:
		img, err = firstFrame(r)
	case kit.FormatJPEG:
		turn = orientation(r)
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, 0, errors.Join(kit.ErrUnreadable, err)
		}
		r.Reset(f)
		img, err = jpeg.Decode(r)
	case kit.FormatWebP:
		if head, _ := r.Peek(21); len(head) == 21 && string(head[12:16]) == "VP8X" && head[20]&2 != 0 {
			img, err = firstWebP(r)
		} else {
			img, err = webp.Decode(r)
		}
	default:
		return nil, 0, kit.NoLoaderError{Format: format}
	}
	if err != nil {
		return nil, 0, errors.Join(kit.ErrBroken, err)
	}
	return img, turn, nil
}

// firstFrame is a GIF's first picture on its whole screen, which it need not fill.
func firstFrame(r *bufio.Reader) (image.Image, error) {
	head, err := r.Peek(10)
	if err != nil {
		return nil, err
	}
	screen := image.Rect(0, 0, int(binary.LittleEndian.Uint16(head[6:])), int(binary.LittleEndian.Uint16(head[8:])))
	img, err := gif.Decode(r)
	if err != nil || img.Bounds() == screen {
		return img, err
	}
	out := image.NewRGBA(screen)
	draw.Draw(out, img.Bounds(), img, img.Bounds().Min, draw.Src)
	return out, nil
}

// firstWebP is an animation's first picture on its whole canvas. The decoder knows no animations,
// but a frame holds just what a still file does, so it is handed over as one.
func firstWebP(r io.Reader) (image.Image, error) {
	var head [30]byte // RIFF, WEBP and the VP8X chunk
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	u24 := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	canvas := image.Rect(0, 0, u24(head[24:])+1, u24(head[27:])+1)
	for {
		var h [8]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		if string(h[:4]) != "ANMF" {
			if _, err := io.CopyN(io.Discard, r, n+n&1); err != nil {
				return nil, err
			}
			continue
		}
		frame, err := io.ReadAll(io.LimitReader(r, n))
		if err != nil {
			return nil, err
		}
		if int64(len(frame)) != n || n < 24 {
			return nil, io.ErrUnexpectedEOF
		}
		at := image.Pt(u24(frame)*2, u24(frame[3:])*2)
		body := frame[16:]
		vp8x := append([]byte("VP8X\x0a\x00\x00\x00\x00\x00\x00\x00"), frame[6:12]...)
		if string(body[:4]) == "ALPH" {
			vp8x[8] = 1 << 4 // see-through
		}
		file := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(4+len(vp8x)+len(body)))
		file = append(append(append(file, "WEBP"...), vp8x...), body...)
		if string(body[:4]) == "VP8L" { // it knows its own transparency
			file = binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(4+len(body)))
			file = append(append(file, "WEBP"...), body...)
		}
		// The frame's own size is checked before its pixels are made.
		c, err := webp.DecodeConfig(bytes.NewReader(file))
		if err != nil {
			return nil, err
		}
		if !image.Rect(0, 0, c.Width, c.Height).Add(at).In(canvas) {
			return nil, errors.New("webp: a frame is outside its canvas")
		}
		img, err := webp.Decode(bytes.NewReader(file))
		if err != nil || img.Bounds() == canvas {
			return img, err
		}
		out := image.NewRGBA(canvas)
		draw.Draw(out, img.Bounds().Add(at), img, img.Bounds().Min, draw.Src)
		return out, nil
	}
}

// shrink is src at w×h. Far smaller than the source, it first averages whole blocks of pixels,
// a strip at a time, so no detail turns into noise and no second full-size copy is made.
func shrink(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	if n := min(b.Dx()/w, b.Dy()/h); n >= 2 {
		src = averaged(src, n)
		b = src.Bounds()
	}
	if rgba, ok := src.(*image.RGBA); ok && b.Dx() == w && b.Dy() == h {
		return rgba
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if b.Dx() == w && b.Dy() == h {
		draw.Draw(out, out.Rect, src, b.Min, draw.Src)
	} else {
		draw.BiLinear.Scale(out, out.Rect, src, b, draw.Src, nil)
	}
	return out
}

// averaged is src with each n×n block made one pixel; what is left at the right and bottom, less
// than a block, joins the last one's share by being dropped evenly from both sides.
func averaged(src image.Image, n int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx()/n, b.Dy()/n
	x0, y0 := b.Min.X+(b.Dx()-w*n)/2, b.Min.Y+(b.Dy()-h*n)/2
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	strip := image.NewRGBA(image.Rect(0, 0, w*n, n))
	area := uint32(n * n)
	sums := make([]uint32, w*4)
	for y := range h {
		draw.Draw(strip, strip.Rect, src, image.Pt(x0, y0+y*n), draw.Src)
		clear(sums)
		for sy := range n {
			row := strip.Pix[sy*strip.Stride:][:w*n*4]
			for x := range w {
				s := sums[x*4 : x*4+4 : x*4+4]
				for px := row[x*n*4:][:n*4]; len(px) >= 4; px = px[4:] {
					s[0] += uint32(px[0])
					s[1] += uint32(px[1])
					s[2] += uint32(px[2])
					s[3] += uint32(px[3])
				}
			}
		}
		to := out.Pix[y*out.Stride:]
		for i, s := range sums {
			to[i] = uint8((s + area/2) / area)
		}
	}
	return out
}

// orient turns an image as the camera was held.
func orient(m *image.RGBA, turn int) *image.RGBA {
	if turn < 2 || turn > 8 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	ow, oh := w, h
	if turn >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := range oh {
		for x := range ow {
			sx, sy := x, y
			switch turn {
			case 2:
				sx = w - 1 - x
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			copy(out.Pix[y*out.Stride+x*4:][:4], m.Pix[sy*m.Stride+sx*4:][:4])
		}
	}
	return out
}

// orientation reads a JPEG's EXIF orientation, 1 when it has none.
func orientation(r *bufio.Reader) int {
	var b [4]byte
	if _, err := io.ReadFull(r, b[:2]); err != nil || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil || b[0] != 0xff || b[1] == 0xda {
			return 1
		}
		n := int(binary.BigEndian.Uint16(b[2:])) - 2
		if n < 0 {
			return 1
		}
		if b[1] != 0xe1 {
			if _, err := r.Discard(n); err != nil {
				return 1
			}
			continue
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(r, seg); err != nil {
			return 1
		}
		if len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
	}
}

func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.LittleEndian
	if string(b[:2]) == "MM" {
		order = binary.BigEndian
	}
	at := uint64(order.Uint32(b[4:]))
	if at+2 > uint64(len(b)) {
		return 1
	}
	n := uint64(order.Uint16(b[at:]))
	for i := range n {
		e := at + 2 + i*12
		if e+12 > uint64(len(b)) {
			return 1
		}
		if order.Uint16(b[e:]) == 0x0112 {
			if v := int(order.Uint16(b[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// onBoard is m as the painter's pixels, see-through parts over the checkered board.
func onBoard(m *image.RGBA) *canvas {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	out := &canvas{pix: make([]byte, w*h*4), w: w, h: h}
	for y := range h {
		from, to := m.Pix[y*m.Stride:][:w*4], out.pix[y*w*4:][:w*4]
		for x := 0; x < w; x++ {
			i := x * 4
			a := uint32(from[i+3])
			r, g, b := from[i], from[i+1], from[i+2]
			if a != 0xff {
				gray := uint32(kit.CheckDark & 0xff)
				if (x/kit.CheckSize+y/kit.CheckSize)%2 == 1 {
					gray = kit.CheckLight & 0xff
				}
				back := div255(gray * (0xff - a))
				r, g, b = uint8(min(0xff, uint32(r)+back)), uint8(min(0xff, uint32(g)+back)), uint8(min(0xff, uint32(b)+back))
			}
			to[i], to[i+1], to[i+2], to[i+3] = b, g, r, 0xff
		}
	}
	return out
}

// stretched is c at w×h.
func (c *canvas) stretched(w, h int) *canvas {
	// Four equal channels: which one is red does not matter to a scaler.
	src := &image.RGBA{Pix: c.pix, Stride: c.w * 4, Rect: image.Rect(0, 0, c.w, c.h)}
	out := shrink(src, w, h)
	return &canvas{pix: out.Pix, w: w, h: h}
}

// excuse is the sentence shown in place of an image. What this system can't open has no package
// to install.
func excuse(err error) copybook.Key {
	if _, ok := errors.AsType[kit.NoLoaderError](err); ok {
		return copybook.StageImageFormat
	}
	return kit.Excuse(err)
}
