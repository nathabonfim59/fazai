//go:build windows

package winhud

import (
	"log/slog"

	"github.com/nathabonfim59/fazai/internal/core"
)

// The HUD thread's side of the settings window: the overlay owns its visibility, as it does
// for every fazai surface, so no capture shows it and no injected input reaches it.

// settingsHost connects the settings thread to the HUD. Every func only posts or reads.
func (h *HUD) settingsHost() settingsHost {
	post := func(what string, fn func()) {
		if err := h.q.post(fn); err != nil {
			slog.Debug("winhud: settings window", "change", what, "err", err)
		}
	}
	return settingsHost{
		present: func(hwnd uintptr) { post("show", func() { h.presentSettings(hwnd) }) },
		dismiss: func() { post("close", h.dismissSettings) },
		guarded: func() bool { return h.ov == nil || h.ov.pointerHeld() },
		html:    func() string { return h.views.HTMLStatus() },
		// The HUD edge and the overlay follow a save at once, as on Linux.
		applied: func(s core.Settings) {
			post("apply", func() {
				if h.loop != nil {
					h.loop.applySettings(s)
					h.loop.dirty = true
				}
			})
		},
	}
}

// presentSettings registers the window before its first show and brings it up, or forward.
// UI thread.
func (h *HUD) presentSettings(hwnd uintptr) {
	if h.presentWindow(&h.prefsRef, &h.prefsHWND, hwnd) {
		h.prefs.post("activate", h.prefs.activate)
	}
}

// presentWindow is presentSettings for either window of the settings thread; ref and known are
// its place among the guarded surfaces.
func (h *HUD) presentWindow(ref **surfaceRef, known *uintptr, hwnd uintptr) bool {
	if *ref == nil || *known != hwnd {
		r, err := h.ov.register(roleWindow, settingsSurface{hwnd})
		if err != nil {
			slog.Warn("winhud: guard a settings window", "err", err)
			return false
		}
		*ref, *known = r, hwnd
	}
	if err := (*ref).setIntended(true); err != nil {
		slog.Warn("winhud: show a settings window", "err", err)
		return false
	}
	return true
}

// addPlugins gives the settings thread a plugins window. Call it before Run.
func (h *HUD) addPlugins(p core.Plugins) {
	post := func(what string, fn func()) {
		if err := h.q.post(fn); err != nil {
			slog.Debug("winhud: plugins window", "change", what, "err", err)
		}
	}
	h.prefs.plugs = newPluginsWindow(h.prefs, p, pluginsHost{
		present: func(hwnd uintptr) {
			post("show", func() {
				if h.presentWindow(&h.plugsRef, &h.plugsHWND, hwnd) {
					h.prefs.post("activate the plugins", h.prefs.plugs.activate)
				}
			})
		},
		dismiss: func() { post("close", func() { hideWindow(h.plugsRef) }) },
		gate: func() (uint64, bool) {
			if h.ov == nil {
				return 0, false
			}
			return h.ov.menuGate()
		},
		guard: func(c *fileChooser) {
			if err := h.q.post(func() { h.guardChooser(c) }); err != nil {
				c.drop()
			}
		},
	})
}

// addConvs gives the settings thread a conversations window.
func (h *HUD) addConvs() {
	post := func(what string, fn func()) {
		if err := h.q.post(fn); err != nil {
			slog.Debug("winhud: conversations window", "change", what, "err", err)
		}
	}
	h.prefs.convs = newConvsWindow(h.prefs, convsHost{
		present: func(hwnd uintptr) {
			post("show", func() {
				if h.presentWindow(&h.convsRef, &h.convsHWND, hwnd) {
					h.prefs.post("activate the conversations", h.prefs.convs.activate)
				}
			})
		},
		dismiss: func() { post("close", func() { hideWindow(h.convsRef) }) },
	})
}

// dismissSettings hides the window; its drafts stay for the next open. UI thread.
func (h *HUD) dismissSettings() { hideWindow(h.prefsRef) }

func hideWindow(ref *surfaceRef) {
	if ref == nil {
		return
	}
	if err := ref.setIntended(false); err != nil {
		slog.Warn("winhud: close a settings window", "err", err)
	}
}

func (h *HUD) releaseSettings() {
	for _, ref := range []**surfaceRef{&h.prefsRef, &h.plugsRef, &h.convsRef, &h.setupRef, &h.promptRef} {
		if *ref != nil {
			if err := (*ref).unregister(); err != nil {
				slog.Debug("winhud: release a settings window", "err", err)
			}
			*ref = nil
		}
	}
}
