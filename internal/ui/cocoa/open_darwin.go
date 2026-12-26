//go:build darwin && cgo

package cocoa

/*
#include <stdlib.h>
#include "native.h"
#include "open.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// OpenPanel is the system's chooser of files or folders that exist, for one answer.
type OpenPanel struct {
	ref unsafe.Pointer
	id  uint64
}

type opening struct {
	paths []string
	done  func([]string)
}

// openings are the live panels by id, main-thread state.
var openings = map[uint64]*opening{}

// NewOpenPanel makes a hidden chooser of files, or else of folders. message says what choosing
// means. done gets the full paths chosen, none when the user cancelled.
func NewOpenPanel(files bool, message, button string, done func(paths []string)) (*OpenPanel, error) {
	if done == nil {
		return nil, errors.New("cocoa: a chooser needs somewhere to answer")
	}
	m, b := C.CString(message), C.CString(button)
	defer C.free(unsafe.Pointer(m))
	defer C.free(unsafe.Pointer(b))
	p := &OpenPanel{id: lastID.Add(1)}
	if err := failure("make a file chooser", C.fz_ui_open_new(C.uint64_t(p.id), flag(files), m, b, &p.ref)); err != nil {
		return nil, err
	}
	openings[p.id] = &opening{done: done}
	return p, nil
}

var errPanelClosed = errors.New("cocoa: the file chooser is closed")

// Show opens it, the first time, and reports what AppKit then has.
func (p *OpenPanel) Show() (visible bool, number int, err error) {
	if p.ref == nil {
		return false, 0, errPanelClosed
	}
	var v, n C.int
	err = failure("show a file chooser", C.fz_ui_open_show(p.ref, &v, &n))
	return v != 0, int(n), err
}

// SetTheme changes how it looks, at once.
func (p *OpenPanel) SetTheme(t Theme) error {
	if p.ref == nil {
		return errPanelClosed
	}
	return failure("colour a file chooser", C.fz_ui_open_theme(p.ref, C.int(t)))
}

// Hide cancels it and reports whether it still is there or still has the keyboard.
func (p *OpenPanel) Hide() (visible, key bool, err error) {
	if p.ref == nil {
		return false, false, nil
	}
	var v, k C.int
	err = failure("cancel a file chooser", C.fz_ui_open_hide(p.ref, &v, &k))
	return v != 0, k != 0, err
}

// Close frees it. Nothing is reported afterwards.
func (p *OpenPanel) Close() {
	if p.ref != nil {
		delete(openings, p.id)
		C.fz_ui_open_free(p.ref)
		p.ref = nil
	}
}

//export fz_ui_go_open_path
func fz_ui_go_open_path(id C.uint64_t, path *C.char) {
	if o, ok := openings[uint64(id)]; ok {
		o.paths = append(o.paths, C.GoString(path))
	}
}

//export fz_ui_go_open_done
func fz_ui_go_open_done(id C.uint64_t) {
	if o, ok := openings[uint64(id)]; ok {
		delete(openings, uint64(id))
		o.done(o.paths)
	}
}
