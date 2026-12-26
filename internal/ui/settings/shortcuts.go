package settings

import (
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// Shortcut is one of the system-wide shortcuts the user chooses.
type Shortcut int

const (
	ShortcutTalk Shortcut = iota
	ShortcutType
	Shortcuts // how many there are
)

// ShortcutOf is the chord settings mean for s, the zero one for none. An error comes with what could
// be read of it.
func ShortcutOf(s Shortcut, talk, typed string) (shortcut.Chord, error) {
	if s == ShortcutTalk {
		return shortcut.Of(talk, shortcut.DefaultTalk)
	}
	return shortcut.Of(typed, shortcut.DefaultType)
}

// ShortcutHost holds the saved shortcuts. Its calls answer at once, on the UI thread.
type ShortcutHost interface {
	// Pause gives the shortcuts back while the user records one, so that pressing one of them only
	// records it, and takes them again.
	Pause(on bool)
	// Free is why a chord can't be had, nil when it can. It is only asked while paused.
	Free(c shortcut.Chord) error
	// Problem is why a saved shortcut isn't working, nil when it is or there is none.
	Problem(s Shortcut) error
}

// Recorder edits the shortcuts of a Model's draft by having the user press them. It is not safe for
// concurrent use.
type Recorder struct {
	m    *Model
	host ShortcutHost
	sys  shortcut.System

	on      bool
	which   Shortcut
	refused [Shortcuts]string // why the last keys pressed weren't taken
}

// NewRecorder edits m's draft.
func NewRecorder(m *Model, host ShortcutHost, sys shortcut.System) *Recorder {
	return &Recorder{m: m, host: host, sys: sys}
}

// Recording reports that the next keys are for Press and nothing else.
func (r *Recorder) Recording() bool { return r.on }

// Record waits for the keys of s. Asking again for the same one stops.
func (r *Recorder) Record(s Shortcut) {
	again := r.on && r.which == s
	r.Stop()
	if again || !r.m.View().Ready {
		return
	}
	r.on, r.which, r.refused[s] = true, s, ""
	r.host.Pause(true)
}

// Stop leaves the shortcut as it was. A window calls it whenever it loses the keyboard.
func (r *Recorder) Stop() {
	if r.on {
		r.on = false
		r.refused[r.which] = ""
		r.host.Pause(false)
	}
}

// Press takes the keys pressed: c.Key is "" for one no shortcut can have. It reports false for a key
// that ends the recording and still means what it always does, such as Tab. escape is Esc.
func (r *Recorder) Press(c shortcut.Chord, escape bool) bool {
	if !r.on {
		return false
	}
	bare := !c.Ctrl && !c.Alt && !c.Super
	if escape || bare && c.Key == "tab" {
		r.Stop()
		return escape
	}
	if c.Key == "" {
		r.refused[r.which] = copybook.ShortcutProblem(shortcut.Chord{}, r.sys, shortcut.ErrReserved)
		return true
	}
	err := c.Check()
	if err == nil {
		if other, _ := r.draft(1 - r.which); other == c {
			err = shortcut.ErrOwn
		}
	}
	if err == nil {
		err = r.host.Free(c)
	}
	if err != nil {
		r.refused[r.which] = copybook.ShortcutProblem(c, r.sys, err)
		return true
	}
	s := r.which
	r.Stop()
	r.set(s, c.String())
	return true
}

// Remove leaves s without a shortcut, and Default gives it fazai's own.
func (r *Recorder) Remove(s Shortcut) { r.Stop(); r.set(s, shortcut.Off) }

func (r *Recorder) Default(s Shortcut) {
	r.Stop()
	def, _ := ShortcutOf(s, "", "")
	if other, _ := r.draft(1 - s); other == def {
		r.refused[s] = copybook.ShortcutProblem(def, r.sys, shortcut.ErrOwn)
		return
	}
	r.set(s, "")
}

// set writes the draft. fazai's default is stored as "", so that pressing it isn't an edit.
func (r *Recorder) set(s Shortcut, value string) {
	r.refused[s] = ""
	if def, _ := ShortcutOf(s, "", ""); value == def.String() {
		value = ""
	}
	r.m.Edit(func(f *Form) {
		if s == ShortcutTalk {
			f.TalkShortcut = value
		} else {
			f.TypeShortcut = value
		}
	})
}

func (r *Recorder) draft(s Shortcut) (shortcut.Chord, error) {
	f := r.m.View().Form
	return ShortcutOf(s, f.TalkShortcut, f.TypeShortcut)
}

// ShortcutView is one shortcut as the settings window shows it.
type ShortcutView struct {
	Line      string // the action and its keys
	Recording bool
	Note      string // what to do while recording, or what is wrong; "" for nothing
	Removable bool
	IsDefault bool
}

// View is what shows of s.
func (r *Recorder) View(s Shortcut) ShortcutView {
	names := [Shortcuts]copybook.Key{copybook.SettingsShortcutTalk, copybook.SettingsShortcutType}
	form := r.m.View()
	c, err := r.draft(s)
	stored := [Shortcuts]string{form.Form.TalkShortcut, form.Form.TypeShortcut}[s]
	v := ShortcutView{Recording: r.on && r.which == s, Removable: !c.Zero(), IsDefault: stored == "", Note: r.refused[s]}
	keys := ""
	if !c.Zero() {
		keys = c.Label(r.sys)
	}
	v.Line = copybook.SettingsShortcutLine(names[s], keys)
	switch {
	case v.Note != "":
	case v.Recording:
		v.Note = copybook.Text(copybook.SettingsShortcutCancel)
	case err != nil:
		v.Note = copybook.ShortcutProblem(c, r.sys, err)
	case form.Ready && stored == [Shortcuts]string{form.Form.base.TalkShortcut, form.Form.base.TypeShortcut}[s]:
		v.Note = copybook.ShortcutProblem(c, r.sys, r.host.Problem(s))
	}
	return v
}
