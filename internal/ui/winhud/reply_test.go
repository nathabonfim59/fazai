package winhud

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/hud/layout"
	"github.com/nathabonfim59/fazai/internal/ui/hudmodel"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

func replyTextOf(src string, w int, m Measurer) *replyText {
	t := &replyText{}
	t.set(src, w)
	t.need(1<<30, m)
	return t
}

func TestReplyBreaksIntoLines(t *testing.T) {
	cases := []struct {
		src  string
		w    int // in characters
		want []string
	}{
		{"", 10, nil},
		{" \n\t\r\n ", 10, nil},
		{"\n\n  one", 10, []string{"one"}},
		{"one two three", 8, []string{"one two", "three"}},
		{"one\ntwo\r\nthree\n\n", 10, []string{"one", "two", "three"}},
		{"one\n\n  two", 10, []string{"one", "", "  two"}},
		{"a\tb\u2028c\rd", 10, []string{"a b c d"}},
		{"abcdefgh", 3, []string{"abc", "def", "gh"}},
		{"a\u202eb\xffc", 10, []string{"a\ufffdb\ufffdc"}},
	}
	for _, c := range cases {
		m := &mono{}
		r := replyTextOf(c.src, c.w*m.Advance("x", FontBody), m)
		var got []string
		for _, l := range r.lines {
			got = append(got, l.s)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q in %d: %q, want %q", c.src, c.w, got, c.want)
		}
	}
}

// randomReply joins pieces that are hard to break: clusters, spaces, breaks, long words.
func randomReply(rnd *rand.Rand, n int) string {
	pieces := []string{"a", "word ", "palavras ", " ", "  ", "\n", "\r\n", "\r", "\t", "é", "a\u0301\u0301", "👩‍👩‍👧‍👦",
		"\u200d", "\xff", "\u202e", "𒐫", strings.Repeat("x", 30), "\u0301"}
	var b strings.Builder
	for range n {
		b.WriteString(pieces[rnd.IntN(len(pieces))])
	}
	return b.String()
}

// Whatever the reply is and however it arrived, its lines are the same, fit, and know which bytes
// they show.
func TestReplyLinesAreTheReplys(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for i := range 3000 {
		var m Measurer = &mono{}
		if i%3 == 0 {
			m = wide{}
		}
		src := randomReply(rnd, 1+rnd.IntN(60))
		w := 7 * (1 + rnd.IntN(30))
		whole := replyTextOf(src, w, m)
		grown := &replyText{}
		for at := 0; at < len(src); {
			at = min(len(src), at+1+rnd.IntN(20))
			for at < len(src) && !utf8.RuneStart(src[at]) {
				at++
			}
			if !grown.set(src[:at], w) {
				t.Fatalf("%q: more of the reply counts as another", src[:at])
			}
			grown.need(1+rnd.IntN(12), m)
		}
		grown.need(1<<30, m)
		if !reflect.DeepEqual(grown.lines, whole.lines) {
			for i, l := range whole.lines {
				if i >= len(grown.lines) || grown.lines[i] != l {
					t.Fatalf("%q in %d: streamed\n%+v\nwhole\n%+v", src, w, grown.lines[max(0, i-1):min(i+2, len(grown.lines))], whole.lines[max(0, i-1):min(i+2, len(whole.lines))])
				}
			}
			t.Fatalf("%q in %d: streaming adds %d lines", src, w, len(grown.lines)-len(whole.lines))
		}
		end := 0
		for _, l := range whole.lines {
			if gap := strings.TrimFunc(src[end:l.from], isSpace); gap != "" {
				t.Fatalf("%q: %q is on no line", src, gap)
			}
			if end = l.to; l.odd {
				continue
			}
			if got, want := utf8.RuneCountInString(l.s), utf8.RuneCountInString(src[l.from:l.to]); got != want {
				t.Fatalf("%q: %d characters drawn for %q", src, got, src[l.from:l.to])
			}
			if m.Advance(l.s, FontBody) > w {
				t.Fatalf("%q: %q is wider than %d", src, l.s, w)
			}
			for x := -5; x < w+5; x += 5 {
				off := whole.offset(&l, x, m)
				if off < l.from || off > l.to || whole.offset(&l, whole.x(&l, off, m), m) != off {
					t.Fatalf("%q: x %d is byte %d of %+v", src, x, off, l)
				}
			}
		}
		if rest := strings.TrimFunc(src[end:], isSpace); rest != "" {
			t.Fatalf("%q: %q is on no line", src, rest)
		}
	}
}

