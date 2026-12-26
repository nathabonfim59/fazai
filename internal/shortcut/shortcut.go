// Package shortcut is what a system-wide shortcut is on every system: its name in the settings, the
// keys it may be made of, how each system numbers and spells them, and fazai's defaults. It registers
// nothing and has no build tag, so it is tested everywhere.
package shortcut

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// Off is the setting for no shortcut. "" is fazai's default.
	Off = "off"

	// DefaultTalk and DefaultType are free on a plain Windows and macOS. They have Shift because
	// Ctrl+Alt is AltGr on Windows, which types characters on many keyboards, and Control-Option-Space
	// switches keyboards on a Mac with more than one.
	DefaultTalk = "ctrl+alt+shift+v"
	DefaultType = "ctrl+alt+shift+space"

	// Allow and Deny answer an open question. They are fixed, so that a capsule can't be set to take
	// a key people type.
	Allow = "ctrl+alt+enter"
	Deny  = "ctrl+alt+backspace"
)

// Chord is one key and the modifiers held with it. The zero Chord is none.
type Chord struct {
	Ctrl, Alt, Shift bool
	Super            bool // the Windows key, or Command
	Key              string
}

// Zero reports no chord.
func (c Chord) Zero() bool { return c == Chord{} }

// The names a modifier may have in the settings; String writes the first of each.
var modifiers = map[string]func(*Chord) *bool{
	"ctrl": ctrl, "control": ctrl,
	"alt": alt, "option": alt,
	"shift": shift,
	"super": super, "win": super, "cmd": super, "command": super,
}

func ctrl(c *Chord) *bool  { return &c.Ctrl }
func alt(c *Chord) *bool   { return &c.Alt }
func shift(c *Chord) *bool { return &c.Shift }
func super(c *Chord) *bool { return &c.Super }

// Parse reads a chord such as "ctrl+alt+shift+space". It only knows the names; Check has the rules.
func Parse(s string) (Chord, error) {
	var c Chord
	parts := strings.Split(strings.ToLower(s), "+")
	last := len(parts) - 1
	for _, p := range parts[:last] {
		p = strings.TrimSpace(p)
		mod, ok := modifiers[p]
		if !ok || *mod(&c) {
			return Chord{}, fmt.Errorf("shortcut %q: %q is not a modifier or is there twice", s, p)
		}
		*mod(&c) = true
	}
	key := strings.TrimSpace(parts[last])
	if _, ok := keys[key]; !ok {
		return Chord{}, fmt.Errorf("shortcut %q: no key %q", s, key)
	}
	c.Key = key
	return c, nil
}

// Must is Parse for the chords written in the source.
func Must(s string) Chord {
	c, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return c
}

// String is the chord as the settings store it, the same on every system.
func (c Chord) String() string {
	var b strings.Builder
	for _, m := range []struct {
		on   bool
		name string
	}{{c.Ctrl, "ctrl+"}, {c.Alt, "alt+"}, {c.Shift, "shift+"}, {c.Super, "super+"}} {
		if m.on {
			b.WriteString(m.name)
		}
	}
	return b.String() + c.Key
}

// The reasons a chord can't be a shortcut of the user's.
var (
	ErrModifiers = errors.New("a shortcut needs more modifier keys")
	ErrReserved  = errors.New("the shortcut has another use")
	ErrOwn       = errors.New("fazai uses the shortcut itself")
	ErrTaken     = errors.New("another app has the shortcut")
	ErrSystem    = errors.New("the system uses the shortcut itself")
)

// Check reports why c may not be taken from every app. It needs two modifiers, or one with a function
// key, and more than Shift: anything less is typed, or is an everyday shortcut such as Ctrl+C.
func (c Chord) Check() error {
	held := 0
	for _, on := range []bool{c.Ctrl, c.Alt, c.Shift, c.Super} {
		if on {
			held++
		}
	}
	function := len(c.Key) > 1 && c.Key[0] == 'f' && c.Key[1] >= '0' && c.Key[1] <= '9'
	switch {
	case !c.Ctrl && !c.Alt && !c.Super, held < 2 && !function:
		return ErrModifiers
	case c.Key == "f4" && c.Alt, c.Key == "tab":
		return ErrReserved // closes windows and switches between them
	}
	for _, own := range ownChords {
		if c == own {
			return ErrOwn
		}
	}
	return nil
}

// ownChords are the fixed shortcuts the capsule takes while a question is open.
var ownChords = []Chord{Must(Allow), Must(Deny), Must("ctrl+alt+pageup"), Must("ctrl+alt+pagedown")}

// Valid reports whether s may be stored: "", Off or a chord that passes Check.
func Valid(s string) error {
	if s == "" || s == Off {
		return nil
	}
	c, err := Parse(s)
	if err != nil {
		return err
	}
	if err := c.Check(); err != nil {
		return fmt.Errorf("shortcut %q: %w", s, err)
	}
	return nil
}

// Of is the chord a setting means, where "" is def. The zero Chord is none.
func Of(setting, def string) (Chord, error) {
	switch setting {
	case "":
		setting = def
	case Off:
		return Chord{}, nil
	}
	c, err := Parse(setting)
	if err != nil {
		return Chord{}, err
	}
	return c, c.Check()
}
