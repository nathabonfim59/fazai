package svg

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tetratelabs/wazero/api"
)

var engines = sync.OnceValues(func() (map[string]*engine, error) {
	out := make(map[string]*engine)
	for name, slow := range map[string]bool{"compiled": false, "interpreted": true} {
		e, err := newEngine(slow)
		if err != nil {
			return nil, err
		}
		out[name] = e
	}
	return out, nil
})

// both runs a test the way Windows and the way macOS draw.
func both(t *testing.T, fn func(t *testing.T, e *engine)) {
	t.Helper()
	all, err := engines()
	if err != nil {
		t.Fatal(err)
	}
	for name, e := range all {
		t.Run(name, func(t *testing.T) { fn(t, e) })
	}
}

func doc(inside string) []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="40" height="20">` + inside + `</svg>`)
}

func blank(m *image.RGBA) bool { return bytes.Count(m.Pix, []byte{0}) == len(m.Pix) }

func TestRender(t *testing.T) {
	both(t, func(t *testing.T, e *engine) {
		m, err := e.render(t.Context(), doc(`<rect width="20" height="20" fill="#f00"/><rect x="20" width="20" height="20" fill="#00f" opacity=".5"/>`), 80, 80, maxTime)
		if err != nil {
			t.Fatal(err)
		}
		if m.Rect != image.Rect(0, 0, 80, 40) {
			t.Errorf("size %v", m.Rect)
		}
		if a, b := m.RGBAAt(10, 10), m.RGBAAt(60, 10); a != (color.RGBA{R: 255, A: 255}) || b.A < 126 || b.A > 129 || b.B != b.A {
			t.Errorf("colors %v %v", a, b)
		}
	})
}

// The program can call nothing: whatever it is made to do stays inside it.
func TestProgramHasNoImports(t *testing.T) {
	both(t, func(t *testing.T, e *engine) {
		if f := e.module.ImportedFunctions(); len(f) != 0 {
			t.Errorf("it imports %d functions", len(f))
		}
		if m := e.module.ImportedMemories(); len(m) != 0 {
			t.Errorf("it imports %d memories", len(m))
		}
	})
}

// A file, an address and a script are left out; a picture inside the file is shown.
func TestNothingFromOutside(t *testing.T) {
	var b bytes.Buffer
	red := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		copy(red.Pix[i*4:], []byte{255, 0, 0, 255})
	}
	if err := png.Encode(&b, red); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	both(t, func(t *testing.T, e *engine) {
		for _, at := range []string{file, "file://" + file, "a.png", "http://127.0.0.1/a.png"} {
			for _, inside := range []string{
				`<image width="40" height="20" href="` + at + `"/>`, `<image width="40" height="20" xlink:href="` + at + `"/>`,
				`<use href="` + at + `#a"/>`, `<style>@import "` + at + `"; rect { fill: url(` + at + `) }</style><rect width="40" height="20" fill="none"/>`,
				`<script>while (true) {}</script>`,
			} {
				m, err := e.render(t.Context(), doc(inside), 40, 20, maxTime)
				if err != nil || !blank(m) && !strings.Contains(inside, "<style>") {
					t.Errorf("%s: %v, or something was drawn", inside, err)
				}
			}
		}
		m, err := e.render(t.Context(), doc(`<image width="40" height="20" href="data:image/png;base64,`+base64.StdEncoding.EncodeToString(b.Bytes())+`"/>`), 40, 20, maxTime)
		if err != nil || m.RGBAAt(20, 10).R != 255 {
			t.Errorf("a picture inside the file: %v", err)
		}
	})
}

// Files made to eat memory, stack or time end as an error, and the next one is drawn.
func TestHostileFiles(t *testing.T) {
	var laughs strings.Builder
	laughs.WriteString(`<g id="l0"><rect width="9" height="9"/></g>`)
	for i := range 30 {
		fmt.Fprintf(&laughs, `<g id="l%d">%s</g>`, i+1, strings.Repeat(fmt.Sprintf(`<use href="#l%d"/>`, i), 10))
	}
	entities := `<!DOCTYPE svg [<!ENTITY a "aaaaaaaaaa">`
	for c := 'b'; c < 'm'; c++ {
		entities += fmt.Sprintf(`<!ENTITY %c "%s">`, c, strings.Repeat(fmt.Sprintf("&%c;", c-1), 10))
	}
	bad := map[string][]byte{
		"nothing": []byte(" "), "text": []byte("hello <svg"), "bytes": []byte("<svg\xff\xfe"),
		"uses":     doc(laughs.String()),
		"entities": append([]byte(entities+"]>"), doc(`<text>&l;</text>`)...),
		"deep":     doc(strings.Repeat("<g>", 200_000)),
		"no size":  []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="0" height="0"/>`),
	}
	both(t, func(t *testing.T, e *engine) {
		for name, data := range bad {
			begin := time.Now()
			// Some of these are cut down to something drawable instead, which is as good.
			if _, err := e.render(t.Context(), data, 40, 40, 2*time.Second); err == nil && name != "uses" && name != "deep" {
				t.Errorf("%s was drawn", name)
			}
			if d := time.Since(begin); d > 10*time.Second {
				t.Errorf("%s took %v", name, d)
			}
		}
		if _, err := e.render(t.Context(), doc(""), 40, 40, maxTime); err != nil {
			t.Errorf("after them: %v", err)
		}
	})
}

