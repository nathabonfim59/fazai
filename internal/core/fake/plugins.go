package fake

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/nathabonfim59/fazai/internal/core"
)

// Plugins is a core.Plugins in memory: two that come with fazai, one installed and running, and
// one that is on but failed. The gallery has folders and the clip maker every type of setting.
// Nothing it lists does anything.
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
			Folders: []core.PluginFolder{
				{Path: "~/Designs", On: true},
				{Path: "~/Exports", On: true, Write: true},
				{Path: "~/Pictures/Photos", On: true, Added: true},
			},
			TakesFolders: true,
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
			Settings: []core.PluginSetting{
				{Key: "sound", Type: core.SettingToggle, Label: "Sound", Hint: "Adds music that fits the clip.", Value: true, Default: true},
				{Key: "seconds", Type: core.SettingNumber, Label: "Length", Value: 8.0, Default: 8.0, Min: bound(1), Max: bound(60), Step: 1, Unit: "s"},
				{Key: "quality", Type: core.SettingSlider, Label: "Quality", Hint: "More takes longer.", Value: 85.0, Default: 70.0, Min: bound(10), Max: bound(100), Step: 5, Unit: "%"},
				{Key: "sign", Type: core.SettingText, Label: "Signature", Hint: "Shown in the last second.", Value: "", Default: ""},
				{Key: "shape", Type: core.SettingChoice, Label: "Shape", Value: "wide", Default: "wide", Choices: []core.PluginChoice{
					{Value: "wide", Label: "Wide"}, {Value: "tall", Label: "Tall"}, {Value: "square", Label: "Square"}}},
				{Key: "style", Type: core.SettingChoice, Label: "Style", Value: "film", Default: "film", Choices: []core.PluginChoice{
					{Value: "film", Label: "Like a film"}, {Value: "paper", Label: "Cut out of paper"}, {Value: "pencil", Label: "Drawn with a pencil"},
					{Value: "clay", Label: "Made of clay"}, {Value: "pixels", Label: "Large pixels, like a game from the eighties"}}},
				{Key: "photos", Type: core.SettingPaths, Access: core.PathRead, Label: "Photos to use", Hint: "Clips can show what is in them.",
					Value: []string{"~/Pictures/Photos", "/srv/shared/photographs/2026/summer-in-the-mountains/with-everyone/selected"}, Default: []string{}},
				{Key: "music", Type: core.SettingPaths, Access: core.PathRead, Label: "Music to use", Value: slices.Clone(music), Default: slices.Clone(music),
					Missing: slices.Clone(absent)},
				{Key: "drafts", Type: core.SettingPaths, Access: core.PathWrite, Files: true, Label: "Draft lists",
					Value: []string{}, Default: []string{}},
			},
		},
		{
			ID: "timer", Name: "Timer", Version: "2.1.0", Author: "Leo", Enabled: true,
			Description: "Counts down in a corner of the screen.",
			Error:       "main.lua:12: attempt to call a nil value (global 'fazai.timer')",
			Phrases:     []string{"set a timer for <minutes> minutes"},
		},
	}}
}

func bound(v float64) *float64 { return &v }

// List returns a copy.
func (p *Plugins) List() []core.PluginInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := slices.Clone(p.list)
	for i := range list {
		list[i].Folders = slices.Clone(list[i].Folders)
		list[i].Settings = slices.Clone(list[i].Settings)
		for j := range list[i].Settings {
			s := &list[i].Settings[j]
			s.Value, s.Default = own(s.Value), own(s.Default)
		}
	}
	return list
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

// absent are the paths that aren't on the demo's computer, and music a list with them and more
// others than a page wants to show.
var (
	absent = []string{"~/Musik", "~/Musique", "~/Música", "~/Musica"}
	music  = []string{"~/Music", "~/Musik", "~/Musique", "~/Música", "~/Musica", "~/Music/Piano", "~/Music/Strings",
		"~/Music/Field recordings", "~/Music/Choir", "~/Music/Drums", "~/Music/Tape loops", "/srv/shared/music"}
)

// SetSetting keeps value when it fits the setting; nil goes back to the default.
func (p *Plugins) SetSetting(id, key string, value any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := p.index(id)
	if i < 0 {
		return errNoPlugin
	}
	for j := range p.list[i].Settings {
		s := &p.list[i].Settings[j]
		if s.Key != key {
			continue
		}
		if value == nil {
			value = s.Default
		}
		if err := check(s, value); err != nil {
			return err
		}
		s.Value = own(value)
		if paths, ok := s.Value.([]string); ok {
			s.Missing = slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return !slices.Contains(absent, p) })
		}
		return nil
	}
	return errors.New("the plugin has no such setting")
}

// own copies a list, which its giver may change later.
func own(value any) any {
	if paths, ok := value.([]string); ok {
		return slices.Clone(paths)
	}
	return value
}

func check(s *core.PluginSetting, value any) error {
	switch v := value.(type) {
	case bool:
		if s.Type == core.SettingToggle {
			return nil
		}
	case float64:
		if s.Type != core.SettingNumber && s.Type != core.SettingSlider {
			break
		}
		if s.Min != nil && v < *s.Min {
			return fmt.Errorf("%s can't be less than %v", s.Label, *s.Min)
		}
		if s.Max != nil && v > *s.Max {
			return fmt.Errorf("%s can't be more than %v", s.Label, *s.Max)
		}
		return nil
	case string:
		if s.Type == core.SettingText || slices.ContainsFunc(s.Choices, func(c core.PluginChoice) bool { return c.Value == v }) {
			return nil
		}
	case []string:
		if s.Type != core.SettingPaths {
			break
		}
		for _, path := range v {
			if err := checkPath(path); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("%s can't be %v", s.Label, value)
}

func checkPath(path string) error {
	switch {
	case !filepath.IsAbs(path) && !strings.HasPrefix(path, "/") && !strings.HasPrefix(filepath.ToSlash(path), "~/"):
		return errors.New("write the whole path, such as ~/Pictures")
	case strings.Contains(filepath.ToSlash(path)+"/", "/.ssh/"):
		return fmt.Errorf("%s keeps keys, so no plugin may use it", path)
	}
	return nil
}

// SetFolder switches a folder the plugin asks for, or adds and removes one of the user's.
func (p *Plugins) SetFolder(id, path string, on, write bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := p.index(id)
	if i < 0 {
		return errNoPlugin
	}
	info := &p.list[i]
	j := slices.IndexFunc(info.Folders, func(f core.PluginFolder) bool { return f.Path == path })
	switch {
	case j >= 0 && !info.Folders[j].Added:
		info.Folders[j].On = on
		return nil
	case j >= 0 && !on:
		info.Folders = slices.Delete(info.Folders, j, j+1)
		return nil
	case j >= 0:
		return fmt.Errorf("%s is already there", path)
	case !on:
		return errors.New("the plugin has no such folder")
	case !info.TakesFolders:
		return errors.New("this plugin takes no folders")
	}
	if err := checkPath(path); err != nil {
		return err
	}
	info.Folders = append(info.Folders, core.PluginFolder{Path: path, On: true, Write: write, Added: true})
	return nil
}
