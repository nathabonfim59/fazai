package shortcut

import (
	"errors"
	"testing"
)

func TestNamesRoundTrip(t *testing.T) {
	for name := range keys {
		c := Chord{Ctrl: true, Alt: true, Shift: true, Super: true, Key: name}
		if got, err := Parse(c.String()); err != nil || got != c {
			t.Errorf("Parse(%q) = %v, %v", c.String(), got, err)
		}
		for _, s := range []System{Windows, Mac} {
			if code, ok := c.Code(s); ok && KeyOf(s, code) != name {
				t.Errorf("key %q on %d comes back as %q", name, s, KeyOf(s, code))
			}
			if c.Label(s) == "" {
				t.Errorf("no label for %q", name)
			}
		}
	}
	if got := Must("Command + option+SPACE").String(); got != "alt+super+space" {
		t.Errorf("another spelling is stored as %q", got)
	}
	if KeyOf(Mac, noKey) != "" || KeyOf(Windows, 0x1b) != "" {
		t.Error("a key without a code or Esc has a name")
	}
}

func TestParseRefuses(t *testing.T) {
	for _, s := range []string{"", "+", "ctrl", "ctrl+", "ctrl+ctrl+a", "ctrl+control+a", "a+ctrl", "hyper+a", "ctrl+escape", "ctrl++"} {
		if c, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) = %v", s, c)
		}
	}
}

func TestCheck(t *testing.T) {
	for s, want := range map[string]error{
		"ctrl+alt+shift+space": nil, "ctrl+shift+k": nil, "super+shift+d": nil, "ctrl+f9": nil, "alt+shift+f13": nil,
		"space": ErrModifiers, "shift+a": ErrModifiers, "ctrl+c": ErrModifiers, "super+q": ErrModifiers,
		"alt+space": ErrModifiers, "shift+f5": ErrModifiers, "f5": ErrModifiers, "enter": ErrModifiers,
		"alt+f4": ErrReserved, "ctrl+alt+tab": ErrReserved,
		Allow: ErrOwn, Deny: ErrOwn, "ctrl+alt+pageup": ErrOwn, "ctrl+alt+pagedown": ErrOwn,
	} {
		if err := Must(s).Check(); !errors.Is(err, want) || (want == nil) != (err == nil) {
			t.Errorf("%s: %v, want %v", s, err, want)
		}
	}
}

func TestDefaultsAndSettings(t *testing.T) {
	for _, d := range []string{DefaultTalk, DefaultType} {
		if c, err := Of("", d); err != nil || c.String() != d {
			t.Errorf("default %q = %v, %v", d, c, err)
		}
	}
	if DefaultTalk == DefaultType {
		t.Error("one chord for both")
	}
	if c, err := Of(Off, DefaultTalk); err != nil || !c.Zero() {
		t.Errorf("off = %v, %v", c, err)
	}
	for s, ok := range map[string]bool{"": true, Off: true, DefaultTalk: true, "ctrl+c": false, "nothing": false, Allow: false} {
		if (Valid(s) == nil) != ok {
			t.Errorf("Valid(%q) = %v", s, Valid(s))
		}
	}
}

func TestLabels(t *testing.T) {
	c := Must(Allow)
	for got, want := range map[string]string{
		c.Label(Windows): "Ctrl+Alt+Enter", c.Label(Mac): "Control-Option-Return", c.Short(Mac): "⌃⌥↩", c.Short(Windows): "Ctrl+Alt+Enter",
		Must("super+shift+pageup").Label(Windows): "Shift+Win+Page Up",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
