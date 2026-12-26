//go:build windows

package main

import (
	"github.com/nathabonfim59/fazai/internal/autostart"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/ui/winhud"
)

// newUI is the native Windows HUD: the layered capsule with its overlay guards, the tray icon
// the prompt, and the settings, Setup and plugins windows. There is no GTK main window or history
// on Windows; `--headless` still runs without any UI.
func newUI(o daemonOptions) uiPart {
	h := winhud.New()
	if o.Demo {
		h.SetPlugins(fake.NewPlugins())
		h.SetVoice(fake.NewVoice())
		h.SetStartup(&autostart.Fake{})
	}
	return h
}
