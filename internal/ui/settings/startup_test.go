package settings

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/autostart"
)

// startupRig runs what is posted when the test says so.
type startupRig struct {
	*Startup
	t     *testing.T
	host  *autostart.Fake
	queue chan func()
	shown int
}

func newStartupRig(t *testing.T) *startupRig {
	r := &startupRig{t: t, host: &autostart.Fake{}, queue: make(chan func(), 8)}
	r.Startup = NewStartup(r.host, func(f func()) bool { r.queue <- f; return true }, func() { r.shown++ })
	t.Cleanup(r.Close)
	return r
}

// settle runs what the calls under way post, until none is left.
func (r *startupRig) settle() StartupView {
	r.t.Helper()
	for r.busy {
		select {
		case f := <-r.queue:
			f()
		case <-time.After(5 * time.Second):
			r.t.Fatal("the call never ended")
		}
	}
	return r.View()
}

func TestStartupShowsTheSystem(t *testing.T) {
	r := newStartupRig(t)
	if v := r.View(); v.On || v.Enabled {
		t.Errorf("before looking: %+v", v)
	}
	r.Set(true)
	r.Look()
	if v := r.settle(); v.On || !v.Enabled || v.Note != "" {
		t.Errorf("off: %+v", v)
	}
	r.Set(true)
	r.Set(false) // one change at a time
	if v := r.View(); !v.On || !v.Enabled {
		t.Errorf("while it changes: %+v", v)
	}
	if v := r.settle(); !v.On || !v.Enabled {
		t.Errorf("turned on: %+v", v)
	}
	r.host.Become(autostart.State{}, nil) // off, in the system's own settings
	r.Look()
	r.Look()
	if v := r.settle(); v.On {
		t.Errorf("changed outside: %+v", v)
	}
	for reason, enabled := range map[autostart.Reason]bool{autostart.Unavailable: false, autostart.Elsewhere: false,
		autostart.OtherCopy: true, autostart.Approval: true} {
		r.host.Become(autostart.State{On: true, Reason: reason, Detail: "/x"}, nil)
		r.Look()
		if v := r.settle(); v.Enabled != enabled || v.Note == "" {
			t.Errorf("reason %d: %+v", reason, v)
		}
	}
	r.host.Become(autostart.State{}, errors.New("no bus"))
	r.Look()
	if v := r.settle(); v.Enabled || !strings.Contains(v.Note, "no bus") {
		t.Errorf("unreadable: %+v", v)
	}
}

// refusing says no to every change, and deaf ignores it.
type (
	refusing struct{ *autostart.Fake }
	deaf     struct{ *autostart.Fake }
)

func (refusing) Set(context.Context, bool) error { return errors.New("no way") }
func (deaf) Set(context.Context, bool) error     { return nil }

func TestStartupRefusals(t *testing.T) {
	r := newStartupRig(t)
	r.Look()
	r.settle()
	r.Startup.host = refusing{r.host}
	r.Set(true)
	if v := r.settle(); v.On || !v.Enabled || !strings.Contains(v.Note, "no way") {
		t.Errorf("refused: %+v", v)
	}
	r.host.Become(autostart.State{On: true}, nil)
	r.Startup.host = deaf{r.host}
	r.Look()
	r.settle()
	r.Set(false)
	if v := r.settle(); !v.On || v.Enabled || v.Note == "" {
		t.Errorf("still on after turning it off: %+v", v)
	}
}

// The click that brings the window back, which looks, may be the one on the switch.
func TestStartupSetDuringALook(t *testing.T) {
	r := newStartupRig(t)
	r.Look()
	r.settle()
	r.Look()
	r.Set(true)
	if v := r.View(); !v.On {
		t.Errorf("while it waits: %+v", v)
	}
	if v := r.settle(); !v.On {
		t.Errorf("the change was lost: %+v", v)
	}
	if st, _ := r.host.State(t.Context()); !st.On {
		t.Error("shown on, but the system has it off")
	}
	r.Look()
	r.Set(false)
	r.host.Become(autostart.State{On: true, Reason: autostart.Elsewhere, Detail: "/x"}, nil)
	r.Look()
	if v := r.settle(); !v.On || v.Enabled {
		t.Errorf("the user's own by then: %+v", v)
	}
}
