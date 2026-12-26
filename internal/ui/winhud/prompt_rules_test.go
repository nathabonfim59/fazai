package winhud

import (
	"errors"
	"slices"
	"testing"
	"unicode/utf16"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

func TestPlacePrompt(t *testing.T) {
	for _, c := range []struct {
		name       string
		work       promptBox
		high, unit float64
		want       promptBox
		ok         bool
	}{
		{"a laptop", promptBox{0, 25, 1440, 805}, 52, 1, promptBox{460, 186, 520, 52}, true},
		{"twice the size, left of the main one", promptBox{-2880, 0, 2880, 1610}, 104, 2, promptBox{-1960, 322, 1040, 104}, true},
		{"narrow", promptBox{0, 0, 400, 300}, 52, 1, promptBox{16, 60, 368, 52}, true},
		{"flat", promptBox{0, 0, 800, 60}, 52, 1, promptBox{140, 8, 520, 52}, true},
		{"too flat", promptBox{0, 0, 800, 50}, 52, 1, promptBox{}, false},
		{"too narrow", promptBox{0, 0, 60, 500}, 52, 1, promptBox{}, false},
	} {
		if got, ok := placePrompt(c.work, c.high, c.unit); got != c.want || ok != c.ok {
			t.Errorf("%s: %+v %t, want %+v %t", c.name, got, ok, c.want, c.ok)
		}
	}
}

type promptCtl struct {
	core.Controller
	state core.State
	sent  []string
}

func (c *promptCtl) Status() core.Status { return core.Status{State: c.state} }
func (c *promptCtl) Submit(s string)     { c.sent = append(c.sent, s) }

// racingCtl starts a turn between the state being read and the request arriving.
type racingCtl struct{ promptCtl }

func (c *racingCtl) SubmitIfIdle(string) bool { return false }

func TestPromptRules(t *testing.T) {
	c := &promptCtl{state: core.StateIdle}
	r := promptRules{c}
	if !r.mayOpen() || !r.send("oi") || !slices.Equal(c.sent, []string{"oi"}) {
		t.Errorf("idle: sent %q", c.sent)
	}
	for _, s := range []core.State{core.StateListening, core.StateThinking, core.StateActing, core.StateWaiting, core.StatePaused} {
		c.state = s
		if r.mayOpen() || r.send("lost") {
			t.Errorf("%s: a request was taken", s)
		}
		if !promptEnds(core.Event{Kind: core.EvState, State: s}) {
			t.Errorf("%s: the prompt stays", s)
		}
	}
	if len(c.sent) != 1 {
		t.Errorf("sent %q", c.sent)
	}
	if promptEnds(core.Event{Kind: core.EvState, State: core.StateDone}) || promptEnds(core.Event{Kind: core.EvNotice}) {
		t.Error("the prompt goes without a turn")
	}
	if (promptRules{&racingCtl{promptCtl{state: core.StateIdle}}}).send("late") {
		t.Error("a request the controller dropped counts as sent")
	}
	if promptRequest(" \n\t ") != "" || promptRequest(" a\nb \n") != "a\nb" {
		t.Error("the request isn't the text without the space around it")
	}
}

func TestKeyHold(t *testing.T) {
	var k keyHold
	if k.showing() {
		t.Error("a window nobody opened takes the keyboard")
	}
	k.want()
	if !k.showing() {
		t.Error("opened without the keyboard")
	}
	k.hiding(true)
	if !k.showing() {
		t.Error("a capture took the keyboard away")
	}
	k.hiding(false)
	if k.showing() {
		t.Error("a capture gave it the keyboard")
	}
	k.want()
	k.passing()
	k.hiding(true)
	if k.showing() {
		t.Error("it took the keyboard from the app fazai worked in")
	}
	k.hiding(true)
	if !k.showing() {
		t.Error("the pointer guard's yield outlived it")
	}
}

func TestWordStart(t *testing.T) {
	for text, want := range map[string]string{
		"": "", "uma": "", "uma ação": "uma ", "uma ação  ": "uma ", "a\r\nb": "a\r\n", "   ": "", "abra 😀": "abra ",
	} {
		u := utf16.Encode([]rune(text))
		if got := string(utf16.Decode(u[:wordStart(u, len(u))])); got != want {
			t.Errorf("%q leaves %q, want %q", text, got, want)
		}
	}
	if got := wordStart(utf16.Encode([]rune("um dois três")), 7); got != 3 {
		t.Errorf("in the middle: %d", got)
	}
}

func TestWorkedIn(t *testing.T) {
	app := windowFacts{id: 1, visible: true}
	below := []windowFacts{
		{id: 10, visible: true, shell: true}, {id: 11}, {id: 12, visible: true, aside: true}, {id: 13, visible: true, hud: true},
		{id: 14, visible: true, minimized: true}, {id: 15, visible: true, cloaked: true}, {id: 16, visible: true}, {id: 17, visible: true},
	}
	for _, c := range []struct {
		name  string
		front windowFacts
		below []windowFacts
		want  uintptr
	}{
		{"an app", app, below, 1},
		{"an app's palette", windowFacts{id: 2, visible: true, aside: true}, below, 2},
		{"the taskbar", windowFacts{id: 3, visible: true, shell: true}, below, 16},
		{"the tray's hidden window", windowFacts{id: 4}, below, 16},
		{"the capsule", windowFacts{id: 5, visible: true, hud: true}, below, 16},
		{"a window minimized since", windowFacts{id: 6, visible: true, minimized: true}, below, 16},
		{"a window gone since", windowFacts{}, below, 16},
		{"nothing", windowFacts{}, below[:6], 0},
	} {
		if got := workedIn(c.front, c.below); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// The capsule shows a notice on one line and cuts the rest.
func TestPromptNoticesFitTheCapsule(t *testing.T) {
	keys := shortcut.Must(shortcut.DefaultType)
	for _, s := range []string{
		copybook.Text(copybook.PromptBusy), copybook.Text(copybook.PromptKept), copybook.Text(copybook.PromptFull),
		copybook.Text(copybook.TalkBusy),
		copybook.ShortcutProblem(keys, shortcut.Windows, shortcut.ErrTaken), copybook.ShortcutProblem(keys, shortcut.Windows, errors.New("x")),
	} {
		if len(s) > 66 {
			t.Errorf("%d characters: %q", len(s), s)
		}
	}
}