func doneView(reply string) hudmodel.View {
	return hudmodel.View{Visible: true, State: core.StateDone, AssistantComplete: true, AssistantMessage: reply}
}

// numbered is a reply of n lines that tell themselves apart.
func numbered(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d\n", i+1)
	}
	return b.String()
}

func shownLines(f Frame) (ls []string) {
	for _, tx := range f.Texts {
		if strings.HasPrefix(tx.S, "line ") {
			ls = append(ls, tx.S)
		}
	}
	return ls
}

func TestReplyHasThreeLinesUntilExpanded(t *testing.T) {
	open := layout.ReplyOpen / style.TypeBody.Line
	cases := []struct {
		lines    int
		expanded bool
		shown    int
		label    copybook.Key
		bar      bool
	}{
		{1, false, 1, "", false},
		{3, false, 3, "", false},
		{4, false, 3, copybook.HUDExpand, true},
		{4, true, 4, copybook.HUDCollapse, false},
		{open, true, open, copybook.HUDCollapse, false},
		{open + 1, true, open, copybook.HUDCollapse, true},
	}
	for _, c := range cases {
		name := fmt.Sprintf("%d lines expanded %v", c.lines, c.expanded)
		m := &mono{}
		v := doneView(numbered(c.lines))
		v.Expanded = c.expanded
		var pg pager
		var rd replyReader
		f := composeScene(layout.Present(v), v, m, Bounds{W: 1920, H: 1080}, &pg, &rd, answerHints{})
		checkFrame(t, name, f, m)
		if got := shownLines(f); len(got) != c.shown || got[0] != "line 1" {
			t.Errorf("%s: shows %q, want %d", name, got, c.shown)
		}
		b, ok := button(f, ActionExpand)
		if ok != (c.label != "") || b.Label.S != copybook.Text(c.label) && ok {
			t.Errorf("%s: button %v %q, want %q", name, ok, b.Label.S, c.label)
		}
		if _, copies := button(f, ActionCopy); copies != ok {
			t.Errorf("%s: Copy %v beside Expand %v", name, copies, ok)
		}
		if rd.thumb.Empty() == c.bar {
			t.Errorf("%s: scrollbar %+v, want one: %v", name, rd.thumb, c.bar)
		}
	}
}

// The question and its answers are where they would be without a reply, or have more room, at any
// height; and nothing of the reply's can bring Allow or Deny under a pointer that pressed it.
func TestALongReplyLeavesTheQuestionAlone(t *testing.T) {
	for _, mw := range []int{320, 480, 1280} {
		for _, expanded := range []bool{false, true} {
			for h := 60; h < 700; h += 5 {
				v := decisionView("Run a command?", "Runs on your computer", "rm -rf ./build\nmake")
				m := &mono{}
				b := Bounds{W: mw, H: h}
				bare := compose(v, m, b)
				v.AssistantMessage, v.Expanded = numbered(200), expanded
				f := compose(v, m, b)
				name := fmt.Sprintf("%dx%d expanded %v", mw, h, expanded)
				checkFrame(t, name, f, m)
				if f.H > max(h, bare.H) {
					t.Errorf("%s: %d high, %d without the reply", name, f.H, bare.H)
				}
				if f.Complete != bare.Complete || f.Page != bare.Page || allows(f) != allows(bare) {
					t.Fatalf("%s: complete %v page %d allow %v, without the reply %v %d %v", name,
						f.Complete, f.Page, allows(f), bare.Complete, bare.Page, allows(bare))
				}
				for _, a := range []Action{ActionAllow, ActionDeny} {
					ans, ok := button(f, a)
					if _, had := button(bare, a); had != ok {
						t.Fatalf("%s: %v there %v, without the reply %v", name, a, ok, had)
					}
					for _, own := range []Action{ActionExpand, ActionCopy} {
						if o, both := button(f, own); ok && both && o.Box.X+o.Box.W > ans.Box.X {
							t.Errorf("%s: %v reaches over the column of %v", name, own, a)
						}
					}
				}
				if f.Page > 0 && !f.Reply.Empty() {
					t.Errorf("%s: a page's reply takes the mouse", name)
				}
			}
		}
	}
	v := decisionView("Run a command?", "", "make")
	v.AssistantMessage = numbered(200)
	f := compose(v, &mono{}, Bounds{W: 1280, H: 1080})
	if _, ok := button(f, ActionExpand); !ok || len(shownLines(f)) != layout.ReplyLines {
		t.Errorf("with room a question has its reply under it: %v %q", ok, texts(f))
	}
}

