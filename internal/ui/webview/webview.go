//go:build linux

// Package webview shows an untrusted HTML page with the web engine of the system, which is opened
// at run time and may be missing: WebKitGTK 6 in a GTK widget, WebView2 in a window on Windows
// and WKWebView in a view on macOS. What a page may do is in package page.
package webview

/*
#cgo pkg-config: gtk4 gio-unix-2.0
#cgo LDFLAGS: -ldl
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"errors"
	"log/slog"
	"strconv"
	"syscall"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// receive is run in the page with the message as its argument data, never as part of the text.
const receive = "__fazaiReceive(data)"

type Options = page.Options

// View is one page. All of it belongs to the GTK main thread.
type View struct {
	*page.Core
	id   uint64
	w    *C.fz_wv
	obj  *coreglib.Object
	root *gtk.Widget
}

// engine is what page.Core asks of WebKit.
type engine struct{ v *View }

var (
	views  = make(map[uint64]*View) // GTK main thread
	nextID uint64
)

func open() string {
	if why := C.fz_wv_open(); why != nil {
		return C.GoString(why)
	}
	return ""
}

// New builds a page that Load has made possible, and starts loading it.
func New(o Options) (*View, error) {
	loaded.mu.Lock()
	ok := loaded.done && loaded.failed == ""
	loaded.mu.Unlock()
	if !ok {
		return nil, errors.New("webview: the library isn't loaded")
	}
	nextID++
	v := &View{id: nextID}
	v.Core = page.NewCore(o, engine{v}, false)
	views[v.id] = v
	args := []*C.char{C.CString(page.Scheme), C.CString(page.CSP), C.CString(page.Script), C.CString(page.Sheet(o.Light))}
	defer func() {
		for _, a := range args {
			C.free(unsafe.Pointer(a))
		}
	}()
	ground := ground(o.Light)
	v.w = C.fz_wv_new(C.uint64_t(v.id), args[0], args[1], args[2], args[3], &ground)
	v.obj = coreglib.Take(unsafe.Pointer(v.w.view))
	root, ok := v.obj.Cast().(gtk.Widgetter)
	if !ok {
		v.Close()
		return nil, errors.New("webview: the page is not a widget")
	}
	v.root = gtk.BaseWidget(root)
	v.Start()
	return v, nil
}

// Root is the page's widget.
func (v *View) Root() *gtk.Widget { return v.root }

func (e engine) Load() {
	uri := C.CString(page.URI)
	defer C.free(unsafe.Pointer(uri))
	C.fz_wv_load(e.v.w, uri)
}

func (e engine) Call(data string) {
	body, arg := C.CString(receive), C.CString(data)
	defer C.free(unsafe.Pointer(body))
	defer C.free(unsafe.Pointer(arg))
	C.fz_wv_call(e.v.w, body, arg)
}

func (e engine) End() { C.fz_wv_kill(e.v.w) }

// SetLight changes the color behind the page.
func (v *View) SetLight(on bool) {
	g := ground(on)
	C.fz_wv_ground(v.w, &g)
}

func ground(light bool) C.GdkRGBA {
	c := style.Dark.Base
	if light {
		c = style.Light.Base
	}
	return C.GdkRGBA{red: C.float(c.R) / 255, green: C.float(c.G) / 255, blue: C.float(c.B) / 255, alpha: 1}
}

// HoldMenus closes the menus a page has open, which lie over everything else, and keeps them
// closed while on.
func (v *View) HoldMenus(on bool) { C.fz_wv_menus(v.w, gbool(on)) }

func gbool(on bool) C.gboolean {
	if on {
		return 1
	}
	return 0
}

// Close ends the page and its process. The widget must have left its parent.
func (v *View) Close() {
	if views[v.id] == nil {
		return
	}
	delete(views, v.id)
	C.fz_wv_free(v.w)
	coreglib.Destroy(v.obj)
}

// ---- Called by WebKit, on the GTK main thread ----

//export fazaiWebviewNavigate
func fazaiWebviewNavigate(id C.uint64_t, uri *C.char) C.gboolean {
	v := views[uint64(id)]
	return gbool(v != nil && v.Navigate(C.GoString(uri)))
}

//export fazaiWebviewOwn
func fazaiWebviewOwn(uri *C.char) C.gboolean { return gbool(page.Own(C.GoString(uri))) }

//export fazaiWebviewLoad
func fazaiWebviewLoad(id C.uint64_t, event C.int) {
	if v := views[uint64(id)]; v != nil && event == 3 { // WEBKIT_LOAD_FINISHED
		v.Finished()
	}
}

//export fazaiWebviewLoadFailed
func fazaiWebviewLoadFailed(id C.uint64_t, event C.int, uri, why *C.char) {
	if v := views[uint64(id)]; v != nil && event != 3 {
		v.LoadFailed(C.GoString(uri), C.GoString(why))
	}
}

//export fazaiWebviewGone
func fazaiWebviewGone(id C.uint64_t, reason C.int) {
	if v := views[uint64(id)]; v != nil {
		v.Gone(strconv.Itoa(int(reason)))
	}
}

//export fazaiWebviewAnswers
func fazaiWebviewAnswers(id C.uint64_t, on C.gboolean) {
	if v := views[uint64(id)]; v != nil {
		v.Responds(on != 0)
	}
}

//export fazaiWebviewCalled
func fazaiWebviewCalled(id C.uint64_t) {
	if v := views[uint64(id)]; v != nil {
		v.Called()
	}
}

//export fazaiWebviewMessage
func fazaiWebviewMessage(id C.uint64_t, data *C.char, size C.gsize) {
	v := views[uint64(id)]
	if v == nil || !v.Take(int(size)) || data == nil { // nil is not from fazai.send
		return
	}
	v.Message(C.GoStringN(data, C.int(size)))
}

//export fazaiWebviewRequest
func fazaiWebviewRequest(id C.uint64_t, request unsafe.Pointer, path, method *C.char) {
	v := views[uint64(id)]
	if v == nil {
		C.fz_wv_refuse(request)
		return
	}
	html, name := v.Answer(C.GoString(method), C.GoString(path))
	switch {
	case html != nil:
		t := C.CString("text/html; charset=utf-8")
		defer C.free(unsafe.Pointer(t))
		b := C.CBytes(html)
		in := C.g_memory_input_stream_new_from_data(b, C.gssize(len(html)), C.GDestroyNotify(C.free))
		C.fz_wv_answer(request, in, C.int64_t(len(html)), t)
		return
	case name == "":
		C.fz_wv_refuse(request)
		return
	}
	o := v.Options()
	go func() {
		f, size, err := openAsset(o.Assets, name)
		done := o.Post(func() {
			if err != nil {
				slog.Debug("webview: a page's file can't be read", "err", err)
				C.fz_wv_refuse(request)
				return
			}
			t := C.CString(page.TypeOf(name))
			defer C.free(unsafe.Pointer(t))
			C.fz_wv_answer_fd(request, C.int(f), C.int64_t(size), t)
		})
		if !done && err == nil {
			syscall.Close(f)
		}
	}()
}

// openAsset opens a file of the page's as a descriptor that WebKit may keep and close.
func openAsset(dir, name string) (fd int, size int64, err error) {
	f, size, err := page.OpenAsset(dir, name)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	raw, err := f.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	fd = -1
	if cerr := raw.Control(func(p uintptr) {
		var n uintptr
		var no syscall.Errno
		if n, _, no = syscall.Syscall(syscall.SYS_FCNTL, p, syscall.F_DUPFD_CLOEXEC, 3); no != 0 {
			err = no
			return
		}
		fd = int(n)
	}); cerr != nil {
		return 0, 0, cerr
	}
	return fd, size, err
}
