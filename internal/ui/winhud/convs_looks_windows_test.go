package winhud

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// inkAt is the colour of the transcript's text at a place; own is false for the system's. A marked
// link is drawn in the control's blue whatever its colour.
func (g *convsRig) inkAt(char int) (c style.RGB, own, marked bool) {
	const emGetCharFormat, cfeAutoColor = 0x043A, 0x40000000
	s := g.c.winStory
	s.still(func() (int, int, int) {
		var f [116]byte
		binary.LittleEndian.PutUint32(f[0:], uint32(len(f)))
		s.choose(char, char+1)
		sendMsg(s.hwnd, emGetCharFormat, scfSelection, uintptr(unsafe.Pointer(&f)))
		runtime.KeepAlive(&f)
		c, own = style.RGB{R: f[20], G: f[21], B: f[22]}, binary.LittleEndian.Uint32(f[8:])&cfeAutoColor == 0
		marked = binary.LittleEndian.Uint32(f[8:])&cfmLink != 0
		return 0, 0, 0
	})
	return c, own, marked
}

func (g *convsRig) place(what string) int {
	text := g.said()
	return len(utf16.Encode([]rune(text[:strings.Index(text, what)])))
}

func TestConvsWindowFollowsTheTheme(t *testing.T) {
	pretend(t, systemLook{light: true})
	g := newConvsRig(t)
	g.past.mu.Lock()
	step := core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{
		ID: "s", Tool: "run_command", Title: "Ran a command", Detail: strings.Repeat("a line\n", 30) + "the last", Status: core.StepFailed,
	}}
	g.past.list[0].Messages = append(g.past.list[0].Messages, step)
	for i := range 200 {
		g.past.list[0].Messages = append(g.past.list[0].Messages, core.Message{Role: core.RoleAssistant, Text: fmt.Sprintf("Line %d 😀", i), At: convNow})
	}
	g.past.mu.Unlock()
	g.w.event(g.past.say(core.RoleAssistant, "before"))
	g.eventually(t, "the long text", func() bool { return strings.Contains(g.said(), "before") })
	s := g.c.winStory
	var text string
	var sel charRange
	var top, y int
	g.on(t, func() {
		text = g.said()
		s.choose(1000, 1100)
		sendMsg(s.hwnd, emLineScroll, 0, 40)
		sel, top = s.selection(), s.top()
		y = s.spot(top)
	})
	dressed := func(want look) {
		t.Helper()
		g.on(t, func() {
			if g.c.skin.look != want {
				t.Fatalf("the look is %d, want %d", g.c.skin.look, want)
			}
			c := rolesOf(want)
			if want != lookContrast {
				if ink, back := colours(t, g.c.hwnd, g.c.ctls[conversations.PartMeta], wmCtlColorStatic); ink != c.muted || back != c.window {
					t.Errorf("look %d: a muted text is %v on %v", want, ink, back)
				}
				if ink, _ := colours(t, g.c.hwnd, g.c.ctls[conversations.PartNotice], wmCtlColorStatic); ink != c.bad {
					t.Errorf("look %d: a failure is %v", want, ink)
				}
			}
			for what, w := range map[string]style.RGB{"Line 7": c.fieldText, "fazai": c.muted, "×": c.bad, "Ran a command": c.fieldText, "Show more": c.link} {
				ink, own, marked := g.inkAt(g.place(what))
				if marked != (what == "Show more" && want == lookLight) {
					t.Errorf("look %d: %q is marked as a link: %t", want, what, marked)
				}
				if own != (want != lookContrast) || (own && ink != w) {
					t.Errorf("look %d: %q is %v, own %t, want %v", want, what, ink, own, w)
				}
			}
			if back := rgbOf(sendMsg(s.hwnd, emSetBkgndColor, 0, colorRef(c.field))); back != c.field {
				t.Errorf("look %d: the transcript is on %v, want %v", want, back, c.field)
			}
			g.c.behind()
			if got := g.said(); got != text {
				t.Errorf("look %d: the text changed", want)
			}
			if got := s.selection(); got != sel {
				t.Errorf("look %d: the selection went from %v to %v", want, sel, got)
			}
			if got := s.spot(top); got-y > 2 || y-got > 2 {
				t.Errorf("look %d: the view went from %d to %d", want, y, got)
			}
		})
	}
	dressed(lookLight)
	g.on(t, func() { g.w.retheme(core.ThemeDark) })
	dressed(lookDark)
	g.on(t, func() {
		systemLookNow = func() systemLook { return systemLook{light: true, contrast: true} }
		sendMsg(g.c.hwnd, wmSettingChange, 0, 0)
	})
	dressed(lookContrast)
	g.on(t, func() {
		systemLookNow = func() systemLook { return systemLook{light: true} }
		sendMsg(g.c.hwnd, wmSettingChange, 0, 0)
		g.w.retheme(core.ThemeSystem)
	})
	dressed(lookLight)
}

