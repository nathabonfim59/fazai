//go:build windows

// Package webview shows an untrusted HTML page with the web engine of the system, which is opened
// at run time and may be missing: WebKitGTK 6 in a GTK widget, WebView2 in a window on Windows
// and WKWebView in a view on macOS. What a page may do is in package page.
package webview

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ui/style"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

var (
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procCoTaskMemAlloc   = ole32.NewProc("CoTaskMemAlloc")
	procSetWinEventHook  = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent   = user32.NewProc("UnhookWinEvent")
	procShowWindowAsync  = user32.NewProc("ShowWindowAsync")
	procGetAncestor      = user32.NewProc("GetAncestor")
	procGetProcessMemory = kernel32.NewProc("K32GetProcessMemoryInfo")
)

const (
	// arguments close the network for good, whatever a page finds to ask it with: every request
	// goes to a port nobody can listen on, loopback included, no name is ever looked up, and
	// calls between browsers may use nothing but that same proxy. The rest keeps the browser
	// itself quiet.
	arguments = `--proxy-server="http://127.0.0.1:1" --proxy-bypass-list="<-loopback>" --host-resolver-rules="MAP * ~NOTFOUND"` +
		` --force-webrtc-ip-handling-policy=disable_non_proxied_udp --webrtc-ip-handling-policy=disable_non_proxied_udp` +
		` --no-pings --disable-background-networking --disable-component-update --disable-domain-reliability --disable-sync` +
		` --disable-gpu-shader-disk-cache --no-first-run --disable-default-apps` +
		` --disable-features=msSmartScreenProtection,OptimizationHints,MediaRouter,Translate,AutofillServerCommunication,WebBluetooth,WebUSB`

	maxMemory = 1536 << 20 // of one of the page's processes, as with WebKitGTK

	denied     = 2          // COREWEBVIEW2_PERMISSION_STATE_DENY
	allSources = 0xFFFFFFFF // COREWEBVIEW2_WEB_RESOURCE_REQUEST_SOURCE_KINDS_ALL
	keyDown    = 0          // COREWEBVIEW2_KEY_EVENT_KIND_KEY_DOWN

	schemeLight = 1 // COREWEBVIEW2_PREFERRED_COLOR_SCHEME_LIGHT
	schemeDark  = 2 // COREWEBVIEW2_PREFERRED_COLOR_SCHEME_DARK

	vkEscape = 0x1B

	eventObjectShow = 0x8002
	gaRoot          = 2
	swHide          = 0
)

type Options = page.Options

// Rect is a place in the parent window, in its pixels.
type Rect struct{ X, Y, W, H int }

// View is one page in a window. All of it belongs to the thread of that window, which must
// handle messages. The browser starts on its own time: until then calls are kept.
type View struct {
	*page.Core
	parent windows.HWND

	// Popup hears of a window the browser opened over everything, such as the list of a select,
	// to put it where it belongs. Focused hears that the page took the keyboard.
	Popup   func(windows.HWND)
	Focused func()

	run    int // counts browsers: what an ended one still says is dropped
	env    object
	ctl    object
	core   object
	proc   windows.Handle
	pid    uint32
	hook   uintptr
	folder string
	nav    uint64 // the load of ours

	at      Rect
	shown   bool
	focus   bool
	held    bool
	light   bool
	closed  bool
	ticking chan struct{}
}

// engine is what page.Core asks of WebView2.
type engine struct{ v *View }

// New prepares a page that Load has made possible, in parent, and starts loading it. It is
// hidden until Show.
func New(o Options, parent uintptr) (*View, error) {
	loaded.mu.Lock()
	ok := loaded.done && loaded.failed == ""
	loaded.mu.Unlock()
	if !ok {
		return nil, errors.New("webview: the library isn't loaded")
	}
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != windows.Errno(sFalse) {
		return nil, fmt.Errorf("webview: start COM: %w", err)
	}
	v := &View{parent: windows.HWND(parent), light: o.Light, ticking: make(chan struct{})}
	v.Core = page.NewCore(o, engine{v}, true)
	go v.tick()
	v.Start()
	return v, nil
}

