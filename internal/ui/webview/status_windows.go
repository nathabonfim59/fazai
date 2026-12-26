//go:build windows

package webview

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
)

// WebView2 is the web engine Windows keeps up to date itself. Microsoft's loader is a library to
// ship; all it does is find the runtime and call one function of it, which is done here.

const (
	runtimeKey = `Software\Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	policyKey  = `Software\Policies\Microsoft\Edge\WebView2\`
	createName = "CreateWebViewEnvironmentWithOptionsInternal"
	// oldest has everything the page is held in with: requests of every kind can be answered here
	// since 125.
	oldest = 125

	noRuntime  = "Microsoft Edge WebView2 Runtime isn't installed"
	oldRuntime = "Microsoft Edge WebView2 Runtime is too old and needs an update"
	noArch     = "pages need a 64-bit fazai"
)

// overrides are variables that make WebView2 run with other arguments, from another folder or
// with a debugger attached. Any of them could undo what holds a page in.
var overrides = []string{
	"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", "WEBVIEW2_USER_DATA_FOLDER",
	"WEBVIEW2_PIPE_FOR_SCRIPT_DEBUGGER", "WEBVIEW2_WAIT_FOR_SCRIPT_DEBUGGER", "WEBVIEW2_USE_EDGE_VIEW",
}

// policies are the same, set in the registry.
var policies = []string{"AdditionalBrowserArguments", "BrowserExecutableFolder", "UserDataFolder"}

var loaded struct {
	mu     sync.Mutex
	done   bool
	failed string
	create uintptr
}

// Status is "" when pages can be shown here, else why not. It only looks; Load is what tries.
func Status() string {
	if why := page.Refused(); why != "" {
		return why
	}
	loaded.mu.Lock()
	done, failed := loaded.done, loaded.failed
	loaded.mu.Unlock()
	if done && failed != "" {
		return failed
	}
	if why := overridden(); why != "" {
		return why
	}
	if done {
		return ""
	}
	_, why := findRuntime()
	return why
}

func overridden() string {
	for _, name := range overrides {
		if os.Getenv(name) != "" {
			return "WebView2 is changed by fazai's environment (" + name + ")"
		}
	}
	for _, name := range policies {
		for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
			k, err := registry.OpenKey(root, policyKey+name, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			names, err := k.ReadValueNames(1)
			k.Close()
			if len(names) > 0 || err == nil {
				return "WebView2 is changed by a policy on this computer (" + name + ")"
			}
		}
	}
	return ""
}

// findRuntime is the library of the installed runtime.
func findRuntime() (dll, why string) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		return "", noArch
	}
	why = noRuntime
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, runtimeKey, registry.QUERY_VALUE|registry.WOW64_32KEY)
		if err != nil {
			continue
		}
		dir, _, err := k.GetStringValue("EBWebView")
		k.Close()
		if err != nil || !filepath.IsAbs(dir) {
			continue
		}
		if major(filepath.Base(dir)) < oldest {
			why = oldRuntime
			continue
		}
		dll := filepath.Join(dir, "EBWebView", arch, "EmbeddedBrowserWebView.dll")
		if _, err := os.Stat(dll); err == nil {
			return dll, ""
		}
	}
	return "", why
}

func major(version string) int {
	first, _, _ := strings.Cut(version, ".")
	n, err := strconv.Atoi(first)
	if err != nil {
		return 0
	}
	return n
}

// Load opens the library, once. It takes a moment the first time, so call it from any thread but
// the UI's.
func Load() error {
	if s := Status(); s != "" {
		return errors.New(s)
	}
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	if !loaded.done {
		loaded.failed = load()
		loaded.done = true
	}
	if loaded.failed != "" {
		return errors.New(loaded.failed)
	}
	return nil
}

func load() string {
	dll, why := findRuntime()
	if why != "" {
		return why
	}
	lib, err := windows.LoadLibraryEx(dll, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		return fmt.Sprintf("WebView2 can't be loaded: %v", err)
	}
	if loaded.create, err = windows.GetProcAddress(lib, createName); err != nil {
		return "WebView2 can't be loaded: it has no " + createName
	}
	sweep()
	return ""
}

// ---- The folder WebView2 insists on ----

const folderName = "fazai-page-"

// newFolder is an empty folder for one page's browser. The page is shown in a private profile, so
// nothing of it is written there; what the browser itself writes goes with the folder.
func newFolder() (string, error) {
	return os.MkdirTemp("", folderName+strconv.Itoa(os.Getpid())+"-")
}

// sweep removes folders left by a fazai that was ended before it could.
func sweep() {
	dirs, err := filepath.Glob(filepath.Join(os.TempDir(), folderName+"*"))
	if err != nil {
		return
	}
	for _, d := range dirs {
		owner, _, ok := strings.Cut(strings.TrimPrefix(filepath.Base(d), folderName), "-")
		pid, err := strconv.ParseUint(owner, 10, 32)
		if !ok || err != nil || running(uint32(pid)) {
			continue
		}
		_ = os.RemoveAll(d)
	}
}

func running(pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err != nil || ev == uint32(windows.WAIT_TIMEOUT)
}
