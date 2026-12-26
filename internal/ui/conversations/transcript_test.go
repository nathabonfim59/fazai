package conversations

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/nathabonfim59/fazai/internal/core"
)

// fakeDoc keeps the text as UTF-16, with a view of the last or first of it.
type fakeDoc struct {
	text   []uint16
	end    bool // the end is in view
	writes []string
	ends   int
	caret  int
	tops   int
}

func (d *fakeDoc) Replace(at, n int, paras []Para) int {
	var b strings.Builder
	for _, p := range paras {
		for _, r := range p.Runs {
			if strings.ContainsAny(r.Text, "\n\r") {
				panic("a line break inside a run")
			}
			b.WriteString(r.Text)
		}
		b.WriteByte('\n')
	}
	in := utf16.Encode([]rune(b.String()))
	d.text = slices.Replace(d.text, at, at+n, in...)
	d.writes = append(d.writes, fmt.Sprintf("%d-%d+%d", at, n, len(in)))
	return len(in)
}
func (d *fakeDoc) Caret() int     { return d.caret }
func (d *fakeDoc) AtEnd() bool    { return d.end }
func (d *fakeDoc) ToEnd()         { d.ends++ }
func (d *fakeDoc) ToTop()         { d.tops++ }
func (d *fakeDoc) String() string { return string(utf16.Decode(d.text)) }

type textRig struct {
	*Transcript
	doc   *fakeDoc
	turns []func()
}

func newTextRig() *textRig {
	r := &textRig{doc: &fakeDoc{}}
	r.Transcript = newTranscript(func(fn func()) { r.turns = append(r.turns, fn) }, func() {})
	return r
}

func (r *textRig) put(id string, msgs []core.Message) {
	r.show(r.doc, id, msgs, base)
	for len(r.turns) > 0 {
		fn := r.turns[0]
		r.turns = r.turns[1:]
		fn()
		r.show(r.doc, id, msgs, base)
	}
}

func said(role core.Role, text string) core.Message {
	return core.Message{Role: role, Text: text, At: base}
}

func did(status core.StepStatus, title, detail, fail string) core.Message {
	return core.Message{Role: core.RoleStep, At: base, Step: &core.Step{ID: title, Title: title, Status: status, Detail: detail, Error: fail, End: base}}
}

func TestTranscriptSaysWhatThePageSays(t *testing.T) {
	r := newTextRig()
	r.put("a", []core.Message{
		said(core.RoleUser, "Rename it 🙂\r\nplease\u202e"),
		did(core.StepOK, "Opened the folder", "", ""),
		did(core.StepFailed, "Ran a command", "ls", "exit status 2"),
		did(core.StepDenied, "Sent it", "", ""),
		{Role: core.RoleStep},
		said(core.RoleAssistant, "Done."),
	})
	want := "You · 12:00\nRename it 🙂\nplease\ufffd\n✓ Opened the folder   Done · 12:00\n× Ran a command   Failed · 12:00\nexit status 2\n" +
		"– Sent it   Denied · 12:00\n… Didn't finish"
	if got := r.doc.String(); !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "fazai · 12:00\nDone.\n") {
		t.Errorf("the text is\n%s", got)
	}
	if r.total != len(r.doc.text) {
		t.Errorf("%d units, counted %d", len(r.doc.text), r.total)
	}
}

func TestTranscriptGrowsWithoutTouchingWhatIsThere(t *testing.T) {
	r := newTextRig()
	msgs := []core.Message{said(core.RoleUser, "one"), said(core.RoleAssistant, "two")}
	r.put("a", msgs)
	size := len(r.doc.text)
	r.doc.writes = nil
	r.put("a", msgs)
	r.put("a", slices.Clone(msgs))
	if len(r.doc.writes) != 0 {
		t.Errorf("the same conversation was written again: %q", r.doc.writes)
	}
	msgs = append(slices.Clone(msgs), said(core.RoleUser, "three"))
	r.put("a", msgs)
	if want := fmt.Sprintf("%d-0+", size); len(r.doc.writes) != 1 || !strings.HasPrefix(r.doc.writes[0], want) {
		t.Errorf("an append wrote %q, want only at %s", r.doc.writes, want)
	}
	if r.doc.ends != 0 {
		t.Error("the view was moved although the end wasn't in it")
	}
	r.doc.end = true
	r.put("a", append(slices.Clone(msgs), said(core.RoleAssistant, "four")))
	if r.doc.ends != 1 || r.doc.tops != 1 {
		t.Errorf("moved to the end %d times, to the top %d", r.doc.ends, r.doc.tops)
	}
	// A message that changed is written again with what follows it, and nothing before it.
	r.doc.writes = nil
	msgs = slices.Clone(msgs)
	msgs[1].Text = "2"
	r.put("a", msgs)
	if strings.HasPrefix(r.doc.writes[0], "0-") || r.total != len(r.doc.text) {
		t.Errorf("a change in the middle wrote %q", r.doc.writes)
	}
	r.put("b", []core.Message{said(core.RoleUser, "other")})
	if r.doc.tops != 2 || strings.Contains(r.doc.String(), "three") {
		t.Errorf("another conversation doesn't start fresh: %q", r.doc)
	}
}

