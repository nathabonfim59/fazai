//go:build linux

package setup

import (
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/uitest/pagetest"
)

// testLiveGroup offers the input group with a stand-in for the command: nothing runs.
func testLiveGroup(t *testing.T) {
	w := pagetest.New(t, style.WindowClass)
	ctl := &liveCtl{status: core.Status{State: core.StateActing, Health: core.Health{
		Takeover: "Can't read the keyboard and mouse. Add your user to the input group (sudo usermod -aG input $USER), then log out and back in."}}}
	a := &fakeAdder{standing: StandingOutside, command: "/usr/bin/pkexec --disable-internal-agent /usr/sbin/usermod -aG input ana",
		answer: copybook.SetupGroupDeclined, hold: make(chan struct{})}
	p := New(ctl, w.Post)
	p.OfferGroup(a)
	t.Cleanup(p.Close)
	p.Open()
	w.Show(p.Root(), style.WindowCSS(false), style.ClassPanel)
	g := &p.group
	w.Until("the offer", func() bool { return g.box.Mapped() && g.command.Height() > 0 })
	if g.command.Text() != a.command || g.add.Sensitive() {
		t.Errorf("during a turn: %q, sensitive %t", g.command.Text(), g.add.Sensitive())
	}
	g.add.Emit("clicked")
	ctl.status.State = core.StateIdle
	p.Apply(core.Event{Kind: core.EvState, State: core.StateIdle})
	g.add.Emit("clicked") // still too soon
	w.Settle()
	if a.adds != 0 {
		t.Fatal("a press that may be the agent's started the command")
	}
	scrollTo(t, w, p, g.box)
	w.Capture("setup-group-dark")
	w.Until("the pause after a turn", p.offer.free)
	if !g.add.GrabFocus() || !g.add.Activate() {
		t.Fatal("the button doesn't work from the keyboard")
	}
	w.Until("the wait for the password", func() bool { return g.add.Label() == copybook.Text(copybook.SetupGroupAdding) })
	if g.add.Sensitive() {
		t.Error("it can be pressed twice")
	}
	a.hold <- struct{}{}
	w.Until("the refusal", func() bool { return g.note.Visible() && g.add.Sensitive() })
	if g.note.Text() != copybook.Text(copybook.SetupGroupDeclined) {
		t.Errorf("a refusal reads %q", g.note.Text())
	}
	a.answer = ""
	w.Style(style.WindowCSS(true))
	g.add.Emit("clicked")
	select {
	case a.hold <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("the second press started nothing")
	}
	w.Until("the new login", func() bool { return !g.before.Visible() && g.note.Text() == copybook.Text(copybook.SetupGroupLogin) })
	scrollTo(t, w, p, g.box)
	w.Capture("setup-group-login-light")
	healthy := core.Health{}
	p.Apply(core.Event{Kind: core.EvHealth, Health: &healthy})
	if g.box.Visible() {
		t.Error("the offer stays although detection works")
	}
}
