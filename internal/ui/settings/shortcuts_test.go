package settings

import (
	"strings"
	"testing"

	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/shortcut"
)

type fakeHolder struct {
	t       *testing.T
	paused  bool
	taken   map[string]error
	problem [Shortcuts]error
}

func (h *fakeHolder) Pause(on bool) {
	if on == h.paused {
		h.t.Errorf("Pause(%v) twice", on)
	}
	h.paused = on
}
func (h *fakeHolder) Free(c shortcut.Chord) error {
	if !h.paused {
		h.t.Error("tried a chord while holding the saved ones")
	}
	return h.taken[c.String()]
}
func (h *fakeHolder) Problem(s Shortcut) error { return h.problem[s] }

func newRecorderRig(t *testing.T) (*Recorder, *Model, *fakeHolder, *fake.Controller) {
	ctl := fake.New()
	m := NewModel(ctl, nil)
	h := &fakeHolder{t: t, taken: map[string]error{}}
	r := NewRecorder(m, h, shortcut.Windows)
	r.Record(ShortcutTalk)
	if r.Recording() || h.paused {
		t.Fatal("records before the window opened")
	}
	m.Open()
	return r, m, h, ctl
}

func TestRecordAndSave(t *testing.T) {
	r, m, h, ctl := newRecorderRig(t)
	if v := r.View(ShortcutTalk); v.Line != "Talk: Ctrl+Alt+Shift+V" || !v.IsDefault || !v.Removable || v.Note != "" {
		t.Fatalf("at first: %+v", v)
	}
	r.Record(ShortcutTalk)
	if !h.paused || !r.View(ShortcutTalk).Recording || r.View(ShortcutType).Recording {
		t.Fatal("not recording, or the old shortcuts still act")
	}
	if !r.Press(shortcut.Must("ctrl+shift+f9"), false) || r.Recording() || h.paused {
		t.Fatal("a good shortcut didn't end the recording")
	}
	if ctl.Settings().TalkShortcut != "" || !m.View().Dirty {
		t.Fatal("written before Save")
	}
	m.Save()
	if got := ctl.Settings(); got.TalkShortcut != "ctrl+shift+f9" || got.TypeShortcut != "" {
		t.Fatalf("saved %q and %q", got.TalkShortcut, got.TypeShortcut)
	}
	// Pressing the default stores the default, and removing is not the same as the default.
	r.Record(ShortcutTalk)
	r.Press(shortcut.Must(shortcut.DefaultTalk), false)
	r.Remove(ShortcutType)
	if v := r.View(ShortcutType); v.Line != "Type a request: no shortcut" || v.Removable || v.IsDefault {
		t.Errorf("removed: %+v", v)
	}
	m.Save()
	if got := ctl.Settings(); got.TalkShortcut != "" || got.TypeShortcut != shortcut.Off {
		t.Fatalf("saved %q and %q", got.TalkShortcut, got.TypeShortcut)
	}
	r.Default(ShortcutType)
	m.Save()
	if got := ctl.Settings().TypeShortcut; got != "" {
		t.Fatalf("default saved as %q", got)
	}
}

func TestRecorderRefuses(t *testing.T) {
	r, m, h, _ := newRecorderRig(t)
	h.taken["ctrl+shift+k"] = shortcut.ErrTaken
	r.Record(ShortcutTalk)
	for keys, want := range map[string]string{
		"ctrl+c": "Hold at least two", "ctrl+shift+k": "Another app already uses Ctrl+Shift+K. Choose another.",
		shortcut.DefaultType: "fazai already uses", shortcut.Allow: "fazai already uses", "alt+f4": "another use", "a": "Hold at least two",
	} {
		if !r.Press(shortcut.Must(keys), false) || !r.Recording() {
			t.Fatalf("%s ended the recording", keys)
		}
		if note := r.View(ShortcutTalk).Note; !strings.Contains(note, want) {
			t.Errorf("%s: %q", keys, note)
		}
	}
	r.Press(shortcut.Chord{Ctrl: true, Alt: true}, false)
	if note := r.View(ShortcutTalk).Note; !strings.Contains(note, "can't be in a shortcut") {
		t.Errorf("an unknown key: %q", note)
	}
	if m.View().Dirty {
		t.Error("a refused shortcut changed the draft")
	}
	if !r.Press(shortcut.Chord{}, true) || r.Recording() || h.paused || r.View(ShortcutTalk).Note != "" {
		t.Error("Esc didn't leave things as they were")
	}
	// Tab goes on to the next control, and a second click on the button stops.
	r.Record(ShortcutType)
	if r.Press(shortcut.Chord{Key: "tab"}, false) || r.Recording() {
		t.Error("Tab was swallowed")
	}
	r.Record(ShortcutType)
	r.Record(ShortcutType)
	if r.Recording() || h.paused {
		t.Error("the button didn't stop")
	}
	// Moving the talk shortcut onto the other's default keeps that default from coming back.
	r.Remove(ShortcutType)
	r.Record(ShortcutTalk)
	r.Press(shortcut.Must(shortcut.DefaultType), false)
	r.Default(ShortcutType)
	if v := r.View(ShortcutType); !strings.Contains(v.Note, "fazai already uses") || v.Removable {
		t.Errorf("both have one shortcut: %+v", v)
	}
}

func TestProblemOfTheSavedShortcut(t *testing.T) {
	r, _, h, _ := newRecorderRig(t)
	h.problem[ShortcutType] = shortcut.ErrTaken
	if note := r.View(ShortcutType).Note; !strings.Contains(note, "Another app already uses") {
		t.Errorf("a taken shortcut: %q", note)
	}
	r.Remove(ShortcutType)
	if note := r.View(ShortcutType).Note; note != "" {
		t.Errorf("a draft shows the saved one's problem: %q", note)
	}
}

func TestShortcutDraftSurvivesAnotherChange(t *testing.T) {
	r, m, _, ctl := newRecorderRig(t)
	r.Remove(ShortcutTalk)
	s := ctl.Settings()
	s.TypeShortcut, s.ShowOverlay = "ctrl+shift+f8", !s.ShowOverlay
	if err := ctl.UpdateSettings(s); err != nil {
		t.Fatal(err)
	}
	m.Open()
	if f := m.View().Form; f.TalkShortcut != shortcut.Off || f.TypeShortcut != "ctrl+shift+f8" {
		t.Errorf("draft %q, %q", f.TalkShortcut, f.TypeShortcut)
	}
}
