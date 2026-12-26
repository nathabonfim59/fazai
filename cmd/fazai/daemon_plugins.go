package main

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/orchestrator"
	"github.com/nathabonfim59/fazai/internal/plugin"
	"github.com/nathabonfim59/fazai/plugins"
)

// daemonPlugins is what the daemon gives the plugin host; buildCore adds the controller's part.
func daemonPlugins(stage core.Stage) *plugin.Options {
	return &plugin.Options{BuiltIn: plugins.FS, Stage: stage}
}

// newPlugins builds the plugin host for a controller that doesn't exist yet: ctl is filled in
// before the host starts. fazai works without plugins, so a failure is only logged.
func newPlugins(life context.Context, opt *plugin.Options, ctl *atomic.Pointer[orchestrator.Controller]) *plugin.Manager {
	if opt == nil {
		return nil
	}
	o := *opt
	o.Notify = func(text string) {
		if c := ctl.Load(); c != nil {
			c.Notice(text)
		}
	}
	o.Ask = func(text string) bool {
		c := ctl.Load()
		return c != nil && c.SubmitIfIdle(text)
	}
	o.Outside = func(out plugin.Outside) {
		if c := ctl.Load(); c != nil {
			askOutside(life, c, out, askRetry)
		}
	}
	o.AllowHTML = func() bool {
		c := ctl.Load()
		return c != nil && c.Settings().AllowHTML
	}
	o.Language = func() string {
		if c := ctl.Load(); c != nil {
			return c.Settings().Language
		}
		return ""
	}
	m, err := plugin.New(o)
	if err != nil {
		slog.Error("plugins are off", "err", err)
		return nil
	}
	return m
}

// runPlugins starts the plugins and hands them the controller's events until ctx ends.
func (c *daemonCore) runPlugins(ctx context.Context) {
	events, stop := c.ctl.Subscribe()
	defer stop()
	// Loading may take a moment and a plugin may already notify, so events are read meanwhile.
	go func() {
		if err := c.plugins.Start(ctx); err != nil {
			slog.Error("some plugins couldn't be read", "err", err)
			c.ctl.Notice("Some plugins couldn't be read; see “fazai plugin list”")
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			c.plugins.HandleEvent(ev)
		}
	}
}

// Plugins is the plugin host for the UI, or nil when there is none.
func (c *daemonCore) Plugins() core.Plugins {
	if c.plugins == nil {
		return nil
	}
	return c.plugins
}

// stageOf returns where ui draws plugin views, or nil on a system without them.
func stageOf(ui uiPart) core.Stage {
	if s, ok := ui.(interface{ Stage() core.Stage }); ok {
		return s.Stage()
	}
	return nil
}

// showPlugins gives the UI the plugins for its settings, when both have them. Call it before Run.
func showPlugins(ui uiPart, c corePart) {
	u, ok := ui.(interface{ SetPlugins(core.Plugins) })
	if !ok {
		return
	}
	if p, ok := c.(interface{ Plugins() core.Plugins }); ok && p.Plugins() != nil {
		u.SetPlugins(p.Plugins())
	}
}
