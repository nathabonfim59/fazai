package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/lua"
)

// Settings a plugin declares in plugin.json and the user changes. The values are kept with the
// user's other choices, not in the plugin's store, and the plugin only reads them. A setting of
// type paths is more than a value: what is in it is what the plugin may use, see access.go.

const (
	maxSettings       = 24
	maxSettingChoices = 20
	maxSettingText    = 500 // characters
	maxPaths          = 50
	maxNumber         = 1e15 // beyond it steps of 1 are lost
)

var settingKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// Setting is one entry of "settings" in plugin.json.
type Setting struct {
	Key     string                 `json:"key"`
	Type    core.PluginSettingType `json:"type"`
	Label   string                 `json:"label"`
	Hint    string                 `json:"hint,omitempty"`
	Default json.RawMessage        `json:"default,omitempty"`
	Min     *float64               `json:"min,omitempty"`
	Max     *float64               `json:"max,omitempty"`
	Step    *float64               `json:"step,omitempty"`
	Unit    string                 `json:"unit,omitempty"`
	Choices []Choice               `json:"choices,omitempty"`
	Access  core.PathAccess        `json:"access,omitempty"`
	Files   bool                   `json:"files,omitempty"`

	def any // Default as a value, set by check
}

// Choice is one answer to a setting of type choice. Without a label the value is shown.
type Choice struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

// settingFields are those a type has besides key, type, label, hint and default.
var settingFields = map[core.PluginSettingType][]string{
	core.SettingToggle: nil,
	core.SettingNumber: {"min", "max", "step", "unit"},
	core.SettingSlider: {"min", "max", "step", "unit"},
	core.SettingText:   nil,
	core.SettingChoice: {"choices"},
	core.SettingPaths:  {"access", "files"},
}

// UnmarshalJSON reads and checks one setting, so that every mistake is told with its key.
func (s *Setting) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return errors.New(`"settings" must be a list of { "key": …, "type": …, "label": … }`)
	}
	var name string
	_ = json.Unmarshal(fields["key"], &name)
	fail := func(err error) error {
		return fmt.Errorf("the setting %q: %s", clip(cleanLine(name, 200), 40), strings.TrimPrefix(err.Error(), "json: "))
	}
	type plain Setting
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode((*plain)(s)); err != nil {
		return fail(err)
	}
	if err := s.check(fields); err != nil {
		return fail(err)
	}
	return nil
}

func (s *Setting) check(fields map[string]json.RawMessage) error {
	if !settingKey.MatchString(s.Key) {
		return errors.New("the key must be 1 to 32 of a-z, 0-9 and _, starting with a letter")
	}
	own, ok := settingFields[s.Type]
	if !ok {
		return fmt.Errorf("the type must be toggle, number, slider, text, choice or paths, not %q", clip(string(s.Type), 40))
	}
	for f, v := range fields {
		if !slices.Contains([]string{"key", "type", "label", "hint", "default"}, f) && !slices.Contains(own, f) {
			return fmt.Errorf("a %s has no %q", s.Type, f)
		}
		if string(v) == "null" {
			return fmt.Errorf("%q is null; leave it out instead", f)
		}
	}
	if err := errors.Join(checkText("label", s.Label, 60, true), checkText("hint", s.Hint, 200, false), checkText("unit", s.Unit, 12, false)); err != nil {
		return err
	}
	switch s.Type {
	case core.SettingNumber, core.SettingSlider:
		if err := s.checkRange(); err != nil {
			return err
		}
	case core.SettingChoice:
		if len(s.Choices) < 2 || len(s.Choices) > maxSettingChoices {
			return fmt.Errorf("a choice needs 2 to %d choices", maxSettingChoices)
		}
		seen := map[string]bool{}
		for i := range s.Choices {
			c := &s.Choices[i]
			if err := errors.Join(checkText("value", c.Value, 64, true), checkText("label", c.Label, 60, false)); err != nil {
				return fmt.Errorf("choice %d: %w", i+1, err)
			}
			if seen[c.Value] {
				return fmt.Errorf("the choice %q is there twice", c.Value)
			}
			seen[c.Value] = true
			c.Label = cmpOr(c.Label, c.Value)
		}
	case core.SettingPaths:
		if s.Access == "" && fields["access"] == nil {
			s.Access = core.PathRead
		}
		if !slices.Contains(accessOrder, s.Access) {
			return errors.New(`access must be "read", "write" or "none"`)
		}
	}
	return s.checkDefault()
}