func TestWhereAReplysButtonsShow(t *testing.T) {
	row := []Button{{Box: layout.Rect{W: 60, H: buttonH}}, {Box: layout.Rect{W: 80, H: buttonH}}}
	w := buttonsWidth(row)
	for _, c := range []struct {
		name                string
		row                 []Button
		beside, inner, free int
		still               bool
		buttons, lines      int
	}{
		{"with room", row, 2, 300, 0, false, 2, 2},
		{"a question's page, with the same room", row, 2, 300, 0, true, 0, 3},
		{"clear of the answers", row, 2, 300, padX + w + gap, false, 2, 2},
		{"into the answers' columns", row, 2, 300, padX + w + gap - 1, false, 0, 3},
		{"as wide as the capsule", row, 2, w, 0, false, 2, 2},
		{"wider than the capsule", row, 2, w - 1, 0, false, 0, 3},
		{"the last line's room", row, 0, 300, 0, false, 0, 3},
		{"nothing to press", nil, 2, 300, 0, false, 0, 3},
	} {
		if got, lines := replyRow(c.row, 3, c.beside, c.inner, c.free, c.still); len(got) != c.buttons || lines != c.lines {
			t.Errorf("%s: %d buttons and %d lines, want %d and %d", c.name, len(got), lines, c.buttons, c.lines)
		}
	}
}

// replyRig is a finished turn whose reply is on screen.
func replyRig(t *testing.T, reply string) *loopRig {
	t.Helper()
	r := newLoopRig(t, core.Status{State: core.StateIdle, Settings: core.DefaultSettings(), Conversation: core.Conversation{ID: "c1"}})
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 1},
		core.Event{Kind: core.EvAssistantDelta, Text: reply, Turn: 1},
		core.Event{Kind: core.EvAssistantMessage, Text: reply, Turn: 1},
		core.Event{Kind: core.EvState, State: core.StateDone, Turn: 1})
	if r.l.frame == nil || r.l.frame.Reply.Empty() {
		t.Fatalf("no reply on screen: %+v", r.l.model.View())
	}
	return r
}

func (r *loopRig) reader() *replyReader { return &r.l.painter.comp.reply }

func (r *loopRig) top() string { return shownLines(*r.l.frame)[0] }

// at is where character n of shown line i begins in the card's window, half a line down.
func at(i, n int) (x, y int) {
	return n * (&mono{}).Advance("x", FontBody), i*style.TypeBody.Line + style.TypeBody.Line/2
}

func (r *loopRig) drag(t *testing.T, i0, n0, i1, n1 int) {
	t.Helper()
	tg := r.button(t, ActionReply)
	x, y := at(i0, n0)
	r.input(tg, pointerDown, x, y)
	x, y = at(i1, n1)
	r.input(tg, pointerMove, x, y)
	r.input(tg, pointerUp, x, y)
}

func TestExpandAndCollapse(t *testing.T) {
	r := replyRig(t, numbered(40))
	r.click(r.button(t, ActionExpand))
	if n := len(shownLines(*r.l.frame)); n != layout.ReplyOpen/style.TypeBody.Line || !r.l.model.View().Expanded {
		t.Fatalf("expanded to %d lines", n)
	}
	r.click(r.button(t, ActionExpand))
	if n := len(shownLines(*r.l.frame)); n != layout.ReplyLines {
		t.Fatalf("collapsed to %d lines", n)
	}
	r.noFailures(t)
}

