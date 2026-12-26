package shortcut

import "strings"

// System is whose names and numbers a chord is wanted in.
type System int

const (
	Windows System = iota
	Mac
)

// key is one key: how people read it, its virtual key on Windows (winuser.h) and its virtual code
// on macOS (HIToolbox/Events.h). A code on macOS is a place on the keyboard, named after a US one.
type key struct {
	label   string
	vk, mac uint32
}

// noKey marks a key a system has no code for. 0 is a letter on macOS.
const noKey = ^uint32(0)

var keys = map[string]key{
	"a": {"A", 'A', 0x00}, "b": {"B", 'B', 0x0b}, "c": {"C", 'C', 0x08}, "d": {"D", 'D', 0x02}, "e": {"E", 'E', 0x0e},
	"f": {"F", 'F', 0x03}, "g": {"G", 'G', 0x05}, "h": {"H", 'H', 0x04}, "i": {"I", 'I', 0x22}, "j": {"J", 'J', 0x26},
	"k": {"K", 'K', 0x28}, "l": {"L", 'L', 0x25}, "m": {"M", 'M', 0x2e}, "n": {"N", 'N', 0x2d}, "o": {"O", 'O', 0x1f},
	"p": {"P", 'P', 0x23}, "q": {"Q", 'Q', 0x0c}, "r": {"R", 'R', 0x0f}, "s": {"S", 'S', 0x01}, "t": {"T", 'T', 0x11},
	"u": {"U", 'U', 0x20}, "v": {"V", 'V', 0x09}, "w": {"W", 'W', 0x0d}, "x": {"X", 'X', 0x07}, "y": {"Y", 'Y', 0x10},
	"z": {"Z", 'Z', 0x06},
	"0": {"0", '0', 0x1d}, "1": {"1", '1', 0x12}, "2": {"2", '2', 0x13}, "3": {"3", '3', 0x14}, "4": {"4", '4', 0x15},
	"5": {"5", '5', 0x17}, "6": {"6", '6', 0x16}, "7": {"7", '7', 0x1a}, "8": {"8", '8', 0x1c}, "9": {"9", '9', 0x19},
	"space": {"Space", 0x20, 0x31}, "enter": {"Enter", 0x0d, 0x24}, "tab": {"Tab", 0x09, 0x30},
	"backspace": {"Backspace", 0x08, 0x33}, "home": {"Home", 0x24, 0x73}, "end": {"End", 0x23, 0x77},
	"pageup": {"Page Up", 0x21, 0x74}, "pagedown": {"Page Down", 0x22, 0x79},
	"f1": {"F1", 0x70, 0x7a}, "f2": {"F2", 0x71, 0x78}, "f3": {"F3", 0x72, 0x63}, "f4": {"F4", 0x73, 0x76},
	"f5": {"F5", 0x74, 0x60}, "f6": {"F6", 0x75, 0x61}, "f7": {"F7", 0x76, 0x62}, "f8": {"F8", 0x77, 0x64},
	"f9": {"F9", 0x78, 0x65}, "f10": {"F10", 0x79, 0x6d}, "f11": {"F11", 0x7a, 0x67}, "f12": {"F12", 0x7b, 0x6f},
	"f13": {"F13", 0x7c, 0x69}, "f14": {"F14", 0x7d, 0x6b}, "f15": {"F15", 0x7e, 0x71}, "f16": {"F16", 0x7f, 0x6a},
	"f17": {"F17", 0x80, 0x40}, "f18": {"F18", 0x81, 0x4f}, "f19": {"F19", 0x82, 0x50}, "f20": {"F20", 0x83, 0x5a},
	"f21": {"F21", 0x84, noKey}, "f22": {"F22", 0x85, noKey}, "f23": {"F23", 0x86, noKey}, "f24": {"F24", 0x87, noKey},
}

// macLabels are the keys a Mac has another name for.
var macLabels = map[string]string{"enter": "Return", "backspace": "Delete"}

// Code is the key's number on a system, and whether it has one there.
func (c Chord) Code(s System) (uint32, bool) {
	k, ok := keys[c.Key]
	n := k.vk
	if s == Mac {
		n = k.mac
	}
	return n, ok && n != noKey
}

// KeyOf is the name of the key with a system's number, "" for one no shortcut can have.
func KeyOf(s System, code uint32) string {
	if code == noKey {
		return ""
	}
	for name, k := range keys {
		if n := k.vk; s == Windows && n == code || s == Mac && k.mac == code {
			return name
		}
	}
	return ""
}

// Label is the chord as a system's own menus and keyboards spell it.
func (c Chord) Label(s System) string {
	names, sep := [4]string{"Ctrl", "Alt", "Shift", "Win"}, "+"
	if s == Mac {
		names, sep = [4]string{"Control", "Option", "Shift", "Command"}, "-"
	}
	var parts []string
	for i, on := range []bool{c.Ctrl, c.Alt, c.Shift, c.Super} {
		if on {
			parts = append(parts, names[i])
		}
	}
	label := keys[c.Key].label
	if l := macLabels[c.Key]; l != "" && s == Mac {
		label = l
	}
	return strings.Join(append(parts, label), sep)
}

// Short is Label for a narrow place such as a button: the symbols macOS has for its modifiers.
func (c Chord) Short(s System) string {
	if s != Mac {
		return c.Label(s)
	}
	out := ""
	for _, m := range []struct {
		on     bool
		symbol string
	}{{c.Ctrl, "⌃"}, {c.Alt, "⌥"}, {c.Shift, "⇧"}, {c.Super, "⌘"}} {
		if m.on {
			out += m.symbol
		}
	}
	switch c.Key {
	case "enter":
		return out + "↩"
	case "backspace":
		return out + "⌫"
	}
	return out + keys[c.Key].label
}
