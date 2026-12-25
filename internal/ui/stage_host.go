//go:build linux

package ui

import (
	"errors"
	"log/slog"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/ui/stage"
	"github.com/nathabonfim59/fazai/internal/ui/webview"
	"github.com/nathabonfim59/fazai/internal/ui/window"
)

var (
	errShuttingDown = errors.New("fazai is shutting down")
	errPagesOff     = errors.New("“Custom HTML screens” is off in fazai's settings")
)

// viewStage is the subset of *stage.Stage the host drives, on the GTK main thread.
type viewStage interface {
	Show(v core.View) error
	CloseView(plugin, id string)
	Post(plugin, id, data string)
	ClosePages()
	SetLight(on bool)
	SetReduced(on bool)
	SetEdge(e core.HUDEdge)
	SetHUDKeys(on bool)
	SetBusy(on bool)
	Close()
}

var _ viewStage = (*stage.Stage)(nil)

// stageFactory builds the stage the first time a view is shown. emit takes what the user does.
type stageFactory func(emit func(core.ViewEvent)) (viewStage, error)

type viewKey struct{ plugin, id string }

// stageHost implements core.Stage. It exists from newApp on, so App.Stage returns one stable
// instance before Run. Calls are queued for the GTK main thread through the dispatcher, which
// keeps those made before activation and drops those after shutdown. A view shown again before
// its last version was drawn replaces it in the queue, so a plugin that reports progress in a
// tight loop never builds a backlog.
type stageHost struct {
	post      func(fn func()) bool
	err       error // why nothing can ever be drawn
	build     stageFactory
	loadPages func() error

	mu       sync.Mutex
	waiting  map[viewKey]*core.View
	events   func(core.ViewEvent)
	settings func() core.Settings // nil until fazai runs

	// GTK main thread only.
	ready  bool // between activation and shutdown
	views  viewStage
	look   *window.Look
	hudKey bool
	busy   bool
}

var _ core.Stage = (*stageHost)(nil)

func newStageHost(post func(fn func()) bool, err error) *stageHost {
	return &stageHost{post: post, err: err, loadPages: webview.Load, waiting: make(map[viewKey]*core.View)}
}

// ShowView queues v. The error covers what is known on the caller's goroutine; a view that
// can't be drawn after all is logged and reported to its plugin as closed.
func (h *stageHost) ShowView(v core.View) error {
	if h.err != nil {
		return h.err
	}
	if v.HTML != "" {
		if err := h.pageError(v); err != nil {
			return err
		}
	}
	v = stage.Copy(v)
	k := viewKey{v.Plugin, v.ID}
	h.mu.Lock()
	defer h.mu.Unlock()
	if w := h.waiting[k]; w != nil {
		*w = v
		return nil
	}
	w := &v
	h.waiting[k] = w
	if !h.post(func() { h.show(k, w) }) {
		delete(h.waiting, k)
		return errShuttingDown
	}
	return nil
}

// CloseView queues the close behind every show made before it.
func (h *stageHost) CloseView(plugin, id string) {
	if h.err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.waiting, viewKey{plugin, id}) // a later show is a new one, after this close
	h.post(func() {
		if h.views != nil {
			h.views.CloseView(plugin, id)
		}
	})
}

// SetViewEvents sets the one receiver.
func (h *stageHost) SetViewEvents(fn func(core.ViewEvent)) {
	h.mu.Lock()
	h.events = fn
	h.mu.Unlock()
}

func (h *stageHost) emit(ev core.ViewEvent) {
	h.mu.Lock()
	fn := h.events
	h.mu.Unlock()
	if fn != nil {
		fn(ev)
	}
}