func (v *View) tick() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-v.ticking:
			return
		case <-t.C:
			v.Options().Post(func() {
				if v.closed {
					return
				}
				v.Tick(func() { v.ask() })
				if v.proc != 0 && v.tooLarge() {
					v.end()
					v.Gone("it used too much memory")
				}
			})
		}
	}
}

func (e engine) Load() {
	if e.v.core == 0 {
		e.v.begin()
		return
	}
	e.v.navigate()
}

func (e engine) Call(data string) {
	p, err := wide(data)
	if err != nil {
		return
	}
	if err := e.v.core.do(wvCorePostWebMessageAsString, uintptr(unsafe.Pointer(p))); err != nil {
		slog.Debug("webview: a message for a page", "err", err)
	}
	runtime.KeepAlive(p)
	e.v.ask() // runs after the message was delivered
}

func (e engine) End() { e.v.end() }

// ask has the page's process answer once it has done everything before.
func (v *View) ask() {
	run := v.run
	zero, _ := wide("0")
	h := newHandler(iidExecuteScriptCompletedHandler, func(uintptr, uintptr) {
		if v.run == run && !v.closed {
			v.Called()
		}
	})
	defer h.release()
	if err := v.core.do(wvCoreExecuteScript, uintptr(unsafe.Pointer(zero)), uintptr(h)); err != nil {
		slog.Debug("webview: ask a page", "err", err)
	}
	runtime.KeepAlive(zero)
}

// fail is a browser that didn't start or can't be held to the rules: no page is shown in it.
func (v *View) fail(what string, err error) {
	v.end()
	v.Gone(fmt.Sprintf("%s: %v", what, err))
}

// begin starts a browser of the page's own: its memory, its storage and its fate are shared with
// no other page.
func (v *View) begin() {
	v.end()
	run := v.run
	dir, err := newFolder()
	if err != nil {
		v.later(func() { v.fail("make a folder", err) })
		return
	}
	v.folder = dir
	path, err := wide(dir)
	if err != nil {
		v.later(func() { v.fail("name a folder", err) })
		return
	}
	h := newHandler(iidCreateCoreWebView2EnvironmentCompletedHandler, func(code, env uintptr) {
		if v.run != run || v.closed {
			return
		}
		if int32(uint32(code)) < 0 || env == 0 {
			v.fail("start WebView2", hresult(uint32(code)))
			return
		}
		v.env = object(env)
		v.env.addRef()
		if err := v.control(run); err != nil {
			v.fail("make a page", err)
		}
	})
	defer h.release()
	// ABI: not documented, as Microsoft's loader calls it: HRESULT (bool checkRunningInstance,
	// int runtimeType 0 for the installed one, PCWSTR userDataFolder, IUnknown* options,
	// handler*).
	r, _, _ := syscall.SyscallN(loaded.create, 1, 0, uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(settings())), uintptr(h))
	runtime.KeepAlive(path)
	if int32(uint32(r)) < 0 {
		v.later(func() { v.fail("start WebView2", hresult(uint32(r))) })
	}
}

// later runs fn after the caller is done, unless the browser changed.
func (v *View) later(fn func()) {
	run := v.run
	v.Options().Post(func() {
		if v.run == run && !v.closed {
			fn()
		}
	})
}

// control makes the page's place in its window, in a private profile.
func (v *View) control(run int) error {
	env, err := v.env.as(&iidEnvironment10)
	if err != nil {
		return err
	}
	defer env.release()
	opt, err := env.object(wvEnvironment10CreateCoreWebView2ControllerOptions)
	if err != nil {
		return err
	}
	defer opt.release()
	if err := opt.do(wvControllerOptionsPutIsInPrivateModeEnabled, 1); err != nil {
		return err
	}
	h := newHandler(iidCreateCoreWebView2ControllerCompletedHandler, func(code, ctl uintptr) {
		if v.run != run || v.closed {
			if ctl != 0 {
				_ = object(ctl).do(wvControllerClose)
			}
			return
		}
		if int32(uint32(code)) < 0 || ctl == 0 {
			v.fail("make a page", hresult(uint32(code)))
			return
		}
		v.ctl = object(ctl)
		v.ctl.addRef()
		if err := v.furnish(run); err != nil {
			v.fail("hold a page to its rules", err)
		}
	})
	defer h.release()
	return env.do(wvEnvironment10CreateCoreWebView2ControllerWithOptions, uintptr(v.parent), uintptr(opt), uintptr(h))
}

