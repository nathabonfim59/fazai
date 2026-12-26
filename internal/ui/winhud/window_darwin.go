package winhud

import (
	"errors"
	"fmt"
)

var errKeepsKeys = errors.New("still has the keyboard")

// macWindow is a window that takes the keyboard, as the overlay drives it: the prompt or the
// settings, on the main thread. A pointer guard always hides it, since without the mouse it would
// still get what fazai types.
//
// keyHold says when it takes the keyboard back after a guard.
type macWindow struct {
	name string
	// everywhere is a window that is on every Space, so one missing means something.
	everywhere bool
	shown      *macPresenter
	show       func(key bool) (visible bool, number int, err error)
	hide       func() (visible, key bool, err error)
	isKey      func() bool

	num  int
	keys keyHold
}

var _ surfaceOps = (*macWindow)(nil)

func (w *macWindow) handle() uintptr { return uintptr(max(w.num, 0)) }

func (w *macWindow) setVisible(on bool) error {
	if on {
		visible, number, err := w.show(w.keys.showing())
		if number > 0 {
			w.num = number
		}
		switch {
		case err != nil:
			return err
		case !visible || number <= 0:
			return fmt.Errorf("winhud: the %s did not show", w.name)
		}
		w.shown.meant(number, true, w.everywhere)
		return nil
	}
	w.keys.hiding(w.isKey())
	w.shown.meant(w.num, false, w.everywhere)
	visible, key, err := w.hide()
	switch {
	case err != nil:
		return err
	case visible:
		return fmt.Errorf("winhud: the %s did not hide", w.name)
	case key:
		return fmt.Errorf("winhud: the %s %w", w.name, errKeepsKeys)
	}
	return nil
}

// setPassThrough always refuses, so the guard hides the window.
func (w *macWindow) setPassThrough(on bool) error {
	if on {
		w.keys.passing()
		return fmt.Errorf("winhud: the %s cannot let input through", w.name)
	}
	return nil
}

// bringUp shows the window for the user, with the keyboard, or as soon as the guards allow.
func (w *macWindow) bringUp(ref *surfaceRef) error {
	w.keys.want()
	if ref.intended && ref.shownNow() {
		return w.setVisible(true)
	}
	return ref.setIntended(true)
}

func (w *macWindow) present(*canvas, int, int) error {
	return fmt.Errorf("winhud: the %s draws itself", w.name)
}

func (w *macWindow) destroy() error {
	w.shown.meant(w.num, false, w.everywhere)
	return nil
}