func (s *Setting) checkRange() error {
	one := 1.0
	if s.Step == nil {
		s.Step = &one
	}
	for _, p := range []*float64{s.Min, s.Max, s.Step} {
		if p != nil && !(math.Abs(*p) <= maxNumber) {
			return errors.New("min, max and step can't be that large")
		}
	}
	switch {
	case *s.Step <= 0:
		return errors.New("step must be above 0")
	case s.Type == core.SettingSlider && (s.Min == nil || s.Max == nil):
		return errors.New("a slider needs min and max")
	case s.Min != nil && s.Max != nil && *s.Min >= *s.Max:
		return errors.New("min must be below max")
	case s.Min != nil && s.Max != nil && *s.Step > *s.Max-*s.Min:
		return errors.New("step is larger than the way from min to max")
	}
	return nil
}

func (s *Setting) checkDefault() error {
	if s.Default == nil {
		switch s.Type {
		case core.SettingToggle:
			s.def = false
		case core.SettingText:
			s.def = ""
		case core.SettingPaths:
			s.def = []string{}
		default:
			return errors.New("default is missing")
		}
		return nil
	}
	var v any
	if err := json.Unmarshal(s.Default, &v); err != nil {
		return fmt.Errorf("default: %w", err)
	}
	if s.Type != core.SettingPaths {
		var err error
		if s.def, err = s.value(v); err != nil {
			return fmt.Errorf("default: %w", err)
		}
		return nil
	}
	list, ok := PathValue(v)
	if !ok {
		return errors.New("default: it must be a list of paths")
	}
	if len(list) > maxPaths {
		return fmt.Errorf("default: more than %d paths", maxPaths)
	}
	for i, p := range list {
		if strings.TrimSpace(p) != p || !plainText(p) || utf8.RuneCountInString(p) > maxPermission {
			return fmt.Errorf("default: %q is too long or has spaces or invisible characters around it", clip(cleanLine(p, 200), 60))
		}
		if err := checkFolder(p); err != nil {
			return fmt.Errorf("default: %q %w", p, err)
		}
		if slices.Contains(list[:i], p) {
			return fmt.Errorf("default: %q is listed twice", p)
		}
	}
	s.def = list
	return nil
}

// checkSettings checks what concerns more than one setting.
func (m *Manifest) checkSettings() error {
	if len(m.Settings) > maxSettings {
		return fmt.Errorf("%d settings, at most %d are allowed", len(m.Settings), maxSettings)
	}
	seen := map[string]bool{}
	total := len(m.Permissions.keys())
	for _, s := range m.Settings {
		if seen[s.Key] {
			return fmt.Errorf("the setting %q is declared twice", s.Key)
		}
		seen[s.Key] = true
		if s.Type != core.SettingPaths || s.Access == core.PathNone {
			continue
		}
		for _, p := range s.def.([]string) {
			// In both places taking it out of the list would not take it away.
			if slices.Contains(m.Permissions.Read, p) || slices.Contains(m.Permissions.Write, p) {
				return fmt.Errorf("the setting %q: %q is in permissions too; the setting alone is enough", s.Key, p)
			}
			total++
		}
	}
	if total > maxPermissions {
		return fmt.Errorf("permissions and default paths: %d entries, at most %d are allowed", total, maxPermissions)
	}
	return nil
}