// furnish sets everything that keeps the page in, and only then loads it. All of it has to work.
func (v *View) furnish(run int) error {
	var err error
	if v.core, err = v.ctl.object(wvControllerGetCoreWebView2); err != nil {
		return err
	}
	var pid uint32
	if err := v.core.do(wvCoreGetBrowserProcessId, uintptr(unsafe.Pointer(&pid))); err != nil {
		return err
	}
	v.pid = pid
	if v.proc, err = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err != nil {
		return fmt.Errorf("find the browser: %w", err)
	}
	v.watchPopups()
	for _, step := range []func() error{v.settle, v.guard, v.place, v.ground} {
		if err := step(); err != nil {
			return err
		}
	}
	if err := v.ctl.do(wvControllerPutIsVisible, flag(v.shown)); err != nil {
		return err
	}
	script, err := wide(page.NativeScript(v.Options()))
	if err != nil {
		return err
	}
	h := newHandler(iidAddScriptToExecuteOnDocumentCreatedCompletedHandler, func(code, _ uintptr) {
		switch {
		case v.run != run || v.closed:
		case int32(uint32(code)) < 0:
			v.fail("prepare a page", hresult(uint32(code)))
		default:
			v.navigate()
			if v.focus {
				v.Focus()
			}
		}
	})
	defer h.release()
	err = v.core.do(wvCoreAddScriptToExecuteOnDocumentCreated, uintptr(unsafe.Pointer(script)), uintptr(h))
	runtime.KeepAlive(script)
	return err
}

func flag(on bool) uintptr {
	if on {
		return 1
	}
	return 0
}

// settle turns off what a page has no use for.
func (v *View) settle() error {
	plain, err := v.core.object(wvCoreGetSettings)
	if err != nil {
		return err
	}
	defer plain.release()
	s, err := plain.as(&iidSettings9)
	if err != nil {
		return err
	}
	defer s.release()
	for _, n := range []int{
		wvSettings9PutAreDefaultScriptDialogsEnabled, wvSettings9PutIsStatusBarEnabled, wvSettings9PutAreDevToolsEnabled,
		wvSettings9PutAreDefaultContextMenusEnabled, wvSettings9PutAreHostObjectsAllowed, wvSettings9PutIsZoomControlEnabled,
		wvSettings9PutIsBuiltInErrorPageEnabled, wvSettings9PutAreBrowserAcceleratorKeysEnabled, wvSettings9PutIsPasswordAutosaveEnabled,
		wvSettings9PutIsGeneralAutofillEnabled, wvSettings9PutIsPinchZoomEnabled, wvSettings9PutIsSwipeNavigationEnabled,
		wvSettings9PutIsReputationCheckingRequired, wvSettings9PutIsNonClientRegionSupportEnabled,
	} {
		if err := s.do(n, 0); err != nil {
			return fmt.Errorf("setting %d: %w", n, err)
		}
	}
	return nil
}

