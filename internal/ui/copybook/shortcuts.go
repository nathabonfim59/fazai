package copybook

import (
	"errors"

	"github.com/nathabonfim59/fazai/internal/shortcut"
)

// The system-wide shortcuts, which fazai takes itself on Windows and macOS. On Linux the compositor
// has them: see SetupBindsTitle.
const (
	SettingsGroupShortcuts   Key = "Shortcuts"
	SettingsShortcutTalk     Key = "Talk"
	SettingsShortcutTalkHint Key = "Press it to start talking and again to send, or hold it while you talk. It works in any app."
	SettingsShortcutType     Key = "Type a request"
	SettingsShortcutTypeHint Key = "Opens the prompt in any app, and closes it again."

	SettingsShortcutChange  Key = "Change…"
	SettingsShortcutPress   Key = "Press the keys…"
	SettingsShortcutRemove  Key = "Remove"
	SettingsShortcutDefault Key = "Use the default"
	SettingsShortcutCancel  Key = "Hold the modifiers and press a key. Esc keeps the shortcut you have."

	settingsShortcutNone    = "no shortcut"
	settingsShortcutBadKey  = "That key can't be in a shortcut."
	settingsShortcutTooFew  = "Hold at least two of Ctrl, Alt, Shift and Win with the key, or one with a function key. Shift alone isn't enough."
	settingsShortcutMacFew  = "Hold at least two of Control, Option, Shift and Command with the key, or one with a function key. Shift alone isn't enough."
	settingsShortcutAnother = " Choose another."
)

// SettingsShortcutLine is an action and its shortcut, keys "" for none.
func SettingsShortcutLine(action Key, keys string) string {
	if keys == "" {
		keys = settingsShortcutNone
	}
	return Text(action) + ": " + keys
}

// SettingsShortcutAbout names one of the buttons for assistive technology, which reads it without
// the line above it.
func SettingsShortcutAbout(button, action Key) string { return Text(button) + " " + Text(action) }

// ShortcutProblem says why a chord isn't a shortcut, or isn't working. The zero chord is a key that
// can't be in one.
func ShortcutProblem(c shortcut.Chord, sys shortcut.System, err error) string {
	keys := c.Label(sys)
	switch {
	case err == nil:
		return ""
	case c.Zero():
		return settingsShortcutBadKey
	case errors.Is(err, shortcut.ErrModifiers) && sys == shortcut.Mac:
		return settingsShortcutMacFew
	case errors.Is(err, shortcut.ErrModifiers):
		return settingsShortcutTooFew
	case errors.Is(err, shortcut.ErrReserved):
		return keys + " has another use in most apps." + settingsShortcutAnother
	case errors.Is(err, shortcut.ErrOwn):
		return "fazai already uses " + keys + "." + settingsShortcutAnother
	case errors.Is(err, shortcut.ErrTaken):
		return "Another app already uses " + keys + "." + settingsShortcutAnother
	case errors.Is(err, shortcut.ErrSystem):
		return "macOS already uses " + keys + "." + settingsShortcutAnother
	}
	return keys + " doesn't work here." + settingsShortcutAnother
}
