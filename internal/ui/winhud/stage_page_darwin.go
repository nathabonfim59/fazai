package winhud

import (
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
	"github.com/nathabonfim59/fazai/internal/ui/webview/webkit"
)

// macPage is viewPage over WKWebView, which lies in the view's own window: what hides the window,
// lets clicks through it or drops fazai's input does so for the page too.
type macPage struct {
	*webkit.View
	w *macView
}

func (w *macView) openPage(o page.Options) (viewPage, error) {
	// Esc comes as every key of the window's does, before the page could see it.
	o.Escape = nil
	// What the page is told of light and dark is the window's, which otherwise follows the system.
	w.setLight(o.Light)
	p := &macPage{View: webkit.New(o, w.v.NewWeb), w: w}
	w.page = p
	w.syncPage()
	p.Focus()
	return p, nil
}

func (w *macView) syncPage() {
	if w.page != nil {
		w.page.Window(w.visible, w.through)
	}
}

func (p *macPage) Place(at pxRect) {
	per := p.w.per
	if p.w.framed() {
		_, _, per = p.w.v.Size()
	}
	if per > 0 {
		p.View.Place(webkit.Rect{X: float64(at.x0) / per, Y: float64(at.y0) / per, W: float64(at.w()) / per, H: float64(at.h()) / per})
	}
}

// SetLight has nothing to do: the ground shows through the page from the view's own pixels, and
// the window tells the page the rest.
func (p *macPage) SetLight(bool) {}

func (p *macPage) Close() {
	if p.w.page == p {
		p.w.page = nil
	}
	p.View.Close()
}
