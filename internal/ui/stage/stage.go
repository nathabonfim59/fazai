//go:build linux

package stage

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/capture"
	"github.com/nathabonfim59/fazai/internal/ui/gtkcss"
	"github.com/nathabonfim59/fazai/internal/ui/layershell"
	"github.com/nathabonfim59/fazai/internal/ui/stage/kit"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// Options are what the host knows when it builds a Stage.
type Options struct {
	App   *gtk.Application
	Coord *capture.Coordinator
	// Post runs fn on the GTK main thread, and reports false once it no longer will.
	Post func(fn func()) bool
	// Mapped runs each time a view maps over the screen, so the host can raise the HUD above it.
	Mapped func()
	// Covers runs when a full-screen view starts or stops hiding the windows.
	Covers func(on bool)

	Light   bool // the windows' appearance now
	Reduced bool
	Edge    core.HUDEdge // the edge the HUD is on
}

// Stage holds the open views. Every method runs on the GTK main thread.
type Stage struct {
	app     *gtk.Application
	coord   *capture.Coordinator
	post    func(func()) bool
	mapped  func()
	covers  func(bool)
	covered bool
	display *gdk.Display
	css     *gtk.CSSProvider
	images  *loader

	open   []*surface // in the order they were opened
	events func(core.ViewEvent)

	light, reduced bool
	edge           core.HUDEdge
	hudKeys, busy  bool // who else needs the keyboard
	closed         bool
}

