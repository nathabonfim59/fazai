//go:build darwin && cgo

package cocoa

import (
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
		f.storySelect(id, 1000, 1100, 700)
		put(end, 0, "after\n")
		if _, from, to, y := f.storyText(id); from != 1000 || to != 1100 || y != 700 {
			t.Errorf("a text after: selection %d to %d, at %g", from, to, y)
		}
		n := put(0, 0, strings.Repeat("above\n", 20))
		if _, from, to, y := f.storyText(id); from != 1000+n || to != 1100+n || y <= 700 {
			t.Errorf("a text above: selection %d to %d, at %g", from, to, y)
		}
		if err := f.WriteStory(id, 1<<20, 0, "x", []StoryRun{{Len: 1}}); err == nil {
			t.Error("a place outside the text was accepted")
		}
	})
}
