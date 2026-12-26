package winhud

import (
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
)

type macConvsRig struct {
	*macRig
	past *convCtl
	f    *fakeForm
}

func newMacConvsRig(t *testing.T) *macConvsRig {
	t.Helper()
	m, ctl, past := newFakeMac(), newMacCtl(), newConvCtl()
	ctl.Controller, ctl.st.Conversation = past, core.Conversation{ID: "c0"}
	r := &macConvsRig{macRig: startMacRig(t, m, newHUD(m, Options{}), ctl), past: past}
	r.h.Show("conversations")
	r.until("the conversations", func() bool {
		return len(m.forms) == 1 && m.forms[0].visible && len(m.forms[0].rows) == 3 && strings.Contains(m.forms[0].said(), "Finished c0")
	})
	r.f = m.forms[0]
	return r
}

func (f *fakeForm) said() string { return string(utf16.Decode(f.story)) }

func (r *macConvsRig) state(c convPart) cocoa.ControlState { return r.f.states[convID(c)] }

// does has the user, or whoever by says, act on the window.
func (r *macConvsRig) does(fn func(by cocoa.Action), by func() cocoa.Action) {
	r.t.Helper()
	time.Sleep(3 * time.Millisecond)
	r.main(func() { fn(by()) })
	r.idle()
}

func (r *macConvsRig) press(c convPart, by func() cocoa.Action) {
	r.t.Helper()
	r.does(func(a cocoa.Action) {
		if !r.f.use(ctlID(convID(c)), a) {
			r.t.Errorf("part %d can't be used", c)
		}
	}, by)
}

func TestMacConvsPage(t *testing.T) {
	r := newMacConvsRig(t)
	list := convID(conversations.PartList)
	r.main(func() {
		for i, s := range r.h.convs.form.page.Parts {
			id := convID(convPart(i))
			if _, placed := r.f.at[id]; !s.Hidden && !placed {
				t.Errorf("part %d was never placed", i)
			}
		}
		if r.f.names[list] == "" || r.f.names[convID(conversations.PartTranscript)] == "" {
			t.Error("the list or the transcript has no name")
		}
		if !strings.Contains(r.f.rows[1], "Book a table") {
			t.Errorf("the second row is %q", r.f.rows[1])
		}
	})
	r.does(func(by cocoa.Action) { r.f.ev.Pick(list, 1, by) }, r.real)
	r.until("the second one", func() bool { return strings.Contains(r.f.said(), "Finished c1") })
	r.does(func(by cocoa.Action) { r.f.ev.Click(list, false, by) }, r.real)
	r.main(func() {
		if r.f.focus != convID(conversations.PartCancel) {
			t.Errorf("Delete put the focus on %d, not on Cancel", r.f.focus)
		}
	})
	// Esc takes the question back, then closes.
	esc := func(by cocoa.Action) { r.f.ev.Key(0, true, by) }
	r.does(esc, r.real)
	r.main(func() {
		if !r.state(conversations.PartQuestion).Hidden || !r.f.visible {
			t.Error("Esc didn't only take the question back")
		}
	})
	r.does(esc, r.real)
	r.until("the window closed", func() bool { return !r.f.visible })
	if got := r.past.asked(); got != "" {
		t.Errorf("asked for %q", got)
	}
}

func TestMacConvsOnlyForTheUser(t *testing.T) {
	r := newMacConvsRig(t)
	own := func() cocoa.Action { a := r.real(); a.Own = true; return a }
	none := func() cocoa.Action { return cocoa.Action{} }
	r.press(conversations.PartDelete, own)
	r.main(func() {
		if !r.state(conversations.PartQuestion).Hidden {
			t.Error("fazai's own click asked to delete")
		}
	})
	r.press(conversations.PartDelete, r.real)
	kept := func(why string) {
		t.Helper()
		if got := r.past.asked(); got != "" {
			t.Fatalf("%s: asked for %q", why, got)
		}
	}
	yes := conversations.PartConfirm
	r.press(yes, own)
	kept("fazai's own click")
	r.ctl.state(core.StateThinking)
	r.idle()
	r.press(yes, none)
	kept("nobody's click during a turn")
	r.ctl.state(core.StateIdle)
	r.idle()
	old := r.real()
	if err := r.h.Overlay().PassThrough(t.Context(), func() error {
		r.main(func() {
			if r.f.visible {
				t.Error("the window stays up for fazai's input")
			}
			r.f.use(ctlID(convID(yes)), r.real())
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.idle()
	kept("under a guard")
	r.press(yes, func() cocoa.Action { return old })
	kept("a click from before a guard")
	time.Sleep(3 * time.Millisecond)
	r.main(func() {
		r.f.use(ctlID(convID(yes)), r.real())
		r.h.ov.mu.Lock()
		r.h.ov.inputGen++
		r.h.ov.mu.Unlock()
	})
	r.idle()
	kept("although a guard came in between")
	time.Sleep(3 * time.Millisecond)
	r.main(func() { r.f.use(ctlID(convID(yes)), r.real()); r.h.convs.form.version++ })
	r.idle()
	kept("a click on a page that changed")
	r.press(yes, r.real)
	r.until("the deletion", func() bool { return r.past.asked() == "delete c0" })
}

func TestMacConvsFollowTheTheme(t *testing.T) {
	r := newMacConvsRig(t)
	for _, c := range []struct {
		theme core.Theme
		want  cocoa.Theme
	}{{core.ThemeDark, cocoa.ThemeDark}, {core.ThemeLight, cocoa.ThemeLight}, {core.ThemeSystem, cocoa.ThemeSystem}} {
		r.main(func() { r.h.retheme(c.theme) })
		if r.f.theme != c.want {
			t.Errorf("%s: the window has theme %d", c.theme, r.f.theme)
		}
	}
	r.main(func() {
		n := len(r.h.themed)
		r.h.convs.free()
		if len(r.h.themed) != n-1 {
			t.Error("a closed window still wears the theme")
		}
	})
}

// The step where the selection is has a button, named for VoiceOver by what it does and to what.
func TestMacConvsStepButton(t *testing.T) {
	r := newMacConvsRig(t)
	r.past.mu.Lock()
	r.past.list[0].Messages = append(r.past.list[0].Messages, core.Message{Role: core.RoleStep, At: convNow, Step: &core.Step{
		ID: "s", Title: "Ran a command", Detail: strings.Repeat("a line\n", 9) + "the last", Status: core.StepOK,
	}})
	r.past.mu.Unlock()
	r.ctl.events <- r.past.say(core.RoleAssistant, "before")
	r.until("the step", func() bool { return strings.Contains(r.f.said(), "Show more") })
	id := convID(conversations.PartStep)
	r.main(func() {
		if !r.state(conversations.PartStep).Hidden {
			t.Error("there is a button with the selection on no step")
		}
		text := r.f.said()
		r.f.caret = len(utf16.Encode([]rune(text[:strings.Index(text, "Show more")])))
		r.f.ev.Moved()
	})
	r.until("the button", func() bool { return !r.state(conversations.PartStep).Hidden })
	for _, want := range []string{"Show less", "Show more"} {
		r.press(conversations.PartStep, r.real)
		r.main(func() {
			if s := r.state(conversations.PartStep); s.Hidden || r.f.names[id] != want+": Ran a command" || strings.Contains(r.f.said(), "the last") != (want == "Show less") {
				t.Errorf("after a press: %+v, named %q; want %q", s, r.f.names[id], want)
			}
		})
	}
}
