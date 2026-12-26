//go:build darwin && cgo

package cocoa

/*
#include <stdlib.h>
#include "view.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"
)

// View is the window of a plugin's view. It never activates fazai.
type View struct {
	ref unsafe.Pointer
	id  uint64
}

var errViewClosed = errors.New("cocoa: view is closed")

// views are the live ones by id, main-thread state. Their mouse input is in panels.
var views = map[uint64]func(ViewEvent){}

// NewView makes a hidden view.
func NewView(kind ViewKind, ev ViewEvents) (*View, error) {
	if ev.Allow == nil || ev.Pointer == nil || ev.Tell == nil {
		return nil, errors.New("cocoa: a view callback is missing")
	}
	v := &View{id: lastID.Add(1)}
	if err := failure("make a view", C.fz_ui_view_new(C.uint64_t(v.id), C.int(kind), &v.ref)); err != nil {
		return nil, err
	}
	views[v.id], panels[v.id], filters[v.id] = ev.Tell, ev.Pointer, ev.Allow
	return v, nil
}

// Present copies w×h premultiplied BGRA pixels into the view, stretched over it. A view without a
// frame also goes to at, in desktop points.
func (v *View) Present(bgra []byte, w, h int, at Rect) error {
	if v.ref == nil {
		return errViewClosed
	}
	if w <= 0 || h <= 0 || h > len(bgra)/4/w {
		return fmt.Errorf("cocoa: %d bytes for a %d×%d view", len(bgra), w, h)
	}
	msg := C.fz_ui_view_present(v.ref, (*C.uint8_t)(unsafe.Pointer(&bgra[0])), C.size_t(w), C.size_t(h),
		C.double(at.X), C.double(at.Y), C.double(at.W), C.double(at.H))
	runtime.KeepAlive(bgra)
	return failure("show a view's pixels", msg)
}

// Open places a framed view by its content, in desktop points.
func (v *View) Open(at Rect) error {
	if v.ref == nil {
		return errViewClosed
	}
	return failure("place a view", C.fz_ui_view_open(v.ref, C.double(at.X), C.double(at.Y), C.double(at.W), C.double(at.H)))
}

func (v *View) SetTitle(s string) error {
	if v.ref == nil {
		return errViewClosed
	}
	t := C.CString(s)
	defer C.free(unsafe.Pointer(t))
	return failure("name a view", C.fz_ui_view_title(v.ref, t))
}

// SetLight colors the frame.
func (v *View) SetLight(on bool) error {
	if v.ref == nil {
		return errViewClosed
	}
	return failure("color a view", C.fz_ui_view_light(v.ref, flag(on)))
}

// Show orders the view in, with the keyboard when key is set, or out, and reports what AppKit
// then has.
func (v *View) Show(on, key bool) (visible bool, number int, hasKey bool, err error) {
	if v.ref == nil {
		return false, 0, false, errViewClosed
	}
	var vis, n, k C.int
	err = failure("order a view", C.fz_ui_view_show(v.ref, flag(on), flag(key), &vis, &n, &k))
	return vis != 0, int(n), k != 0, err
}

// IgnoreMouse lets clicks through, or takes them, and reports what AppKit then has.
func (v *View) IgnoreMouse(on bool) (bool, error) {
	if v.ref == nil {
		return false, errViewClosed
	}
	var got C.int
	err := failure("change a view's mouse handling", C.fz_ui_view_ignore(v.ref, flag(on), &got))
	return got != 0, err
}

// Hit reports whether a click at the view's centre would land on it.
func (v *View) Hit() (bool, error) {
	if v.ref == nil {
		return false, errViewClosed
	}
	var hit C.int
	err := failure("test a view for clicks", C.fz_ui_view_hit(v.ref, &hit))
	return hit != 0, err
}

// Key reports whether it has the keyboard.
func (v *View) Key() bool { return v.ref != nil && C.fz_ui_view_is_key(v.ref) != 0 }

// Size is the content's size in points and its pixels a point.
func (v *View) Size() (w, h, scale float64) {
	if v.ref == nil {
		return 0, 0, 0
	}
	var cw, ch, s C.double
	C.fz_ui_view_size(v.ref, &cw, &ch, &s)
	return float64(cw), float64(ch), float64(s)
}

// Close takes the view off screen and frees it. Later calls do nothing.
func (v *View) Close() {
	if v.ref != nil {
		delete(views, v.id)
		delete(panels, v.id)
		delete(filters, v.id)
		C.fz_ui_view_free(v.ref)
		v.ref = nil
	}
}

type viewState struct {
	visible, key, main, ignores, everywhere bool
	level                                   int
}

func (v *View) state() viewState {
	var s C.fz_ui_view_state
	C.fz_ui_view_read(v.ref, &s)
	return viewState{s.visible != 0, s.can_key != 0, s.main != 0, s.ignores != 0, s.everywhere != 0, int(s.level)}
}

// Looks is the system's appearance, and whether it asks for less motion and for more contrast.
func Looks() (dark, reduced, contrast bool) {
	var d, r, c C.int
	C.fz_ui_looks(&d, &r, &c)
	return d != 0, r != 0, c != 0
}

// MainScreen is the index in Screens of the display with the keyboard focus, -1 when there is
// none.
func MainScreen() int { return int(C.fz_ui_main_screen()) }

//export fz_ui_go_view
func fz_ui_go_view(id C.uint64_t, what, code C.int, text *C.char, mods C.uint64_t, repeat C.int, at C.uint64_t, own C.int) {
	if tell := views[uint64(id)]; tell != nil {
		tell(ViewEvent{Kind: ViewEventKind(what), Code: uint16(code), Text: C.GoString(text), Mods: uint64(mods),
			Repeat: repeat != 0, At: uint64(at), Own: own != 0})
	}
}