func TestTranscriptShowsStepsInFull(t *testing.T) {
	r := newTextRig()
	long := strings.Repeat("echo word; ", 40)
	msgs := []core.Message{said(core.RoleUser, "go"), did(core.StepOK, "first", long, ""), did(core.StepOK, "second", "a\nb\nc\nd", ""), said(core.RoleAssistant, "ok")}
	r.put("a", msgs)
	if got := r.doc.String(); strings.Contains(got, long) || strings.Contains(got, "c\nd") || strings.Count(got, "Show more") != 2 {
		t.Errorf("long details aren't short:\n%s", got)
	}
	at := func(s string) int {
		text := r.doc.String()
		return len(utf16.Encode([]rune(text[:strings.Index(text, s)])))
	}
	if !r.link(at("Show more"), base) || !r.link(at("Show more")+8, base) || r.link(at("Show more")+9, base) || r.link(at("Show more")-1, base) || r.link(-1, base) || r.link(1<<20, base) {
		t.Error("the link isn't where it reads Show more")
	}
	if r.toggle(at("go")) || r.toggle(-1) || r.toggle(1<<20) {
		t.Error("something that isn't a long step opened")
	}
	if !r.toggle(at("second")) {
		t.Fatal("the second step can't be opened")
	}
	r.put("a", msgs)
	if got := r.doc.String(); !strings.Contains(got, "a\nb\nc\nd\nShow less") || strings.Contains(got, long) {
		t.Errorf("one step opened:\n%s", got)
	}
	if any, open := r.long(); !any || open {
		t.Error("not every step is open")
	}
	r.openAll(true)
	msgs = append(slices.Clone(msgs), did(core.StepOK, "third", long, ""))
	r.put("a", msgs)
	if got := r.doc.String(); strings.Contains(got, "Show more") || strings.Count(got, "Show less") != 3 || r.total != len(r.doc.text) {
		t.Errorf("not every step is in full:\n%s", got)
	}
	r.openAll(false)
	r.put("a", msgs)
	if got := r.doc.String(); strings.Contains(got, "Show less") || r.total != len(r.doc.text) {
		t.Errorf("not every step is short again:\n%s", got)
	}
}

func TestLongTranscriptComesInPieces(t *testing.T) {
	r := newTextRig()
	var msgs []core.Message
	for i := range 3000 {
		msgs = append(msgs, said(core.RoleUser, fmt.Sprintf("message %d %s", i, strings.Repeat("word ", 20))))
	}
	r.doc.end = true // of what there is so far
	r.show(r.doc, "a", msgs, base)
	if n := len(r.shown); n == 0 || n >= len(msgs)/2 || len(r.turns) != 1 {
		t.Fatalf("%d messages at once, %d turns asked for", n, len(r.turns))
	}
	// Updates in between don't ask twice.
	r.show(r.doc, "a", msgs, base)
	if len(r.turns) != 1 {
		t.Errorf("%d turns asked for", len(r.turns))
	}
	r.put("a", msgs)
	if len(r.shown) != len(msgs) || r.total != len(r.doc.text) || !strings.Contains(r.doc.String(), "message 2999") {
		t.Errorf("%d messages came", len(r.shown))
	}
	if r.doc.ends != 0 {
		t.Error("the view ran after a conversation being opened")
	}
}

func TestShortNote(t *testing.T) {
	for in, want := range map[string]string{"a\nb": "a\nb", "a\nb\nc": "a\nb…", "a\n\n\nc": "a…", strings.Repeat("é", 500): strings.Repeat("é", noteLongRunes) + "…"} {
		if got := shortNote(in); got != want {
			t.Errorf("shortNote(%.10q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplit(t *testing.T) {
	for _, c := range []struct{ width, list int }{{0, 0}, {splitMinW - 1, 0}, {splitMinW, listPaneW}, {splitMinW + 2*listExtraW, listPaneW + listExtraW}} {
		if got := Split(c.width); got != c.list {
			t.Errorf("Split(%d) = %d, want %d", c.width, got, c.list)
		}
	}
}

func TestTranscriptIsColouredAgainInPieces(t *testing.T) {
	r := newTextRig()
	var msgs []core.Message
	for i := range 40 {
		msgs = append(msgs, said(core.RoleAssistant, fmt.Sprintf("%d %s", i, strings.Repeat("🙂 word ", 1000))))
	}
	r.put("a", msgs)
	text := r.doc.String()
	r.doc.writes = nil
	r.stale = len(r.shown)
	// A message comes in while the pieces do.
	r.show(r.doc, "a", msgs, base)
	if n := len(r.doc.writes); n != 1 || len(r.turns) != 1 {
		t.Fatalf("%d writes in one turn, %d turns to come", n, len(r.turns))
	}
	msgs = append(slices.Clone(msgs), said(core.RoleUser, "new"))
	r.put("a", msgs)
	if got := r.doc.String(); !strings.HasPrefix(got, text) || !strings.HasSuffix(got, "new\n") || r.total != len(r.doc.text) || r.stale != 0 {
		t.Errorf("the text changed, or %d units were counted for %d, %d stale", r.total, len(r.doc.text), r.stale)
	}
	if n := len(r.doc.writes); n < 4 || n > 20 {
		t.Errorf("%d writes", n)
	}
	covered := 0
	for _, w := range r.doc.writes {
		var at, n, in int
		if _, err := fmt.Sscanf(w, "%d-%d+%d", &at, &n, &in); err != nil {
			t.Fatal(err)
		}
		covered += n
	}
	if want := len(utf16.Encode([]rune(text))); covered != want {
		t.Errorf("%d of %d units were written again", covered, want)
	}
	// Another conversation has nothing left to colour.
	r.stale = len(r.shown)
	r.put("b", []core.Message{said(core.RoleUser, "other")})
	if r.stale != 0 || r.doc.String() != "You · 12:00\nother\n" {
		t.Errorf("%d stale, %q", r.stale, r.doc)
	}
}
