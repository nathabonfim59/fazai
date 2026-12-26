//go:build linux

package main

import (
	"github.com/nathabonfim59/fazai/internal/autostart"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/ui"
)

// Part B (UI lead) owns this file: build the GTK UI here.

func newUI(o daemonOptions) uiPart {
	opts := []ui.Option{ui.WithVersion(version)}
	if o.Demo {
		opts = append(opts, ui.WithPlugins(fake.NewPlugins()), ui.WithVoice(fake.NewVoice()), ui.WithStartup(&autostart.Fake{}))
	}
	return ui.NewApp(opts...)
}
