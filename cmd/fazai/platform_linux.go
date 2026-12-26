//go:build linux

package main

import (
	"context"
	"os"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop/atspi"
	"github.com/nathabonfim59/fazai/internal/desktop/compositor"
	"github.com/nathabonfim59/fazai/internal/desktop/hyprland"
	"github.com/nathabonfim59/fazai/internal/desktop/wayland"
	"github.com/nathabonfim59/fazai/internal/health"
)

// preparePlatform readies the process before any window exists. Linux needs nothing.
func preparePlatform(daemonOptions) error { return nil }

// desktopBackends builds real Wayland screen and input, the windows of niri, sway or
// Hyprland, and AT-SPI. Nothing is opened here: the AT-SPI backend dials the accessibility bus on
// its first call, so a daemon without one still starts and elements fails in plain words.
func desktopBackends() backends {
	session := compositor.Find(os.Getenv)
	windows := session.Windows
	screen := &wayland.Screen{FocusedOutput: windows.FocusedOutput}
	if h, ok := windows.(*hyprland.Client); ok {
		screen.CheckCapture = h.CheckCapture
	}
	input := wayland.NewInput()
	// NewInput goes by NIRI_SOCKET, which another compositor started inside niri inherits.
	input.GlobalPointer = session.Name == "niri"
	return backends{Screen: screen, Input: input, Windows: windows, A11y: atspi.New(atspi.Config{Windows: windows})}
}

// desktopProbes checks the compositor protocols and the accessibility bus.
func desktopProbes() []health.Probe {
	return []health.Probe{
		health.WaylandProbe(health.WaylandOptions{Capabilities: wayland.ProbeCapabilities}),
		health.A11yProbe(dialA11y),
	}
}

// dialA11y connects to the accessibility bus and closes the connection at once.
func dialA11y(ctx context.Context) error {
	t, err := atspi.Dial(ctx)
	if err != nil {
		return err
	}
	return t.Close()
}

// platformSettings has nothing to change here.
func platformSettings(s core.Settings) core.Settings { return s }