// guard answers what the page asks for, and listens to it.
func (v *View) guard() error {
	run := v.run
	live := func() bool { return v.run == run && !v.closed }
	refuse := func(n int) func(_, args object) {
		return func(_, args object) { v.must(args.do(n, 1)) }
	}
	w := v.core
	if err := errors.Join(
		w.on(wvCoreAddNavigationStarting, iidNavigationStartingHandler, func(_, args object) {
			uri, err := args.text(wvNavigationStartingGetUri, nil)
			if live() && err == nil && v.Navigate(uri) {
				v.nav, _ = args.uint64(wvNavigationStartingGetNavigationId)
				return
			}
			v.must(args.do(wvNavigationStartingPutCancel, 1))
		}),
		// The content policy has no frames load; this has them go nowhere either.
		w.on(wvCoreAddFrameNavigationStarting, iidNavigationStartingHandler, refuse(wvNavigationStartingPutCancel)),
		w.on(wvCoreAddNavigationCompleted, iidNavigationCompletedHandler, func(_, args object) {
			if id, err := args.uint64(wvNavigationCompletedGetNavigationId); !live() || err != nil || id != v.nav {
				return
			}
			if ok, err := args.int32(wvNavigationCompletedGetIsSuccess); err == nil && ok != 0 {
				v.Finished()
				return
			}
			why, _ := args.int32(wvNavigationCompletedGetWebErrorStatus)
			v.LoadFailed(page.URI, fmt.Sprintf("status %d", why))
		}),
		w.on(wvCoreAddNewWindowRequested, iidNewWindowRequestedHandler, refuse(wvNewWindowRequestedPutHandled)),
		w.on(wvCoreAddPermissionRequested, iidPermissionRequestedHandler, func(_, args object) {
			v.must(args.do(wvPermissionRequestedPutState, denied))
		}),
		w.on(wvCoreAddProcessFailed, iidProcessFailedHandler, func(_, args object) {
			kind, err := args.int32(wvProcessFailedGetProcessFailedKind)
			// The browser, the page or a frame of it. What only hangs is noticed by Tick, and
			// helpers are started again.
			if live() && (err != nil || kind == 0 || kind == 1 || kind == 3) {
				v.later(func() { v.fail("a process ended", fmt.Errorf("kind %d", kind)) })
			}
		}),
		w.on(wvCoreAddWebMessageReceived, iidWebMessageReceivedHandler, func(_, args object) {
			if !live() {
				return
			}
			if from, err := args.text(wvWebMessageReceivedGetSource, nil); err != nil || !page.Own(from) {
				return
			}
			taken := false
			s, err := args.text(wvWebMessageReceivedTryGetWebMessageAsString, func(n int) bool {
				taken = true
				return v.Take(n)
			})
			switch {
			case err == nil:
				v.Message(s)
			case !taken: // not a string, so not from fazai.send
				v.Take(0)
			}
		}),
		w.on(wvCoreAddWebResourceRequested, iidWebResourceRequestedHandler, func(_, args object) {
			if live() {
				v.answer(args)
			}
		}),
		v.ctl.on(wvControllerAddAcceleratorKeyPressed, iidAcceleratorKeyPressedHandler, func(_, args object) {
			if live() {
				v.key(args)
			}
		}),
		v.ctl.on(wvControllerAddGotFocus, iidFocusChangedHandler, func(object, object) {
			if live() && v.Focused != nil {
				v.Focused()
			}
		}),
	); err != nil {
		return err
	}
	for _, e := range []struct {
		iid windows.GUID
		add int
		on  windows.GUID
		no  int
	}{
		{iidV4, wvV4AddDownloadStarting, iidDownloadStartingHandler, wvDownloadStartingPutCancel},
		{iidV10, wvV10AddBasicAuthenticationRequested, iidBasicAuthenticationRequestedHandler, wvBasicAuthenticationRequestedPutCancel},
		{iidV18, wvV18AddLaunchingExternalUriScheme, iidLaunchingExternalUriSchemeHandler, wvLaunchingExternalUriSchemePutCancel},
		{iidV24, wvV24AddNotificationReceived, iidNotificationReceivedHandler, wvNotificationReceivedPutHandled},
		{iidV25, wvV25AddSaveAsUIShowing, iidSaveAsUIShowingHandler, wvSaveAsUIShowingPutCancel},
	} {
		iid := e.iid
		o, err := w.as(&iid)
		if err != nil {
			// Notifications and saving are refused by permission, script and content policy too;
			// the runtimes before 129 have no event for them.
			if e.iid == iidV24 || e.iid == iidV25 {
				continue
			}
			return err
		}
		err = o.on(e.add, e.on, refuse(e.no))
		o.release()
		if err != nil {
			return err
		}
	}
	all, err := w.as(&iidV22)
	if err != nil {
		return err
	}
	defer all.release()
	// Requests of every kind and of every worker, wherever they go.
	any, _ := wide("*")
	err = all.do(wvV22AddWebResourceRequestedFilterWithRequestSourceKinds, uintptr(unsafe.Pointer(any)), 0, allSources)
	runtime.KeepAlive(any)
	return err
}

// must is a refusal that has to reach the browser: when it can't, the page ends.
func (v *View) must(err error) {
	if err != nil && !v.closed {
		v.later(func() { v.fail("refuse a page something", err) })
	}
}

