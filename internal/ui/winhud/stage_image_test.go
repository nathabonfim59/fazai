package winhud

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

func tempFile(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func (c *canvas) rgb(x, y int) style.RGB {
	i := (y*c.w + x) * 4
	return style.RGB{R: c.pix[i+2], G: c.pix[i+1], B: c.pix[i]}
}

func near(a, b style.RGB) bool {
	d := func(x, y uint8) bool { return max(x, y)-min(x, y) < 40 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
}

// turnedJPEG is a picture with a red top left quarter and the rest blue, held as turn says.
func turnedJPEG(t *testing.T, turn int, order binary.AppendByteOrder, mark string) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 320, 160))
	for y := range 160 {
		for x := range 320 {
			c := color.RGBA{B: 255, A: 255}
			if x < 160 && y < 80 {
				c = color.RGBA{R: 255, A: 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	exif := []byte("Exif\x00\x00" + mark)
	exif = order.AppendUint16(exif, 42)
	exif = order.AppendUint32(exif, 8)
	exif = order.AppendUint16(exif, 1)
	exif = order.AppendUint16(exif, 0x0112)
	exif = order.AppendUint16(exif, 3)
	exif = order.AppendUint32(exif, 1)
	exif = order.AppendUint16(exif, uint16(turn))
	exif = append(exif, 0, 0, 0, 0, 0, 0)
	out := append([]byte{0xff, 0xd8, 0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(len(exif)+2))...)
	return append(append(out, exif...), b.Bytes()[2:]...)
}

func TestStageDecodeTurnsPhotos(t *testing.T) {
	red, blue := style.RGB{R: 255}, style.RGB{B: 255}
	for turn, corner := range map[int][2]int{1: {0, 0}, 2: {1, 0}, 3: {1, 1}, 4: {0, 1}, 5: {0, 0}, 6: {1, 0}, 7: {1, 1}, 8: {0, 1}} {
		order, mark := binary.AppendByteOrder(binary.LittleEndian), "II"
		if turn%2 == 0 {
			order, mark = binary.BigEndian, "MM"
		}
		p := decodeView(kit.ImageKey{Path: tempFile(t, "p.jpg", turnedJPEG(t, turn, order, mark)), W: 160, H: 160})
		if p.Err != nil {
			t.Errorf("turn %d: %v", turn, p.Err)
			continue
		}
		w, h := 160, 80
		if turn >= 5 {
			w, h = 80, 160
		}
		if p.W != w || p.H != h || p.Tex.w != w || p.Tex.h != h {
			t.Errorf("turn %d is %d×%d, want %d×%d", turn, p.W, p.H, w, h)
			continue
		}
		for cy := range 2 {
			for cx := range 2 {
				want := blue
				if corner == [2]int{cx, cy} {
					want = red
				}
				if got := p.Tex.rgb(w/4+cx*w/2, h/4+cy*h/2); !near(got, want) {
					t.Errorf("turn %d: corner %d,%d is %v, want %v", turn, cx, cy, got, want)
				}
			}
		}
	}
}

func TestStageDecodeFormats(t *testing.T) {
	pal := color.Palette{color.RGBA{A: 0}, color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	first := image.NewPaletted(image.Rect(10, 10, 20, 20), pal)
	second := image.NewPaletted(image.Rect(0, 0, 40, 40), pal)
	for i := range first.Pix {
		first.Pix[i] = 1
	}
	for i := range second.Pix {
		second.Pix[i] = 2
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{5, 5}, Config: image.Config{ColorModel: pal, Width: 40, Height: 40}}); err != nil {
		t.Fatal(err)
	}
	p := decodeView(kit.ImageKey{Path: tempFile(t, "a.gif", b.Bytes()), W: 40, H: 40})
	if p.Err != nil || p.W != 40 || p.H != 40 || p.Tex.rgb(15, 15) != (style.RGB{R: 255}) || p.Tex.rgb(30, 30).R > 0x90 {
		t.Errorf("a GIF's first frame: %+v", p.Err)
	}
	still, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	if p := decodeView(kit.ImageKey{Path: tempFile(t, "a.webp", still), W: 40, H: 40}); p.Err != nil || !p.Small {
		t.Errorf("a WebP: %v", p.Err)
	}
	jpg := turnedJPEG(t, 1, binary.LittleEndian, "II")
	if p := decodeView(kit.ImageKey{Path: tempFile(t, "cut.jpg", jpg[:len(jpg)/2]), W: 40, H: 40}); !errors.Is(p.Err, kit.ErrBroken) {
		t.Errorf("half a JPEG: %v", p.Err)
	}
}

// An animated WebP shows its first picture where that lies on the canvas, and no later one.
func TestStageDecodeAnimatedWebP(t *testing.T) {
	for name, text := range map[string]string{
		"lossy":       "UklGRvAAAABXRUJQVlA4WAoAAAACAAAAJwAAJwAAQU5JTQYAAAAAAAAAAABBTk1GUgAAAAUAAAUAAAkAAAkAADIAAAJWUDggOgAAALABAJ0BKgoACgAAwBIloAADXxQWlwAA/v1REJ//93m//7nz//ufP+L3//+tHP//V0X//V0X/rKwAABBTk1GagAAAAAAAAAAACcAACcAADIAAABWUDggUgAAAFQFAJ0BKigAKAA+MRaIRAI4AABglnAHYA/AD9ADK1qIvYMTFhOYAWK5wFgvcOFqh+WaAAD++RYP//0TOg6TH/0TX//9wwAJjdv/uF/BMwAAAAA=",
		"lossless":    "UklGRoQAAABXRUJQVlA4WAoAAAACAAAAJwAAJwAAQU5JTQYAAAAAAAAAAABBTk1GKAAAAAUAAAUAAAkAAAkAADIAAAJWUDhMDwAAAC8JQAIABxD9j/4HIqL/AQBBTk1GKAAAAAAAAAAAACcAACcAADIAAABWUDhMDwAAAC8nwAkAB9D/iP4HIqL/AQA=",
		"see-through": "UklGRgIBAABXRUJQVlA4WAoAAAASAAAAJwAAJwAAQU5JTQYAAAAAAAAAAABBTk1GcAAAAAQAAAQAAA8AAA8AADIAAAJBTFBIIAAAAAFHICRIQ4Gj7jEiYkAgCzBRiCWWWMYw+f6I/odqOm4BVlA4IDAAAAAwAQCdASoQABAAAoBCJaAAA3AA/u921//8K1/K1/K1eN//+9gv/92C//3YL/WwAABBTk1GXgAAAAAAAAAAACcAACcAADIAAABWUDggRgAAAHQDAJ0BKigAKAA+tVCeTwI4AAFolnAM12gH4AArRSsPg/ErWAD+2O7//MEr8g3ah//Rh/DD+GH+MH8Ius7yzpPTKxiAAAA=",
	} {
		b, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			t.Fatal(err)
		}
		p := decodeView(kit.ImageKey{Path: tempFile(t, "a.webp", b), W: 40, H: 40})
		if p.Err != nil {
			t.Errorf("%s: %v", name, p.Err)
			continue
		}
		if p.W != 40 || p.H != 40 || !near(p.Tex.rgb(13, 13), style.RGB{R: 255}) {
			t.Errorf("%s: %d×%d, %v inside the frame", name, p.W, p.H, p.Tex.rgb(13, 13))
		}
		if c := p.Tex.rgb(35, 35); c.R != c.G || c.G != c.B {
			t.Errorf("%s: %v beside the frame, want the board", name, c)
		}
		for cut := range b {
			decodeView(kit.ImageKey{Path: tempFile(t, "cut.webp", b[:cut]), W: 40, H: 40}) // must not panic past the guard or hang
		}
		b[30+14+8] = 0xff // the frame's place, far off the canvas
		if p := decodeView(kit.ImageKey{Path: tempFile(t, "off.webp", b), W: 40, H: 40}); !errors.Is(p.Err, kit.ErrBroken) {
			t.Errorf("%s with its frame outside: %v", name, p.Err)
		}
	}
}

func TestStageDecodeSVG(t *testing.T) {
	const doc = `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10"><rect width="10" height="10" fill="#f00"/><rect x="15" width="5" height="10" fill="#00f"/></svg>`
	p := decodeView(kit.ImageKey{Path: tempFile(t, "a.svg", []byte(doc)), W: 400, H: 400})
	if p.Err != nil || p.W != 400 || p.H != 200 || p.Ratio != 2 || p.Small {
		t.Fatalf("%v, %d×%d ratio %v small %v", p.Err, p.W, p.H, p.Ratio, p.Small)
	}
	if a, b, c := p.Tex.rgb(100, 100), p.Tex.rgb(350, 100), p.Tex.rgb(250, 100); a != (style.RGB{R: 255}) || b != (style.RGB{B: 255}) || c.R != c.G || c.G != c.B {
		t.Errorf("colors %v %v and %v where it is see-through", a, b, c)
	}
	if p := decodeView(kit.ImageKey{Path: tempFile(t, "b.svg", []byte("<svg")), W: 40, H: 40}); !errors.Is(p.Err, kit.ErrBroken) {
		t.Errorf("half an SVG: %v", p.Err)
	}
}

// Decoders are given files a plugin chose. One that panics costs the picture, not fazai.
func TestStageDecodePanicStaysInside(t *testing.T) {
	real := decodeFile
	defer func() { decodeFile = real }()
	stamp := kit.Stamp{Size: 7}
	decodeFile = func(pic *picture, _ kit.ImageKey) error {
		pic.Stamp, pic.W, pic.Tex = stamp, 5, &canvas{}
		var none []byte
		_ = none[len(pic.Tex.pix)] // as a decoder would
		return nil
	}
	p := decodeView(kit.ImageKey{Path: "x", W: 4, H: 4})
	// The stamp stays, so the file isn't tried again until it changes.
	if p == nil || !errors.Is(p.Err, kit.ErrBroken) || p.Tex != nil || p.W != 0 || p.Stamp != stamp {
		t.Errorf("after a panic: %+v", p)
	}
}

// A fine pattern far smaller than its file becomes its average, not noise.
func TestStageDecodeAverages(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 900, 900))
	for y := range 900 {
		for x := range 900 {
			v := uint8(255 * ((x + y) % 2))
			m.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	out := shrink(m, 100, 100)
	for i := 0; i < len(out.Pix); i += 4 {
		if v := out.Pix[i]; v < 0x74 || v > 0x8c {
			t.Fatalf("a checkered pattern became %#x", v)
		}
	}
}
