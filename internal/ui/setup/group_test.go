package setup

import (
	"context"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

type fakeAdder struct {
	standing Standing
	command  string
	adds     int
	answer   copybook.Key
	hold     chan struct{} // Add waits for it, when set
}

func (f *fakeAdder) Standing() Standing { return f.standing }
func (f *fakeAdder) Command() string    { return f.command }
func (f *fakeAdder) Add(context.Context) copybook.Key {
	f.adds++
	if f.hold != nil {
		<-f.hold
	}
	if f.answer == "" {
		f.standing = StandingLogin
	}
	return f.answer
}

func TestGroupOfferOnlyWhenItHelps(t *testing.T) {
	a := &fakeAdder{standing: StandingOutside, command: "pkexec usermod"}
	g := newGroupOffer(a, core.StateIdle)
	if g.read(false); g.view().shown {
		t.Error("offered while detection works")
	}
	if g.read(true); !g.view().shown || g.view().command != a.command || !g.view().can {
		t.Errorf("not offered: %+v", g.view())
	}
	a.command = ""
	if g.read(true); g.view().shown {
		t.Error("offered with nothing to run")
	}
	a.standing = StandingLogin
	if g.read(true); !g.view().login || g.view().command != "" {
		t.Errorf("after joining: %+v", g.view())
	}
	a.standing = StandingFine
	if g.read(true); g.view().shown {
		t.Error("offered to a member")
	}
	if g := newGroupOffer(nil, core.StateIdle); g.begin(core.StateIdle) || g.view().shown {
		t.Error("offered without an adder")
	}
}

func TestGroupOfferIsNotTheAgents(t *testing.T) {
	now := time.Now()
	g := newGroupOffer(&fakeAdder{standing: StandingOutside, command: "x"}, core.StateIdle)
	g.now = func() time.Time { return now }
	g.read(true)
	for _, s := range []core.State{core.StateListening, core.StateTranscribing, core.StateThinking, core.StateActing, core.StateWaiting, core.StatePaused} {
		now = now.Add(time.Minute)
		if g.begin(s) {
			t.Fatalf("a press during %s was taken", s)
		}
		if g.view().can || g.view().note == "" {
			t.Errorf("%s: %+v", s, g.view())
		}
		if g.begin(core.StateIdle) {
			t.Fatalf("a press right after %s was taken", s)
		}
	}
	now = now.Add(afterTurn)
	if !g.begin(core.StateIdle) {
		t.Fatal("the user's press was refused")
	}
	if g.begin(core.StateIdle) {
		t.Error("a second press started another")
	}
	g.ended(copybook.SetupGroupDeclined)
	if v := g.view(); v.note != copybook.Text(copybook.SetupGroupDeclined) || !v.can {
		t.Errorf("after a failure: %+v", v)
	}
}
