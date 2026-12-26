package winhud

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/webview/webkit"
)

// viewOps is a cocoa.View.
type viewOps interface {
	Present(bgra []byte, w, h int, at cocoa.Rect) error
	Open(at cocoa.Rect) error
	SetTitle(string) error
	SetLight(bool) error
	Show(on, key bool) (visible bool, number int, hasKey bool, err error)
	IgnoreMouse(on bool) (bool, error)
	Hit() (bool, error)
	Key() bool
	Size() (w, h, scale float64)
	// NewWeb puts a page over the pixels.
	NewWeb(webkit.Settings, webkit.Events) (webkit.Web, error)
	Close()
}

// macStage is stagePlatform on macOS, on the main thread.
type macStage struct{ h *HUD }

var _ stagePlatform = macStage{}

func (p macStage) screens() ([]screen, error) { return p.h.plat.screens() }
func (p macStage) inputClock() uint64         { return p.h.plat.inputClock() }

func (p macStage) inUse(ss []screen) int {
	if i := p.h.host.mainScreen(); i >= 0 && i < len(ss) {
		return i
	}
	return 0
}

func (p macStage) look() viewLook {
	dark, reduced, contrast := p.h.host.looks()
	return viewLook{light: !dark, reduced: reduced, stronger: contrast}
}

func (p macStage) typing() bool { return p.h.prompt.isOpen() }

func (p macStage) newFaces(sc scale) (faces, error) {
	return &macFaces{sc: sc, fonts: map[face]*cocoa.Font{}}, nil
}

func (p macStage) newView(mode core.ViewMode, _ bool, in viewSink) (viewWindow, error) {
	w := &macView{plat: p.h.plat, mode: mode, in: in, per: 1}
	kind := cocoa.ViewWindow
	switch mode {
	case core.ViewFullscreen:
		kind = cocoa.ViewFull
	case core.ViewPanel:
		kind = cocoa.ViewPanel
	}
	v, err := p.h.host.newView(kind, cocoa.ViewEvents{
		// A secondary click opens nothing here, and fazai's own input never counts.
		Allow:   func(in cocoa.Input) bool { return !in.Own && !in.Secondary },
		Pointer: w.pointer, Tell: w.tell,
	})
	if err != nil {
		return nil, fmt.Errorf("winhud: %w", err)
	}
	w.v = v
	return w, nil
}

// macView is one view's window. Without the mouse a window with the keyboard would still get what
// fazai types, so a pointer guard has one of those hidden instead.
type macView struct {
	v      viewOps
	plat   *macPlatform
	mode   core.ViewMode
	in     viewSink
	page   *macPage // nil without one
	number int
	per    float64 // pixels a point

	visible bool
	through bool
	hold    bool // it should have the keyboard while it is on screen
	had     bool // it had it when a capture hid it
	yield   bool // a pointer guard is why it goes
}

var _ viewWindow = (*macView)(nil)

func (w *macView) framed() bool    { return w.mode == core.ViewWindow }
func (w *macView) handle() uintptr { return uintptr(max(w.number, 0)) }

func (w *macView) setVisible(on bool) error {
	if on {
		return w.show(w.hold || (w.had && !w.yield))
	}
	w.had = w.framed() && w.v.Key()
	return w.hide()
}

func (w *macView) show(key bool) error {
	visible, number, hasKey, err := w.v.Show(true, key)
	if number > 0 {
		w.number = number
	}
	switch {
	case err != nil:
		return err
	case !visible || number <= 0:
		return errors.New("winhud: a view did not show")
	}
	w.plat.shown.meant(number, true, !w.framed())
	w.visible, w.yield, w.had = true, false, false
	w.syncPage()
	if w.framed() {
		w.hold = false // once: after that it is a window like any other
	}
	if key && !hasKey { // it works without: a click gives it the keyboard
		slog.Info("winhud: a view has no keyboard")
	}
	return nil
}

func (w *macView) hide() error {
	w.plat.shown.meant(w.number, false, !w.framed())
	visible, _, key, err := w.v.Show(false, false)
	switch {
	case err != nil:
		return err
	case visible:
		return errors.New("winhud: a view did not hide")
	case key:
		return fmt.Errorf("winhud: a view %w", errKeepsKeys)
	}
	w.visible = false
	w.syncPage()
	return nil
}

// setPassThrough lets clicks through, as macPanel's, but only without the keyboard.
func (w *macView) setPassThrough(on bool) error {
	before := w.through
	got, err := w.v.IgnoreMouse(on)
	if err != nil {
		return err
	}
	if got != on {
		return fmt.Errorf("winhud: a view's pass-through did not change to %t", on)
	}
	w.through = on
	w.syncPage()
	if !on {
		return nil
	}
	if w.v.Key() {
		w.yield = true
		return fmt.Errorf("winhud: a view %w", errKeepsKeys)
	}
	if !before {
		return nil
	}
	hit, err := w.v.Hit()
	if err != nil {
		return err
	}
	if hit {
		return errPanelTakesClicks
	}
	return nil
}

// holdKeys gives the keyboard back by leaving the screen for a moment: that is what has the
// active app's window take it.
func (w *macView) holdKeys(on bool) error {
	w.hold = on
	switch {
	case on && w.visible && !w.through:
		return w.show(true)
	case !on && w.visible && w.v.Key():
		if err := w.hide(); err != nil {
			return err
		}
		return w.show(false)
	}
	return nil
}

