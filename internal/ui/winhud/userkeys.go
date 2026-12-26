package winhud

import (
	"errors"
	"log/slog"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
)

// The two system-wide shortcuts the user chooses, to talk and to type, apart from the system: which
// are held, what is wrong with the others and what a press of the first does. What a press is allowed
// to do at all is HUD.fromUser's to say.

// chordOps takes system-wide shortcuts from every app, on the thread that owns them. The errors are
// shortcut.ErrTaken and ErrSystem where the system tells.
type chordOps interface {
	registerChord(id int, c shortcut.Chord) error
	unregisterChord(id int) error
}

// The ids of the user's shortcuts are settings.Shortcut's; this one only tries whether a chord is free.
const chordTrial = int(settings.Shortcuts)

// userKeys holds the shortcuts as the settings say. One thread's state.
type userKeys struct {
	ops    chordOps
	want   [settings.Shortcuts]shortcut.Chord
	held   [settings.Shortcuts]shortcut.Chord // the zero chord is none
	errs   [settings.Shortcuts]error
	paused bool
}

var _ settings.ShortcutHost = (*userKeys)(nil)

// follow takes the shortcuts of s and gives back those it no longer has.
func (u *userKeys) follow(s core.Settings) {
	for k := range settings.Shortcuts {
		u.want[k], u.errs[k] = settings.ShortcutOf(k, s.TalkShortcut, s.TypeShortcut)
	}
	u.sync()
}

// retry asks again for what another app had: it may have ended.
func (u *userKeys) retry() { u.sync() }

func (u *userKeys) sync() {
	// All go before any comes, so that two can change places.
	for k := range settings.Shortcuts {
		if u.held[k].Zero() || (!u.paused && u.held[k] == u.want[k]) {
			continue
		}
		if err := u.ops.unregisterChord(int(k)); err != nil {
			slog.Warn("winhud: release a shortcut", "keys", u.held[k].String(), "err", err)
			continue // it is still held, and may go at the next try
		}
		u.held[k] = shortcut.Chord{}
	}
	if u.paused {
		return
	}
	for k := range settings.Shortcuts {
		c := u.want[k]
		if c.Zero() {
			continue // none is wanted, or errs says why there is none
		}
		if c == u.held[k] {
			u.errs[k] = nil
			continue
		}
		if err := c.Check(); err != nil {
			u.errs[k] = err
			continue
		}
		if k > 0 && c == u.want[0] {
			u.errs[k] = shortcut.ErrOwn
			continue
		}
		if !u.held[k].Zero() {
			u.errs[k] = errors.New("winhud: the shortcut before this one would not go")
			continue
		}
		if u.errs[k] = u.ops.registerChord(int(k), c); u.errs[k] != nil {
			slog.Warn("winhud: a shortcut doesn't work", "keys", c.String(), "err", u.errs[k])
			continue
		}
		u.held[k] = c
	}
}

// Pause, Free and Problem are for the settings window, which records new ones.
func (u *userKeys) Pause(on bool) { u.paused = on; u.sync() }

func (u *userKeys) Free(c shortcut.Chord) error {
	if err := u.ops.registerChord(chordTrial, c); err != nil {
		return err
	}
	return u.ops.unregisterChord(chordTrial)
}

func (u *userKeys) Problem(s settings.Shortcut) error { return u.errs[s] }

// close gives every shortcut back.
func (u *userKeys) close() { u.Pause(true) }

// shortcutUse is what a shortcut does, or why it does nothing, for the Setup page. "" is a shortcut
// the user removed.
func (u *userKeys) shortcutUse(s settings.Shortcut, sys shortcut.System) (text string, failed bool) {
	c := u.want[s]
	switch {
	case u.errs[s] != nil:
		return copybook.ShortcutProblem(c, sys, u.errs[s]), true
	case c.Zero():
		return "", false
	case s == settings.ShortcutTalk:
		return copybook.TalkShortcut(c.Label(sys)), false
	}
	return copybook.PromptShortcut(c.Label(sys)), false
}

// uses is shortcutUse for each shortcut there is something to say about.
func (u *userKeys) uses(sys shortcut.System) (texts []string, failed []bool) {
	for k := range settings.Shortcuts {
		if text, bad := u.shortcutUse(k, sys); text != "" {
			texts, failed = append(texts, text), append(failed, bad)
		}
	}
	return texts, failed
}

// talkHold is how long the talk shortcut is held before letting go sends what was said. Less is a
// tap, and fazai goes on listening until the next one.
const talkHold = 500 * time.Millisecond

// talkKey is what the talk shortcut does. UI thread.
type talkKey struct {
	ctl  core.Controller
	now  func() time.Time
	say  func(text string) // a line in the capsule
	down time.Time         // when the press that started listening came; zero for none
}

// press starts listening, or stops and sends.
func (t *talkKey) press() {
	t.down = time.Time{}
	switch st := t.ctl.Status().State; {
	case st == core.StateListening:
		t.ctl.StopListening()
	case st.Busy():
		t.say(copybook.Text(copybook.TalkBusy))
	default:
		t.down = t.now()
		t.ctl.Listen()
	}
}

// release is the key going up. A system that can't tell when never calls it, and one that calls it
// too early makes a tap of a hold: both leave fazai listening until the next press.
func (t *talkKey) release() {
	down := t.down
	t.down = time.Time{}
	if !down.IsZero() && t.now().Sub(down) >= talkHold && t.ctl.Status().State == core.StateListening {
		t.ctl.StopListening()
	}
}

// chordMods is RegisterHotKey's modifiers for c. A held key presses it once.
func chordMods(c shortcut.Chord) uint32 {
	mods := uint32(modNoRepeat)
	for _, m := range []struct {
		on  bool
		bit uint32
	}{{c.Ctrl, modControl}, {c.Alt, modAlt}, {c.Shift, modShift}, {c.Super, modWin}} {
		if m.on {
			mods |= m.bit
		}
	}
	return mods
}