func TestTimeLimit(t *testing.T) {
	heavy := doc(`<filter id="f"><feGaussianBlur stdDeviation="9"/><feTurbulence numOctaves="9"/></filter>` +
		strings.Repeat(`<rect width="40" height="20" filter="url(#f)"/>`, 400))
	both(t, func(t *testing.T, e *engine) {
		begin := time.Now()
		_, err := e.render(t.Context(), heavy, 1200, 600, 300*time.Millisecond)
		if !errors.Is(err, ErrSlow) {
			t.Errorf("err %v", err)
		}
		if d := time.Since(begin); d > 5*time.Second {
			t.Errorf("it took %v", d)
		}
	})
}

func TestMemoryLimit(t *testing.T) {
	both(t, func(t *testing.T, e *engine) {
		m, err := e.run.InstantiateModule(t.Context(), e.module, moduleConfig())
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close(context.Background())
		if _, err := m.ExportedFunction("room").Call(t.Context(), api.EncodeU32(maxPages*65536)); err == nil {
			t.Error("it has more memory than it may")
		}
	})
}

// Where drawing is slow the picture is smaller, never another shape.
func TestSlowEngineDrawsLess(t *testing.T) {
	both(t, func(t *testing.T, e *engine) {
		m, err := e.render(t.Context(), doc(""), 4000, 4000, maxTime)
		if err != nil {
			t.Fatal(err)
		}
		w, h := m.Rect.Dx(), m.Rect.Dy()
		if e.slow != (w < 4000) || w*h > slowArea && e.slow || w < 2*h-2 || w > 2*h+2 {
			t.Errorf("%d×%d", w, h)
		}
	})
}

func TestFonts(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"sans.ttf", "bold.ttf", "serif.ttf", "georgia.ttf", "wide.ttf"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := systemFonts
	defer func() { systemFonts = old }()
	systemFonts = func() (string, []family, []string) {
		return dir, []family{{sans, "arial", []string{"sans.ttf", "bold.ttf"}}, {serif, "times", []string{"serif.ttf"}},
			{mono, "mono", []string{"gone.ttf"}}, {named, "georgia", []string{"georgia.ttf"}}}, []string{"wide.ttf"}
	}
	for text, want := range map[string]string{
		`<rect/>`:                                "",
		`<text>é</text>`:                         "0sans.ttf 3bold.ttf 1serif.ttf",
		`<text font-family="Georgia">a</text>`:   "0sans.ttf 3bold.ttf 1serif.ttf 3georgia.ttf",
		`<text>日本</text>`:                        "0sans.ttf 3bold.ttf 1serif.ttf 3wide.ttf",
		`<text>&#26085;</text>`:                  "0sans.ttf 3bold.ttf 1serif.ttf 3wide.ttf",
		`<text font-family="../../etc/passwd"/>`: "0sans.ttf 3bold.ttf 1serif.ttf",
	} {
		var got []string
		for _, f := range fontsFor([]byte(text)) {
			got = append(got, fmt.Sprintf("%d%s", f.kind, f.data))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: %q, want %q", text, s, want)
		}
	}
	// None of these is a font. The text is left out and the rest is drawn.
	both(t, func(t *testing.T, e *engine) {
		m, err := e.render(t.Context(), doc(`<text y="15">Hello</text><rect width="5" height="5"/>`), 40, 20, maxTime)
		if err != nil || m.RGBAAt(2, 2).A != 255 {
			t.Errorf("with broken fonts: %v", err)
		}
	})
}

// Text is drawn with a font of this system's, where one is found.
func TestText(t *testing.T) {
	var found string
	for _, p := range []string{"/usr/share/fonts/liberation/LiberationSans-Regular.ttf", "/usr/share/fonts/TTF/DejaVuSans.ttf",
		"/usr/share/fonts/noto/NotoSans-Regular.ttf", "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"} {
		if _, err := os.Stat(p); err == nil {
			found = p
			break
		}
	}
	if found != "" {
		old := systemFonts
		defer func() { systemFonts = old }()
		systemFonts = func() (string, []family, []string) {
			return filepath.Dir(found), []family{{sans, "arial", []string{filepath.Base(found)}}, {serif, "times", []string{filepath.Base(found)}}}, nil
		}
	} else if dir, _, _ := systemFonts(); dir == "" {
		t.Skip("no font found here")
	}
	both(t, func(t *testing.T, e *engine) {
		m, err := e.render(t.Context(), doc(`<text x="2" y="15" font-size="14">Hey</text>`), 80, 40, maxTime)
		if err != nil || blank(m) {
			t.Errorf("no text: %v", err)
		}
	})
}