// New prepares the stage. Nothing is drawn before the first Show.
func New(o Options) (*Stage, error) {
	switch {
	case o.App == nil:
		return nil, errors.New("stage: a GTK application is required")
	case o.Coord == nil:
		return nil, errors.New("stage: a capture coordinator is required")
	case o.Post == nil:
		return nil, errors.New("stage: a main-loop dispatch is required")
	}
	st := &Stage{
		app: o.App, coord: o.Coord, post: o.Post, mapped: o.Mapped, covers: o.Covers, display: gdk.DisplayGetDefault(),
		light: o.Light, reduced: o.Reduced, edge: o.Edge,
	}
	if st.display == nil {
		return nil, errors.New("stage: no display")
	}
	if st.mapped == nil {
		st.mapped = func() {}
	}
	if st.covers == nil {
		st.covers = func(bool) {}
	}
	css, err := gtkcss.Load(style.StageCSS())
	if err != nil {
		slog.Warn("ui: view css parsing error", "err", err)
	}
	st.css = css
	gtk.StyleContextAddProviderForDisplay(st.display, css, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	st.images = kit.NewLoader(o.Post, decodeImage, free, st.imageReady)
	st.images.Start()
	return st, nil
}

// Show opens v or updates it where it is. A plugin has one view: another id takes the place of
// the one before, in the same surface when both have the same mode.
func (st *Stage) Show(v core.View) error {
	if st.closed {
		return errClosed
	}
	v = kit.Normalize(v)
	i := slices.IndexFunc(st.open, func(s *surface) bool { return s.view.Plugin == v.Plugin })
	if i >= 0 && st.open[i].view.Mode == v.Mode {
		st.images.Refresh()
		st.open[i].update(v)
		return nil
	}
	if v.Mode != core.ViewWindow && !layershell.Supported() {
		return errors.New("stage: the compositor has no layer shell")
	}
	s, err := newSurface(st, v)
	if err != nil {
		return fmt.Errorf("stage: open a view: %w", err)
	}
	var old *surface
	if i >= 0 {
		old = st.open[i]
		st.open = slices.Delete(st.open, i, i+1)
	}
	st.open = append(st.open, s)
	st.images.Refresh()
	st.cover()
	s.open()
	if old != nil {
		old.destroy()
	}
	st.stackPanels()
	return nil
}

// CloseView closes a view the plugin is done with, without an event.
func (st *Stage) CloseView(plugin, id string) {
	for _, s := range st.open {
		if kit.IDOf(s.view) == (kit.ID{Plugin: plugin, ID: id}) {
			st.remove(s)
			return
		}
	}
}

// Post hands JSON to the page of an open HTML view; there may be none.
func (st *Stage) Post(plugin, id, data string) {
	for _, s := range st.open {
		if kit.IDOf(s.view) == (kit.ID{Plugin: plugin, ID: id}) && s.web.web != nil {
			s.web.web.Post(data)
		}
	}
}

// ClosePages closes every view that is a plugin's own page, as the user would.
func (st *Stage) ClosePages() {
	for _, s := range slices.Clone(st.open) {
		if s.view.HTML != "" {
			st.closedByUser(s)
		}
	}
}

func (st *Stage) remove(s *surface) {
	st.open = slices.DeleteFunc(st.open, func(o *surface) bool { return o == s })
	s.destroy()
	st.cover()
	st.stackPanels()
}

func (st *Stage) cover() {
	on := slices.ContainsFunc(st.open, func(s *surface) bool { return s.view.Mode == core.ViewFullscreen })
	if on != st.covered {
		st.covered = on
		st.covers(on)
	}
}

func (st *Stage) closedByUser(s *surface) {
	st.remove(s)
	s.emit(core.ViewEvent{Kind: core.ViewClosed})
}

// SetEvents sets the one receiver of what the user does in views.
func (st *Stage) SetEvents(fn func(core.ViewEvent)) { st.events = fn }

func (st *Stage) emit(ev core.ViewEvent) {
	if st.events != nil && !st.closed {
		st.events(ev)
	}
}

// SetLight changes the appearance of open windows.
func (st *Stage) SetLight(on bool) {
	if st.light == on {
		return
	}
	st.light = on
	for _, s := range st.open {
		s.look()
	}
}

// SetReduced turns gliding to an item into a jump.
func (st *Stage) SetReduced(on bool) {
	st.reduced = on
	for _, s := range st.open {
		s.list.reduced = on
	}
}

// SetEdge follows the HUD to another edge: panels go to the opposite one.
func (st *Stage) SetEdge(e core.HUDEdge) {
	if st.edge == e {
		return
	}
	st.edge = e
	for _, s := range st.open {
		st.edgeRoom(s)
		s.placed = -1
	}
	st.stackPanels()
}

// SetHUDKeys says whether the HUD wants the keyboard, for its entry or an approval.
func (st *Stage) SetHUDKeys(on bool) {
	st.hudKeys = on
	for _, s := range st.open {
		if s.web.web != nil {
			s.web.web.HoldMenus(on) // a menu of a page would lie over the HUD's question
		}
	}
	st.syncKeyboard()
}

// SetBusy says whether fazai is working on the desktop: its keystrokes go to the focused
// window, which a full screen must not be then.
func (st *Stage) SetBusy(on bool) {
	st.busy = on
	st.syncKeyboard()
}

func (st *Stage) keysAway() bool { return st.hudKeys || st.busy }

func (st *Stage) syncKeyboard() {
	for _, s := range st.open {
		s.syncKeyboard()
	}
}

// Close destroys every view for good, without events.
func (st *Stage) Close() {
	if st.closed {
		return
	}
	st.closed = true
	for _, s := range st.open {
		s.destroy()
	}
	st.open = nil
	st.images.Close()
	gtk.StyleContextRemoveProviderForDisplay(st.display, st.css)
}

func (st *Stage) imageReady(k kit.ImageKey) {
	for _, s := range st.open {
		s.ready(k)
	}
}

func (st *Stage) bottomHUD() bool { return st.edge == core.HUDBottom }

// edgeRoom keeps the middle of the HUD's edge free in a full screen.
func (st *Stage) edgeRoom(s *surface) {
	bar, foot := 0, 0
	if s.view.Mode == core.ViewFullscreen {
		if st.bottomHUD() {
			foot = kit.HUDRoom
		} else {
			bar = kit.HUDRoom
		}
	}
	s.barRoom.SetSizeRequest(bar, -1)
	s.footRoom.SetSizeRequest(foot, -1)
	// Without room to keep free the words at both sides share the whole width.
	s.barRoom.SetVisible(bar > 0)
	s.footRoom.SetVisible(foot > 0)
	side := -1
	if foot > 0 {
		side = max(1, (s.w-2*s.m.Pad-foot)/2-style.Space24) // equal, so the room is in the middle
	}
	s.words.SetSizeRequest(side, -1)
	s.hint.SetSizeRequest(side, -1)
}

// stackPanels puts the panels in the corner across from the HUD, the oldest at the edge.
func (st *Stage) stackPanels() {
	edge, off := layershell.EdgeBottom, layershell.EdgeTop
	if st.bottomHUD() {
		edge, off = off, edge
	}
	at := style.Space16
	for _, s := range st.open {
		if s.view.Mode != core.ViewPanel {
			continue
		}
		if s.placed != at {
			s.placed = at
			layershell.Anchor(s.win, off, false)
			layershell.Anchor(s.win, edge, true)
			layershell.Margin(s.win, edge, at)
		}
		at += s.root.Height() + style.Space12
	}
}

// screen is a monitor to size a view by until the compositor has put it on one.
func (st *Stage) screen() *gdk.Monitor {
	l := st.display.Monitors()
	if l == nil || l.NItems() == 0 {
		return nil
	}
	obj := l.Item(0)
	if obj == nil {
		return nil
	}
	return &gdk.Monitor{Object: obj}
}
