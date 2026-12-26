package winhud

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
)

// The conversations window's native tests keep it hidden, like the settings window's.

type convsRig struct {
	*prefsRig
	c       *convsWindow
	past    *convCtl
	present chan uintptr
	closed  chan struct{}
}

func newConvsRig(t *testing.T) *convsRig {
	t.Helper()
	g := &convsRig{past: newConvCtl(), present: make(chan uintptr, 8), closed: make(chan struct{}, 8)}
	g.prefsRig = newPrefsRigWith(t, func(w *settingsWindow) {
		g.c = newConvsWindow(w, convsHost{
			present: func(h uintptr) { g.present <- h },
			dismiss: func() { g.closed <- struct{}{} },
		})
		w.convs = g.c
	})
	g.on(t, func() { g.w.ctl = g.past })
	g.prefsRig.press(t, ctlConvs) // the settings window's button
	prefsReceive(t, g.present, "the conversations window to be made")
	g.eventually(t, "the conversations", func() bool { return len(g.c.entries) == 3 && strings.Contains(g.said(), "Finished c0") })
	return g
}

// said is the transcript as the control has it, with a line's end as one unit.
func (g *convsRig) said() string {
	return strings.ReplaceAll(windowTextOf(g.c.winStory.hwnd), "\r\n", "\n")
}

func (g *convsRig) real(t *testing.T, fn func()) {
	t.Helper()
	g.on(t, func() {
		g.c.real = true
		defer func() { g.c.real = false }()
		fn()
	})
}

func (g *convsRig) press(t *testing.T, c convPart) {
	t.Helper()
	g.real(t, func() { sendMsg(g.c.ctls[c], bmClick, 0, 0) })
}

