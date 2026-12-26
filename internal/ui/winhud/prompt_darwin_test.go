package winhud

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
	"github.com/nathabonfim59/fazai/internal/ui/tray"
)

// The shortcuts fazai has when nothing is chosen.
var (
	testShortcut = mustMacKey(shortcut.DefaultType)
	testTalk     = mustMacKey(shortcut.DefaultTalk)
)

// press presses a shortcut now, and reports false when fazai does not hold it.
func (r *macRig) press(k cocoa.Key, own bool) (held bool) {
	r.t.Helper()
	time.Sleep(3 * time.Millisecond)
	r.main(func() {
		if h := r.m.keys[k]; h != nil {
			held = true
			h.pressed(false, r.m.uptime(), own)
		}
	})
	return held
}

// typed types into the prompt now, as the user or as fazai, and reports whether it was let in.
func (r *macRig) typed(s string, own bool) (in bool) {
	r.t.Helper()
	time.Sleep(3 * time.Millisecond)
	r.main(func() { in = r.m.prompts[0].types(s, cocoa.Input{At: r.m.uptime(), Own: own}) })
	return in
}

// openPrompt opens the prompt with the shortcut.
func (r *macRig) openPrompt() *fakePrompt {
	r.t.Helper()
	if !r.press(testShortcut, false) {
		r.t.Fatal("the shortcut is not registered")
	}
	r.until("the prompt", func() bool { return len(r.m.prompts) == 1 && r.m.prompts[0].key })
	return r.m.prompts[0]
}

func TestMacPrompt(t *testing.T) {
	r := newMacRig(t)
	p := r.openPrompt()
	r.main(func() {
		// 520 points wide in a 1440 point display, a fifth down its 805 point work area.
		if p.at != (cocoa.Rect{X: 460, Y: 186, W: 520, H: 52}) {
			t.Errorf("prompt at %+v", p.at)
		}
	})
	r.typed("  ", false)
	r.typed("\r", false)
	r.idle()
	if got := r.ctl.requests(); len(got) != 0 || !p.visible {
		t.Fatalf("a blank request: sent %q, prompt open %t", got, p.visible)
	}
	r.typed("envie a declaração ", false)
	r.typed("\x1b", false)
	r.until("the prompt closed by Esc", func() bool { return !p.visible })
	r.press(testShortcut, false)
	r.until("the prompt again", func() bool { return p.visible })
	r.press(testShortcut, false)
	r.until("the prompt closed by its shortcut", func() bool { return !p.visible })
	r.h.Show("hud")
	r.until("the prompt from the command line", func() bool { return p.visible })
	if !r.typed("\r", false) {
		t.Error("Return was refused")
	}
	r.until("the request", func() bool { return len(r.ctl.requests()) == 1 })
	if got := r.ctl.requests(); !slices.Equal(got, []string{"envie a declaração"}) {
		t.Errorf("sent %q", got)
	}
	r.main(func() {
		if p.visible || p.text != "" || len(r.m.prompts) != 1 {
			t.Errorf("after sending: visible %t, text %q, %d prompts", p.visible, p.text, len(r.m.prompts))
		}
	})
	if err := r.stop(); err != nil {
		t.Error(err)
	}
	if !p.closed || len(r.m.keys) != 0 {
		t.Errorf("after the end: prompt freed %t, %d shortcuts held", p.closed, len(r.m.keys))
	}
}