func (v *View) key(args object) {
	key, err := args.int32(wvAcceleratorKeyPressedGetVirtualKey)
	if err != nil || key != vkEscape {
		return
	}
	v.must(args.do(wvAcceleratorKeyPressedPutHandled, 1))
	// ABI: COREWEBVIEW2_PHYSICAL_KEY_STATUS: UINT32 repeats, UINT32 scan code, four BOOLs, the
	// third of them whether the key was down already.
	var s [6]uint32
	_ = args.do(wvAcceleratorKeyPressedGetPhysicalKeyStatus, uintptr(unsafe.Pointer(&s)))
	if kind, err := args.int32(wvAcceleratorKeyPressedGetKeyEventKind); err == nil && kind == keyDown && v.Options().Escape != nil {
		v.Options().Escape(s[4] != 0)
	}
}

// answer gives the page what it may have. Without an answer a request of its own scheme fails,
// and one elsewhere is refused here before the closed network could.
func (v *View) answer(args object) {
	req, err := args.object(wvWebResourceRequestedGetRequest)
	if err != nil {
		v.must(err)
		return
	}
	defer req.release()
	uri, err := req.text(wvWebResourceRequestGetUri, nil)
	if err != nil {
		v.must(err)
		return
	}
	if strings.HasPrefix(uri, "data:") || strings.HasPrefix(uri, "blob:") {
		return // made by the page itself
	}
	method, _ := req.text(wvWebResourceRequestGetMethod, nil)
	u, err := url.Parse(uri)
	if err != nil || !page.Own(uri) {
		v.must(v.respond(args, 0, 403, "text/plain"))
		return
	}
	html, name := v.Answer(method, u.EscapedPath())
	if html != nil {
		s := newStream(strings.NewReader(string(html)), int64(len(html)), nil)
		defer s.release()
		v.must(v.respond(args, s, 200, "text/html; charset=utf-8"))
		return
	}
	if name == "" {
		return
	}
	wait, err := args.object(wvWebResourceRequestedGetDeferral)
	if err != nil {
		v.must(err)
		return
	}
	args.addRef()
	run, o := v.run, v.Options()
	go func() {
		f, size, err := page.OpenAsset(o.Assets, name)
		done := o.Post(func() {
			defer wait.release()
			defer args.release()
			switch {
			case err != nil:
				slog.Debug("webview: a page's file can't be read", "err", err)
			case v.run != run || v.closed:
				f.Close()
			default:
				s := newStream(f, size, func() { f.Close() })
				if err := v.respond(args, s, 200, page.TypeOf(name)); err != nil {
					slog.Debug("webview: give a page its file", "err", err)
				}
				s.release()
			}
			_ = wait.do(wvDeferralComplete)
		})
		if !done && err == nil {
			f.Close()
		}
	}()
}

func (v *View) respond(args, body object, code int, kind string) error {
	var lines []string
	for k, val := range page.Headers(kind) {
		lines = append(lines, k+": "+val)
	}
	slices.Sort(lines)
	head, err := wide(strings.Join(lines, "\r\n"))
	if err != nil {
		return err
	}
	reason, _ := wide(map[int]string{200: "OK", 403: "Forbidden"}[code])
	res, err := v.env.object(wvEnvironmentCreateWebResourceResponse, uintptr(body), uintptr(code), uintptr(unsafe.Pointer(reason)), uintptr(unsafe.Pointer(head)))
	runtime.KeepAlive(head)
	runtime.KeepAlive(reason)
	if err != nil {
		return err
	}
	defer res.release()
	return args.do(wvWebResourceRequestedPutResponse, uintptr(res))
}

func (v *View) navigate() {
	uri, _ := wide(page.URI)
	err := v.core.do(wvCoreNavigate, uintptr(unsafe.Pointer(uri)))
	runtime.KeepAlive(uri)
	if err != nil {
		v.later(func() { v.fail("load a page", err) })
	}
}

// ---- Its place ----

// Place moves the page within its window.
func (v *View) Place(at Rect) {
	if at != v.at {
		v.at = at
		v.log(v.place())
	}
}

func (v *View) place() error {
	if v.ctl == 0 {
		return nil
	}
	r := [4]int32{int32(v.at.X), int32(v.at.Y), int32(v.at.X + v.at.W), int32(v.at.Y + v.at.H)}
	defer runtime.KeepAlive(&r)
	if runtime.GOARCH == "arm64" {
		// ABI: put_Bounds takes a RECT by value, 16 bytes in two registers here.
		p := (*[2]uintptr)(unsafe.Pointer(&r))
		return v.ctl.do(wvControllerPutBounds, p[0], p[1])
	}
	return v.ctl.do(wvControllerPutBounds, uintptr(unsafe.Pointer(&r))) // and a pointer to a copy on x64
}