func TestConvsWindowIsBuiltHiddenWithStandardControls(t *testing.T) {
	g := newConvsRig(t)
	g.on(t, func() {
		if windows.IsWindowVisible(windows.HWND(g.c.hwnd)) {
			t.Error("the window showed itself; only the overlay may")
		}
		class := make([]uint16, 64)
		n, err := windows.GetClassName(windows.HWND(g.c.hwnd), &class[0], int32(len(class)))
		if err != nil || windows.UTF16ToString(class[:n]) != win32.SettingsWindowClass {
			t.Errorf("class %q, %v: the agent's tools would see it", windows.UTF16ToString(class[:n]), err)
		}
		var want, got []convPart
		for i, s := range g.c.form.page.Parts {
			if k := convSpecs[i].kind; !s.Hidden && k != convText && k != convTitle {
				want = append(want, convPart(i))
			}
			if r := windowRect(g.c.ctls[i]); !s.Hidden && (r.right <= r.left || r.bottom <= r.top) {
				t.Errorf("part %d has no place", i)
			}
		}
		first, _ := call(procGetNextDlgTabItem, g.c.hwnd, 0, 0)
		for c := first; c != 0; {
			got = append(got, g.c.ids[c])
			if c, _ = call(procGetNextDlgTabItem, g.c.hwnd, c, 0); c == first || len(got) > 50 {
				break
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("tab order %v, want %v", got, want)
		}
	})
}

func TestConvsWindowReadsAndDeletes(t *testing.T) {
	g := newConvsRig(t)
	list := g.c.ctls[conversations.PartList]
	choose := func(row uintptr) {
		sendMsg(list, lbSetCurSel, row, 0)
		sendMsg(g.c.hwnd, wmCommand, lbnSelChange<<16, list)
	}
	g.real(t, func() { choose(1) })
	g.eventually(t, "the second one", func() bool { return strings.Contains(g.said(), "Finished c1") })
	// Under a guard nothing changes, and the list goes back.
	g.guarded.Store(true)
	g.real(t, func() {
		choose(2)
		sendMsg(g.c.ctls[conversations.PartDelete], bmClick, 0, 0)
		if row := sendMsg(list, lbGetCurSel, 0, 0); row != 1 || shown(g.c.ctls[conversations.PartQuestion]) {
			t.Errorf("under a guard: row %d, question %t", row, shown(g.c.ctls[conversations.PartQuestion]))
		}
	})
	g.guarded.Store(false)
	g.press(t, conversations.PartDelete)
	g.on(t, func() {
		if !shown(g.c.ctls[conversations.PartQuestion]) || g.c.lastFocus != g.c.ctls[conversations.PartCancel] {
			t.Error("Delete doesn't ask with the focus on Cancel")
		}
	})
	g.past.mu.Lock()
	g.past.st.State = core.StateThinking
	g.past.mu.Unlock()
	g.on(t, func() { sendMsg(g.c.ctls[conversations.PartConfirm], bmClick, 0, 0) })
	if got := g.past.asked(); got != "" {
		t.Fatalf("a click nobody made asked for %q during a turn", got)
	}
	g.press(t, conversations.PartConfirm)
	g.eventually(t, "the deletion", func() bool { return g.past.asked() == "delete c1" && len(g.c.entries) == 2 })
}

func TestConvsTranscriptStaysPut(t *testing.T) {
	g := newConvsRig(t)
	odd := "é ✓ 😀 {\\rtf1 \\par} C:\\new\\path\ttab <b>&amp;</b>"
	g.past.mu.Lock()
	for i := range 200 {
		g.past.list[0].Messages = append(g.past.list[0].Messages, core.Message{Role: core.RoleAssistant, Text: fmt.Sprintf("Line %d. %s", i, odd), At: convNow})
	}
	g.past.mu.Unlock()
	g.w.event(g.past.say(core.RoleAssistant, "before"))
	g.eventually(t, "the long text", func() bool { return strings.Contains(g.said(), "before") })
	s := g.c.winStory
	var top, y int
	var sel charRange
	g.on(t, func() {
		text := g.said()
		if !strings.Contains(text, "Line 7. "+odd) {
			t.Errorf("the text came out changed: %q", text[:min(len(text), 600)])
		}
		if n := len(utf16.Encode([]rune(text))); s.length() != n {
			t.Errorf("%d units for a text of %d", s.length(), n)
		}
		s.ToEnd()
		if !s.AtEnd() {
			t.Error("the end isn't in view after going there")
		}
		s.ToTop()
		if s.AtEnd() {
			t.Error("the end of a long text is in view at its top")
		}
		sendMsg(s.hwnd, emLineScroll, 0, 40)
		s.choose(1000, 1100)
		sendMsg(s.hwnd, emLineScroll, 0, uintptr(40))
		top, sel = s.top(), s.selection()
		y = s.spot(top)
		if top == 0 {
			t.Fatal("the text doesn't scroll")
		}
	})
	still := func(what string) {
		t.Helper()
		g.on(t, func() {
			if got := s.selection(); got != sel {
				t.Errorf("%s: the selection went from %v to %v", what, sel, got)
			}
			if got := s.spot(top); got-y > 2 || y-got > 2 {
				t.Errorf("%s: the first line moved from %d to %d", what, y, got)
			}
		})
	}
	g.w.event(g.past.say(core.RoleAssistant, "after"))
	g.eventually(t, "the reply", func() bool { return strings.Contains(g.said(), "after") })
	still("a reply")
	g.on(t, func() {
		at := s.length() - 20
		s.Replace(at, 5, []conversations.Para{{Runs: []conversations.Run{{Text: "put in place"}}}})
	})
	still("a change below")
	g.on(t, func() {
		n := s.Replace(0, 0, []conversations.Para{{Runs: []conversations.Run{{Text: strings.Repeat("above ", 500)}}}})
		if n != 3001 {
			t.Errorf("%d units for 3001", n)
		}
		top += n
		sel.from += int32(n)
		sel.to += int32(n)
		if got := s.spot(top); got-y >= s.line || y-got >= s.line {
			t.Errorf("text above moved the view from %d to %d", y, got)
		}
		if got := s.selection(); got != sel {
			t.Errorf("text above: the selection is %v, want %v", got, sel)
		}
	})
}

// Opening a step leaves the paragraph after it as it looked.
func TestConvsTranscriptKeepsTheLookAfterAChange(t *testing.T) {
	g := newConvsRig(t)
	g.past.mu.Lock()
	step := func(title, detail string) core.Message {
		return core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{ID: title, Tool: "run_command", Title: title, Detail: detail, Status: core.StepOK}}
	}
	g.past.list[0].Messages = append(g.past.list[0].Messages, step("Ran a command", strings.Repeat("a line\n", 30)+"the last"), step("Clicked Reserve", ""))
	g.past.mu.Unlock()
	g.w.event(g.past.say(core.RoleAssistant, "before"))
	g.eventually(t, "the steps", func() bool { return strings.Contains(g.said(), "before") })
	place := func(what string) int {
		text := g.said()
		return len(utf16.Encode([]rune(text[:strings.Index(text, what)])))
	}
	var was paraFormat
	g.on(t, func() { was = g.c.format(place("Clicked Reserve")) })
	g.real(t, func() { g.c.form.link(place("Show more")+1, true) })
	g.on(t, func() {
		if !strings.Contains(g.said(), "the last") {
			t.Fatal("the step didn't open")
		}
		if got := g.c.format(place("Clicked Reserve")); got != was {
			t.Errorf("it looks like %v, not %v", got, was)
		}
	})
}

func TestStoryRTFKeepsTextApart(t *testing.T) {
	got := string(storyRTF([]conversations.Para{{Runs: []conversations.Run{{Text: `a\b{c}` + "é😀"}}}}, nil))
	if want := `a\\b\{c\}\u233?\u-10179?\u-8704?}`; !strings.Contains(got, want) {
		t.Errorf("%q lacks %q", got, want)
	}
}

func TestConvsTranscriptStartsAtItsTop(t *testing.T) {
	g := newConvsRig(t)
	g.past.mu.Lock()
	for i := range 60 {
		g.past.list[2].Messages = append(g.past.list[2].Messages, core.Message{Role: core.RoleAssistant, Text: fmt.Sprintf("Line %d. %s", i, strings.Repeat("It goes on. ", 12)), At: convNow})
	}
	g.past.mu.Unlock()
	list, s := g.c.ctls[conversations.PartList], g.c.winStory
	g.real(t, func() {
		sendMsg(list, lbSetCurSel, 2, 0)
		sendMsg(g.c.hwnd, wmCommand, lbnSelChange<<16, list)
	})
	g.eventually(t, "the long one", func() bool {
		return strings.Contains(g.said(), "Line 59.") && !g.c.form.page.Parts[conversations.PartTranscript].Hidden
	})
	g.on(t, func() {
		if top := s.top(); top != 0 || s.AtEnd() {
			t.Errorf("it opens at %d of %d", top, s.length())
		}
	})
}

// Each settings thread has a controls context of its own, and the text control's library is loaded
// once for all of them.
func TestConvsWindowOnASecondSettingsThread(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) { newConvsRig(t) })
	}
}
