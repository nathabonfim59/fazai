//go:build linux

package icon

import (
	"log/slog"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Draw strokes i in the context's current source, in a size by size box at x, y.
func Draw(cr *cairo.Context, i Icon, x, y, size float64) {
	cr.SetLineWidth(Stroke * size / 16)
	cr.SetLineCap(cairo.LineCapRound)
	cr.SetLineJoin(cairo.LineJoinRound)
	cr.NewPath()
	if err := i.Trace(cr, x, y, size); err != nil {
		slog.Warn("ui: icon", "err", err)
	}
	cr.Stroke()
}

// Widget shows one icon in its CSS foreground color. It never takes the pointer or focus.
type Widget struct {
	*gtk.DrawingArea
	icon Icon
	size float64
}

// New builds a size px widget showing i.
func New(i Icon, size int, classes ...string) *Widget {
	w := &Widget{DrawingArea: gtk.NewDrawingArea(), icon: i, size: float64(size)}
	w.SetContentWidth(size)
	w.SetContentHeight(size)
	w.SetHAlign(gtk.AlignCenter)
	w.SetVAlign(gtk.AlignCenter)
	w.SetCanTarget(false)
	for _, c := range classes {
		w.AddCSSClass(c)
	}
	w.SetDrawFunc(func(area *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		c := area.Color()
		cr.SetSourceRGBA(float64(c.Red()), float64(c.Green()), float64(c.Blue()), float64(c.Alpha()))
		Draw(cr, w.icon, (float64(width)-w.size)/2, (float64(height)-w.size)/2, w.size)
	})
	return w
}

// Icon is the icon shown now.
func (w *Widget) Icon() Icon { return w.icon }

// Set shows i instead.
func (w *Widget) Set(i Icon) {
	if w.icon != i {
		w.icon = i
		w.QueueDraw()
	}
}

// SetName is what assistive technology reads for the icon.
func (w *Widget) SetName(name string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(name)})
}
