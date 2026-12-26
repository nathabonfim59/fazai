package winhud

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
)

// fakeChords is the system's table of shortcuts.
type fakeChords struct {
	t     *testing.T
	held  map[int]string
	taken map[string]error
	stuck bool
}

func (f *fakeChords) registerChord(id int, c shortcut.Chord) error {
	if err := f.taken[c.String()]; err != nil {
		return err
	}
	for other, s := range f.held {
		if s == c.String() || other == id {
			f.t.Errorf("register %s as %d with %v held", c, id, f.held)
		}
	}
	f.held[id] = c.String()
	return nil
}

func (f *fakeChords) unregisterChord(id int) error {
	if f.stuck {
		return errors.New("stuck")
	}
	if f.held[id] == "" {
		f.t.Errorf("release %d, which isn't held", id)
	}
	delete(f.held, id)
	return nil
}

func newUserKeys(t *testing.T) (*userKeys, *fakeChords) {
	f := &fakeChords{t: t, held: map[int]string{}, taken: map[string]error{}}
	return &userKeys{ops: f}, f
}

func TestUserKeysFollowTheSettings(t *testing.T) {
	u, f := newUserKeys(t)
	holds := func(when, talk, typed string) {
		t.Helper()
		if f.held[0] != talk || f.held[1] != typed || len(f.held) > 2 {
			t.Errorf("%s: %v", when, f.held)
		}
	}
	u.follow(core.Settings{})
	u.follow(core.Settings{})
	holds("defaults", shortcut.DefaultTalk, shortcut.DefaultType)
	u.follow(core.Settings{TalkShortcut: shortcut.DefaultType, TypeShortcut: shortcut.DefaultTalk})
	holds("swapped", shortcut.DefaultType, shortcut.DefaultTalk)
	u.follow(core.Settings{TalkShortcut: "ctrl+shift+f9", TypeShortcut: shortcut.Off})
	holds("one removed", "ctrl+shift+f9", "")
	if text, _ := u.uses(shortcut.Windows); len(text) != 1 || !strings.HasPrefix(text[0], "Ctrl+Shift+F9 ") {
		t.Errorf("uses %q", text)
	}
	u.follow(core.Settings{TalkShortcut: "ctrl+shift+f9", TypeShortcut: "ctrl+shift+f9"})
	holds("both the same", "ctrl+shift+f9", "")
	if !errors.Is(u.Problem(settings.ShortcutType), shortcut.ErrOwn) {
		t.Errorf("both the same: %v", u.Problem(settings.ShortcutType))
	}
	u.follow(core.Settings{TalkShortcut: "v"})
	holds("a key alone", "", shortcut.DefaultType)
	if u.Problem(settings.ShortcutTalk) == nil {
		t.Error("a key alone has no problem")
	}
	u.close()
	holds("closed", "", "")
}

func TestUserKeysTakenAndPaused(t *testing.T) {
	u, f := newUserKeys(t)
	f.taken[shortcut.DefaultTalk] = shortcut.ErrTaken
	u.follow(core.Settings{})
	if !errors.Is(u.Problem(settings.ShortcutTalk), shortcut.ErrTaken) || u.Problem(settings.ShortcutType) != nil {
		t.Errorf("problems: %v", u.errs)
	}
	texts, failed := u.uses(shortcut.Windows)
	if len(texts) != 2 || !failed[0] || failed[1] || !strings.Contains(texts[0], "Another app") {
		t.Errorf("uses %q %v", texts, failed)
	}
	u.Pause(true)
	if len(f.held) != 0 {
		t.Errorf("while recording: %v", f.held)
	}
	u.follow(core.Settings{TypeShortcut: "ctrl+shift+f8"}) // saved elsewhere meanwhile
	if len(f.held) != 0 {
		t.Errorf("settings while recording: %v", f.held)
	}
	if err := u.Free(shortcut.Must("ctrl+shift+f7")); err != nil || len(f.held) != 0 {
		t.Errorf("trying one: %v, %v", err, f.held)
	}
	if err := u.Free(shortcut.Must(shortcut.DefaultTalk)); !errors.Is(err, shortcut.ErrTaken) {
		t.Errorf("trying a taken one: %v", err)
	}
	delete(f.taken, shortcut.DefaultTalk)
	u.Pause(false)
	if f.held[0] != shortcut.DefaultTalk || f.held[1] != "ctrl+shift+f8" || u.Problem(settings.ShortcutTalk) != nil {
		t.Errorf("after recording: %v, %v", f.held, u.errs)
	}
	f.stuck = true
	u.follow(core.Settings{TalkShortcut: "ctrl+shift+f9"})
	if u.Problem(settings.ShortcutTalk) == nil || f.held[0] != shortcut.DefaultTalk {
		t.Errorf("one that won't go: %v, %v", u.errs, f.held)
	}
	f.stuck = false
	u.retry()
	if f.held[0] != "ctrl+shift+f9" || u.Problem(settings.ShortcutTalk) != nil {
		t.Errorf("after a retry: %v, %v", f.held, u.errs)
	}
}

type talkCtl struct {
	core.Controller
	state core.State
	calls []string
}

func (c *talkCtl) Status() core.Status { return core.Status{State: c.state} }
func (c *talkCtl) Listen()             { c.calls = append(c.calls, "listen"); c.state = core.StateListening }
func (c *talkCtl) StopListening()      { c.calls = append(c.calls, "stop"); c.state = core.StateThinking }

func TestTalkKey(t *testing.T) {
	now := time.Unix(100, 0)
	for _, c := range []struct {
		name  string
		state core.State
		held  time.Duration
		again bool
		want  string
		said  bool
	}{
		{"a tap goes on listening", core.StateIdle, 200 * time.Millisecond, false, "listen", false},
		{"a second tap sends", core.StateDone, 200 * time.Millisecond, true, "listen stop", false},
		{"holding it sends at the end", core.StateIdle, talkHold, false, "listen stop", false},
		{"while thinking", core.StateThinking, talkHold, false, "", true},
		{"while a question waits", core.StateWaiting, talkHold, false, "", true},
	} {
		ctl, said := &talkCtl{state: c.state}, false
		k := talkKey{ctl: ctl, now: func() time.Time { return now }, say: func(string) { said = true }}
		k.press()
		now = now.Add(c.held)
		k.release()
		k.release()
		if c.again {
			k.press()
			now = now.Add(time.Hour)
			k.release()
		}
		if got := strings.Join(ctl.calls, " "); got != c.want || said != c.said {
			t.Errorf("%s: %q, said %v", c.name, got, said)
		}
	}
}

func TestChordMods(t *testing.T) {
	// winuser.h: MOD_ALT 1, MOD_CONTROL 2, MOD_SHIFT 4, MOD_WIN 8, MOD_NOREPEAT 0x4000.
	for s, want := range map[string]uint32{shortcut.DefaultType: 0x4007, "ctrl+super+a": 0x400a} {
		if got := chordMods(shortcut.Must(s)); got != want {
			t.Errorf("%s: %#x", s, got)
		}
	}
}
