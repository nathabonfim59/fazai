package layout_test

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
)

func TestDecision(t *testing.T) {
	q := layout.Approval{ID: "a", Title: "Run a command?", Detail: "ls", Enabled: true}
	whole := layout.Span{From: 0, To: 200, Total: 200, Width: 400}
	box := func(from, to int) layout.Span { return layout.Span{From: from, To: to, Total: 500, Width: 380} }
	bound := func() *layout.Decision {
		d := &layout.Decision{}
		d.Bind(q)
		return d
	}

	d := bound()
	if d.Read() {
		t.Error("read before a frame")
	}
	if d.Show(whole, layout.Span{}); !d.Read() {
		t.Error("a short question asks for more")
	}

	d = bound()
	d.Show(whole, box(0, 132))
	d.Show(whole, box(368, 500))
	if d.Read() {
		t.Error("read after a jump to the end")
	}
	for from := 0; from <= 368; from += 46 {
		if d.Read() {
			t.Errorf("read at %d", from)
		}
		d.Show(whole, box(from, from+132))
	}
	if !d.Read() {
		t.Error("not read at the end")
	}
	answered := q
	answered.Enabled = false
	if d.Bind(answered); !d.Read() {
		t.Error("an answer starts it over")
	}
	other := q
	other.Detail = "rm" // the same ID
	if d.Bind(other); d.Read() {
		t.Error("another text counts as read")
	}

	for name, change := range map[string]func(*layout.Approval){
		"how":  func(a *layout.Approval) { a.How = "Runs elsewhere" },
		"note": func(a *layout.Approval) { a.Note = "The agent says: “something else”" },
	} {
		d = bound()
		d.Show(whole, layout.Span{})
		other := q
		change(&other)
		if d.Bind(other); d.Read() {
			t.Errorf("another %s counts as read", name)
		}
	}

	d = bound()
	d.Show(layout.Span{From: 0, To: 150, Total: 200, Width: 400}, layout.Span{})
	if d.Read() {
		t.Error("the panel goes on below")
	}
	d.Show(layout.Span{From: 50, To: 200, Total: 200, Width: 400}, layout.Span{})
	if !d.Read() {
		t.Error("the panel was scrolled to its end")
	}
	d.Show(layout.Span{From: 0, To: 150, Total: 260, Width: 300}, layout.Span{})
	if d.Read() {
		t.Error("a new layout counts as read")
	}
}

func TestSpanClip(t *testing.T) {
	s := layout.Span{From: 40, To: 140, Total: 500, Width: 1}
	for _, c := range []struct{ y, h, from, to int }{
		{10, 300, 40, 140}, // all of it
		{250, 300, 40, 90}, // cut below
		{-30, 300, 70, 140},
		{400, 300, 40, 40}, // out of view below
		{-150, 300, 190, 190},
	} {
		if got := s.Clip(c.y, c.h); got.From != c.from || got.To != c.to || got.Total != 500 {
			t.Errorf("Clip(%d, %d) = %+v, want %d to %d", c.y, c.h, got, c.from, c.to)
		}
	}
}
