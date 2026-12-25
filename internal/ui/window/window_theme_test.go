//go:build linux

package window

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
)

func TestAppearanceIsLight(t *testing.T) {
	for _, c := range []struct {
		name  string
		in    appearanceInput
		light bool
	}{
		{"nothing set", appearanceInput{}, true},
		{"scheme dark", appearanceInput{hasScheme: true, scheme: gtk.InterfaceColorSchemeDark}, false},
		{"scheme light beats prefer dark", appearanceInput{hasScheme: true, scheme: gtk.InterfaceColorSchemeLight, preferDark: true}, true},
		{"scheme light beats a dark theme", appearanceInput{hasScheme: true, scheme: gtk.InterfaceColorSchemeLight, themeName: "Adwaita-dark"}, true},
		{"scheme default falls back to prefer dark", appearanceInput{hasScheme: true, scheme: gtk.InterfaceColorSchemeDefault, preferDark: true}, false},
		{"scheme unsupported falls back to the theme", appearanceInput{hasScheme: true, scheme: gtk.InterfaceColorSchemeUnsupported, themeName: "Adwaita-dark"}, false},
		{"scheme value without the property is ignored", appearanceInput{scheme: gtk.InterfaceColorSchemeDark}, true},
		{"prefer dark", appearanceInput{preferDark: true}, false},
		{"dark theme name", appearanceInput{themeName: "Adwaita-dark"}, false},
		{"dark variant syntax", appearanceInput{themeName: "Adwaita:dark"}, false},
		{"theme name case", appearanceInput{themeName: "Breeze-Dark"}, false},
		{"light theme", appearanceInput{themeName: "Adwaita"}, true},
		{"dark inside a name", appearanceInput{themeName: "Darkness-light"}, true},
	} {
		if got := c.in.isLight(); got != c.light {
			t.Errorf("%s: isLight(%+v) = %v, want %v", c.name, c.in, got, c.light)
		}
	}
}

func TestChosenThemeBeatsTheDesktop(t *testing.T) {
	light, dark := appearanceInput{themeName: "Adwaita"}, appearanceInput{preferDark: true}
	for _, c := range []struct {
		theme core.Theme
		in    appearanceInput
		want  bool
	}{
		{core.ThemeSystem, light, true},
		{core.ThemeSystem, dark, false},
		{core.ThemeLight, dark, true},
		{core.ThemeDark, light, false},
	} {
		if got := c.in.lightFor(c.theme); got != c.want {
			t.Errorf("theme %q on %+v: light = %v, want %v", c.theme, c.in, got, c.want)
		}
	}
}
