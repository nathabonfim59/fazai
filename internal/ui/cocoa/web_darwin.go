//go:build darwin && cgo

package cocoa

/*
#cgo LDFLAGS: -framework WebKit -framework Network -framework Foundation
#include <stdlib.h>
#include "web.h"
*/
import "C"

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/nathabonfim59/fazai/internal/ui/webview/webkit"
)

// Web is a page in a View, drawn by the system's WebKit in a process of its own.
type Web struct {
	ref unsafe.Pointer
	id  uint64
}

var (
	_ webkit.Web = (*Web)(nil)

	errWebClosed = errors.New("cocoa: web view is closed")

	webs = map[uint64]webkit.Events{} // main thread

	rulesMu sync.Mutex
	rules   = map[uint64]chan string{}
)

const rulesTime = 20 * time.Second

// PrepareWeb makes pages possible, or says why they aren't. folder holds the block list; nothing
// of a page is ever written there. It waits for the main thread, so call it from another.
func PrepareWeb(list, folder string) error {
	if err := failure("use WebKit", C.fz_ui_web_missing()); err != nil {
		return err
	}
	id, done := lastID.Add(1), make(chan string, 1)
	rulesMu.Lock()
	rules[id] = done
	rulesMu.Unlock()
	defer func() {
		rulesMu.Lock()
		delete(rules, id)
		rulesMu.Unlock()
	}()
	l, f := C.CString(list), C.CString(folder)
	defer C.free(unsafe.Pointer(l))
	defer C.free(unsafe.Pointer(f))
	C.fz_ui_web_rules(C.uint64_t(id), l, f)
	select {
	case why := <-done:
		if why != "" {
			return errors.New("cocoa: compile the block list: " + why)
		}
		return nil
	case <-time.After(rulesTime):
		return errors.New("cocoa: compile the block list: no answer")
	}
}

// NewWeb puts a hidden page into v, over its pixels.
func (v *View) NewWeb(s webkit.Settings, ev webkit.Events) (webkit.Web, error) {
	if v.ref == nil {
		return nil, errViewClosed
	}
	if !ev.Complete() {
		return nil, errors.New("cocoa: a web callback is missing")
	}
	raw := C.fz_ui_web_settings{radius: C.double(s.Radius)}
	for _, f := range []struct {
		to   **C.char
		text string
	}{{&raw.scheme, s.Scheme}, {&raw.policy, s.Policy}, {&raw.script, s.Script}, {&raw.off, strings.Join(s.Off, "\n")}, {&raw.must, strings.Join(s.Must, "\n")}} {
		*f.to = C.CString(f.text)
		defer C.free(unsafe.Pointer(*f.to))
	}
	w := &Web{id: lastID.Add(1)}
	if err := failure("make a web view", C.fz_ui_web_new(C.uint64_t(w.id), v.ref, &raw, &w.ref)); err != nil {
		return nil, err
	}
	webs[w.id] = ev
	return w, nil
}

// call runs one of web.h's calls that can fail.
func (w *Web) call(what string, fn func() *C.char) error {
	if w.ref == nil {
		return errWebClosed
	}
	return failure(what, fn())
}

func (w *Web) Load(uri string) error {
	u := C.CString(uri)
	defer C.free(unsafe.Pointer(u))
	return w.call("load a page", func() *C.char { return C.fz_ui_web_load(w.ref, u) })
}

func (w *Web) Receive(data string) error {
	d := C.CString(data)
	defer C.free(unsafe.Pointer(d))
	return w.call("hand a page a message", func() *C.char { return C.fz_ui_web_receive(w.ref, d) })
}

func (w *Web) Ping() error {
	return w.call("ask a page", func() *C.char { return C.fz_ui_web_ping(w.ref) })
}

func (w *Web) Place(at webkit.Rect) error {
	return w.call("place a page", func() *C.char {
		return C.fz_ui_web_place(w.ref, C.double(at.X), C.double(at.Y), C.double(at.W), C.double(at.H))
	})
}

func (w *Web) Memory() (int64, error) {
	var n C.int64_t
	err := w.call("measure a page", func() *C.char { return C.fz_ui_web_memory(w.ref, &n) })
	return int64(n), err
}

func (w *Web) Show(on bool) {
	if w.ref != nil {
		C.fz_ui_web_show(w.ref, flag(on))
	}
}

func (w *Web) Focus() { w.focus(true) }
func (w *Web) Blur()  { w.focus(false) }

func (w *Web) focus(on bool) {
	if w.ref != nil {
		C.fz_ui_web_focus(w.ref, flag(on))
	}
}

func (w *Web) HoldMenus(on bool) {
	if w.ref != nil {
		C.fz_ui_web_menus(w.ref, flag(on))
	}
}

func (w *Web) Mute(on bool) {
	if w.ref != nil {
		C.fz_ui_web_mute(w.ref, flag(on))
	}
}

