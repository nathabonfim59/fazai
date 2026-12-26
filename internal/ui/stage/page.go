//go:build linux

package stage

import (
	"log/slog"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/webview"
	rules "github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// page is the place of a plugin's own HTML in a view. The bar with the title and the cross stays
// above it, outside the page's reach.
type page struct {
	s    *surface
	root *gtk.Overlay
	hold *gtk.Box
	note *gtk.Label
	web  *webview.View // nil until a page is shown, and after it is taken down
}

func newPage(s *surface) *page {
	p := &page{s: s}
	p.hold = gtk.NewBox(gtk.OrientationVertical, 0)
	p.hold.SetHExpand(true)
	p.hold.SetVExpand(true)
	p.note = plain("", style.StagePlate, style.StageNote)
	p.note.SetHAlign(gtk.AlignCenter)
	p.note.SetVAlign(gtk.AlignCenter)
	p.note.SetVisible(false)
	wrap(p.note)
	p.root = gtk.NewOverlay()
	p.root.SetChild(p.hold)
	p.root.AddOverlay(p.note)
	if s.view.Mode == core.ViewPanel {
		p.root.SetSizeRequest(-1, kit.PanelPageH)
	}
	return p
}

// show draws v's page. One made of the same text and folder stays as it is, so a plugin can
// change the title without losing what the page has going on.
func (p *page) show(v core.View) {
	if p.web != nil {
		if !p.web.Shows(v.HTML, v.Assets) {
			p.web.Load(v.HTML, v.Assets)
		}
		return
	}
	w, err := webview.New(webview.Options{
		HTML: v.HTML, Assets: v.Assets, Light: p.s.light(), Post: p.s.st.post,
		Message: func(data string) {
			p.s.emit(core.ViewEvent{Kind: core.ViewMessage, Data: data})
		},
		State: p.state,
	})
	if err != nil {
		slog.Warn("ui: a page can't be shown", "err", err)
		p.state(rules.Failed)
		return
	}
	p.web = w
	r := w.Root()
	r.SetHExpand(true)
	r.SetVExpand(true)
	p.hold.Append(r)
	w.HoldMenus(p.s.st.hudKeys)
	if v.Mode == core.ViewPanel {
		r.SetFocusable(false)
		r.SetCanFocus(false)
		return
	}
	p.s.tabbed = true // the page has the keys, all but Esc
	r.GrabFocus()
}

func (p *page) state(st rules.State) {
	var k copybook.Key
	switch st {
	case rules.Hung:
		k = copybook.StagePageHung
	case rules.Failed:
		k = copybook.StagePageFailed
	case rules.Flooded:
		k = copybook.StagePageFlooded
	}
	if k != "" {
		setText(p.note, copybook.Text(k))
	}
	p.note.SetVisible(k != "")
	p.hold.SetVisible(st == rules.Working || st == rules.Hung)
}

func (p *page) drop() {
	if p.web == nil {
		return
	}
	w := p.web
	p.web = nil
	p.s.tabbed = false
	p.s.win.SetFocus(nil)
	p.hold.Remove(w.Root())
	w.Close()
	p.note.SetVisible(false)
	p.hold.SetVisible(true)
}
