package svg

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Kinds of font: the first file of each stands for the generic family.
const (
	sans = iota
	serif
	mono
	named
)

type font struct {
	kind int
	data []byte
}

// family is a font of the system: its files in this order, regular first.
type family struct {
	kind  int
	name  string // as an SVG would name it, in lower case
	files []string
}

// maxFont keeps one font file from taking the renderer's memory.
const maxFont = 40 << 20

// The generic families are what browsers use on each system. The others are read when a picture
// names them, and the last ones when it has letters the rest may lack.
var (
	windowsFonts = []family{
		{sans, "arial", []string{"arial.ttf", "arialbd.ttf", "ariali.ttf", "arialbi.ttf"}},
		{serif, "times new roman", []string{"times.ttf", "timesbd.ttf", "timesi.ttf", "timesbi.ttf"}},
		{mono, "consolas", []string{"consola.ttf", "consolab.ttf", "consolai.ttf", "consolaz.ttf"}},
		{named, "segoe ui", []string{"segoeui.ttf", "segoeuib.ttf", "segoeuii.ttf", "seguisb.ttf", "segoeuil.ttf"}},
		{named, "courier new", []string{"cour.ttf", "courbd.ttf"}},
		{named, "georgia", []string{"georgia.ttf", "georgiab.ttf", "georgiai.ttf"}},
		{named, "verdana", []string{"verdana.ttf", "verdanab.ttf"}},
		{named, "tahoma", []string{"tahoma.ttf", "tahomabd.ttf"}},
		{named, "trebuchet ms", []string{"trebuc.ttf", "trebucbd.ttf"}},
		{named, "calibri", []string{"calibri.ttf", "calibrib.ttf"}},
		{named, "impact", []string{"impact.ttf"}},
	}
	windowsWide = []string{"seguisym.ttf", "msyh.ttc", "YuGothM.ttc", "malgun.ttf"}

	macFonts = []family{
		{sans, "arial", []string{"Supplemental/Arial.ttf", "Supplemental/Arial Bold.ttf", "Supplemental/Arial Italic.ttf", "Supplemental/Arial Bold Italic.ttf"}},
		{serif, "times new roman", []string{"Supplemental/Times New Roman.ttf", "Supplemental/Times New Roman Bold.ttf", "Supplemental/Times New Roman Italic.ttf"}},
		{mono, "menlo", []string{"Menlo.ttc"}},
		{named, "helvetica", []string{"Helvetica.ttc"}},
		{named, "helvetica neue", []string{"HelveticaNeue.ttc"}},
		{named, "sf", []string{"SFNS.ttf"}},
		{named, "courier new", []string{"Supplemental/Courier New.ttf", "Supplemental/Courier New Bold.ttf"}},
		{named, "georgia", []string{"Supplemental/Georgia.ttf", "Supplemental/Georgia Bold.ttf", "Supplemental/Georgia Italic.ttf"}},
		{named, "verdana", []string{"Supplemental/Verdana.ttf", "Supplemental/Verdana Bold.ttf"}},
		{named, "tahoma", []string{"Supplemental/Tahoma.ttf", "Supplemental/Tahoma Bold.ttf"}},
		{named, "trebuchet ms", []string{"Supplemental/Trebuchet MS.ttf", "Supplemental/Trebuchet MS Bold.ttf"}},
		{named, "avenir", []string{"Avenir.ttc", "Avenir Next.ttc"}},
		{named, "impact", []string{"Supplemental/Impact.ttf"}},
	}
	macWide = []string{"Supplemental/Arial Unicode.ttf"}
)

// systemFonts is where the fonts are and which there are, by operating system. Variable for tests.
var systemFonts = func() (dir string, families []family, wide []string) {
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		return filepath.Join(root, "Fonts"), windowsFonts, windowsWide
	case "darwin":
		return "/System/Library/Fonts", macFonts, macWide
	}
	return "", nil, nil
}

// fontsFor reads the fonts that the text in an SVG needs. The names come from the lists above,
// never from the picture.
func fontsFor(data []byte) []font {
	if !bytes.Contains(data, []byte("text")) {
		return nil
	}
	dir, families, wide := systemFonts()
	low := strings.ToLower(string(data))
	var out []font
	add := func(kind int, name string) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() || info.Size() > maxFont {
			return
		}
		if b, err := os.ReadFile(p); err == nil {
			out = append(out, font{kind, b})
		}
	}
	for _, f := range families {
		if f.kind == named && !strings.Contains(low, f.name) {
			continue
		}
		for i, name := range f.files {
			kind := f.kind
			if i > 0 {
				kind = named
			}
			add(kind, name)
		}
	}
	if hasWide(data) {
		for _, name := range wide {
			add(named, name)
		}
	}
	return out
}

// hasWide reports letters beyond Latin, Greek and Cyrillic, written out or as an entity.
func hasWide(data []byte) bool {
	if bytes.Contains(data, []byte("&#")) {
		return true
	}
	for len(data) > 0 {
		r, n := utf8.DecodeRune(data)
		if r >= 0x0530 && r != utf8.RuneError {
			return true
		}
		data = data[n:]
	}
	return false
}