func (w *macView) open(at pxRect) error {
	r, err := w.plat.layout.points(at.x0, at.y0, at.w(), at.h())
	if err != nil {
		return err
	}
	return w.v.Open(r)
}

func (w *macView) draw(c *canvas, x, y int, _ pxRect) error {
	var at cocoa.Rect
	if !w.framed() {
		var err error
		if at, err = w.plat.layout.points(x, y, c.w, c.h); err != nil {
			return err
		}
		w.per = float64(c.w) / at.W
	}
	if err := w.v.Present(c.pix, c.w, c.h, at); err != nil {
		return fmt.Errorf("winhud: %w", err)
	}
	return nil
}

func (w *macView) present(*canvas, int, int) error {
	return errors.New("winhud: a view is drawn with draw")
}

func (w *macView) setTitle(s string) error { return w.v.SetTitle(s) }

func (w *macView) setLight(on bool) {
	if err := w.v.SetLight(on); err != nil {
		slog.Debug("winhud: color a view", "err", err)
	}
}

func (w *macView) destroy() error {
	w.in = nil
	w.v.Close()
	w.plat.shown.meant(w.number, false, true)
	return nil
}

// send records input for the pass it signals for.
func (w *macView) send(ev viewInput) {
	if w.in != nil {
		w.in(ev)
		w.plat.host.signal()
	}
}

func (w *macView) pointer(ev cocoa.Pointer) {
	if ev.Own && ev.Kind != cocoa.PointerLeave {
		return
	}
	per := w.per
	if w.framed() {
		_, _, per = w.v.Size()
	}
	in := viewInput{x: int(math.Floor(ev.X * per)), y: int(math.Floor(ev.Y * per)), at: uint32(ev.At)}
	switch ev.Kind {
	case cocoa.PointerMove:
		in.kind = viewMove
	case cocoa.PointerDown:
		in.kind = viewDown
	case cocoa.PointerUp:
		in.kind = viewUp
	case cocoa.PointerWheel:
		if w.through {
			return
		}
		in.kind, in.wheel = viewWheel, ev.Wheel
	default:
		in = viewInput{kind: viewLeave, at: in.at}
	}
	w.send(in)
}

func (w *macView) tell(ev cocoa.ViewEvent) {
	if ev.Own {
		return
	}
	in := viewInput{at: uint32(ev.At)}
	switch ev.Kind {
	case cocoa.ViewKey:
		if in.kind, in.key, in.repeat = viewKey, macViewKey(ev), ev.Repeat; in.key == "" {
			return
		}
	case cocoa.ViewClose:
		in.kind = viewCloseAsked
	case cocoa.ViewLooks:
		in.kind = viewLooks
	case cocoa.ViewResized:
		if !w.framed() {
			return // placed by fazai, which follows the displays itself
		}
		pw, ph, per := w.v.Size()
		sc, err := newScale(int(math.Round(baseDPI * per)))
		if err != nil {
			slog.Debug("winhud: a view's scale", "err", err)
			return
		}
		in.kind, in.w, in.h, in.sc = viewResized, int(math.Round(pw*per)), int(math.Round(ph*per)), sc
	default:
		return
	}
	w.send(in)
}

// macViewKeys are the virtual key codes (Events.h) of the keys with a name.
var macViewKeys = map[uint16]string{
	0x35: keyEscape, 0x30: keyTab, 0x74: keyPageUp, 0x79: keyPageDown, 0x73: keyHome, 0x77: keyEnd,
	0x7B: "left", 0x7C: "right", 0x7D: "down", 0x7E: "up", 0x31: "space", 0x24: "enter", 0x4C: "enter",
}

// macViewKey is a key's name, "" for a shortcut or one that types nothing.
func macViewKey(ev cocoa.ViewEvent) string {
	if ev.Mods&(cocoa.HeldCommand|cocoa.HeldControl) != 0 {
		return ""
	}
	if name := macViewKeys[ev.Code]; name != "" {
		switch {
		case ev.Mods&cocoa.HeldOption != 0:
			return ""
		case name == keyTab && ev.Mods&cocoa.HeldShift != 0:
			return keyBackTab
		}
		return name
	}
	r, n := utf8.DecodeRuneInString(ev.Text)
	if n == 0 || n != len(ev.Text) {
		return ""
	}
	return kit.Printable(r)
}

// macFaces draws views' text with Core Text; see macText.
type macFaces struct {
	sc    scale
	fonts map[face]*cocoa.Font
}

func (m *macFaces) scale() scale { return m.sc }

func (m *macFaces) font(f face) (*cocoa.Font, error) {
	if font := m.fonts[f]; font != nil {
		return font, nil
	}
	font, err := cocoa.NewFont(cocoa.FontSpec{Size: float64(f.size), Weight: f.weight, Mono: f.mono, Digits: f.digits})
	if err != nil {
		return nil, fmt.Errorf("winhud: a view's font: %w", err)
	}
	m.fonts[f] = font
	return font, nil
}

func (m *macFaces) width(s string, f face) (int, error) {
	font, err := m.font(f)
	if err != nil {
		return 0, err
	}
	w, err := font.Width(s)
	return int(math.Ceil(w)), err
}

func (m *macFaces) draw(to mask, s string, f face) error {
	font, err := m.font(f)
	if err != nil {
		return err
	}
	return font.Draw(to.cov, to.w, to.h, float64(m.sc.dpi)/baseDPI, s)
}

func (m *macFaces) close() error {
	for _, f := range m.fonts {
		f.Close()
	}
	clear(m.fonts)
	return nil
}
