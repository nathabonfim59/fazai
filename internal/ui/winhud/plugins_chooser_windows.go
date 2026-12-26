package winhud

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ui/copybook"
	"github.com/nathabonfim59/fazai/internal/ui/plugins"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// Windows' own file dialog, for the paths a plugin may use. Choosing one is the user's yes, and
// the dialog isn't fazai's to filter input for, so every guard closes it, as it does the tray
// menu, before fazai captures or clicks anything.

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
)

const (
	// Slots of IFileOpenDialog, IShellItemArray and IShellItem.
	dialogShow       = 3
	dialogSetOptions = 9
	dialogGetOptions = 10
	dialogSetTitle   = 17
	dialogSetOK      = 18
	dialogGetResults = 27
	itemsGetCount    = 7
	itemsGetItemAt   = 8
	itemGetName      = 5

	fosNoChangeDir = 0x8
	fosPickFolders = 0x20
	fosFileSystem  = 0x40
	fosMulti       = 0x200
	fosPathExists  = 0x800
	fosFileExists  = 0x1000
	fosDontAdd     = 0x2000000

	sigdnFileSysPath = 0x80058000
	hrCancelled      = 0x800704C7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)

	idCancel = 2
	// chooserPoll and chooserPollMax bound how often a dialog is told to close.
	chooserPoll    = 20 * time.Millisecond
	chooserPollMax = 100 * time.Millisecond
	// chooserWait bounds how long a guard waits for the dialog to close. A slow or cold machine
	// needs more than a second, and giving up makes fazai's action fail.
	chooserWait = 10 * time.Second
	maxPicked   = 200
)

var errChooserOpen = errors.New("winhud: the file chooser did not close")

// fileChooser is one opening of the dialog. It is a surface of the overlay's: shown once, and
// closed for good when it has to go.
type fileChooser struct {
	owner  uintptr
	what   plugins.Pick
	answer func(paths []string, err error)    // once, from any goroutine; no paths when cancelled
	open   func(winsys.Object) winsys.HRESULT // IModalWindow.Show; tests put a slow one here
	wait   time.Duration                      // awaitClosed's bound
	ended  chan struct{}                      // closed by over once no window of it can be left
	over   func()

	mu      sync.Mutex
	thread  uint32
	started bool
	stopped bool
}

var _ slowToClose = (*fileChooser)(nil)

func newFileChooser(owner uintptr, what plugins.Pick) *fileChooser {
	c := &fileChooser{owner: owner, what: what, wait: chooserWait, ended: make(chan struct{})}
	c.over = sync.OnceFunc(func() { close(c.ended) })
	c.open = func(d winsys.Object) winsys.HRESULT { return winsys.Call(d, dialogShow, owner) }
	return c
}

// begin opens the dialog on a thread of its own, once.
func (c *fileChooser) begin() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started || c.stopped {
		return
	}
	c.started = true
	go c.run()
}

// drop ends a chooser that never opened.
func (c *fileChooser) drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.started && !c.stopped {
		c.stopped = true
		c.over()
		c.answer(nil, nil)
	}
}

func (c *fileChooser) run() {
	// Never unlocked: the thread and anything left on it end together.
	runtime.LockOSThread()
	paths, err := c.show()
	c.over()
	c.answer(paths, err)
}

func (c *fileChooser) show() ([]string, error) {
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != windows.Errno(sFalse) {
		return nil, fmt.Errorf("winhud: initialize COM: %w", err)
	}
	defer windows.CoUninitialize()
	d, err := winsys.CreateInstance(&clsidFileOpenDialog, &iidFileOpenDialog)
	if err != nil {
		return nil, err
	}
	defer winsys.Release(d)
	var options uint32
	if err := winsys.Check("read the chooser's options", winsys.Call(d, dialogGetOptions, uintptr(unsafe.Pointer(&options)))); err != nil {
		return nil, err
	}
	options |= fosNoChangeDir | fosFileSystem | fosMulti | fosPathExists | fosDontAdd
	if c.what.Files {
		options |= fosFileExists
	} else {
		options |= fosPickFolders
	}
	if err := winsys.Check("set the chooser's options", winsys.Call(d, dialogSetOptions, uintptr(options))); err != nil {
		return nil, err
	}
	for slot, text := range map[int]string{dialogSetTitle: c.what.Title(), dialogSetOK: copybook.Text(copybook.PluginsAdd)} {
		s, err := windows.UTF16PtrFromString(text)
		if err != nil {
			return nil, err
		}
		hr := winsys.Call(d, slot, uintptr(unsafe.Pointer(s)))
		runtime.KeepAlive(s)
		// The title says what choosing allows: without it nothing is asked.
		if err := winsys.Check("name the chooser", hr); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	c.thread = windows.GetCurrentThreadId()
	stopped := c.stopped
	c.mu.Unlock()
	if stopped {
		return nil, nil
	}
	hr := c.open(d)
	// Its windows are gone. Freeing the dialog can take the shell a while longer, and no guard has
	// to wait for that.
	c.over()
	if hr == hrCancelled {
		return nil, nil
	}
	if err := winsys.Check("show the chooser", hr); err != nil {
		return nil, err
	}
	var items winsys.Object
	if err := winsys.Check("read the choice", winsys.Call(d, dialogGetResults, uintptr(unsafe.Pointer(&items)))); err != nil {
		return nil, err
	}
	defer winsys.Release(items)
	var n uint32
	if err := winsys.Check("count the choice", winsys.Call(items, itemsGetCount, uintptr(unsafe.Pointer(&n)))); err != nil {
		return nil, err
	}
	var paths []string
	for i := range min(n, maxPicked) {
		path, err := pathOfItem(items, i)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func pathOfItem(items winsys.Object, i uint32) (string, error) {
	var item winsys.Object
	if err := winsys.Check("read a chosen item", winsys.Call(items, itemsGetItemAt, uintptr(i), uintptr(unsafe.Pointer(&item)))); err != nil {
		return "", err
	}
	defer winsys.Release(item)
	var name *uint16 // COM's memory, freed below
	if err := winsys.Check("read a chosen path", winsys.Call(item, itemGetName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name)))); err != nil {
		return "", err
	}
	if name == nil {
		return "", errors.New("winhud: a chosen item has no path")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name), nil
}

// close tells the dialog to go, and any box it opened itself, without waiting. It is told until it
// does: one still being made, or busy with a slow folder, takes no notice at first.
func (c *fileChooser) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	c.stopped = true
	if c.started {
		go c.keepClosing()
	}
}

