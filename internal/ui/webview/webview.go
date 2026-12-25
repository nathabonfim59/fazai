//go:build linux

package webview

/*
#cgo pkg-config: gtk4 gio-unix-2.0
#cgo LDFLAGS: -ldl
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/nathabonfim59/fazai/internal/ui/style"
)

//go:embed page.js
var pageScript string

// receive is run in the page with the message as its argument data, never as part of the text.
const receive = "__fazaiReceive(data)"

// State is what became of a page.
type State int

const (
	Working State = iota
	Hung          // it doesn't answer, and may again
	Failed        // it crashed, used too much memory or couldn't be loaded
	Flooded       // it was ended because it sent too much
)

// Options are what a View is built with. Post runs a function on the GTK main thread; every
// callback runs there.
type Options struct {
	HTML   string
	Assets string // the folder its files come from, or ""
	Light  bool
	Post   func(func()) bool

	Message func(data string) // valid JSON
	State   func(State)
}

// View is one page. All of it belongs to the GTK main thread.
type View struct {
	o     Options
	id    uint64
	w     *C.fz_wv
	obj   *coreglib.Object
	root  *gtk.Widget
	limit *limiter

	wanted  bool // a load of ours is about to start
	loaded  bool
	posts   []string // until the page has loaded
	waiting int      // handed to the page and not run yet
	state   State
}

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
	v := &View{o: o, id: nextID, limit: newLimiter(time.Now())}
	views[v.id] = v
	args := []*C.char{C.CString(scheme), C.CString(csp), C.CString(pageScript), C.CString(sheet(o.Light))}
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
	v.load()
	return v, nil
}

// Root is the page's widget.
func (v *View) Root() *gtk.Widget { return v.root }

// Shows reports whether the page is made of html and the files in assets.
func (v *View) Shows(html, assets string) bool { return v.o.HTML == html && v.o.Assets == assets }

// Load replaces the page.
func (v *View) Load(html, assets string) {
	v.o.HTML, v.o.Assets = html, assets
	v.load()
}

func (v *View) load() {
	v.loaded, v.wanted, v.waiting = false, true, 0
	v.set(Working)
	uri := C.CString(pageURI)
	defer C.free(unsafe.Pointer(uri))
	C.fz_wv_load(v.w, uri)
}

// SetLight changes the color behind the page.
func (v *View) SetLight(on bool) {
	v.o.Light = on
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

// sheet makes a page that styles nothing readable on the view's ground.
func sheet(light bool) string {
	if light {
		return ":root { color-scheme: light; }"
	}
	return ":root { color-scheme: dark; }"
}

// Post hands JSON to the page, after it has loaded. A page that doesn't take its messages loses
// the oldest ones.
func (v *View) Post(data string) {
	if len(data) > MaxMessage || !json.Valid([]byte(data)) {
		slog.Warn("webview: a message for a page was dropped", "bytes", len(data))
		return
	}
	if !v.loaded || v.waiting >= maxPosts {
		if len(v.posts) >= maxPosts {
			v.posts = v.posts[1:]
		}
		v.posts = append(v.posts, data)
		return
	}
	v.call(data)
}

func (v *View) call(data string) {
	v.waiting++
	body, arg := C.CString(receive), C.CString(strings.ToValidUTF8(data, "\ufffd"))
	defer C.free(unsafe.Pointer(body))
	defer C.free(unsafe.Pointer(arg))
	C.fz_wv_call(v.w, body, arg)
}

func (v *View) flush() {
	for len(v.posts) > 0 && v.loaded && v.waiting < maxPosts {
		data := v.posts[0]
		v.posts = v.posts[1:]
		v.call(data)
	}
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

func (v *View) set(s State) {
	if v.state != s {
		v.state = s
		v.o.State(s)
	}
}

// ---- Called by WebKit, on the GTK main thread ----

//export fazaiWebviewNavigate
func fazaiWebviewNavigate(id C.uint64_t, uri *C.char) C.gboolean {
	v := views[uint64(id)]
	if v == nil || !v.wanted || !isPage(C.GoString(uri)) {
		return 0
	}
	v.wanted = false // one load of ours; the page can't go anywhere, not even to itself
	return 1
}

//export fazaiWebviewOwn
func fazaiWebviewOwn(uri *C.char) C.gboolean { return gbool(own(C.GoString(uri))) }

//export fazaiWebviewLoad
func fazaiWebviewLoad(id C.uint64_t, event C.int) {
	v := views[uint64(id)]
	if v == nil || event != 3 { // WEBKIT_LOAD_FINISHED
		return
	}
	v.loaded = true
	v.flush()
}

//export fazaiWebviewLoadFailed
func fazaiWebviewLoadFailed(id C.uint64_t, event C.int, uri, why *C.char) {
	v := views[uint64(id)]
	if v == nil || v.loaded || event == 3 || !isPage(C.GoString(uri)) {
		return // a link or a file of the page's
	}
	slog.Warn("webview: a page didn't load", "err", C.GoString(why))
	v.set(Failed)
}

//export fazaiWebviewGone
func fazaiWebviewGone(id C.uint64_t, reason C.int) {
	v := views[uint64(id)]
	if v == nil {
		return
	}
	v.loaded, v.waiting, v.posts = false, 0, nil
	if v.state != Flooded {
		slog.Warn("webview: a page's process ended", "reason", int(reason))
		v.set(Failed)
	}
}

//export fazaiWebviewAnswers
func fazaiWebviewAnswers(id C.uint64_t, on C.gboolean) {
	v := views[uint64(id)]
	switch {
	case v == nil:
	case on == 0 && v.state == Working:
		v.set(Hung)
	case on != 0 && v.state == Hung:
		v.set(Working)
	}
}

//export fazaiWebviewCalled
func fazaiWebviewCalled(id C.uint64_t) {
	if v := views[uint64(id)]; v != nil {
		v.waiting = max(0, v.waiting-1)
		v.flush()
	}
}

//export fazaiWebviewMessage
func fazaiWebviewMessage(id C.uint64_t, data *C.char, size C.gsize) {
	v := views[uint64(id)]
	if v == nil || v.state == Flooded || v.state == Failed {
		return
	}
	switch v.limit.take(time.Now(), int(size)) {
	case drop:
		return
	case stop:
		v.set(Flooded)
		C.fz_wv_kill(v.w)
		return
	}
	if data == nil {
		return // not from fazai.send
	}
	if s := C.GoStringN(data, C.int(size)); json.Valid([]byte(s)) {
		v.o.Message(s)
	}
}

//export fazaiWebviewRequest
func fazaiWebviewRequest(id C.uint64_t, request unsafe.Pointer, path, method *C.char) {
	v := views[uint64(id)]
	name := ""
	if v != nil && C.GoString(method) == "GET" {
		if C.GoString(path) == "/" {
			html := []byte(v.o.HTML)
			t := C.CString("text/html; charset=utf-8")
			defer C.free(unsafe.Pointer(t))
			b := C.CBytes(html)
			in := C.g_memory_input_stream_new_from_data(b, C.gssize(len(html)), C.GDestroyNotify(C.free))
			C.fz_wv_answer(request, in, C.int64_t(len(html)), t)
			return
		}
		name = asset(C.GoString(path))
	}
	if name == "" || v.o.Assets == "" {
		C.fz_wv_refuse(request)
		return
	}
	dir := v.o.Assets
	go func() {
		f, size, err := openAsset(dir, name)
		done := v.o.Post(func() {
			if err != nil {
				slog.Debug("webview: a page's file can't be read", "err", err)
				C.fz_wv_refuse(request)
				return
			}
			t := C.CString(typeOf(name))
			defer C.free(unsafe.Pointer(t))
			C.fz_wv_answer_fd(request, C.int(f), C.int64_t(size), t)
		})
		if !done && err == nil {
			syscall.Close(f)
		}
	}()
}

// openAsset opens a regular file inside dir. os.Root follows no link that leads out of it.
func openAsset(dir, name string) (fd int, size int64, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, 0, err
	}
	defer root.Close()
	// Without blocking, or a pipe left in the folder would hold this up for good.
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, 0, &fs.PathError{Op: "open", Path: name, Err: errors.New("not a regular file")}
	}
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
	return fd, info.Size(), err
}
