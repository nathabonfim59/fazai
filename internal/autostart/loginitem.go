package autostart

import (
	"context"
	"errors"
)

// The app's login item on macOS, which System Settings lists under General, Login Items.

// loginStatus is SMAppServiceStatus.
type loginStatus int

const (
	loginNone     loginStatus = iota // not registered
	loginEnabled                     // starts at login
	loginApproval                    // registered, but the user turned it off or has to allow it
	loginNotFound                    // macOS finds no such app
)

// loginItems is what the login item takes of macOS.
type loginItems interface {
	bundled() bool // this program runs from an app
	status() (loginStatus, error)
	register() error
	unregister() error
	openSettings() error
}

// errNoApp is a program that isn't inside Fazai.app, which is all macOS can start at login.
var errNoApp = errors.New("autostart: fazai isn't running from Fazai.app")

// loginItem is the Host of macOS.
type loginItem struct{ mac loginItems }

func (l loginItem) State(context.Context) (State, error) {
	if !l.mac.bundled() {
		return State{Reason: Unavailable}, nil
	}
	st, err := l.mac.status()
	if err != nil {
		return State{}, err
	}
	switch st {
	case loginEnabled:
		return State{On: true}, nil
	case loginApproval:
		return State{Reason: Approval}, nil
	}
	return State{}, nil // macOS says not found for one that was never registered, too
}

func (l loginItem) Set(_ context.Context, on bool) error {
	if !l.mac.bundled() {
		return errNoApp
	}
	st, err := l.mac.status()
	if err != nil {
		return err
	}
	if !on {
		if st == loginNone || st == loginNotFound {
			return nil
		}
		return l.mac.unregister()
	}
	if st != loginApproval {
		if err := l.mac.register(); err != nil {
			// One the user turned off before can't be registered over that.
			if now, e := l.mac.status(); e != nil || now != loginApproval {
				return err
			}
		}
		if st, err = l.mac.status(); err != nil {
			return err
		}
	}
	if st == loginApproval {
		return l.mac.openSettings()
	}
	return nil
}
