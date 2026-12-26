//go:build darwin && cgo

package cocoa

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestStoryStaysPut(t *testing.T) {
	formRig(t, func(f *Form, _ *[]string) {
		const id = 20
		for _, err := range []error{
			f.Add(Control{ID: id, Kind: ControlStory, Name: "Transcript"}),
			f.Add(Control{ID: id + 1, Kind: ControlItems, Name: "Conversations"}),
			f.Place(id, Rect{X: 0, Y: 0, W: 300, H: 200}),
			f.SetRows(id+1, []string{ItemRow("Title", "now", "Done", "Title, now, Done", false)}, 0),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		put := func(at, n int, text string) int {
			units := len(utf16.Encode([]rune(text)))
			if err := f.WriteStory(id, at, n, text, []StoryRun{{Len: units, Above: 4}}); err != nil {
				t.Fatal(err)
			}
			return units
		}
		var b strings.Builder
		for i := range 200 {
			fmt.Fprintf(&b, "Line %d with é and 😀\n", i)
		}
		end := put(0, 0, b.String())
		if text, _, _, _ := f.storyText(id); text != b.String() {
			t.Error("the text came out changed")
		}
		f.ScrollStory(id, true)
		if !f.StoryAtEnd(id) {
			t.Error("the end isn't in view after going there")
		}
		f.ScrollStory(id, false)
		if f.StoryAtEnd(id) {
			t.Error("the end of a long text is in view at its top")
		}
		// The starts of lines 46 and 50: a selection can't begin inside an emoji's two units.
		const from0, to0 = 10*21 + 36*22, 10*21 + 40*22
		f.storySelect(id, from0, to0, 700)
		put(end, 0, "after\n")
		if _, from, to, y := f.storyText(id); from != from0 || to != to0 || y != 700 {
			t.Errorf("a text after: selection %d to %d, at %g", from, to, y)
		}
		n := put(0, 0, strings.Repeat("above\n", 20))
		if _, from, to, y := f.storyText(id); from != from0+n || to != to0+n || y <= 700 {
			t.Errorf("a text above: selection %d to %d, at %g", from, to, y)
		}
		if err := f.WriteStory(id, 1<<20, 0, "x", []StoryRun{{Len: 1}}); err == nil {
			t.Error("a place outside the text was accepted")
		}
	})
}

// A selected "Show more" is still selected once it reads "Show less", and nothing scrolls.
func TestStoryKeepsALinkSelected(t *testing.T) {
	formRig(t, func(f *Form, _ *[]string) {
		const id = 20
		put := func(at, n int, detail, link string) (total int) {
			total = len(detail) + len(link) + 1
			if err := f.WriteStory(id, at, n, detail+link+"\n", []StoryRun{
				{Len: len(detail)}, {At: len(detail), Len: len(link), Ink: StoryLink}, {At: total - 1, Len: 1},
			}); err != nil {
				t.Fatal(err)
			}
			return total
		}
		if err := errors.Join(f.Add(Control{ID: id, Kind: ControlStory, Name: "Transcript"}), f.Place(id, Rect{W: 300, H: 200})); err != nil {
			t.Fatal(err)
		}
		n := put(0, 0, "a line\n", "Show more")
		put(n, 0, "another\n", "Show more")
		f.storySelect(id, 7, 16, 0)
		put(0, n, strings.Repeat("a line\n", 50), "Show less")
		if _, from, to, y := f.storyText(id); from != 350 || to != 359 || y != 0 || f.StoryCaret(id) != 350 {
			t.Errorf("the selection is %d to %d, scrolled to %g", from, to, y)
		}
		// A place in what gets shorter stays in it.
		f.storySelect(id, 340, 340, 0)
		n = put(0, 360, "a line\n", "Show more")
		if got := f.StoryCaret(id); got >= n {
			t.Errorf("the selection went on to %d, past the %d of its step", got, n)
		}
	})
}
