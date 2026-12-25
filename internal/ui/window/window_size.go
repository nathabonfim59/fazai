//go:build linux

package window

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The size the window opens at on a roomy display, in logical px.
const (
	openW = 960
	openH = 650
)

// releaseFrames is how many frames a window keeps its fixed size after a map: the frame
// that commits the first buffer, then one more, so the compositor has made its floating
// decision against min = max size before the constraint goes.
const releaseFrames = 2

// screenMargin is kept free around the window on each axis when the display is too small
// for the open size, so the compositor can still center it with some desktop around it.
const screenMargin = style.Space48

// monitorSize is one monitor's logical size.
type monitorSize struct{ w, h int }

// fitSize is the size the window maps at: want (openW x openH the first time, then the
// size it had when it was last unmapped, whatever the user resized it to), capped per axis
// by the smallest monitor less screenMargin, so it fits on whichever output the compositor
// picks. A monitor too small to spare the margin caps at its own size; tiny screens get a
// tiny window rather than one larger than the screen. Monitors with no size are ignored,
// and so is a want with no size, which means the open size.
func fitSize(want monitorSize, mons []monitorSize) (w, h int) {
	w, h = want.w, want.h
	if w <= 0 || h <= 0 {
		w, h = openW, openH
	}
	for _, m := range mons {
		if m.w <= 0 || m.h <= 0 {
			continue
		}
		w = min(w, capAxis(m.w))
		h = min(h, capAxis(m.h))
	}
	return w, h
}

func capAxis(size int) int {
	if size > 2*screenMargin {
		return size - screenMargin
	}
	return size
}

// Fit is fitSize for another window of fazai's that wants to open at w x h on d.
func Fit(d *gdk.Display, w, h int) (int, int) {
	return fitSize(monitorSize{w, h}, displayMonitors(d))
}

// Pin holds win at w x h for its next map: a fixed size (min = max) makes tiling compositors
// (niri, sway) map the window floating, also when it maps again after a capture or a close,
// which are new maps to the compositor. The constraint goes a couple of frames after the map,
// so the user can resize the window again. root is the window's child. release drops the
// constraint's frame callback, for a window that is pinned again or destroyed before it ran.
func Pin(win *gtk.Window, root gtk.Widgetter, w, h int) (release func()) {
	box := gtk.BaseWidget(root)
	win.SetDefaultSize(w, h)
	// The request pins the size even if GTK sizes a non-resizable window by its content.
	box.SetSizeRequest(w, h)
	win.SetResizable(false)
	frames := 0
	var tick uint
	tick = win.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		frames++
		if frames < releaseFrames {
			return true
		}
		tick = 0
		box.SetSizeRequest(-1, -1)
		win.SetResizable(true)
		return false
	})
	return func() {
		if tick != 0 {
			win.RemoveTickCallback(tick)
			tick = 0
		}
	}
}

// displayMonitors lists the logical size of every monitor of d.
func displayMonitors(d *gdk.Display) []monitorSize {
	if d == nil {
		return nil
	}
	list := d.Monitors()
	if list == nil {
		return nil
	}
	n := list.NItems()
	out := make([]monitorSize, 0, n)
	for i := uint(0); i < n; i++ {
		obj := list.Item(i)
		if obj == nil {
			continue
		}
		g := (&gdk.Monitor{Object: obj}).Geometry()
		if g == nil {
			continue
		}
		out = append(out, monitorSize{g.Width(), g.Height()})
	}
	return out
}
