//go:build darwin

// Package cocoa is the thin native side of fazai's macOS UI: Core Text, borderless panels, the
// menu bar item, global shortcuts and form controls, behind plain Go calls. It decides nothing.
// What is shown, when, and what a click means lives in internal/ui/winhud, where it is tested
// without AppKit.
//
// Everything but text, images, Signal, Uptime and Windows belongs to the process's main thread:
// call it there, before Run or from inside a callback. Importing this package keeps main.main on
// that thread. Failures come back as errors, never as Objective-C exceptions.
package cocoa

import "errors"

// ErrUnavailable is returned by every call in a build without cgo.
var ErrUnavailable = errors.New("cocoa: this build has no native macOS support (cgo is off)")

// ErrTaken is a shortcut another app holds.
var ErrTaken = errors.New("cocoa: another app has this shortcut")

// Handler is what the application calls, on the main thread. A menu or a window being dragged
// runs a loop of its own inside Run, and these come during it too.
type Handler struct {
	Wake    func() // after Signal
	Timer   func() // the deadline of SetTimer came
	Screens func() // displays, their scale or their usable area changed
	Quit    func() // the system or another app asks fazai to quit
}

// Rect is a rectangle in points.
type Rect struct{ X, Y, W, H float64 }

// Insets are lengths in from each edge, in points.
type Insets struct{ Top, Left, Bottom, Right float64 }

// Screen is one display. Its rectangles are AppKit's: y up from the main display's bottom edge.
type Screen struct {
	Name    string
	Frame   Rect
	Visible Rect    // without the menu bar and the Dock
	Safe    Insets  // what the camera housing covers
	Scale   float64 // pixels a point
	FPS     int     // the highest refresh rate, 0 when unknown
}

// StatusLevel is the level of menu bar items (NSStatusWindowLevel); the HUD's panels are above it.
const StatusLevel = 25

// Window is one of this process's windows on screen.
type Window struct{ Number, Level int }

// PointerKind is what the mouse did on a panel.
type PointerKind uint8

const (
	PointerMove PointerKind = iota
	PointerDown
	PointerUp
	PointerLeave
	PointerWheel
)

// Pointer is one mouse event on a panel.
type Pointer struct {
	Kind  PointerKind
	X, Y  float64 // points from the panel's top left
	Wheel float64 // steps of a notched wheel, positive towards earlier content
	At    uint64  // Uptime when it happened
	Own   bool    // fazai injected it
}

// MenuItem is one entry of the menu bar item's menu. ID comes back when it is chosen.
type MenuItem struct {
	ID      int
	Label   string
	Enabled bool
	Checked bool
}

// MenuEvents is what a menu asks and tells, on the main thread. The menu runs a loop of its own
// while it is open, in which the Handler's calls keep coming.
type MenuEvents struct {
	// Fill gives the items of a menu about to open; none keeps it closed. at is when the input
	// that opens it happened and own whether fazai injected that input.
	Fill func(at uint64, own bool) []MenuItem
	Up   func(up bool) // the menu is on screen, or left it
	// Choose is an enabled item being chosen, after the menu closed.
	Choose func(id int, own bool)
}

// Icon is a square image in two sizes, premultiplied BGRA: Small for 1x displays, Large for 2x.
type Icon struct {
	Small, Large         []byte
	SmallSide, LargeSide int
	Points               float64
	Title                string // for assistive technology
}

// Key is a shortcut: a virtual key code (Events.h) and Carbon's modifier bits.
type Key struct{ Code, Mods uint32 }

// Carbon's modifier bits, as Key takes them.
const (
	ModCommand = 1 << 8
	ModShift   = 1 << 9
	ModOption  = 1 << 11
	ModControl = 1 << 12
)

// Input is an event a window that takes the keyboard is about to handle.
type Input struct {
	At        uint64 // Uptime when it happened
	Own       bool   // fazai injected it
	Secondary bool   // a click that would open a menu
}

// PromptEvents is what the prompt asks and tells, on the main thread.
type PromptEvents struct {
	Allow func(Input) bool // whether to handle an event; one refused is dropped unseen
	Send  func(string)     // Return
	Leave func()           // Esc, or the keyboard going to another window
}

// PromptLook is how the prompt is drawn, lengths in points.
type PromptLook struct {
	Plate, Border, Text, Muted Ink
	Radius, Inset, Size        float64
	Placeholder                string
	Name                       string // for assistive technology
}

// ControlKind is a native control of a form.
type ControlKind int

const (
	ControlText ControlKind = iota
	ControlHeading
	ControlButton
	ControlRadio
	ControlCheck
	ControlEdit
	ControlList
	ControlMessage // read-only text that scrolls when it is long
	ControlRow     // a flat button in bold, its text at the left
	ControlFlat    // a flat button that reads like a link
	ControlSlider  // reports its steps through Pick
	ControlRule    // a line across
	ControlCopy    // a field to copy from
)