func (h *stageHost) show(k viewKey, w *core.View) {
	h.mu.Lock()
	if h.waiting[k] == w {
		delete(h.waiting, k)
	}
	v := *w
	h.mu.Unlock()
	if !h.ready {
		return
	}
	// The setting may have been turned off since.
	if v.HTML != "" && !h.settings().AllowHTML {
		h.emit(core.ViewEvent{Plugin: v.Plugin, View: v.ID, Kind: core.ViewClosed, Columns: 1})
		return
	}
	err := error(nil)
	if h.views == nil {
		if h.views, err = h.build(h.emit); err != nil {
			h.views = nil
		} else {
			h.views.SetHUDKeys(h.hudKey)
			h.views.SetBusy(h.busy)
		}
	}
	if err == nil {
		err = h.views.Show(v)
	}
	if err != nil {
		slog.Warn("ui: a plugin's view can't be shown", "plugin", v.Plugin, "err", err)
		h.emit(core.ViewEvent{Plugin: v.Plugin, View: v.ID, Kind: core.ViewClosed, Columns: 1})
	}
}

// setHUDKeys follows the HUD asking for the keyboard and giving it back.
func (h *stageHost) setHUDKeys(on bool) {
	h.hudKey = on
	if h.views != nil {
		h.views.SetHUDKeys(on)
	}
}

// setState follows the turn: while fazai works its keystrokes are for the windows under a view.
func (h *stageHost) setState(s core.State) {
	h.busy = s == core.StateThinking || s == core.StateActing
	if h.views != nil {
		h.views.SetBusy(h.busy)
	}
}

func (h *stageHost) setReduced(on bool) {
	if h.views != nil {
		h.views.SetReduced(on)
	}
}

// applySettings follows the HUD's edge and the window theme.
func (h *stageHost) applySettings(s core.Settings) {
	if h.views != nil {
		h.views.SetEdge(hudEdge(s))
		if !s.AllowHTML {
			h.views.ClosePages()
		}
	}
	if h.look != nil {
		h.look.Choose(s.Theme)
	}
}

// start lets views be drawn, on the activated application.
func (h *stageHost) start(ctl core.Controller, s core.State) {
	h.mu.Lock()
	h.settings = ctl.Settings
	h.mu.Unlock()
	h.ready = true
	h.setState(s)
}

// close destroys the views at shutdown, before the capture coordinator goes.
func (h *stageHost) close() {
	h.ready = false
	if h.look != nil {
		h.look.Close()
		h.look = nil
	}
	if h.views != nil {
		h.views.Close()
		h.views = nil
	}
}

// Stage returns the stable core.Stage of this UI host. It can be used before Run.
func (a *App) Stage() core.Stage { return a.stage }

// gtkStage builds the real stage on the activated GTK application.
func (a *App) gtkStage(emit func(core.ViewEvent)) (viewStage, error) {
	s := a.ctl.Settings()
	var st *stage.Stage
	look := window.NewLook(gdk.DisplayGetDefault(), s.Theme, func(light bool) {
		if st != nil {
			st.SetLight(light)
		}
	})
	st, err := stage.New(stage.Options{
		App: a.gtkApp, Coord: a.surfaces.Coordinator(), Post: a.dispatch.Post,
		// A view maps over the HUD like a canvas does, so the same raise puts the HUD back on top.
		Mapped: func() { a.surfaces.host.canvasMapped(desktop.Output{}) },
		Covers: a.hud.SetCovered,
		Light:  look.Light(), Reduced: a.reduced, Edge: hudEdge(s),
	})
	if err != nil {
		look.Close()
		return nil, err // not a typed nil inside the interface
	}
	st.SetEvents(emit)
	a.stage.look = look
	return st, nil
}

// PostToView queues data behind every view shown before it.
func (h *stageHost) PostToView(plugin, id, data string) {
	if h.err != nil {
		return
	}
	h.post(func() {
		if h.views != nil {
			h.views.Post(plugin, id, data)
		}
	})
}

// HTMLStatus is "" when plugins' own pages can be drawn here, else why not.
func (h *stageHost) HTMLStatus() string {
	if h.err != nil {
		return h.err.Error()
	}
	return webview.Status()
}

// pageError says why v's own page can't be shown. The first page loads the library, which takes
// a moment here instead of on the GTK thread.
func (h *stageHost) pageError(v core.View) error {
	h.mu.Lock()
	settings := h.settings
	h.mu.Unlock()
	if settings == nil {
		return errors.New("fazai is still starting")
	}
	if !settings().AllowHTML {
		return errPagesOff
	}
	return h.loadPages()
}