// A drawn row is on the look's own background, and the selected one stands out.
func TestConvsRowsAreDrawnInTheLook(t *testing.T) {
	pretend(t, systemLook{light: true})
	g := newConvsRig(t)
	for _, th := range []core.Theme{core.ThemeDark, core.ThemeLight} {
		g.on(t, func() {
			g.w.retheme(th)
			c := g.c.skin.colors
			pix, w, _ := printed(t, g.c.ctls[conversations.PartList])
			at := func(row int) style.RGB {
				i := ((row*g.c.item+3)*w + 3) * 4
				return style.RGB{R: pix[i+2], G: pix[i+1], B: pix[i]}
			}
			if at(0) != c.down || at(1) != c.field {
				t.Errorf("%s: the selected row is on %v, another on %v; want %v and %v", th, at(0), at(1), c.down, c.field)
			}
		})
	}
}

func rgbOf(c uintptr) style.RGB { return style.RGB{R: uint8(c), G: uint8(c >> 8), B: uint8(c >> 16)} }

// "Show more" is pressed by place, in every look and only by a press that began on it.
func TestConvsLinksArePressed(t *testing.T) {
	pretend(t, systemLook{light: true})
	g := newConvsRig(t)
	g.past.mu.Lock()
	g.past.list[0].Messages = append(g.past.list[0].Messages, core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{
		ID: "s", Tool: "run_command", Title: "Ran a command", Detail: strings.Repeat("a line\n", 9) + "the last", Status: core.StepOK,
	}})
	g.past.mu.Unlock()
	g.w.event(g.past.say(core.RoleAssistant, "before"))
	g.eventually(t, "the step", func() bool { return strings.Contains(g.said(), "Show more") })
	s := g.c.winStory
	mouse := func(m uint32, char int) {
		p := s.place(char)
		g.c.filter(&msg{hwnd: s.hwnd, message: m, time: uint32(bootMillis()), lParam: uintptr(uint16(p.x+2)) | uintptr(uint16(p.y+4))<<16})
	}
	g.on(t, func() {
		if n := g.c.names; n.o != 0 && !strings.Contains(n.given[accKey{s.hwnd, accHint}], "Enter") {
			t.Error("nothing says what Enter does on a step")
		}
	})
	open := false
	// press goes from one text to another. Some come so soon after another at the same place that the
	// text control takes them for a double click, and selects the word.
	press := func(from, to string, guarded bool) {
		g.guarded.Store(guarded)
		defer g.guarded.Store(false)
		g.on(t, func() {
			a, b := g.place(from)+2, g.place(to)+2
			mouse(wmLButtonDown, a)
			mouse(wmLButtonUp, b)
			open = strings.Contains(g.said(), "the last")
		})
	}
	const more, less, beside = "Show more", "Show less", "Ran a command"
	for _, th := range []core.Theme{core.ThemeLight, core.ThemeDark} {
		g.on(t, func() { g.w.retheme(th) })
		g.on(t, func() {
			cursor := func(what string) uintptr {
				call(procSetCursor, 0)
				mouse(wmMouseMove, g.place(what)+2)
				c, _ := call(user32.NewProc("GetCursor"))
				return c
			}
			hand, _ := call(procLoadCursorW, 0, idcHand)
			if cursor(more) != hand || cursor(beside) == hand {
				t.Errorf("%s: the hand isn't over the link, or not only there", th)
			}
		})
		if press(beside, more, false); open {
			t.Fatalf("%s: a press that began elsewhere opened the step", th)
		}
		if press(more, beside, false); open {
			t.Fatalf("%s: a press that ended elsewhere opened the step", th)
		}
		if press(more, more, true); open {
			t.Fatalf("%s: a press under a guard opened the step", th)
		}
		if press(more, more, false); !open {
			t.Fatalf("%s: a press on the link does nothing", th)
		}
		if press(less, less, false); open {
			t.Errorf("%s: Show less does nothing", th)
		}
		// The same place again, as the message Windows makes of the second press.
		g.on(t, func() {
			for range 3 {
				for _, what := range []string{more, less} {
					at := g.place(what) + 2
					mouse(wmLButtonDblClk, at)
					mouse(wmLButtonUp, at)
					if strings.Contains(g.said(), "the last") != (what == more) {
						t.Errorf("%s: a second press on %q does nothing", th, what)
						return
					}
				}
			}
			a := g.place(more)
			mouse(wmLButtonDown, a+1)
			mouse(wmLButtonUp, a+len(more)-1)
			if strings.Contains(g.said(), "the last") {
				t.Errorf("%s: selecting some of the link opened the step", th)
			}
		})
	}
	// An answer that grows while the button is down changes nothing about the link over it.
	g.on(t, func() { mouse(wmLButtonDown, g.place(more)+2) })
	g.w.event(g.past.say(core.RoleAssistant, "and after"))
	g.eventually(t, "the answer", func() bool { return strings.Contains(g.said(), "and after") })
	g.on(t, func() {
		mouse(wmLButtonUp, g.place(more)+2)
		if !strings.Contains(g.said(), "the last") {
			t.Error("a press during an answer does nothing")
		}
	})
}

