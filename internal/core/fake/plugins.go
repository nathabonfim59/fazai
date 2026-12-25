package fake

import (
	"errors"
	"slices"
	"sync"

	"github.com/nathabonfim59/fazai/internal/core"
)

// Plugins is a core.Plugins in memory: two that come with fazai, one installed and running, and
// one that is on but failed. Nothing it lists does anything.
type Plugins struct {
	mu   sync.Mutex
	list []core.PluginInfo
}

var _ core.Plugins = (*Plugins)(nil)

// NewPlugins returns the demo's plugins.
func NewPlugins() *Plugins {
	return &Plugins{list: []core.PluginInfo{
		{
			ID: "gallery", Name: "Gallery", Version: "1.0.0", BuiltIn: true, Enabled: true,
			Description: "Shows a folder of designs across the whole screen, so you can go through them without your hands.",
			Permissions: []string{"Read files in ~/Designs"},
			Tools:       []string{"gallery_show"},
			Phrases:     []string{"show my designs", "next", "back", "close"},
		},
		{
			ID: "steps", Name: "Steps", Version: "1.0.0", BuiltIn: true,
			Description: "Runs a list of steps you saved, without asking the agent each time.",
			Permissions: []string{"Run fazai's own tools for clicking and typing", "Remember your steps on this computer"},
			Tools:       []string{"steps_save", "steps_run"},
			Phrases:     []string{"run <name>", "save these steps as <name>"},
		},
		{
			ID: "clips", Name: "Clip maker", Version: "0.3.1", Author: "Ana Souza", Enabled: true,
			Description: "Makes short videos from a sentence and shows how far along they are.",
			Permissions: []string{"Reach api.example.com", "Use the setting “API key”", "Save files in ~/Videos/clips"},
			Tools:       []string{"clips_make"},
			Phrases:     []string{"make a clip of <text>"},
		},
		{
			ID: "timer", Name: "Timer", Version: "2.1.0", Author: "Leo", Enabled: true,
			Description: "Counts down in a corner of the screen.",
			Error:       "main.lua:12: attempt to call a nil value (global 'fazai.timer')",
			Phrases:     []string{"set a timer for <minutes> minutes"},
		},
	}}
}

// List returns a copy.
func (p *Plugins) List() []core.PluginInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.list)
}

// SetEnabled turns a plugin on or off.
func (p *Plugins) SetEnabled(id string, on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := p.index(id)
	if i < 0 {
		return errNoPlugin
	}
	p.list[i].Enabled = on
	return nil
}

// Remove deletes an installed plugin.
func (p *Plugins) Remove(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := p.index(id)
	switch {
	case i < 0:
		return errNoPlugin
	case p.list[i].BuiltIn:
		return errors.New("a plugin that comes with fazai can be turned off, not removed")
	}
	p.list = slices.Delete(p.list, i, i+1)
	return nil
}

var errNoPlugin = errors.New("no such plugin")

func (p *Plugins) index(id string) int {
	return slices.IndexFunc(p.list, func(i core.PluginInfo) bool { return i.ID == id })
}

// SetSetting implements core.Plugins.
func (p *Plugins) SetSetting(id, key string, value any) error { return errors.New("not yet") }

// SetFolder implements core.Plugins.
func (p *Plugins) SetFolder(id, path string, on, write bool) error { return errors.New("not yet") }
