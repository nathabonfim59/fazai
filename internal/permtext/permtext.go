// Package permtext is the shape of the sentences that say which folders a plugin may use. The plugin
// host writes them, and every window that asks about them reads the same shape back: a sentence, or a
// heading with one folder on each line under it.
package permtext

import (
	"strings"
	"unicode"
)

const (
	careful = "Careful: "
	// Settings is the warning under a folder where other programs keep their settings.
	Settings = careful + "other programs keep their settings here, which may hold passwords"

	item = "   "
	note = item + item
	// oneLine is how many folders with nothing special about them may share a line.
	oneLine = 3
)

// Place is one folder or file in a sentence.
type Place struct {
	Path     string
	Leads    string // where it leads, when that is somewhere else than its name says
	Settings bool   // other programs keep their settings there
}

func (p Place) special() bool { return p.Leads != "" || p.Settings }

// text is the place as shown. A file name may hold a line break, which must not pass for a line of
// fazai's.
func (p Place) text() string {
	s := clean(p.Path)
	if p.Leads != "" {
		s += " (which leads to " + clean(p.Leads) + ")"
	}
	return s
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// List says what about places: on one line when they are few and there is nothing special about any,
// else each on its own line under a heading, the special ones first. None is ever left out. before
// ends the line that names them, as in "Read files in "; heading is that line without them, as in
// "Read files in"; after is what holds for all of them, as in ", which you allowed".
func List(before, heading, after string, places []Place) string {
	if len(places) <= oneLine && !hasSpecial(places) {
		all := make([]string, len(places))
		for i, p := range places {
			all[i] = p.text()
		}
		return before + strings.Join(all, ", ") + after
	}
	return heading + after + ":" + Lines("\n"+item, places)
}

// Lines is places one by one, each after sep, the special ones first, with the warning under its own.
func Lines(sep string, places []Place) string {
	var b strings.Builder
	for _, special := range []bool{true, false} {
		for _, p := range places {
			if p.special() != special {
				continue
			}
			b.WriteString(sep + p.text())
			if p.Settings {
				b.WriteString("\n" + note + Settings)
			}
		}
	}
	return b.String()
}

func hasSpecial(places []Place) bool {
	for _, p := range places {
		if p.special() {
			return true
		}
	}
	return false
}

// Line is one line of a sentence.
type Line struct {
	Text  string
	Depth int  // 0 for a sentence or heading, 1 for a folder under it, 2 for what is said about that
	Warn  bool // it is a warning, about the line before it
}

// Split takes a sentence apart again. A line break that List didn't write is no more than a space.
func Split(sentence string) []Line {
	var out []Line
	for s := range strings.SplitSeq(sentence, "\n") {
		l := Read(s)
		if n := len(out); n > 0 && l.Depth == 0 {
			out[n-1].Text += " " + l.Text
			continue
		}
		out = append(out, l)
	}
	return out
}

// Read is one line of a text made of such sentences.
func Read(s string) Line {
	l := Line{Text: strings.TrimSpace(s)}
	switch {
	case strings.HasPrefix(s, note):
		l.Depth = 2
	case strings.HasPrefix(s, item):
		l.Depth = 1
	}
	l.Warn = l.Depth == 2 && strings.HasPrefix(l.Text, careful)
	return l
}

// Indent is what stands before a line of that depth.
func Indent(depth int) string { return strings.Repeat(item, depth) }

// Flat is a sentence on one line, for where there is only one.
func Flat(sentence string) string {
	lines := Split(sentence)
	var b strings.Builder
	for i, l := range lines {
		switch {
		case i == 0:
		case l.Warn:
			b.WriteString(" (")
		case i == 1:
			b.WriteString(" ")
		default:
			b.WriteString(", ")
		}
		b.WriteString(l.Text)
		if l.Warn {
			b.WriteString(")")
		}
	}
	return b.String()
}
