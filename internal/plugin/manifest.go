package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
)

const (
	manifestFile = "plugin.json"
	defaultMain  = "main.lua"
	apiVersion   = 1
	maxManifest  = 64 << 10
	// maxPermissions bounds the whole list, so that the question put to the user stays readable.
	maxPermissions = 64
	maxPermission  = 200 // characters of one entry

	// nativeBrowser marks the built-in plugin whose tools are the Go browser_* ones.
	nativeBrowser = "browser"
)

// Manifest is a plugin.json.
type Manifest struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Version     string      `json:"version"`
	API         int         `json:"api"`
	Description string      `json:"description,omitempty"`
	Author      string      `json:"author,omitempty"`
	Main        string      `json:"main,omitempty"`
	Native      string      `json:"native,omitempty"` // built-in plugins only
	Permissions Permissions `json:"permissions"`
	Settings    []Setting   `json:"settings,omitempty"`
	// Folders offers the user to add folders; a plugin that lists some in Permissions has that anyway.
	Folders bool `json:"folders,omitempty"`
}

// Permissions is everything a plugin may do besides computing.
type Permissions struct {
	HTTP     []string `json:"http,omitempty"`
	Commands []string `json:"commands,omitempty"`
	Secrets  []string `json:"secrets,omitempty"`
	Read     []string `json:"read,omitempty"`
	Write    []string `json:"write,omitempty"`
	Tools    []string `json:"tools,omitempty"`
	UI       bool     `json:"ui,omitempty"`
	HTML     bool     `json:"html,omitempty"`
	Ask      bool     `json:"ask,omitempty"`
}

var (
	idPattern     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	secretPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	toolPattern   = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
)

// CheckID reports why id can't name a plugin. It also keeps ids safe as folder names.
func CheckID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("the id %q must be 2 to 32 of a-z, 0-9 and -, starting with a letter", clip(id, 40))
	}
	if reservedWindowsName(id) {
		return fmt.Errorf("the id %q is a reserved name on Windows", id)
	}
	return nil
}

// parseManifest reads and checks a plugin.json. builtIn allows the fields only fazai's own
// plugins may use.
func parseManifest(data []byte, builtIn bool) (*Manifest, error) {
	if len(data) > maxManifest {
		return nil, fmt.Errorf("plugin.json is larger than %d KB", maxManifest>>10)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("plugin.json: %w", jsonError(data, err))
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("plugin.json: there is something after the closing brace")
	}
	if err := m.check(builtIn); err != nil {
		return nil, fmt.Errorf("plugin.json: %w", err)
	}
	return &m, nil
}

// jsonError adds the line to a syntax or type error.
func jsonError(data []byte, err error) error {
	var off int64
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syn):
		off = syn.Offset
	case errors.As(err, &typ):
		off = typ.Offset
	case errors.Is(err, io.EOF):
		return errors.New("the file is empty")
	default:
		return errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	off = min(off, int64(len(data)))
	line := 1 + bytes.Count(data[:off], []byte("\n"))
	return fmt.Errorf("line %d: %s", line, strings.TrimPrefix(err.Error(), "json: "))
}

func (m *Manifest) check(builtIn bool) error {
	if err := CheckID(m.ID); err != nil {
		return err
	}
	if m.API != apiVersion {
		return fmt.Errorf("\"api\" must be %d, got %d", apiVersion, m.API)
	}
	for _, f := range []struct {
		name, value string
		max         int
		required    bool
	}{
		{"name", m.Name, 60, true},
		{"version", m.Version, 32, true},
		{"description", m.Description, 300, false},
		{"author", m.Author, 100, false},
	} {
		if err := checkText(f.name, f.value, f.max, f.required); err != nil {
			return err
		}
	}
	switch {
	case m.Native == "":
	case !builtIn:
		return errors.New(`"native" is only for the plugins that come with fazai`)
	case m.Native != nativeBrowser:
		return fmt.Errorf("unknown \"native\" value %q", m.Native)
	}
	if m.Main == "" {
		m.Main = defaultMain
	}
	if err := checkFileName(m.Main); err != nil {
		return fmt.Errorf("\"main\": %w", err)
	}
	if !strings.HasSuffix(m.Main, ".lua") {
		return errors.New("\"main\" must be a .lua file")
	}
	if err := m.Permissions.check(); err != nil {
		return err
	}
	return m.checkSettings()
}

// keys is what turning the plugin on agrees to, as Permissions.keys, with the default paths of its
// settings: those are permissions too.
func (m *Manifest) keys() []string {
	out := m.Permissions.keys()
	for _, s := range m.Settings {
		if s.Type != core.SettingPaths || s.Access == core.PathNone {
			continue
		}
		kind := string(s.Access)
		if s.Files {
			kind += "-file"
		}
		for _, p := range s.def.([]string) {
			out = append(out, kind+":"+p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func checkText(field, v string, max int, required bool) error {
	switch {
	case required && strings.TrimSpace(v) == "":
		return fmt.Errorf("%q is missing", field)
	case utf8.RuneCountInString(v) > max:
		return fmt.Errorf("%q is longer than %d characters", field, max)
	case v != "" && !plainText(v):
		return fmt.Errorf("%q has characters that can't be shown", field)
	}
	return nil
}

// plainText reports whether s reads on screen as what it is.
func plainText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}
