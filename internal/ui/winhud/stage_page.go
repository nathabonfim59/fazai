package winhud

import (
	"log/slog"
	"slices"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// A plugin's own page in a view. The engine draws it in a child of the view's window, under the
// bar with the title and the cross, which stay fazai's; the rules are in package page.

// webEngine is the system's web engine.
type webEngine interface {
	// Status is "" when pages can be shown, else why not. It only looks.
	Status() string
	// Load gets the engine ready and may take a moment, so it is called off the UI thread.
	Load() error
}

// viewPage is a page in a view's window, on the UI thread.
type viewPage interface {
	Shows(html, assets string) bool
	Load(html, assets string)
	Post(data string)
	State() page.State
	// Place moves the page, in device pixels of the window's content.
	Place(at pxRect)
	Show(on bool)
	SetLight(on bool)
	// HoldMenus closes what the page has open outside the window, such as the list of a select,
	// and keeps it closed while on.
	HoldMenus(on bool)
	Close()
}

func (n *nativeView) isPage() bool { return n.view.HTML != "" }

// openPage starts the page of a new view. One that can't start is said in its place, like one
// that stopped.
func (n *nativeView) openPage() {
	st := n.st
	web, err := n.win.openPage(page.Options{
		HTML: n.view.HTML, Assets: n.view.Assets, Light: n.lightNow(), Keys: n.view.Mode != core.ViewPanel,
		Post: func(fn func()) bool { return st.post(fn) == nil },
		Message: func(data string) {
			if !n.closed {
				n.emit(core.ViewEvent{Kind: core.ViewMessage, Data: data})
			}
		},
		State: func(page.State) {
			n.stale = true
			st.wake()
		},
		Escape: func(repeat bool) {
			n.record(viewInput{kind: viewKey, key: keyEscape, repeat: repeat, at: uint32(st.plat.inputClock())})
			st.wake()
		},
	})
	if err != nil {
		slog.Warn("winhud: a page can't be shown", "plugin", n.view.Plugin, "err", err)
		return
	}
	n.web = web
	web.HoldMenus(st.menusHeld)
}

// pageNote is what stands in the page's place, "" while it shows. The page is a window of its own
// there, so nothing can be written over one that hangs.
func (n *nativeView) pageNote() copybook.Key {
	if n.web == nil {
		return copybook.StagePageFailed
	}
	switch n.web.State() {
	case page.Hung:
		return copybook.StagePageHung
	case page.Failed:
		return copybook.StagePageFailed
	case page.Flooded:
		return copybook.StagePageFlooded
	}
	return ""
}

// placePage puts the page where the body is, after the window was drawn.
func (n *nativeView) placePage() {
	if n.web != nil {
		n.web.Place(n.sc.rect(n.port).intersect(pxRect{0, 0, n.dw, n.dh}))
		n.web.Show(n.pageNote() == "")
	}
}

// wake has the UI thread take another step, from a callback outside of one.
func (st *nativeStage) wake() { _ = st.post(func() {}) }

// syncMenus keeps a page's menus closed while the HUD has the keyboard or asks something: they lie
// over everything.
func (st *nativeStage) syncMenus() {
	held := st.plat.typing() || st.state() == core.StateWaiting
	if held == st.menusHeld {
		return
	}
	st.menusHeld = held
	for _, n := range st.open {
		if n.web != nil {
			n.web.HoldMenus(held)
		}
	}
}

// postTo hands data to a view's page.
func (st *nativeStage) postTo(plugin, id, data string) {
	for _, n := range st.open {
		if n.view.Plugin == plugin && n.view.ID == id && n.web != nil {
			n.web.Post(data)
		}
	}
}

// closePages closes every view that is a plugin's own page, as the user would.
func (st *nativeStage) closePages() {
	for _, n := range slices.Clone(st.open) {
		if n.isPage() {
			st.closedByUser(n)
		}
	}
}