// value checks a value of any type but paths and returns it as core.PluginSetting has it. The
// error continues "the value".
func (s *Setting) value(v any) (any, error) {
	switch s.Type {
	case core.SettingToggle:
		if b, ok := v.(bool); ok {
			return b, nil
		}
		return nil, errors.New("it must be true or false")
	case core.SettingNumber, core.SettingSlider:
		switch n := v.(type) {
		case float64:
			return s.number(n)
		case int:
			return s.number(float64(n))
		case int64:
			return s.number(float64(n))
		}
		return nil, errors.New("it must be a number")
	case core.SettingText:
		t, ok := v.(string)
		switch {
		case !ok:
			return nil, errors.New("it must be text")
		case utf8.RuneCountInString(t) > maxSettingText:
			return nil, fmt.Errorf("it is longer than %d characters", maxSettingText)
		case !plainText(t):
			return nil, errors.New("it must be one line, without characters that can't be shown")
		}
		return t, nil
	case core.SettingChoice:
		t, ok := v.(string)
		if ok && slices.ContainsFunc(s.Choices, func(c Choice) bool { return c.Value == t }) {
			return t, nil
		}
		names := make([]string, len(s.Choices))
		for i, c := range s.Choices {
			names[i] = c.Value
		}
		return nil, fmt.Errorf("it must be one of %s", strings.Join(names, ", "))
	}
	return nil, errors.New("it can't be changed")
}

// number takes n to its step, since what a slider sends is rarely exact.
func (s *Setting) number(n float64) (float64, error) {
	show := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	switch {
	case !(math.Abs(n) <= maxNumber):
		return 0, errors.New("the number is too large")
	case s.Min != nil && s.Max != nil && (n < *s.Min || n > *s.Max):
		return 0, fmt.Errorf("it goes from %s to %s", show(*s.Min), show(*s.Max))
	case s.Min != nil && n < *s.Min:
		return 0, fmt.Errorf("it must be %s or more", show(*s.Min))
	case s.Max != nil && n > *s.Max:
		return 0, fmt.Errorf("it must be %s or less", show(*s.Max))
	case s.Max != nil && n == *s.Max:
		return n, nil
	}
	from := 0.0
	if s.Min != nil {
		from = *s.Min
	}
	steps := math.Round((n - from) / *s.Step)
	near := from + steps**s.Step
	if math.Abs(near-n) > *s.Step*1e-6 {
		return 0, fmt.Errorf("it goes in steps of %s", show(*s.Step))
	}
	near, err := strconv.ParseFloat(strconv.FormatFloat(near, 'g', 15, 64), 64)
	if err != nil {
		return 0, err
	}
	return near + 0, nil // never -0
}

// PathValue reads a list of paths as Go or JSON has it.
func PathValue(v any) ([]string, bool) {
	switch v := v.(type) {
	case []string:
		return v, true
	case []any:
		out := make([]string, len(v))
		for i, x := range v {
			s, ok := x.(string)
			if !ok {
				return nil, false
			}
			out[i] = s
		}
		return out, true
	}
	return nil, false
}

