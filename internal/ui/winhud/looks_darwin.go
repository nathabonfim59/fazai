package winhud

import (
	"log/slog"
	"slices"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
)

// themedWindow is a window of AppKit's that can be made light or dark: a form, the prompt or the
// file chooser. Its colours and controls follow by themselves, and on System the system does too.
type themedWindow interface{ SetTheme(cocoa.Theme) error }

func macTheme(t core.Theme) cocoa.Theme {
	switch t {
	case core.ThemeLight:
		return cocoa.ThemeLight
	case core.ThemeDark:
		return cocoa.ThemeDark
	}
	return cocoa.ThemeSystem
}

// wear gives a new window the saved theme and has it follow every change until unwear. Main thread.
func (h *HUD) wear(w themedWindow) {
	h.themed = append(h.themed, w)
	h.dress(w)
}

func (h *HUD) unwear(w themedWindow) {
	h.themed = slices.DeleteFunc(h.themed, func(o themedWindow) bool { return o == w })
}

// retheme applies a saved theme to every window. Main thread.
func (h *HUD) retheme(t core.Theme) {
	if t == h.theme {
		return
	}
	h.theme = t
	for _, w := range h.themed {
		h.dress(w)
	}
}

func (h *HUD) dress(w themedWindow) {
	if err := w.SetTheme(macTheme(h.theme)); err != nil {
		slog.Warn("winhud: colour a window", "err", err)
	}
}
