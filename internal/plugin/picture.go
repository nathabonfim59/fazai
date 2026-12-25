package plugin

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"

	"github.com/nathabonfim59/fazai/internal/mcp"
)

const (
	maxPictureFile   = 32 << 20
	maxPicturePixels = 50_000_000 // checked before anything is decoded
	maxPictureEdge   = 1280       // what a screenshot is scaled to
	maxPictureOut    = 3 << 20    // a larger PNG is sent as a JPEG
)

// pictureFor reads a PNG or JPEG the plugin may read and scales it for the agent.
func pictureFor(files *fileAccess, path string) (mcp.Content, error) {
	data, err := files.readFile(path, maxPictureFile)
	if err != nil {
		return mcp.Content{}, err
	}
	kind := pictureKind(data)
	if kind != "png" && kind != "jpeg" {
		return mcp.Content{}, fmt.Errorf("%s isn't a PNG or JPEG", path)
	}
	config, decode := png.DecodeConfig, png.Decode
	if kind == "jpeg" {
		config, decode = jpeg.DecodeConfig, jpeg.Decode
	}
	cfg, err := config(bytes.NewReader(data))
	if err != nil {
		return mcp.Content{}, fmt.Errorf("%s can't be read as a picture: %w", path, err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPicturePixels/cfg.Height {
		return mcp.Content{}, fmt.Errorf("%s is too large: %d by %d pixels", path, cfg.Width, cfg.Height)
	}
	img, err := decode(bytes.NewReader(data))
	if err != nil {
		return mcp.Content{}, fmt.Errorf("%s can't be read as a picture: %w", path, err)
	}
	small := shrink(img, maxPictureEdge)
	var out bytes.Buffer
	mime := "image/png"
	if err := png.Encode(&out, small); err != nil {
		return mcp.Content{}, err
	}
	if out.Len() > maxPictureOut {
		out.Reset()
		mime = "image/jpeg"
		if err := jpeg.Encode(&out, small, &jpeg.Options{Quality: 85}); err != nil {
			return mcp.Content{}, err
		}
	}
	return mcp.Content{Type: "image", Data: base64.StdEncoding.EncodeToString(out.Bytes()), MimeType: mime}, nil
}

// shrink scales img so that its long edge is at most edge, averaging the pixels each new one
// covers, on a white background.
func shrink(img image.Image, edge int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	nw, nh := w, h
	if long := max(w, h); long > edge {
		nw, nh = max(1, w*edge/long), max(1, h*edge/long)
	}
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range nh {
		y0, y1 := y*h/nh, max(y*h/nh+1, (y+1)*h/nh)
		for x := range nw {
			x0, x1 := x*w/nw, max(x*w/nw+1, (x+1)*w/nw)
			var r, g, bl, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					white := uint64(0xffff - ca)
					r, g, bl, n = r+uint64(cr)+white, g+uint64(cg)+white, bl+uint64(cb)+white, n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), 255})
		}
	}
	return out
}

// pictureKind recognizes a picture by its first bytes, whatever its name says.
func pictureKind(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "webp"
	}
	head := strings.TrimLeft(strings.TrimPrefix(string(data[:min(len(data), 1024)]), "\ufeff"), " \t\r\n")
	if strings.HasPrefix(head, "<svg") || (strings.HasPrefix(head, "<?xml") || strings.HasPrefix(head, "<!")) && strings.Contains(head, "<svg") {
		return "svg"
	}
	return ""
}

// viewPicture checks a picture for a view and returns its real path.
func viewPicture(files *fileAccess, path string) (string, error) {
	f, real, err := files.openFile(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 1024)
	n, _ := f.Read(head)
	if pictureKind(head[:n]) == "" {
		return "", errors.New(path + " isn't a PNG, JPEG, WebP, GIF or SVG picture")
	}
	return real, nil
}
