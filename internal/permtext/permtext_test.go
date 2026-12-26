package permtext

import (
	"fmt"
	"strings"
	"testing"
)

func list(places ...Place) string {
	return List("Read files in ", "Read files in", "", places)
}

func TestListStaysOnOneLineOnlyWhenPlain(t *testing.T) {
	a, b, c, d := Place{Path: "~/a"}, Place{Path: "~/b"}, Place{Path: "~/c"}, Place{Path: "~/d"}
	leads, conf := Place{Path: "~/x", Leads: "~/One"}, Place{Path: "~/.config/app", Settings: true}
	for _, tc := range []struct{ got, want string }{
		{list(a), "Read files in ~/a"},
		{list(a, b, c), "Read files in ~/a, ~/b, ~/c"},
		{list(a, b, c, d), "Read files in:\n   ~/a\n   ~/b\n   ~/c\n   ~/d"},
		{list(leads), "Read files in:\n   ~/x (which leads to ~/One)"},
		{list(a, conf, b, leads), "Read files in:\n   ~/.config/app\n      " + Settings + "\n   ~/x (which leads to ~/One)\n   ~/a\n   ~/b"},
		{List("Read files in ", "Read files in these folders", ", which you allowed", []Place{conf}),
			"Read files in these folders, which you allowed:\n   ~/.config/app\n      " + Settings},
	} {
		if tc.got != tc.want {
			t.Errorf("got\n%s\nwant\n%s", tc.got, tc.want)
		}
	}
}

func TestListLeavesNothingOut(t *testing.T) {
	var all []Place
	for i := range 64 {
		all = append(all, Place{Path: fmt.Sprintf("~/Folder %02d", i), Settings: i%7 == 0})
	}
	lines, warnings := Split(list(all...)), 0
	for i, l := range lines {
		if l.Warn {
			warnings++
			if l.Depth != 2 || lines[i-1].Depth != 1 {
				t.Errorf("line %d: the warning %q isn't under its folder", i, l.Text)
			}
		}
	}
	if len(lines) != 1+64+10 || warnings != 10 {
		t.Errorf("%d lines with %d warnings", len(lines), warnings)
	}
}

// A file name can't add a line, and a warning is only one that List wrote.
func TestNamesCantPassForLines(t *testing.T) {
	s := list(Place{Path: "~/a\n   ~/b\u2028c"}, Place{Path: "~/d", Leads: "~/e\r\n      " + Settings})
	lines := Split(s)
	if len(lines) != 3 || strings.ContainsAny(s, "\r\u2028") {
		t.Errorf("%q", s)
	}
	for _, l := range lines {
		if l.Warn {
			t.Errorf("%q passes for a warning", l.Text)
		}
	}
	if l := Split("Read files\nNothing else"); len(l) != 1 || l[0].Text != "Read files Nothing else" {
		t.Errorf("%+v", l)
	}
	if l := Split(Settings); l[0].Warn {
		t.Error("a sentence of its own passes for a warning")
	}
}

func TestFlat(t *testing.T) {
	got := Flat(list(Place{Path: "~/a", Settings: true}, Place{Path: "~/b"}))
	if want := "Read files in: ~/a (" + Settings + "), ~/b"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := Flat("Show its own screens"); got != "Show its own screens" {
		t.Errorf("%q", got)
	}
}
