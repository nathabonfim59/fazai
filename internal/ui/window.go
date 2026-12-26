//go:build linux

package ui

import (
	"log/slog"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/inputgroup"
	"github.com/nathabonfim59/fazai/internal/ui/conversations"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
	"github.com/nathabonfim59/fazai/internal/ui/settings"
	"github.com/nathabonfim59/fazai/internal/ui/setup"
	"github.com/nathabonfim59/fazai/internal/ui/window"
)

// mainWindow is the subset of *window.Window the host drives, always on the GTK main thread.
type mainWindow interface {
	Present()
	OpenSetup()
	OpenSettings()
	Apply(core.Event)
	Close()
}

// windowHooks are the host's answers to what the window's pages ask of it, called on the GTK
// main thread. applied runs once per successful settings save with exactly the saved
// settings; openSetup shows the Setup page in the same window.
type windowHooks struct {
	applied   func(core.Settings)
	openSetup func()
}

// windowFactory builds the main window on the GTK main thread, the first time it is shown.
// The window builds its pages lazily from ctl.
type windowFactory func(ctl core.Controller, hooks windowHooks) (mainWindow, error)

var _ mainWindow = (*window.Window)(nil)

// gtkWindow builds the real window on the GTK application the main loop activated. Each page
// is built the first time it is shown, with the controller and the main-loop dispatch, which
// drops its work after shutdown.
func (a *App) gtkWindow(ctl core.Controller, hooks windowHooks) (mainWindow, error) {
	post := a.dispatch.Post
	var pluginsPage window.Factory
	if a.plugins != nil {
		pluginsPage = func() window.Page { return plugins.New(a.plugins, post, a.choosePaths) }
	}
	w, err := window.New(a.gtkApp, a.surfaces.Coordinator(), window.Factories{
		Conversations: func() window.Page { return conversations.New(ctl, post) },
		Settings: func() window.Page {
			p := settings.New(ctl, post, hooks.applied, hooks.openSetup, a.stage.HTMLStatus, a.voices)
			if a.startup != nil {
				p.ShowStartup(a.startup)
			}
			return p
		},
		Plugins: pluginsPage,
		Setup: func() window.Page {
			p := setup.New(ctl, post)
			p.OfferGroup(inputGroup{inputgroup.System()})
			return p
		},
		Version: a.version,
		Agent:   func() string { return copybook.Text(copybook.AgentName(ctl.Settings().Agent)) },
		Theme:   func() core.Theme { return ctl.Settings().Theme },
	})
	if err != nil {
		return nil, err // not a typed nil inside the interface
	}
	return w, nil
}

// presentWindow is Show("window") on the GTK main thread, and presentSettings Show("settings").
func (a *App) presentWindow() {
	if a.haveWindow() {
		a.win.Present()
	}
}

func (a *App) presentSettings() {
	if a.haveWindow() {
		a.win.OpenSettings()
	}
}

// haveWindow builds the window on first use. Before activation and after shutdown there is no
// controller and no window. One that fails to build is retried on the next show.
func (a *App) haveWindow() bool {
	if a.ctl == nil {
		return false
	}
	if a.win == nil {
		w, err := a.windows(a.ctl, windowHooks{applied: a.applySettings, openSetup: a.openSetup})
		if err != nil {
			slog.Warn("ui: main window unavailable", "err", err)
			return false
		}
		a.win = w
	}
	return true
}

// openSetup shows the Setup page in the window that asked for it; it never builds a window.
func (a *App) openSetup() {
	if a.ctl == nil || a.win == nil {
		return
	}
	a.win.OpenSetup()
}

// applySettings carries a settings snapshot to the HUD and the overlay on the GTK main
// thread. Successful saves and EvSettings echoes share it, and settingsSync applies only
// effective changes so the local echo cannot move, clear or redraw anything twice. The
// Yolo change itself is painted by the EvSettings flush every successful save publishes;
// adding another refresh here would defeat that coalescing. Capture hiding does not depend
// on any of these values.
func (a *App) applySettings(s core.Settings) {
	if a.ctl == nil || a.model == nil || a.hud == nil {
		return
	}
	a.stage.applySettings(s)
	change := a.settings.apply(s)
	if change.edgeChanged {
		a.hud.SetEdge(change.edge)
	}
	if change.overlayChanged {
		a.surfaces.SetShowOverlay(change.overlay)
	}
	if change.yoloChanged {
		a.model.SetYolo(change.yolo)
		if a.tray != nil {
			a.tray.setYolo(change.yolo)
		}
	}
}

// hudEdge is the HUD edge for s; an unset edge is the default one.
func hudEdge(s core.Settings) core.HUDEdge {
	if s.HUDEdge == "" {
		return core.DefaultSettings().HUDEdge
	}
	return s.HUDEdge
}

// windowEvent reports whether the window's pages receive events of kind. They show saved
// history, settings and health, never the microphone level, live words or the streamed
// reply, so those frequent events would only wake the window.
func windowEvent(kind core.EventKind) bool {
	switch kind {
	case core.EvLevel, core.EvPartial, core.EvAssistantDelta:
		return false
	}
	return true
}
