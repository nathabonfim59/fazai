package winhud

import (
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
)

// The shortcuts in the settings window of Windows and macOS. What shows and what a key pressed means
// is settings.Recorder's to say.

// keyRow is the controls of one shortcut.
type keyRow struct {
	which                                    settings.Shortcut
	action, about                            copybook.Key
	line, hint, change, standard, none, note ctlID
}

func keyRows() []keyRow {
	return []keyRow{
		{settings.ShortcutTalk, copybook.SettingsShortcutTalk, copybook.SettingsShortcutTalkHint,
			ctlTalkLine, ctlTalkHint, ctlTalkChange, ctlTalkDefault, ctlTalkRemove, ctlTalkNote},
		{settings.ShortcutType, copybook.SettingsShortcutType, copybook.SettingsShortcutTypeHint,
			ctlTypeLine, ctlTypeHint, ctlTypeChange, ctlTypeDefault, ctlTypeRemove, ctlTypeNote},
	}
}

func addKeyControls(add func(ctlID, ctlKind, string)) {
	add(ctlKeysHeading, kindHeading, copybook.Text(copybook.SettingsGroupShortcuts))
	for _, r := range keyRows() {
		add(r.line, kindText, "")
		add(r.hint, kindText, copybook.Text(r.about))
		add(r.change, kindButton, copybook.Text(copybook.SettingsShortcutChange))
		add(r.standard, kindButton, copybook.Text(copybook.SettingsShortcutDefault))
		add(r.none, kindButton, copybook.Text(copybook.SettingsShortcutRemove))
		add(r.note, kindText, "")
	}
}

// keyStates adds what the shortcuts show; nil hides them all.
func keyStates(m map[ctlID]ctlState, rec *settings.Recorder, ready bool) {
	m[ctlKeysHeading] = ctlState{hidden: rec == nil}
	for _, r := range keyRows() {
		if rec == nil {
			for id := r.line; id <= r.note; id++ {
				m[id] = ctlState{hidden: true}
			}
			continue
		}
		v := rec.View(r.which)
		label := copybook.SettingsShortcutChange
		if v.Recording {
			label = copybook.SettingsShortcutPress
		}
		m[r.line] = ctlState{text: v.Line, setText: true}
		m[r.hint] = ctlState{}
		m[r.change] = ctlState{text: copybook.Text(label), setText: true, disabled: !ready}
		m[r.standard] = ctlState{hidden: v.IsDefault, disabled: !ready}
		m[r.none] = ctlState{hidden: !v.Removable, disabled: !ready}
		m[r.note] = ctlState{text: v.Note, setText: true, hidden: v.Note == ""}
	}
}

// keyNames are the buttons' names for assistive technology: both shortcuts have the same ones.
func keyNames(rec *settings.Recorder) map[ctlID]string {
	m := map[ctlID]string{}
	if rec == nil {
		return m
	}
	for _, r := range keyRows() {
		label := copybook.SettingsShortcutChange
		if rec.View(r.which).Recording {
			label = copybook.SettingsShortcutPress
		}
		m[r.change] = copybook.SettingsShortcutAbout(label, r.action)
		m[r.standard] = copybook.SettingsShortcutAbout(copybook.SettingsShortcutDefault, r.action)
		m[r.none] = copybook.SettingsShortcutAbout(copybook.SettingsShortcutRemove, r.action)
	}
	return m
}

// keyClick is one of the buttons being used; it reports whether id is one. Any other use of the
// window ends a recording.
func keyClick(rec *settings.Recorder, id ctlID) bool {
	if rec == nil {
		return false
	}
	for _, r := range keyRows() {
		switch id {
		case r.change:
			rec.Record(r.which)
			return true
		case r.standard:
			rec.Default(r.which)
			return true
		case r.none:
			rec.Remove(r.which)
			return true
		}
	}
	rec.Stop()
	return false
}

// heirOf is the control that takes the keyboard from one that went away, 0 for the next one.
func heirOf(had ctlID, m map[ctlID]ctlState) ctlID {
	for _, r := range keyRows() {
		if (had == r.standard || had == r.none) && m[had].hidden {
			return r.change
		}
	}
	return voiceHeir(had, m)
}

// chordOf is a key pressed while recording, by its number on sys.
func chordOf(sys shortcut.System, code uint32, ctrl, alt, shift, super bool) shortcut.Chord {
	return shortcut.Chord{Ctrl: ctrl, Alt: alt, Shift: shift, Super: super, Key: shortcut.KeyOf(sys, code)}
}