// settingsOf is what the user sees and the plugin reads. A saved value that doesn't fit what the
// plugin declares now counts as the default.
func settingsOf(mf *Manifest, home string, you choices) []core.PluginSetting {
	var out []core.PluginSetting
	for _, s := range mf.Settings {
		p := core.PluginSetting{Key: s.Key, Type: s.Type, Label: s.Label, Hint: s.Hint, Default: s.def,
			Min: s.Min, Max: s.Max, Unit: s.Unit, Access: s.Access, Files: s.Files}
		if s.Step != nil {
			p.Step = *s.Step
		}
		for _, c := range s.Choices {
			p.Choices = append(p.Choices, core.PluginChoice(c))
		}
		raw := you.settings[s.Key]
		if s.Type == core.SettingPaths {
			p.Value, p.Default = shownPaths(home, s.entries(home, raw)), shownPaths(home, s.entries(home, nil))
		} else {
			p.Value = s.def
			var v any
			if raw != nil && json.Unmarshal(raw, &v) == nil {
				if v, err := s.value(v); err == nil {
					p.Value = v
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// cloneSettings keeps what callers do with a list from changing the snapshot.
func cloneSettings(list []core.PluginSetting) []core.PluginSetting {
	list = slices.Clone(list)
	clone := func(v any) any {
		if p, ok := v.([]string); ok {
			return append([]string{}, p...)
		}
		return v
	}
	for i := range list {
		s := &list[i]
		s.Value, s.Default, s.Choices = clone(s.Value), clone(s.Default), slices.Clone(s.Choices)
	}
	return list
}

func (m *Manifest) setting(key string) *Setting {
	for i := range m.Settings {
		if m.Settings[i].Key == key {
			return &m.Settings[i]
		}
	}
	return nil
}

// SetSetting implements core.Plugins. The plugin goes on running and hears of the change.
func (m *Manager) SetSetting(id, key string, value any) error {
	return m.setSetting(id, key, value, nil)
}

func (m *Manager) setSetting(id, key string, value any, asked []agreedPlace) error {
	return m.adjust(id, func(st *diskState, mf *Manifest) ([]string, error) {
		s := mf.setting(key)
		if s == nil {
			return nil, fmt.Errorf("%s has no setting %q", cmpOr(mf.Name, id), clip(cleanLine(key, 200), 40))
		}
		before, _ := json.Marshal(settingOf(mf, m.opt.Home, st.choices(id), key))
		var err error
		switch {
		case s.Type == core.SettingPaths:
			err = m.setPaths(st, id, mf, s, value, asked)
		case value == nil:
			st.setValue(id, key, nil)
		default:
			var v any
			if v, err = s.value(value); err == nil {
				var raw json.RawMessage
				if raw, err = json.Marshal(v); err == nil {
					st.setValue(id, key, raw)
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("“%s”: %w", s.Label, err)
		}
		if after, _ := json.Marshal(settingOf(mf, m.opt.Home, st.choices(id), key)); bytes.Equal(before, after) {
			return nil, nil
		}
		return []string{key}, nil
	})
}

func settingOf(mf *Manifest, home string, you choices, key string) any {
	for _, s := range settingsOf(mf, home, you) {
		if s.Key == key {
			return s.Value
		}
	}
	return nil
}

// apiSettingsGet is fazai.settings.get. A plugin has no way to change a setting: they are the
// user's, and a list of paths would be a permission it gives itself.
func (in *instance) apiSettingsGet(c *lua.Call) ([]lua.Value, error) {
	key, err := c.String(0)
	if err != nil {
		return nil, err
	}
	for _, s := range *in.settings.Load() {
		if s.Key != key {
			continue
		}
		switch v := s.Value.(type) {
		case float64:
			if v == math.Trunc(v) {
				return []lua.Value{int64(v)}, nil // at most maxNumber
			}
			return []lua.Value{v}, nil
		case []string:
			t := lua.NewTable()
			in.codec.markArray(t)
			for i, p := range v {
				if err := t.Set(int64(i+1), in.files.expand(p)); err != nil {
					return nil, err
				}
			}
			return []lua.Value{t}, nil
		default:
			return []lua.Value{v}, nil
		}
	}
	return nil, fmt.Errorf("plugin.json declares no setting %q", clip(cleanLine(key, 200), 40))
}

// FormatSetting is a setting's value as one types it.
func FormatSetting(v any) string {
	switch v := v.(type) {
	case bool:
		if v {
			return "on"
		}
		return "off"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		return v
	}
	list, _ := PathValue(v)
	return strings.Join(list, ", ")
}

// ParseSetting reads a value a person typed. For a list of paths it is "add <path>" or
// "remove <path>", which change the present value.
func ParseSetting(s core.PluginSetting, text string) (any, error) {
	switch s.Type {
	case core.SettingToggle:
		switch strings.ToLower(text) {
		case "on", "true", "yes":
			return true, nil
		case "off", "false", "no":
			return false, nil
		}
		return nil, errors.New("say on or off")
	case core.SettingNumber, core.SettingSlider:
		n, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, fmt.Errorf("%q isn't a number", clip(text, 40))
		}
		return n, nil
	case core.SettingPaths:
		list, _ := PathValue(s.Value)
		what, path, _ := strings.Cut(text, " ")
		path = strings.TrimSpace(path)
		switch {
		case path == "" || what != "add" && what != "remove":
			return nil, errors.New("say add <path> or remove <path>")
		case what == "add":
			return append(slices.Clone(list), path), nil
		}
		left := slices.DeleteFunc(slices.Clone(list), func(p string) bool { return samePath(p, path) })
		if len(left) == len(list) {
			return nil, fmt.Errorf("%s isn't in the list", path)
		}
		return left, nil
	}
	return text, nil
}
