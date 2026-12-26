package winhud

import (
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/autostart"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
)

func TestMacStartAtLogin(t *testing.T) {
	m, login := newFakeMac(), &autostart.Fake{}
	h := newHUD(m, Options{})
	h.SetStartup(login)
	r := startMacRig(t, m, h, newMacCtl())
	r.h.Show("settings")
	r.until("the switch", func() bool { return len(m.forms) == 1 && r.shows(m.forms[0], ctlStart)() })
	f := m.forms[0]
	on := func() bool { return f.states[int(ctlStart)].On }
	starts := func() bool { st, _ := login.State(t.Context()); return st.On }
	time.Sleep(3 * time.Millisecond)

	r.main(func() { f.use(ctlStart, cocoa.Action{Own: true}) })
	r.idle()
	if starts() || on() {
		t.Error("fazai turned it on itself")
	}
	r.ctl.set(func(s *core.Status) { s.State = core.StateThinking })
	r.main(func() { f.use(ctlStart, cocoa.Action{}) })
	r.idle()
	if starts() {
		t.Error("an action without a click turned it on during a turn")
	}
	r.ctl.set(func(s *core.Status) { s.State = core.StateIdle })
	r.use(f, ctlStart)
	r.until("it to be on", func() bool { return starts() && on() })
	if r.h.prefs.model.View().Dirty {
		t.Error("it waits for Save")
	}

	login.Become(autostart.State{Reason: autostart.Approval}, nil) // in System Settings
	r.main(func() { f.ev.Keyed() })
	r.until("the note", func() bool { return !on() && f.states[int(ctlStartNote)].Text != "" })
}