// Moved is the window itself having moved.
func (v *View) Moved() {
	if v.ctl != 0 {
		v.log(v.ctl.do(wvControllerNotifyParentWindowPositionChanged))
	}
}

// Show puts the page on screen or takes it off.
func (v *View) Show(on bool) {
	if on == v.shown {
		return
	}
	v.shown = on
	if v.ctl != 0 {
		v.log(v.ctl.do(wvControllerPutIsVisible, flag(on)))
	}
	if !on {
		v.hidePopups()
	}
}

// Focus gives the page the keyboard of its window, now or once there is a page.
func (v *View) Focus() {
	v.focus = true
	if v.ctl != 0 && v.shown && v.Options().Keys {
		v.log(v.ctl.do(wvControllerMoveFocus, 0))
	}
}

// Blur has a page that is still starting take no keyboard.
func (v *View) Blur() { v.focus = false }

// SetLight changes the color behind the page.
func (v *View) SetLight(on bool) {
	if on != v.light {
		v.light = on
		v.log(v.ground())
	}
}

func (v *View) ground() error {
	if v.ctl == 0 {
		return nil
	}
	c, scheme := style.Dark.Base, uintptr(schemeDark)
	if v.light {
		c, scheme = style.Light.Base, schemeLight
	}
	if err := v.prefer(scheme); err != nil {
		return err
	}
	ctl, err := v.ctl.as(&iidController2)
	if err != nil {
		return err
	}
	defer ctl.release()
	// ABI: COREWEBVIEW2_COLOR by value: the bytes A, R, G, B, in one register.
	return ctl.do(wvController2PutDefaultBackgroundColor, 0xff|uintptr(c.R)<<8|uintptr(c.G)<<16|uintptr(c.B)<<24)
}

// prefer has a page that knows both looks take the view's, not the one Windows is set to: they
// would differ on a full screen, which is always dark.
func (v *View) prefer(scheme uintptr) error {
	core, err := v.core.as(&iidV13)
	if err != nil {
		return err
	}
	defer core.release()
	p, err := core.object(wvV13GetProfile)
	if err != nil {
		return err
	}
	defer p.release()
	if err := p.do(wvProfilePutPreferredColorScheme, scheme); err != nil {
		return err
	}
	// That is for the browser's own menus. Under Wine it doesn't reach the page, so the page is told
	// by itself.
	name := "dark"
	if scheme == schemeLight {
		name = "light"
	}
	method, _ := wide("Emulation.setEmulatedMedia")
	media, _ := wide(`{"features":[{"name":"prefers-color-scheme","value":"` + name + `"}]}`)
	h := newHandler(iidCallDevToolsProtocolMethodCompletedHandler, func(code, _ uintptr) {
		if int32(uint32(code)) < 0 {
			slog.Debug("webview: give a page its look", "err", hresult(uint32(code)))
		}
	})
	defer h.release()
	err = v.core.do(wvCoreCallDevToolsProtocolMethod, uintptr(unsafe.Pointer(method)), uintptr(unsafe.Pointer(media)), uintptr(h))
	runtime.KeepAlive(method)
	runtime.KeepAlive(media)
	return err
}

func (v *View) log(err error) {
	if err != nil {
		slog.Debug("webview: change a page's place", "err", err)
	}
}

// ---- Windows of the browser's own ----

var popupHooks = map[uintptr]*View{} // UI thread

var popupShown = sync1(func() uintptr {
	// ABI: WINEVENTPROC(HWINEVENTHOOK, DWORD event, HWND, LONG object, LONG child, DWORD thread,
	// DWORD time), called on the thread that set the hook.
	return syscall.NewCallback(func(hook, _, hwnd, obj, _, _, _ uintptr) uintptr {
		if v := popupHooks[hook]; v != nil && int32(uint32(obj)) == 0 && hwnd != 0 {
			v.popup(windows.HWND(hwnd))
		}
		return 0
	})
})

