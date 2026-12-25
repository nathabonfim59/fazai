//go:build linux

package window

import (
	"fmt"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/gtkcss"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

// The GtkSettings properties that carry the desktop's appearance. Each is read and watched
// only when this GTK has it, so an older or newer GTK logs no property warnings.
const (
	propColorScheme = "gtk-interface-color-scheme" // GTK 4.20+, follows the portal
	propPreferDark  = "gtk-application-prefer-dark-theme"
	propThemeName   = "gtk-theme-name"
)

// appearanceInput is what GtkSettings says about the desktop's appearance. A field is
// meaningful only when this GTK has the property behind it.
type appearanceInput struct {
	hasScheme  bool
	scheme     gtk.InterfaceColorScheme
	preferDark bool
	themeName  string
}

// isLight picks the window's appearance: an explicit dark or light color scheme wins;
// unsupported and default carry no choice, and then a dark preference or a "-dark" theme
// name means dark; anything else is light.
func (in appearanceInput) isLight() bool {
	if in.hasScheme {
		switch in.scheme {
		case gtk.InterfaceColorSchemeDark:
			return false
		case gtk.InterfaceColorSchemeLight:
			return true
		}
	}
	if in.preferDark {
		return false
	}
	name := strings.ToLower(in.themeName)
	return !strings.HasSuffix(name, "-dark") && !strings.HasSuffix(name, ":dark")
}

// lightFor is the window's appearance under a saved theme: the chosen one, else the desktop's.
func (in appearanceInput) lightFor(t core.Theme) bool {
	switch t {
	case core.ThemeLight:
		return true
	case core.ThemeDark:
		return false
	}
	return in.isLight()
}

// appearance installs the window stylesheet for the chosen or the desktop's appearance and
// swaps it when that changes. Both stylesheets are parsed once, up front, so a switch is a
// provider swap with nothing left to fail.
type appearance struct {
	display   *gdk.Display
	settings  *coreglib.Object
	providers [2]*gtk.CSSProvider // dark, light
	installed *gtk.CSSProvider
	handlers  []coreglib.SignalHandle
	theme     core.Theme
	light     bool
	changed   func() // runs after light changed
	closed    bool
}

func newAppearance(display *gdk.Display) (*appearance, error) {
	if display == nil {
		return nil, fmt.Errorf("window: no display")
	}
	a := &appearance{display: display}
	for i, light := range []bool{false, true} {
		p, err := gtkcss.Load(style.WindowCSS(light))
		if err != nil {
			return nil, fmt.Errorf("window: load the %s stylesheet: %w", appearanceName(light), err)
		}
		a.providers[i] = p
	}
	a.changed = a.install
	a.watch()
	a.install()
	return a, nil
}

// watch reads the desktop's appearance and follows it from now on.
func (a *appearance) watch() {
	if s := gtk.SettingsGetForDisplay(a.display); s != nil {
		a.settings = coreglib.BaseObject(s)
		for _, prop := range []string{propColorScheme, propPreferDark, propThemeName} {
			if a.has(prop) {
				a.handlers = append(a.handlers, a.settings.NotifyProperty(prop, a.update))
			}
		}
	}
	a.light = a.read().isLight()
}

// Look follows whether fazai's windows are light, for windows with a stylesheet of their own.
type Look struct{ a *appearance }

// NewLook starts following display's appearance under the saved theme t; changed runs on the
// GTK main thread with each new answer.
func NewLook(display *gdk.Display, t core.Theme, changed func(light bool)) *Look {
	a := &appearance{display: display, theme: t}
	a.watch()
	a.light = a.read().lightFor(t)
	a.changed = func() { changed(a.light) }
	return &Look{a}
}

// Light is the appearance now.
func (l *Look) Light() bool { return l.a.light }

// Choose applies a saved theme.
func (l *Look) Choose(t core.Theme) { l.a.choose(t) }

// Close stops following the desktop.
func (l *Look) Close() { l.a.close() }

func appearanceName(light bool) string {
	if light {
		return "light"
	}
	return "dark"
}

func (a *appearance) has(prop string) bool {
	return a.settings != nil && a.settings.PropertyType(prop) != coreglib.TypeInvalid
}

// read collects the appearance properties this GTK has.
func (a *appearance) read() appearanceInput {
	var in appearanceInput
	if a.has(propColorScheme) {
		if v, ok := a.settings.ObjectProperty(propColorScheme).(gtk.InterfaceColorScheme); ok {
			in.hasScheme, in.scheme = true, v
		}
	}
	if a.has(propPreferDark) {
		in.preferDark, _ = a.settings.ObjectProperty(propPreferDark).(bool)
	}
	if a.has(propThemeName) {
		in.themeName, _ = a.settings.ObjectProperty(propThemeName).(string)
	}
	return in
}

// choose applies a saved theme; it runs on the GTK main thread.
func (a *appearance) choose(t core.Theme) {
	a.theme = t
	a.update()
}

// update follows a settings change; it runs on the GTK main thread.
func (a *appearance) update() {
	if a.closed {
		return
	}
	light := a.read().lightFor(a.theme)
	if light == a.light {
		return
	}
	a.light = light
	a.changed()
}

// install puts the current appearance's provider on the display, the new one before the
// old one leaves so no frame is drawn unstyled.
func (a *appearance) install() {
	p := a.providers[0]
	if a.light {
		p = a.providers[1]
	}
	if p == a.installed {
		return
	}
	gtk.StyleContextAddProviderForDisplay(a.display, p, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	if a.installed != nil {
		gtk.StyleContextRemoveProviderForDisplay(a.display, a.installed)
	}
	a.installed = p
}

// close stops following the settings and removes the stylesheet. It is idempotent.
func (a *appearance) close() {
	if a.closed {
		return
	}
	a.closed = true
	for _, h := range a.handlers {
		a.settings.HandlerDisconnect(h)
	}
	a.handlers = nil
	if a.installed != nil {
		gtk.StyleContextRemoveProviderForDisplay(a.display, a.installed)
		a.installed = nil
	}
}