func (w *Web) Respond(task uint64, status int, headers map[string]string) bool {
	if w.ref == nil {
		return false
	}
	var lines []string
	for k, v := range headers {
		lines = append(lines, k, v)
	}
	h := C.CString(strings.Join(lines, "\n"))
	defer C.free(unsafe.Pointer(h))
	return C.fz_ui_web_respond(w.ref, C.uint64_t(task), C.int(status), h) != 0
}

func (w *Web) Data(task uint64, b []byte) bool {
	if w.ref == nil {
		return false
	}
	if len(b) == 0 {
		return true
	}
	ok := C.fz_ui_web_data(w.ref, C.uint64_t(task), unsafe.Pointer(&b[0]), C.size_t(len(b)))
	runtime.KeepAlive(b)
	return ok != 0
}

func (w *Web) Finish(task uint64) {
	if w.ref != nil {
		C.fz_ui_web_finish(w.ref, C.uint64_t(task))
	}
}

func (w *Web) Refuse(task uint64) {
	if w.ref != nil {
		C.fz_ui_web_refuse(w.ref, C.uint64_t(task))
	}
}

// Close ends the page and its process. Later calls do nothing.
func (w *Web) Close() {
	if ref := w.ref; ref != nil {
		w.ref = nil // first: ending it may call back
		delete(webs, w.id)
		C.fz_ui_web_free(ref)
	}
}

// pids are the page's processes, for tests.
func (w *Web) pids() (page, gpu int) {
	var p, g C.int
	C.fz_ui_web_pids(w.ref, &p, &g)
	return int(p), int(g)
}

// click, press, areas and copyText are for tests; see web.h.
func (w *Web) click(x, y float64) { C.fz_ui_web_click(w.ref, C.double(x), C.double(y)) }

func (w *Web) press(key string, code int) {
	k := C.CString(key)
	defer C.free(unsafe.Pointer(k))
	C.fz_ui_web_press(w.ref, k, C.int(code))
}

func (w *Web) areas() int { return int(C.fz_ui_web_areas(w.ref)) }

func (w *Web) copyText(text string) bool {
	s := C.CString(text)
	defer C.free(unsafe.Pointer(s))
	return C.fz_ui_web_copy(s) != 0
}

// runLoop runs the main thread's events for a while, for tests that have no application.
func runLoop(d time.Duration) { C.fz_ui_web_run(C.double(d.Seconds())) }

//export fz_ui_go_web_rules
func fz_ui_go_web_rules(id C.uint64_t, why *C.char) {
	rulesMu.Lock()
	defer rulesMu.Unlock()
	if done := rules[uint64(id)]; done != nil {
		done <- C.GoString(why)
		delete(rules, uint64(id))
	}
}

//export fz_ui_go_web_navigate
func fz_ui_go_web_navigate(id C.uint64_t, uri *C.char, main C.int) C.int {
	ev, ok := webs[uint64(id)]
	return flag(ok && ev.Navigate(C.GoString(uri), main != 0))
}

//export fz_ui_go_web_response
func fz_ui_go_web_response(id C.uint64_t, uri *C.char) C.int {
	ev, ok := webs[uint64(id)]
	return flag(ok && ev.Response(C.GoString(uri)))
}

//export fz_ui_go_web_finished
func fz_ui_go_web_finished(id C.uint64_t) {
	if ev, ok := webs[uint64(id)]; ok {
		ev.Finished()
	}
}

//export fz_ui_go_web_failed
func fz_ui_go_web_failed(id C.uint64_t, uri, why *C.char) {
	if ev, ok := webs[uint64(id)]; ok {
		ev.Failed(C.GoString(uri), C.GoString(why))
	}
}

//export fz_ui_go_web_gone
func fz_ui_go_web_gone(id C.uint64_t) {
	if ev, ok := webs[uint64(id)]; ok {
		ev.Gone()
	}
}

//export fz_ui_go_web_take
func fz_ui_go_web_take(id C.uint64_t, size C.size_t, ours C.int) C.int {
	ev, ok := webs[uint64(id)]
	return flag(ok && ev.Take(int(size), ours != 0))
}

//export fz_ui_go_web_message
func fz_ui_go_web_message(id C.uint64_t, text *C.char, size C.size_t) {
	if ev, ok := webs[uint64(id)]; ok {
		ev.Message(C.GoStringN(text, C.int(size)))
	}
}

//export fz_ui_go_web_called
func fz_ui_go_web_called(id C.uint64_t) {
	if ev, ok := webs[uint64(id)]; ok {
		ev.Called()
	}
}

//export fz_ui_go_web_request
func fz_ui_go_web_request(id, task C.uint64_t, method, uri, span *C.char) {
	if ev, ok := webs[uint64(id)]; ok {
		ev.Request(uint64(task), C.GoString(method), C.GoString(uri), C.GoString(span))
	}
}

//export fz_ui_go_web_dropped
func fz_ui_go_web_dropped(id, task C.uint64_t) {
	if ev, ok := webs[uint64(id)]; ok {
		ev.Dropped(uint64(task))
	}
}