func TestTheWheelScrollsTheReply(t *testing.T) {
	for _, over := range []Action{ActionReply, ActionExpand, ActionCopy} {
		r := replyRig(t, numbered(40))
		tg := r.button(t, over)
		r.input(tg, pointerWheel, -wheelNotch, 0)
		if r.top() != "line 4" {
			t.Fatalf("over %v: a notch down shows %q first", over, r.top())
		}
		r.input(tg, pointerWheel, -wheelNotch/6, 0)
		r.input(tg, pointerWheel, -wheelNotch/6, 0)
		if r.top() != "line 5" {
			t.Errorf("over %v: a third of a notch shows %q first", over, r.top())
		}
		r.input(tg, pointerWheel, wheelNotch*50, 0)
		if r.top() != "line 1" {
			t.Errorf("over %v: far up shows %q first", over, r.top())
		}
		r.input(tg, pointerWheel, -wheelNotch*50, 0)
		if ls := shownLines(*r.l.frame); ls[len(ls)-1] != "line 40" {
			t.Errorf("over %v: far down shows %q", over, ls)
		}
	}
	r := replyRig(t, numbered(40))
	r.input(r.button(t, ActionClose), pointerWheel, -wheelNotch, 0)
	if r.top() != "line 1" {
		t.Error("the wheel over another button scrolled the reply")
	}
}

func TestDraggingTheScrollbar(t *testing.T) {
	r := replyRig(t, numbered(40))
	tg, rd := r.button(t, ActionReply), r.reader()
	x := rd.thumb.X - rd.card.X + 1
	r.input(tg, pointerDown, x, 2)
	if r.top() != "line 1" {
		t.Fatalf("taking the thumb scrolled to %q", r.top())
	}
	r.input(tg, pointerMove, x, 500)
	if ls := shownLines(*r.l.frame); ls[len(ls)-1] != "line 40" {
		t.Fatalf("dragged to the end shows %q", ls)
	}
	r.input(tg, pointerMove, x, 2)
	r.input(tg, pointerUp, x, 2)
	if r.top() != "line 1" || rd.selected() {
		t.Errorf("dragged back to %q, selected %v", r.top(), rd.selected())
	}
	r.input(tg, pointerMove, x, 500)
	if r.top() != "line 1" {
		t.Error("the scrollbar followed the pointer after its release")
	}
}

func TestSelectingAndCopying(t *testing.T) {
	r := replyRig(t, "one two\r\nthree")
	if _, ok := button(*r.l.frame, ActionCopy); ok {
		t.Fatal("a short reply has a Copy button before anything is selected")
	}
	r.drag(t, 0, 4, 1, 2)
	fills := 0
	for _, fl := range r.l.frame.Fills {
		if fl.Color == style.HUDSelected {
			fills++
		}
	}
	if fills != 2 {
		t.Errorf("%d lines are marked, want 2", fills)
	}
	r.click(r.button(t, ActionCopy))
	if got := r.plat.copies; len(got) != 1 || got[0] != "two\r\nth" {
		t.Fatalf("copied %q", got)
	}
	if b, _ := button(*r.l.frame, ActionCopy); b.Label.S != copybook.Text(copybook.HUDCopy) {
		t.Errorf("says %q before the copy finished", b.Label.S)
	}
	before, _ := button(*r.l.frame, ActionCopy)
	for err, want := range map[error]copybook.Key{nil: copybook.HUDCopied, errCopyTest: copybook.HUDCopyFailed} {
		r.plat.copyDone[0](err)
		r.l.settle()
		if b, _ := button(*r.l.frame, ActionCopy); b.Label.S != copybook.Text(want) || b.Box != before.Box {
			t.Errorf("after %v: %q in %+v, was %+v", err, b.Label.S, b.Box, before.Box)
		}
	}
	// Backwards too, and a plain click takes the selection away.
	r.drag(t, 1, 5, 0, 0)
	r.click(r.button(t, ActionCopy))
	if got := r.plat.copies[1]; got != "one two\r\nthree" {
		t.Errorf("copied %q", got)
	}
	r.drag(t, 0, 1, 0, 1)
	if r.reader().selected() {
		t.Error("a click left the selection")
	}
	r.noFailures(t)
}

var errCopyTest = fmt.Errorf("the clipboard is busy")

func TestCopyTakesAllOfALongReply(t *testing.T) {
	r := replyRig(t, numbered(40))
	r.click(r.button(t, ActionCopy))
	if got := r.plat.copies; len(got) != 1 || strings.TrimSpace(got[0]) != strings.TrimSpace(numbered(40)) {
		t.Fatalf("copied %q", got)
	}
	// An answer that comes after the next turn began says nothing about its reply.
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 2},
		core.Event{Kind: core.EvAssistantMessage, Text: numbered(40), Turn: 2})
	r.plat.copyDone[0](nil)
	r.l.settle()
	if b, ok := button(*r.l.frame, ActionCopy); ok && b.Label.S != copybook.Text(copybook.HUDCopy) {
		t.Errorf("another turn's reply says %q", b.Label.S)
	}
}

