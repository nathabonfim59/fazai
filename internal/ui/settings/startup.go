package settings

import (
	"context"
	"time"

	"github.com/nathabonfim59/fazai/internal/autostart"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// startupWait bounds one look at the system or one change of it.
const startupWait = 10 * time.Second

// Startup is the switch that starts fazai at login. It isn't in the draft: it shows what the system
// has and changes it at once. Its methods run on the UI thread, the system's calls don't.
type Startup struct {
	host    autostart.Host
	post    func(func()) bool
	changed func()
	ctx     context.Context
	stop    context.CancelFunc

	st     autostart.State
	known  bool
	failed string // why the last change was refused, until the next one
	err    string // why the state can't be read
	busy   bool
	target *bool // what the change under way, or waiting for a look to end, is for
	next   bool  // it waits
	again  bool  // look once more after the call under way
}

// NewStartup shows host's state through changed. post runs a function on the UI thread, and reports
// false when that is over.
func NewStartup(host autostart.Host, post func(func()) bool, changed func()) *Startup {
	s := &Startup{host: host, post: post, changed: changed}
	s.ctx, s.stop = context.WithCancel(context.Background())
	return s
}

// Look reads the state again. A window calls it when it opens and when the user comes back to it,
// since the system's own settings change it too.
func (s *Startup) Look() {
	if s.busy {
		s.again = true
		return
	}
	s.do(s.host.State)
}

// Set turns it on or off. A second one before the first ended does nothing. One during a look waits:
// the click that brings the window back is often on the switch itself.
func (s *Startup) Set(on bool) {
	if v := s.View(); s.target != nil || !v.Enabled {
		return
	}
	s.failed, s.target = "", &on
	if s.busy {
		s.next = true
	} else {
		s.change(on)
	}
	s.changed()
}

func (s *Startup) change(on bool) {
	s.do(func(ctx context.Context) (autostart.State, error) {
		failed := s.host.Set(ctx, on)
		st, err := s.host.State(ctx)
		if err == nil && failed == nil && !on && st.On && st.Reason == autostart.Plain {
			st.Reason = autostart.Elsewhere // it is off as far as fazai goes
		}
		if failed != nil {
			s.post(func() { s.failed = copybook.StartupFailed(failed) })
		}
		return st, err
	})
}

func (s *Startup) do(call func(context.Context) (autostart.State, error)) {
	s.busy = true
	go func() {
		ctx, cancel := context.WithTimeout(s.ctx, startupWait)
		defer cancel()
		st, err := call(ctx)
		s.post(func() {
			s.busy = false
			s.known, s.err = err == nil, ""
			if err == nil {
				s.st = st
			} else {
				s.err = copybook.StartupFailed(err)
			}
			if s.ctx.Err() != nil {
				return
			}
			waited := s.target
			s.target = nil
			switch wait := s.next; {
			case wait && s.View().Enabled:
				s.next, s.again, s.target = false, false, waited
				s.change(*waited)
			case s.again:
				s.next, s.again = false, false
				s.Look()
			default:
				s.next = false
			}
			s.changed()
		})
	}()
}

// Close ends it. A change under way is let go.
func (s *Startup) Close() { s.stop() }

// StartupView is what shows of it.
type StartupView struct {
	On, Enabled bool
	Note        string // what is odd or wrong, "" for nothing
}

// View is the switch as it stands.
func (s *Startup) View() StartupView {
	v := StartupView{On: s.known && s.st.On, Note: s.failed}
	fixed := s.st.Reason == autostart.Unavailable || s.st.Reason == autostart.Elsewhere
	v.Enabled = s.known && !fixed
	if s.target != nil {
		v.On = *s.target
	}
	if v.Note == "" {
		v.Note = s.err
	}
	if v.Note == "" && s.known {
		v.Note = copybook.StartupNote(s.st)
	}
	return v
}