// Control is one control of a form.
type Control struct {
	ID    int // not 0
	Kind  ControlKind
	Text  string
	Name  string // for assistive technology, where Text doesn't say it
	Body  bool   // in the part that scrolls
	Muted bool
	Tone  ControlTone
	Group int // tells radio groups apart, 0 to 7; LoneRadio leaves turning the others off to Go
}

// LoneRadio is the Group of a radio AppKit keeps in none.
const LoneRadio = -1

// ControlTone is how a text looks, beyond Muted.
type ControlTone int

const (
	TonePlain ControlTone = iota
	ToneWarn
	ToneBad
)

// ControlState is what a control shows. Text applies only with SetText.
type ControlState struct {
	Text                          string
	SetText, Hidden, Disabled, On bool
}

// Action is the input behind something done in a form. Real is a click or a key of the last
// second in that window; without it, assistive technology did it, or a program through it.
type Action struct {
	Real bool
	Input
}

// FormEvents is what a form asks and tells, on the main thread. Tracking a click bypasses Allow,
// so every action carries the input behind it.
type FormEvents struct {
	Allow   func(Input) bool // whether to handle an event; one refused is dropped unseen
	Click   func(id int, on bool, by Action)
	Edit    func(id int, text string, by Action)
	Pick    func(id, row int, by Action)         // row is -1 for none
	Key     func(id int, escape bool, by Action) // Return in a field, or Esc; id 0 is none
	Resized func()
	Close   func() // the close button: the form stays until it is hidden
	Keyed   func() // it got the keyboard
	// Pressed is a key while Record is on: its virtual key code and NSEventModifierFlags. It reports
	// whether that was all the key was for. It may be nil.
	Pressed func(code uint16, mods uint64, by Action) bool
	// Resigned is the window losing the keyboard. It may be nil.
	Resigned func()
	// Moved is the selection of a ControlStory changing. It may be nil.
	Moved func()
	// Left is a field losing the keyboard to another control. It may be nil.
	Left func(id int, by Action)
}

// ViewKind is how a View is on screen.
type ViewKind int

const (
	ViewFull   ViewKind = iota // over everything but the HUD
	ViewWindow                 // an ordinary titled window
	ViewPanel                  // over other windows, never with the keyboard
)

// ViewEventKind is what happened in a View beyond the mouse.
type ViewEventKind int

const (
	ViewKey     ViewEventKind = iota
	ViewClose                 // the close button: the view stays until it is closed
	ViewResized               // to another size or another scale
	ViewLooks                 // the system's appearance, contrast or motion changed
)

// ViewEvent is one of those. Code, Text, Mods and Repeat are a key's: its virtual key code, what it
// types and NSEventModifierFlags.
type ViewEvent struct {
	Kind   ViewEventKind
	Code   uint16
	Text   string
	Mods   uint64
	Repeat bool
	At     uint64 // Uptime when it happened
	Own    bool   // fazai injected it
}

// The modifiers of a ViewEvent that make a key a shortcut.
const (
	HeldControl = 1 << 18
	HeldOption  = 1 << 19
	HeldCommand = 1 << 20
	HeldShift   = 1 << 17
)

// ViewEvents is what a view asks and tells, on the main thread.
type ViewEvents struct {
	Allow   func(Input) bool // whether to handle an event; one refused is dropped unseen
	Pointer func(Pointer)
	Tell    func(ViewEvent)
}

// FontSpec asks for the system font. Size is in points and Weight on the CSS scale.
type FontSpec struct {
	Size   float64
	Weight int
	Mono   bool
	Italic bool
	// Digits gives every digit the same width, for numbers that change in place.
	Digits bool
}

// fontWeights maps the CSS scale to NSFontWeight's published values.
var fontWeights = []struct {
	css    int
	native float64
}{{100, -0.8}, {200, -0.6}, {300, -0.4}, {400, 0}, {500, 0.23}, {600, 0.3}, {700, 0.4}, {800, 0.56}, {900, 0.62}}

// nativeWeight is w on NSFontWeight's scale, interpolated between the named weights.
func nativeWeight(w int) float64 {
	first, last := fontWeights[0], fontWeights[len(fontWeights)-1]
	switch {
	case w <= first.css:
		return first.native
	case w >= last.css:
		return last.native
	}
	for i, hi := range fontWeights {
		if w <= hi.css {
			lo := fontWeights[i-1]
			return lo.native + (hi.native-lo.native)*float64(w-lo.css)/float64(hi.css-lo.css)
		}
	}
	return last.native
}