func TestDraggingPastTheEndScrolls(t *testing.T) {
	r := replyRig(t, numbered(40))
	tg := r.button(t, ActionReply)
	x, y := at(0, 0)
	r.input(tg, pointerDown, x, y)
	for range 4 {
		r.input(tg, pointerMove, x, 400)
	}
	if r.top() != "line 5" || !r.reader().selected() {
		t.Errorf("shows %q first, selected %v", r.top(), r.reader().selected())
	}
}

// A character that joins the start of the last line can bring that line up to the one before.
func TestStreamingRejoinsLines(t *testing.T) {
	const src = "é\t\u200d\r\n\ra\xff é"
	m, w := &mono{}, 21
	grown := &replyText{}
	for at := range src {
		grown.set(src[:at], w)
		grown.need(9, m)
	}
	grown.set(src, w)
	grown.need(9, m)
	if want := replyTextOf(src, w, m); !reflect.DeepEqual(grown.lines, want.lines) {
		t.Errorf("streamed %+v, whole %+v", grown.lines, want.lines)
	}
}

func TestCopiedIsAboutTheTextItCopied(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateIdle, Settings: core.DefaultSettings(), Conversation: core.Conversation{ID: "c1"}})
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 1},
		core.Event{Kind: core.EvAssistantDelta, Text: numbered(20), Turn: 1})
	r.click(r.button(t, ActionCopy))
	r.plat.copyDone[0](nil)
	r.l.settle()
	if b, _ := button(*r.l.frame, ActionCopy); b.Label.S != copybook.Text(copybook.HUDCopied) {
		t.Fatalf("says %q", b.Label.S)
	}
	r.event(core.Event{Kind: core.EvAssistantDelta, Text: "more", Turn: 1})
	if b, _ := button(*r.l.frame, ActionCopy); b.Label.S != copybook.Text(copybook.HUDCopy) {
		t.Errorf("says %q of a reply that grew since", b.Label.S)
	}
}

// More of the same reply moves nothing the user holds; another turn starts over.
func TestStreamingKeepsThePlace(t *testing.T) {
	r := newLoopRig(t, core.Status{State: core.StateIdle, Settings: core.DefaultSettings(), Conversation: core.Conversation{ID: "c1"}})
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 1},
		core.Event{Kind: core.EvAssistantDelta, Text: numbered(20), Turn: 1})
	r.input(r.button(t, ActionReply), pointerWheel, -wheelNotch, 0)
	x, y := at(0, 0)
	r.input(r.button(t, ActionReply), pointerDown, x, y)
	r.event(core.Event{Kind: core.EvAssistantDelta, Text: "and more\nof it", Turn: 1})
	x, y = at(0, 4)
	r.input(r.button(t, ActionReply), pointerMove, x, y)
	r.input(r.button(t, ActionReply), pointerUp, x, y)
	if r.top() != "line 4" || r.reader().copyText() != "line" {
		t.Errorf("shows %q first with %q selected", r.top(), r.reader().copyText())
	}
	r.event(core.Event{Kind: core.EvState, State: core.StateThinking, Turn: 2},
		core.Event{Kind: core.EvAssistantDelta, Text: numbered(20), Turn: 2})
	if r.top() != "line 1" || r.reader().selected() {
		t.Errorf("the next turn shows %q first, selected %v", r.top(), r.reader().selected())
	}
}