func (c *fileChooser) keepClosing() {
	for wait := chooserPoll; ; wait = min(2*wait, chooserPollMax) {
		c.mu.Lock()
		thread := c.thread
		c.mu.Unlock()
		if thread != 0 {
			for _, h := range threadWindows(thread) {
				// ABI: PostMessageW(HWND, UINT, WPARAM, LPARAM) returns BOOL. Not a send: the box
				// may be busy, and what matters is that the thread ends.
				call(procPostMessageW, h, wmCommand, idCancel, 0)
			}
		}
		select {
		case <-c.ended:
			return
		case <-time.After(wait):
		}
	}
}

// closeWithOwner closes the dialog on its owner's thread, which is about to destroy the owner. It
// waits only shortly and answers what is sent meanwhile: the dialog tells its owner that it ends,
// and neither would go on otherwise.
func (c *fileChooser) closeWithOwner() {
	c.close()
	var m msg
	for deadline := time.Now().Add(guardSendWait); time.Now().Before(deadline); {
		// ABI: PeekMessageW as in pump, with PM_NOREMOVE: it delivers sent messages and takes none.
		call(procPeekMessageW, uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0)
		runtime.KeepAlive(&m)
		select {
		case <-c.ended:
			return
		case <-time.After(chooserPoll):
		}
	}
}

// awaitClosed implements slowToClose.
func (c *fileChooser) awaitClosed() error {
	c.mu.Lock()
	started := c.started
	c.mu.Unlock()
	if !started {
		return nil
	}
	t := time.NewTimer(c.wait)
	defer t.Stop()
	select {
	case <-c.ended:
	case <-t.C:
		return errChooserOpen
	}
	// A dialog that ends gives the keyboard to its owner, also one the guard has hidden, and what
	// fazai types next would be lost there.
	leaveForeground(c.owner)
	return nil
}

// threadWindows lists the visible top-level windows of a thread.
func threadWindows(thread uint32) (out []uintptr) {
	var h uintptr
	for range 10000 { // the order can change while it is walked
		// ABI: FindWindowExW(HWND parent, HWND after, LPCWSTR class, LPCWSTR title) returns the
		// next top-level window with a NULL parent, NULL after the last.
		if h, _ = call(procFindWindowExW, 0, h, 0, 0); h == 0 {
			break
		}
		if t, err := windows.GetWindowThreadProcessId(windows.HWND(h), nil); err == nil && t == thread && windows.IsWindowVisible(windows.HWND(h)) {
			out = append(out, h)
		}
	}
	return out
}

// handle is no window, so that no capture counts on the dialog being left out of it.
func (c *fileChooser) handle() uintptr { return 0 }

func (c *fileChooser) setVisible(on bool) error {
	if on {
		c.begin()
		return nil
	}
	c.mu.Lock()
	started := c.started
	c.mu.Unlock()
	if started { // registering hides it first, and it can still open then
		c.close()
	}
	return nil
}

func (c *fileChooser) setPassThrough(on bool) error {
	if on {
		return errWindowTakesInput
	}
	return nil
}

func (c *fileChooser) present(*canvas, int, int) error {
	return errors.New("winhud: the file chooser draws itself")
}

func (c *fileChooser) destroy() error { return nil }

// guardChooser puts c under the guards and opens it, unless one holds. UI thread.
func (h *HUD) guardChooser(c *fileChooser) {
	ref, err := h.ov.register(roleWindow, c)
	if err != nil {
		slog.Warn("winhud: guard the file chooser", "err", err)
		c.drop()
		return
	}
	if err := ref.setIntended(true); err != nil || !ref.shownNow() {
		c.drop() // a guard holds
	}
	go func() {
		<-c.ended
		if err := h.q.post(func() { _ = ref.unregister() }); err != nil {
			slog.Debug("winhud: release the file chooser", "err", err)
		}
	}()
}
