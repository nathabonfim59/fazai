package winhud

import (
	"testing"

	"github.com/nathabonfim59/fazai/internal/autostart"
)

func TestSettingsStartAtLogin(t *testing.T) {
	login := &autostart.Fake{}
	r := newPrefsRigWith(t, func(w *settingsWindow) { w.login = login })
	box := func() (on, enabled bool) {
		s := r.w.view.states[ctlStart]
		return s.checked, !s.disabled && !s.hidden
	}
	r.on(t, func() { sendMsg(r.w.view.hwnd, wmActivate, 1, 0) })
	r.eventually(t, "the state", func() bool { on, enabled := box(); return !on && enabled })
	r.on(t, func() { sendMsg(r.w.view.ctls[ctlStart], bmSetCheck, 1, 0) })
	r.clicks(t, ctlStart)
	r.eventually(t, "it to be on", func() bool { on, _ := box(); st, _ := login.State(t.Context()); return on && st.On })
	login.Become(autostart.State{}, nil) // in Task Manager
	r.on(t, func() { sendMsg(r.w.view.hwnd, wmActivate, 1, 0) })
	r.eventually(t, "it to be off", func() bool { on, _ := box(); return !on })
}
