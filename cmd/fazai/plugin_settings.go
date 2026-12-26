package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/plugin"
)

const resetFlag = "--reset"

// settings shows a plugin's settings or changes one. A list of folders or files takes add and
// remove, since typing all of it again invites mistakes.
func (c *pluginCmd) settings(args []string) error {
	return c.with(func(a plugin.Admin) error {
		id := args[0]
		i, err := a.Get(c.ctx, id)
		if err != nil {
			return err
		}
		if len(args) == 1 {
			if len(i.Settings) == 0 {
				c.printf("%s has no settings.\n", i.Name)
			}
			for _, s := range i.Settings {
				c.setting(s)
			}
			return nil
		}
		find := func() (core.PluginSetting, error) {
			at := slices.IndexFunc(i.Settings, func(s core.PluginSetting) bool { return s.Key == args[1] })
			if at < 0 {
				keys := make([]string, len(i.Settings))
				for n, s := range i.Settings {
					keys[n] = s.Key
				}
				return core.PluginSetting{}, fmt.Errorf("%s has no setting %q; it has %s", i.Name, args[1], cmpOr(strings.Join(keys, ", "), "none"))
			}
			return i.Settings[at], nil
		}
		s, err := find()
		if err != nil {
			return err
		}
		if len(args) > 2 {
			var value any // nil for the default
			switch {
			case len(args) == 3 && args[2] == resetFlag:
			case s.Type == core.SettingPaths && len(args) == 4:
				path, err := typedPath(args[3])
				if err != nil {
					return err
				}
				value, err = plugin.ParseSetting(s, args[2]+" "+path)
				if err != nil {
					return err
				}
			default:
				if value, err = plugin.ParseSetting(s, strings.Join(args[2:], " ")); err != nil {
					return err
				}
			}
			if err := a.SetSetting(c.ctx, id, s.Key, value); err != nil {
				return err
			}
			if i, err = a.Get(c.ctx, id); err != nil {
				return err
			}
			if s, err = find(); err != nil {
				return err
			}
		}
		c.setting(s)
		return nil
	})
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// setting prints one setting: its key and value, and then what it is.
func (c *pluginCmd) setting(s core.PluginSetting) {
	if list, ok := plugin.PathValue(s.Value); ok {
		c.printf("%s:\n", s.Key)
		for _, p := range list {
			c.printf("  %s\n", p)
		}
		if len(list) == 0 {
			c.printf("  (none)\n")
		}
	} else {
		value := plugin.FormatSetting(s.Value)
		if s.Type == core.SettingText {
			value = strconv.Quote(value)
		}
		c.printf("%s = %s\n", s.Key, strings.TrimSpace(value+" "+s.Unit))
	}
	about := s.Label
	switch show := func(f *float64) string { return plugin.FormatSetting(*f) }; {
	case s.Type == core.SettingToggle:
		about += ": on or off"
	case s.Min != nil && s.Max != nil:
		about += ": " + show(s.Min) + " to " + show(s.Max)
	case s.Min != nil:
		about += ": " + show(s.Min) + " or more"
	case s.Max != nil:
		about += ": " + show(s.Max) + " or less"
	case s.Type == core.SettingChoice:
		names := make([]string, len(s.Choices))
		for i, ch := range s.Choices {
			if names[i] = ch.Value; ch.Label != ch.Value {
				names[i] += " (" + ch.Label + ")"
			}
		}
		about += ": " + strings.Join(names, ", ")
	case s.Access == core.PathRead:
		about += ": it may read these"
	case s.Access == core.PathWrite:
		about += ": it may read, change and delete these"
	}
	c.printf("    %s\n", about)
	if s.Hint != "" {
		c.printf("    %s\n", s.Hint)
	}
}

// typedPath is a path from the command line as fazai shows it: full, with ~ for the home folder,
// which the shell may have replaced.
func typedPath(p string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if rest, ok := strings.CutPrefix(filepath.FromSlash(p), "~"+string(filepath.Separator)); ok {
		p = filepath.Join(home, rest)
	}
	if p, err = filepath.Abs(p); err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(home, p); err == nil && rel != "." && filepath.IsLocal(rel) {
		return "~" + string(filepath.Separator) + rel, nil
	}
	return p, nil
}

// folder shows a plugin's folders, or switches one on or off.
func (c *pluginCmd) folder(args []string, write bool) error {
	return c.with(func(a plugin.Admin) error {
		id := args[0]
		i, err := a.Get(c.ctx, id)
		if err != nil {
			return err
		}
		if len(args) > 1 {
			if len(args) != 3 || !slices.Contains([]string{"on", "off", "add", "remove"}, args[1]) {
				return fmt.Errorf("say plugin folder %s on, off, add or remove, and the folder", id)
			}
			on := args[1] == "on" || args[1] == "add"
			if write && !on {
				return errors.New("--write goes with add; remove takes back everything")
			}
			path, err := typedPath(args[2])
			if err != nil {
				return err
			}
			at := slices.IndexFunc(i.Folders, func(f core.PluginFolder) bool { return f.Path == path })
			if at >= 0 && !i.Folders[at].Added {
				write = write || on && i.Folders[at].Write // back to what the plugin asks for
			}
			if err := a.SetFolder(c.ctx, id, path, on, write); err != nil {
				return err
			}
			if i, err = a.Get(c.ctx, id); err != nil {
				return err
			}
		}
		if len(i.Folders) == 0 {
			c.printf("%s has no folders of its own.\n", i.Name)
		}
		for _, f := range i.Folders {
			state := "on "
			if !f.On {
				state = "off"
			}
			var notes []string
			if f.Write {
				notes = append(notes, "read, change and delete")
			}
			if f.Added {
				notes = append(notes, "added by you")
			}
			line := state + "  " + f.Path
			if len(notes) > 0 {
				line += "  (" + strings.Join(notes, "; ") + ")"
			}
			c.printf("%s\n", line)
		}
		for _, s := range i.Settings {
			if s.Type == core.SettingPaths && s.Access != core.PathNone {
				c.printf("Also what is in its setting “%s”: fazai plugin settings %s %s\n", s.Label, id, s.Key)
			}
		}
		return nil
	})
}
