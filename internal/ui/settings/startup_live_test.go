//go:build linux

package settings

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/autostart"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/uitest/pagetest"
)

// TestLiveSettingsStartup drives the switch to start at login over a system that is none: it acts at
// once, touches no draft, follows a change made elsewhere and leaves the user's own setup alone. The
// bindings to copy are on the same pictures.
func TestLiveSettingsStartup(t *testing.T) {
	w := pagetest.New(t, style.WindowClass)
	ctl := newPickerCtl(t, core.DefaultSettings())
	p := New(ctl, w.Post, nil, nil, nil, nil)
	t.Cleanup(p.Close)
	h := &autostart.Fake{}
	p.ShowStartup(h)
	p.Open()
	w.Show(p.Root(), style.WindowCSS(false), style.ClassPanel)
	applyModels(p, core.AgentClaude, "", claudeModels()...)
	g := p.startup
	w.Until("the state", g.toggle.IsSensitive)
	if g.toggle.Active() || g.note.Visible() {
		t.Errorf("off shows as %v, %q", g.toggle.Active(), g.note.Text())
	}
	w.Settle()
	scrollIntoView(t, w, p, g.toggle)
	w.Capture("settings-startup-off")

	g.toggle.SetActive(true)
	w.Until("it to be on", func() bool { st, _ := h.State(t.Context()); return st.On && !g.busy })
	if !g.toggle.Active() || p.save.IsSensitive() {
		t.Errorf("on shows as %v; Save offered %v", g.toggle.Active(), p.save.IsSensitive())
	}
	h.Become(autostart.State{}, nil)
	g.Look()
	w.Until("the change made elsewhere", func() bool { return !g.busy && !g.toggle.Active() })

	h.Become(autostart.State{On: true, Reason: autostart.Elsewhere, Detail: "/home/me/.config/systemd/user/fazai.service"}, nil)
	g.Look()
	w.Until("the user's own setup", g.note.IsVisible)
	if g.toggle.IsSensitive() || !g.toggle.Active() {
		t.Errorf("the user's own setup can be changed: %v, on %v", g.toggle.IsSensitive(), g.toggle.Active())
	}
	w.Style(style.WindowCSS(true)) // light
	w.Settle()
	scrollIntoView(t, w, p, g.toggle, g.note)
	w.Capture("settings-startup-elsewhere-light")
}
