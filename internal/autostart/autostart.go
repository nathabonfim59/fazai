// Package autostart has the system start fazai when the user logs in: a systemd user unit on Linux,
// the user's Run key on Windows and the app's login item on macOS. It keeps nothing of its own: the
// state is always read from the system, where the user can change it too, and turning it off removes
// only what fazai made.
package autostart

import (
	"context"
	"errors"
	"sync"
)

// Reason is why the state isn't simply on or off.
type Reason int

const (
	Plain       Reason = iota
	Unavailable        // fazai can't be started at login here, or that can't be changed
	Elsewhere          // something fazai didn't make starts it: only the user can turn that off
	OtherCopy          // it starts another copy of fazai; turning it on again corrects that
	Approval           // macOS wants the user to allow it in System Settings
)

// State is what happens at the next login.
type State struct {
	On     bool
	Reason Reason
	Detail string // the program, the file or the system's words behind Reason; may be ""
}

// Host reads and changes it. Its calls may take a while and can be made from any goroutine.
type Host interface {
	State(ctx context.Context) (State, error)
	// Set turns it on or off. On with Approval opens the place where the user allows it.
	Set(ctx context.Context, on bool) error
}

// ErrElsewhere refuses to change what fazai didn't make.
var ErrElsewhere = errors.New("autostart: fazai didn't make this entry")

// Fake is a Host that changes nothing, for the demo and for tests.
type Fake struct {
	mu  sync.Mutex
	st  State
	err error
}

// Become is the system changing, or failing with err from now on.
func (f *Fake) Become(st State, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st, f.err = st, err
}

func (f *Fake) State(context.Context) (State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st, f.err
}

func (f *Fake) Set(_ context.Context, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.st = State{On: on}
	}
	return f.err
}
