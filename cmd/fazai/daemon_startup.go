package main

import (
	"log/slog"

	"github.com/nathabonfim59/fazai/internal/autostart"
)

// showStartup gives the UI the system's way to start fazai at login. Without one its settings have
// no such switch. Call it before Run.
func showStartup(ui uiPart) {
	u, ok := ui.(interface{ SetStartup(autostart.Host) })
	if !ok {
		return
	}
	h, err := autostart.System()
	if err != nil {
		slog.Warn("fazai can't be started at login from here", "err", err)
		return
	}
	u.SetStartup(h)
}