// Nothing done to the reply survives a guard: fazai's own input, or what was queued before it.
func TestGuardsVoidReplyInput(t *testing.T) {
	cases := map[string]func(*loopRig, *target){
		"wheel": func(r *loopRig, tg *target) { tg.ops.(*loopSurface).in(pointerWheel, -wheelNotch, 0, r.plat.stamp()) },
		"drag": func(r *loopRig, tg *target) {
			x, y := at(0, 0)
			tg.ops.(*loopSurface).in(pointerDown, x, y, r.plat.stamp())
			x, y = at(1, 3)
			tg.ops.(*loopSurface).in(pointerMove, x, y, r.plat.stamp())
		},
	}
	untouched := func(t *testing.T, r *loopRig, when string) {
		t.Helper()
		if r.top() != "line 1" || r.reader().selected() || len(r.plat.copies) > 0 {
			t.Errorf("%s: shows %q first, selected %v, copied %q", when, r.top(), r.reader().selected(), r.plat.copies)
		}
	}
	for name, do := range cases {
		t.Run(name, func(t *testing.T) {
			r := replyRig(t, numbered(40))
			tg := r.button(t, ActionReply)
			do(r, tg)
			r.ov.guard(true)
			r.l.settle()
			untouched(t, r, "recorded before the guard")
			do(r, tg)
			r.l.settle()
			untouched(t, r, "during the guard")
			late := r.plat.stamp()
			r.plat.clock++
			r.ov.guard(false)
			r.l.settle()
			tg.ops.(*loopSurface).in(pointerWheel, -wheelNotch, 0, late)
			r.l.settle()
			untouched(t, r, "queued before its end")
			x, y := at(1, 3)
			r.input(tg, pointerMove, x, y)
			untouched(t, r, "a drag from before it")
			do(r, tg)
			r.l.settle()
			if r.top() == "line 1" && !r.reader().selected() {
				t.Error("the reply stays dead after the guard")
			}
		})
	}
	r := replyRig(t, numbered(40))
	tg := r.button(t, ActionCopy)
	r.input(tg, pointerDown, 2, 2)
	r.ov.guard(true)
	r.ov.guard(false)
	r.input(tg, pointerUp, 2, 2)
	untouched(t, r, "a press on Copy across a guard")
}

// Reading holds the capsule, as on Linux, and the card is a window like the buttons: fazai's own
// input passes through it and captures leave it out.
func TestTheReplysWindow(t *testing.T) {
	r := replyRig(t, numbered(40))
	tg := r.button(t, ActionReply)
	r.input(tg, pointerMove, 5, 5)
	if !r.l.model.View().Hovered {
		t.Error("the pointer on the reply does not hold the capsule")
	}
	if s := tg.ops.(*loopSurface); s.role != roleInteractive || !s.registered {
		t.Errorf("role %v, registered with the overlay %v", s.role, s.registered)
	}
	r.input(tg, pointerLeave, 0, 0)
	if r.l.model.View().Hovered {
		t.Error("the capsule is still held")
	}
}

// A reply that was scrolled is shown from its start beside a question's pages, and the same words
// in another turn are another reply.
func TestTheReaderStartsOver(t *testing.T) {
	m := &mono{}
	var pg pager
	var rd replyReader
	bounds := Bounds{W: 1280, H: 1080}
	show := func(v hudmodel.View) Frame {
		s := layout.Present(v)
		pg.bind(v, s.HasApproval)
		return composeScene(s, v, m, bounds, &pg, &rd, answerHints{})
	}
	v := doneView(numbered(40))
	show(v)
	rd.scroll(5, m)
	if got := shownLines(show(v)); got[0] != "line 6" {
		t.Fatalf("scrolled to %q", got)
	}
	q := decisionView("Run a command?", "", "make")
	q.AssistantMessage = v.AssistantMessage
	bounds.H = 141 // pages with a line to spare
	if f := show(q); f.Page != 1 || len(shownLines(f)) != 1 || shownLines(f)[0] != "line 1"+ellipsis {
		t.Errorf("beside page %d: %q", f.Page, texts(f))
	}
	bounds.H = 1080
	show(v)
	rd.scroll(5, m)
	v.Turn++
	if got := shownLines(show(v)); got[0] != "line 1" {
		t.Errorf("the next turn's reply shows %q", got)
	}
}

func TestTheWheelTurnsPagesBeforeTheReply(t *testing.T) {
	v := decisionView("Run a command?", "", strings.Repeat("make\n", 200))
	v.AssistantMessage = numbered(40)
	f := compose(v, &mono{}, Bounds{W: 1280, H: 1080})
	if f.Page != 1 || !f.Reply.Empty() {
		t.Errorf("page %d with a reply that takes the mouse at %+v", f.Page, f.Reply)
	}
	if _, ok := button(f, ActionExpand); ok {
		t.Error("a page has an Expand button")
	}
}
