package winhud

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/shortcut"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/setup"
)

// setupWindow is the Setup page in a window like that of the plugins: the same controls, guards
// and keys on the same thread, with another page in it.
type setupWindow struct {
	*pluginsWindow
	page *setup.Pane // settings-thread state, nil before the first opening
}

// newSetupWindow makes the window behind the settings' Setup button. link opens a page in the
// user's browser and must not wait for it.
func newSetupWindow(on *settingsWindow, host pluginsHost, link func(url string)) *setupWindow {
	w := &setupWindow{}
	w.pluginsWindow = &pluginsWindow{on: on, host: host, title: copybook.SetupWindowTitle}
	w.newPane = func(_ func(fn func()) bool, changed func()) formPane {
		o := setup.PaneOptions{
			A11y: copybook.SetupCheckWinA11y, Guide: copybook.SetupWinGuide, GuideURL: copybook.SetupWinGuideURL,
			Link: link, Changed: changed,
		}
		if p := on.prompt; p != nil {
			o.Shortcuts, o.Retry = func() ([]string, []bool) { return p.keys.uses(shortcut.Windows) }, p.keys.retry
		}
		w.page = setup.NewPane(on.ctl, o)
		return w.page
	}
	return w
}

// follow hands the page the events it shows, from any goroutine.
func (w *setupWindow) follow(ev core.Event) {
	if ev.Kind != core.EvHealth && ev.Kind != core.EvSettings {
		return
	}
	w.on.post("show the setup", func() {
		if w.page != nil && w.hwnd != 0 {
			w.page.Apply(ev)
		}
	})
}

// addSetup gives the settings thread the Setup window. Call it before Run.
func (h *HUD) addSetup() {
	post := func(what string, fn func()) {
		if err := h.q.post(fn); err != nil {
			slog.Debug("winhud: setup window", "change", what, "err", err)
		}
	}
	h.prefs.setup = newSetupWindow(h.prefs, pluginsHost{
		present: func(hwnd uintptr) {
			post("show", func() {
				if h.presentWindow(&h.setupRef, &h.setupHWND, hwnd) {
					h.prefs.post("activate the setup", h.prefs.setup.activate)
				}
			})
		},
		dismiss: func() { post("close", func() { hideWindow(h.setupRef) }) },
		gate: func() (uint64, bool) {
			if h.ov == nil {
				return 0, false
			}
			return h.ov.menuGate()
		},
		guard: func(c *fileChooser) { c.drop() }, // no page of its opens one
	}, func(url string) {
		go func() {
			if err := openLink(url); err != nil {
				slog.Warn("winhud: open a page in the browser", "url", url, "err", err)
			}
		}()
	})
}

// openLink opens one of fazai's own pages in the user's browser, on a thread of its own: the shell
// may take its time and may use COM.
func openLink(url string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	u, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil || errors.Is(err, windows.Errno(sFalse)) {
		defer windows.CoUninitialize()
	}
	if err := windows.ShellExecute(0, verb, u, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("ShellExecute: %w", err)
	}
	return nil
}