func TestMacPromptIsTheUsers(t *testing.T) {
	r := newMacRig(t)
	r.press(testShortcut, true)
	r.idle()
	if len(r.m.prompts) != 0 {
		t.Fatal("fazai's own keys opened the prompt")
	}
	p := r.openPrompt()
	if r.typed("rm -rf", true) || r.typed("\r", true) {
		t.Error("fazai typed into its own prompt")
	}
	before := r.m.uptime()
	r.main(func() {
		if p.ev.Allow(cocoa.Input{At: before + 1000, Secondary: true}) {
			t.Error("a secondary click may open a menu")
		}
	})
	for _, name := range []string{"capture", "pointer"} {
		guard := r.h.Overlay().HideForCapture
		if name == "pointer" {
			guard = r.h.Overlay().PassThrough
		}
		err := guard(context.Background(), func() error {
			r.main(func() {
				if p.visible || p.key {
					t.Errorf("%s: the prompt stayed", name)
				}
				if p.ev.Allow(cocoa.Input{At: r.m.uptime()}) {
					t.Errorf("%s: the prompt takes input", name)
				}
			})
			r.press(testShortcut, false)
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r.until("the prompt back", func() bool { return p.visible && p.key == (name == "capture") })
	}
	r.main(func() {
		if p.ev.Allow(cocoa.Input{At: before}) {
			t.Error("a key from before the guards got in")
		}
	})
	// A pointer guard left the keyboard with the app in front; the shortcut brings it back.
	r.press(testShortcut, false)
	r.until("the keyboard back", func() bool { return p.visible && p.key })
	if !r.typed("oi", false) || p.text != "oi" {
		t.Error("the user can't type after the guards")
	}
	r.main(func() { p.keeps = true })
	err := r.h.Overlay().PassThrough(context.Background(), func() error { t.Error("clicked"); return nil })
	if err == nil {
		t.Error("a guard ran with the keyboard still in the prompt")
	}
	r.main(func() { p.keeps = false })
}

func TestMacPromptLivesBetweenTurns(t *testing.T) {
	r := newMacRig(t)
	p := r.openPrompt()
	r.typed("draft", false)
	r.ctl.state(core.StateThinking)
	r.until("the prompt gone with a turn", func() bool { return !p.visible })
	r.press(testShortcut, false)
	r.h.Show("hud")
	r.idle()
	r.main(func() {
		if p.visible {
			t.Error("the prompt opened during a turn")
		}
	})
	r.ctl.state(core.StateDone)
	r.press(testShortcut, false)
	r.until("the prompt after the turn", func() bool { return p.visible })
	if p.text != "draft" {
		t.Errorf("the draft became %q", p.text)
	}
	// A turn the HUD has not heard of yet: the request would be lost, so it stays a draft.
	r.ctl.set(func(s *core.Status) { s.State = core.StateListening })
	r.typed("\r", false)
	r.until("the prompt closed", func() bool { return !p.visible })
	if got := r.ctl.requests(); len(got) != 0 || p.text != "draft" {
		t.Errorf("sent %q, draft %q", got, p.text)
	}
	r.ctl.state(core.StateIdle)
	r.openMenu()
	r.main(func() { r.m.status.choose(tray.TypeRequest, false) })
	r.until("the prompt from the menu", func() bool { return p.visible })
	r.main(func() { r.m.h.Screens() })
	r.until("the prompt closed as the displays changed", func() bool { return !p.visible })
}

func TestMacShortcutSettings(t *testing.T) {
	keys := func(talk, typed string, m *fakeMac) (*macRig, []cocoa.Key) {
		ctl := newMacCtl()
		ctl.set(func(s *core.Status) { s.Settings.TalkShortcut, s.Settings.TypeShortcut = talk, typed })
		r := startMacRig(t, m, newHUD(m, Options{}), ctl)
		r.idle()
		var out []cocoa.Key
		r.main(func() {
			for k := range m.keys {
				out = append(out, k)
			}
		})
		slices.SortFunc(out, func(a, b cocoa.Key) int { return int(a.Code) - int(b.Code) })
		return r, out
	}
	if _, got := keys("", "", newFakeMac()); !slices.Equal(got, []cocoa.Key{testTalk, testShortcut}) {
		t.Errorf("default: %v", got)
	}
	if _, got := keys(shortcut.Off, "shift+super+f5", newFakeMac()); !slices.Equal(got, []cocoa.Key{{Code: 0x60, Mods: cocoa.ModCommand | cocoa.ModShift}}) {
		t.Errorf("chosen: %v", got)
	}
	system := newFakeMac()
	system.systems = true
	if r, got := keys("", "", system); len(got) != 0 || !errors.Is(r.h.keys.Problem(settings.ShortcutTalk), shortcut.ErrSystem) {
		t.Errorf("macOS has them: %v, %v", got, r.h.keys.errs)
	}
	m := newFakeMac()
	m.taken = map[cocoa.Key]error{testShortcut: cocoa.ErrTaken}
	if r, got := keys("", "", m); !slices.Equal(got, []cocoa.Key{testTalk}) || !errors.Is(r.h.keys.Problem(settings.ShortcutType), shortcut.ErrTaken) {
		t.Errorf("another app has one: %v, %v", got, r.h.keys.errs)
	}
}

func TestMacTalkShortcut(t *testing.T) {
	r := newMacRig(t)
	talked := func() string { return strings.Join(r.ctl.calls(), " ") }
	become := func(st core.State) { r.ctl.set(func(s *core.Status) { s.State = st }) }
	up := func(own bool) {
		r.main(func() { r.m.keys[testTalk].pressed(true, r.m.uptime(), own) })
		r.idle()
	}
	r.press(testTalk, true)
	r.idle()
	if got := talked(); got != "" {
		t.Fatalf("fazai's own keys: %q", got)
	}
	err := r.h.Overlay().HideForCapture(context.Background(), func() error { r.press(testTalk, false); return nil })
	if err != nil {
		t.Fatal(err)
	}
	r.idle()
	if got := talked(); got != "" {
		t.Fatalf("under a guard: %q", got)
	}
	r.press(testTalk, false)
	r.until("listening", func() bool { return talked() == "listen" })
	become(core.StateListening)
	up(false) // at once: a tap
	if got := talked(); got != "listen" {
		t.Errorf("a tap: %q", got)
	}
	r.press(testTalk, false)
	r.until("sent", func() bool { return talked() == "listen stop listening" })
	become(core.StateIdle)
	r.press(testTalk, false)
	r.until("listening again", func() bool { return talked() == "listen stop listening listen" })
	become(core.StateListening)
	r.main(func() { r.h.talk.now = func() time.Time { return time.Now().Add(talkHold) } })
	up(true)
	if got := talked(); got != "listen stop listening listen" {
		t.Errorf("fazai let go of it: %q", got)
	}
	up(false)
	r.until("sent by letting go", func() bool { return talked() == "listen stop listening listen stop listening" })
}

func TestMacRecordsAShortcut(t *testing.T) {
	r := newMacRig(t)
	r.h.Show("settings")
	r.until("the settings", func() bool { return len(r.m.forms) == 1 && r.m.forms[0].key })
	f := r.m.forms[0]
	by := func() cocoa.Action { return cocoa.Action{Real: true, Input: cocoa.Input{At: r.m.uptime()}} }
	time.Sleep(3 * time.Millisecond)
	press := func(code uint16, mods uint64) (took bool) {
		r.main(func() { took = f.ev.Pressed(code, mods, by()) })
		r.idle()
		return took
	}
	line := func() (s string) { r.main(func() { s = f.states[int(ctlTalkLine)].Text }); return s }
	if got := line(); got != "Talk: Control-Option-Shift-V" {
		t.Errorf("at first %q", got)
	}
	if press(0x65, cocoa.HeldControl) {
		t.Error("a key was taken with nothing to record")
	}
	record := func() {
		r.main(func() { f.use(ctlTalkChange, by()) })
		r.until("recording", func() bool { return f.recording })
	}
	record()
	if r.press(testTalk, false) || r.press(testShortcut, false) {
		t.Error("the old shortcuts still act while recording")
	}
	if !press(0x65, cocoa.HeldControl|cocoa.HeldCommand) || line() != "Talk: Control-Command-F9" || f.recording {
		t.Errorf("recorded %q", line())
	}
	r.main(func() { f.use(ctlSave, by()) })
	want := mustMacKey("ctrl+super+f9")
	r.until("the save", func() bool { return r.ctl.Settings().TalkShortcut == "ctrl+super+f9" })
	r.ctl.events <- core.Event{Kind: core.EvSettings}
	r.until("the new shortcut", func() bool { return r.m.keys[want] != nil && r.m.keys[testTalk] == nil })
	// A guard takes the window away, and with it the recording.
	time.Sleep(3 * time.Millisecond)
	record()
	if err := r.h.Overlay().HideForCapture(context.Background(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	r.until("the shortcuts back", func() bool { return !f.recording && r.m.keys[want] != nil })
	time.Sleep(3 * time.Millisecond)
	record()
	if !press(macEscape, 0) || f.recording || !f.visible {
		t.Error("Esc closed the window or went on recording")
	}
}

// A decision of several pages holds the paging shortcuts while it is on screen, and gives them
// back for a guard: the agent must be able to press the same keys in an app.
func TestMacPagingShortcuts(t *testing.T) {
	r := newMacRig(t)
	st := loopWaiting("q1", time.Time{})
	st.Pending.Detail = strings.Repeat("echo uma linha comprida do comando; ", 200)
	r.ctl.set(func(s *core.Status) { s.State, s.Pending = st.State, st.Pending })
	r.ctl.events <- core.Event{Kind: core.EvState, State: core.StateWaiting}
	r.ctl.events <- loopApprovalEvent(st)
	// The page shown, once the window server confirmed it: only then does it turn.
	page := func() int {
		if f := r.h.loop.frame; f != nil && f == r.h.loop.pages.confirmed {
			return f.Page
		}
		return 0
	}
	r.until("the first page with its shortcuts", func() bool { return page() == 1 && r.m.keys[macPageKeys[pageKeyNext]] != nil })
	r.press(macPageKeys[pageKeyNext], true)
	r.idle()
	r.main(func() {
		if page() != 1 {
			t.Error("fazai turned a page itself")
		}
	})
	r.press(macPageKeys[pageKeyNext], false)
	r.until("the second page", func() bool { return page() == 2 })
	err := r.h.Overlay().PassThrough(context.Background(), func() error {
		if r.press(macPageKeys[pageKeyNext], false) || r.press(macPageKeys[pageKeyPrevious], false) {
			t.Error("the paging shortcuts are held during a guard")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r.until("the shortcuts back", func() bool { return r.m.keys[macPageKeys[pageKeyPrevious]] != nil })
	r.press(macPageKeys[pageKeyPrevious], false)
	r.until("the first page again", func() bool { return page() == 1 })
	if len(r.ctl.answered()) != 0 {
		t.Error("paging answered the question")
	}
}
