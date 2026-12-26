//go:build windows

package winhud

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procCreateActCtxW    = kernel32.NewProc("CreateActCtxW")
	procActivateActCtx   = kernel32.NewProc("ActivateActCtx")
	procDeactivateActCtx = kernel32.NewProc("DeactivateActCtx")
)

// controlsManifest asks for the themed common controls. The program's own manifest
// (internal/winres) doesn't, and a plain go build has none, so the settings thread activates this
// one for itself.
const controlsManifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
<dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls"
version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
</assembly>`

// actCtx is ACTCTXW.
type actCtx struct {
	size                  uint32
	flags                 uint32
	source                *uint16
	processorArchitecture uint16
	langID                uint16
	assemblyDirectory     *uint16
	resourceName          *uint16
	applicationName       *uint16
	module                uintptr
}

// controlsCtx is the one context of the process, never released. A library loaded within a context
// registers its window classes for that context alone, and the text control's is loaded once: with a
// context for each settings thread, only the first would find it.
var controlsCtx struct {
	mu sync.Mutex
	h  uintptr
}

// themedControls makes windows created on the calling (locked) thread use common controls 6
// until the returned function runs. Without it they work the same and look classic.
func themedControls() (release func(), err error) {
	h, err := controlsContext()
	if err != nil {
		return nil, err
	}
	var cookie uintptr
	// ABI: ActivateActCtx(HANDLE, ULONG_PTR* cookie) returns BOOL.
	if r, lastErr := call(procActivateActCtx, h, uintptr(unsafe.Pointer(&cookie))); r == 0 {
		return nil, failed("activate the controls context", lastErr)
	}
	release = func() {
		// ABI: DeactivateActCtx(DWORD flags, ULONG_PTR cookie).
		call(procDeactivateActCtx, 0, cookie)
	}
	if err := initCommonControls(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// controlsContext makes the context once; a failure is tried again by the next thread.
func controlsContext() (uintptr, error) {
	controlsCtx.mu.Lock()
	defer controlsCtx.mu.Unlock()
	if controlsCtx.h != 0 {
		return controlsCtx.h, nil
	}
	f, err := os.CreateTemp("", "fazai-controls-*.manifest")
	if err != nil {
		return 0, fmt.Errorf("winhud: write the controls manifest: %w", err)
	}
	// Windows reads the file while it creates the context and not again.
	defer os.Remove(f.Name())
	_, werr := f.WriteString(controlsManifest)
	if err := errors.Join(werr, f.Close()); err != nil {
		return 0, fmt.Errorf("winhud: write the controls manifest: %w", err)
	}
	path, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		return 0, err
	}
	a := actCtx{source: path}
	a.size = uint32(unsafe.Sizeof(a))
	// ABI: CreateActCtxW(const ACTCTXW*) returns a HANDLE, INVALID_HANDLE_VALUE on failure.
	h, lastErr := call(procCreateActCtxW, uintptr(unsafe.Pointer(&a)))
	runtime.KeepAlive(&a)
	runtime.KeepAlive(path)
	if h == 0 || h == ^uintptr(0) {
		return 0, failed("create the controls context", lastErr)
	}
	controlsCtx.h = h
	return h, nil
}

// initCommonControls loads the comctl32 the active context names, not the system32 one the
// process may already hold, and registers its classes.
func initCommonControls() error {
	lib, err := windows.LoadLibrary("comctl32.dll")
	if err != nil {
		return fmt.Errorf("winhud: load the common controls: %w", err)
	}
	proc, err := windows.GetProcAddress(lib, "InitCommonControlsEx")
	if err != nil {
		return fmt.Errorf("winhud: find InitCommonControlsEx: %w", err)
	}
	icc := struct{ size, classes uint32 }{8, 0x4000 | 0x0004} // ICC_STANDARD_CLASSES, ICC_BAR_CLASSES for sliders
	// ABI: InitCommonControlsEx(const INITCOMMONCONTROLSEX*) returns BOOL.
	r, _, _ := syscall.SyscallN(proc, uintptr(unsafe.Pointer(&icc)))
	runtime.KeepAlive(&icc)
	if r == 0 {
		return errors.New("winhud: initialise the common controls failed")
	}
	return nil
}
