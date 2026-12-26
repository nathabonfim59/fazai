package winhud

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
)

var (
	procGetTextColorT = gdi32.NewProc("GetTextColor")
	procGetObjectT    = gdi32.NewProc("GetObjectW")
	procCreateDCT     = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDCT     = gdi32.NewProc("DeleteDC")
)

// pretend has the system look like l, without touching the user's settings.
func pretend(t *testing.T, l systemLook) {
	t.Helper()
	was := systemLookNow
	systemLookNow = func() systemLook { return l }
	t.Cleanup(func() { systemLookNow = was })
}

// colours asks a window what a control in it is drawn with, as the control does.
func colours(t *testing.T, parent, ctl uintptr, m uint32) (text, back style.RGB) {
	t.Helper()
	dc, _ := call(procCreateDCT, 0)
	defer call(procDeleteDCT, dc)
	brush := sendMsg(parent, uintptr(m), dc, ctl)
	ink, _ := call(procGetTextColorT, dc)
	var b struct {
		style, color uint32
		hatch        uintptr
	}
	if n, _ := call(procGetObjectT, brush, unsafe.Sizeof(b), uintptr(unsafe.Pointer(&b))); n == 0 {
		t.Fatal("no brush")
	}
	runtime.KeepAlive(&b)
	rgb := func(c uint32) style.RGB { return style.RGB{R: uint8(c), G: uint8(c >> 8), B: uint8(c >> 16)} }
	return rgb(uint32(ink)), rgb(b.color)
}

func (r *prefsRig) dressed(t *testing.T, want look) {
	t.Helper()
	v := &r.w.view
	if v.skin.look != want {
		t.Fatalf("the look is %d, want %d", v.skin.look, want)
	}
	c := rolesOf(want)
	if text, back := colours(t, v.body, v.ctls[ctlThemeLabel], wmCtlColorStatic); text != c.text || back != c.window {
		t.Errorf("look %d: a text is %v on %v", want, text, back)
	}
	if text, back := colours(t, v.body, v.ctls[ctlLanguage], wmCtlColorEdit); text != c.fieldText || back != c.field {
		t.Errorf("look %d: a field is %v on %v", want, text, back)
	}
	if text, back := colours(t, v.body, v.ctls[ctlModels], wmCtlColorList); text != c.fieldText || back != c.field {
		t.Errorf("look %d: a list is %v on %v", want, text, back)
	}
}

func TestSettingsWindowFollowsTheTheme(t *testing.T) {
	pretend(t, systemLook{light: true})
	r := newPrefsRig(t)
	r.on(t, func() { r.dressed(t, lookLight) })
	r.press(t, ctlTheme0+2)
	r.on(t, func() { r.dressed(t, lookLight) }) // chosen, not saved
	r.press(t, ctlSave)
	if s := prefsReceive(t, r.applied, "the save"); s.Theme != core.ThemeDark {
		t.Errorf("saved %q", s.Theme)
	}
	r.on(t, func() { r.dressed(t, lookDark) })
	// Saved elsewhere, such as in another window.
	s := r.ctl.Settings()
	s.Theme = core.ThemeLight
	if err := r.ctl.UpdateSettings(s); err != nil {
		t.Fatal(err)
	}
	r.eventually(t, "the light look", func() bool { return r.w.view.skin.look == lookLight })
	r.on(t, func() { r.dressed(t, lookLight) })
}

func TestSkinFollowsTheSystem(t *testing.T) {
	pretend(t, systemLook{light: true})
	r := newPrefsRig(t)
	change := func(l systemLook) {
		systemLookNow = func() systemLook { return l }
		sendMsg(r.w.view.hwnd, wmSettingChange, 0, 0)
	}
	r.on(t, func() {
		change(systemLook{})
		r.dressed(t, lookDark)
		change(systemLook{light: true})
		r.dressed(t, lookLight)
		r.w.retheme(core.ThemeDark)
		r.dressed(t, lookDark)
		change(systemLook{light: true, contrast: true}) // over the chosen theme
		if r.w.view.skin.look != lookContrast {
			t.Error("high contrast was recoloured")
		}
		if _, ok := r.w.view.skin.message(r.w.view.body, wmCtlColorStatic, 0, 0); ok {
			t.Error("fazai coloured a control in high contrast")
		}
		change(systemLook{light: true})
		r.dressed(t, lookDark)
	})
}

func TestPluginsWindowFollowsTheTheme(t *testing.T) {
	pretend(t, systemLook{light: true})
	g := newPlugsRig(t)
	g.on(t, func() {
		for _, l := range []struct {
			theme core.Theme
			look  look
		}{{core.ThemeDark, lookDark}, {core.ThemeLight, lookLight}, {core.ThemeSystem, lookLight}} {
			g.w.retheme(l.theme)
			if g.p.skin.look != l.look || g.w.view.skin.look != l.look {
				t.Errorf("%q: the plugins window has look %d, settings %d", l.theme, g.p.skin.look, g.w.view.skin.look)
			}
		}
	})
}

func TestHighContrastBeatsThePagesTheme(t *testing.T) {
	n := &nativeView{}
	n.st.theme = core.ThemeLight
	n.st.look = viewLook{contrast: true}
	if n.lightNow() {
		t.Error("a chosen theme beat high contrast")
	}
}