// The step at the caret has a real button, for the keyboard and assistive technology.
func TestConvsStepButton(t *testing.T) {
	pretend(t, systemLook{})
	g := newConvsRig(t)
	g.past.mu.Lock()
	for _, title := range []string{"Ran a command", "Ran another"} {
		g.past.list[0].Messages = append(g.past.list[0].Messages, core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{
			ID: title, Tool: "run_command", Title: title, Detail: strings.Repeat("a line\n", 40) + "the last", Status: core.StepOK,
		}})
	}
	g.past.mu.Unlock()
	g.w.event(g.past.say(core.RoleAssistant, "before"))
	g.eventually(t, "the steps", func() bool { return strings.Contains(g.said(), "before") })
	s, button := g.c.winStory, g.c.ctls[conversations.PartStep]
	var story rect
	g.on(t, func() {
		if shown(button) {
			t.Error("there is a button with the caret on no step")
		}
		story = windowRect(s.hwnd)
		s.choose(g.place("Ran a command")+2, g.place("Ran a command")+5) // as a screen reader does it
	})
	g.eventually(t, "the button", func() bool { return shown(button) })
	var top, y int
	var sel charRange
	g.on(t, func() {
		if windowRect(s.hwnd) != story {
			t.Error("the transcript moved for the button")
		}
		if next, _ := call(procGetNextDlgTabItem, g.c.hwnd, s.hwnd, 0); next != button || windowTextOf(button) != "Show more" {
			t.Errorf("Tab from the text goes to %d, the button reads %q", g.c.ids[next], windowTextOf(button))
		}
		if n := g.c.names; n.o != 0 && n.given[accKey{button, accName}] != "Show more: Ran a command" {
			t.Errorf("the button is named %q", n.given[accKey{button, accName}])
		}
		top, sel = s.top(), s.selection()
		y = s.spot(top)
	})
	for _, want := range []struct {
		text  string
		lasts int
	}{{"Show less", 1}, {"Show more", 0}} {
		g.press(t, conversations.PartStep)
		g.on(t, func() {
			if got := windowTextOf(button); got != want.text || !shown(button) || strings.Count(g.said(), "the last") != want.lasts {
				t.Errorf("after a press the button reads %q, shown %t, want %q", got, shown(button), want.text)
			}
			if got := s.selection(); got != sel || s.spot(top) != y {
				t.Errorf("%s: the selection went from %v to %v, the view from %d to %d", want.text, sel, got, y, s.spot(top))
			}
		})
	}
	// At the end of an open step, closing it leaves the caret in the step.
	g.press(t, conversations.PartStep)
	g.on(t, func() { s.choose(g.place("the last"), g.place("the last")) })
	g.press(t, conversations.PartStep)
	g.on(t, func() {
		if c := s.Caret(); c < g.place("Ran a command") || c >= g.place("Ran another")-len("? ") || !shown(button) {
			t.Errorf("closing the step left the caret at %d, the button shown %t", c, shown(button))
		}
	})
	g.guarded.Store(true)
	g.press(t, conversations.PartStep)
	g.guarded.Store(false)
	g.on(t, func() {
		if strings.Contains(g.said(), "the last") {
			t.Error("a press under a guard opened the step")
		}
	})
	g.on(t, func() { s.choose(0, 0) })
	g.eventually(t, "the button gone", func() bool { return !shown(button) })
}
