package winhud

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
)

func TestMacWindowsFollowTheTheme(t *testing.T) {
	r := newMacPlugsRig(t)
	r.h.Show("settings")
	r.until("the settings", func() bool { return len(r.m.forms) == 2 && r.m.forms[1].visible })
	prefs := r.m.forms[1]
	p := r.openPrompt()
	all := func(want cocoa.Theme) bool {
		return r.f.theme == want && prefs.theme == want && p.theme == want
	}
	r.main(func() {
		if !all(cocoa.ThemeSystem) {
			t.Error("a new window doesn't follow the system")
		}
	})
	for _, c := range []struct {
		theme core.Theme
		want  cocoa.Theme
	}{{core.ThemeDark, cocoa.ThemeDark}, {core.ThemeLight, cocoa.ThemeLight}, {core.ThemeSystem, cocoa.ThemeSystem}} {
		r.ctl.set(func(s *core.Status) { s.Settings.Theme = c.theme })
		r.ctl.events <- core.Event{Kind: core.EvSettings}
		r.until("every window in "+string(c.theme), func() bool { return all(c.want) })
	}
}

func TestMacSettingsSaveTheTheme(t *testing.T) {
	r, f := newSettingsRig(t)
	r.use(f, ctlTheme0+2)
	r.main(func() {
		if f.theme != cocoa.ThemeSystem {
			t.Error("the theme changed before Save")
		}
	})
	r.use(f, ctlSave)
	if r.ctl.Settings().Theme != core.ThemeDark {
		t.Error("the theme wasn't saved")
	}
	r.ctl.events <- core.Event{Kind: core.EvSettings} // as every save is announced
	r.until("the dark window", func() bool { return f.theme == cocoa.ThemeDark })
}