// watchPopups looks after windows the browser opens beside the page: they lie over everything.
func (v *View) watchPopups() {
	r, _, _ := procSetWinEventHook.Call(eventObjectShow, eventObjectShow, 0, popupShown(), uintptr(v.pid), 0, 0)
	if r != 0 {
		v.hook = r
		popupHooks[r] = v
	}
}

func (v *View) popup(h windows.HWND) {
	if root, _, _ := procGetAncestor.Call(uintptr(h), gaRoot); windows.HWND(root) != h {
		return // inside the page's window
	}
	var name [64]uint16
	n, _ := windows.GetClassName(h, &name[0], int32(len(name)))
	// A tooltip is a window with the page's words that could lie over the HUD.
	if v.held || !v.shown || windows.UTF16ToString(name[:max(n, 0)]) == "tooltips_class32" {
		procShowWindowAsync.Call(uintptr(h), swHide)
		return
	}
	if v.Popup != nil {
		v.Popup(h)
	}
}

// Popups are the browser's windows on screen beside the page.
func (v *View) Popups() []windows.HWND {
	if v.pid == 0 {
		return nil
	}
	var out []windows.HWND
	enumPopups = func(h windows.HWND) {
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(h, &pid); err == nil && pid == v.pid && windows.IsWindowVisible(h) {
			out = append(out, h)
		}
	}
	_ = windows.EnumWindows(enumEach(), nil)
	enumPopups = nil
	return out
}

var (
	enumPopups func(windows.HWND) // UI thread
	enumEach   = sync1(func() uintptr {
		return syscall.NewCallback(func(h, _ uintptr) uintptr {
			enumPopups(windows.HWND(h))
			return 1
		})
	})
)

// hidePopups returns once none is on screen: a capture may be next. A browser that doesn't let go
// of one is ended.
func (v *View) hidePopups() {
	open := v.Popups()
	if len(open) == 0 {
		return
	}
	for _, h := range open {
		procShowWindowAsync.Call(uintptr(h), swHide)
	}
	for range 60 {
		if open = v.Popups(); len(open) == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = windows.TerminateProcess(v.proc, 1)
	_, _ = windows.WaitForSingleObject(v.proc, 1000)
}

// HoldMenus closes the menus a page has open and keeps them closed while on.
func (v *View) HoldMenus(on bool) {
	v.held = on
	if on {
		v.hidePopups()
	}
}

// ---- Its end ----

// memoryCounters is PROCESS_MEMORY_COUNTERS_EX.
type memoryCounters struct {
	size, faults uint32
	_            [8]uintptr
	private      uintptr
}

// tooLarge reports a process of the browser's over the limit.
func (v *View) tooLarge() bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ParentProcessID != v.pid {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		var m memoryCounters
		m.size = uint32(unsafe.Sizeof(m))
		r, _, _ := procGetProcessMemory.Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.size))
		windows.CloseHandle(h)
		if r != 0 && m.private > maxMemory {
			return true
		}
	}
	return false
}

// end closes the browser and sees that it is gone, hung or not. Its folder goes with it.
func (v *View) end() {
	v.run++
	if v.hook != 0 {
		procUnhookWinEvent.Call(v.hook)
		delete(popupHooks, v.hook)
		v.hook = 0
	}
	if v.ctl != 0 {
		v.log(v.ctl.do(wvControllerClose))
	}
	v.core.release()
	v.ctl.release()
	v.env.release()
	proc, folder := v.proc, v.folder
	v.proc, v.pid, v.folder = 0, 0, ""
	if proc != 0 || folder != "" {
		go bury(proc, folder)
	}
}

func bury(proc windows.Handle, folder string) {
	if proc != 0 {
		if ev, err := windows.WaitForSingleObject(proc, 1000); err != nil || ev != windows.WAIT_OBJECT_0 {
			_ = windows.TerminateProcess(proc, 1)
			_, _ = windows.WaitForSingleObject(proc, 2000)
		}
		windows.CloseHandle(proc)
	}
	if folder == "" {
		return
	}
	var err error
	for range 20 { // its last helpers hold files for a moment
		if err = os.RemoveAll(folder); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	slog.Debug("webview: remove a page's folder", "err", err)
}

// Close ends the page and its processes.
func (v *View) Close() {
	if v.closed {
		return
	}
	v.closed = true
	close(v.ticking)
	v.end()
}
