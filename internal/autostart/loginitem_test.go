package autostart

import (
	"errors"
	"testing"
)

type fakeLogin struct {
	app    bool
	st     loginStatus
	refuse error
	after  loginStatus // what a refused registration leaves
	opened int
}

func (f *fakeLogin) bundled() bool                { return f.app }
func (f *fakeLogin) status() (loginStatus, error) { return f.st, nil }
func (f *fakeLogin) unregister() error            { f.st = loginNone; return nil }
func (f *fakeLogin) openSettings() error          { f.opened++; return nil }
func (f *fakeLogin) register() error {
	if f.refuse != nil {
		f.st = f.after
		return f.refuse
	}
	f.st = loginEnabled
	return nil
}

func TestLoginItem(t *testing.T) {
	f := &fakeLogin{app: true, st: loginNotFound}
	l := loginItem{f}
	want(t, l, false, Plain)
	set(t, l, true)
	want(t, l, true, Plain)
	f.st = loginApproval // turned off in System Settings
	want(t, l, false, Approval)
	set(t, l, true)
	if f.opened != 1 {
		t.Error("the place to allow it didn't open")
	}
	set(t, l, false)
	want(t, l, false, Plain)

	f.refuse, f.after = errors.New("Operation not permitted"), loginApproval
	set(t, l, true)
	if f.opened != 2 {
		t.Error("macOS wants approval, and nothing opened")
	}
	f.st, f.after = loginNone, loginNone
	if err := l.Set(t.Context(), true); err == nil {
		t.Error("a refusal was no error")
	}
	f.app = false
	want(t, l, false, Unavailable)
	if err := l.Set(t.Context(), true); err == nil {
		t.Error("turned on without an app")
	}
}
