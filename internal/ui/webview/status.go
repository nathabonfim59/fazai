//go:build linux

package webview

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	library = "libwebkitgtk-6.0.so.4"

	noLibrary  = "WebKitGTK 6 isn't installed (package webkitgtk-6.0)"
	noBwrap    = "bubblewrap isn't installed, and pages run in its sandbox"
	noProxy    = "xdg-dbus-proxy isn't installed, and WebKit's sandbox needs it"
	badBwrap   = "WebKit's sandbox can't start here"
	noSandbox  = "WebKit's sandbox is turned off in fazai's environment (" + sandboxOff + ")"
	badLibrary = "WebKitGTK 6 can't be loaded"

	sandboxOff = "WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS"
)

var loaded struct {
	mu     sync.Mutex
	done   bool
	failed string
}

// Status is "" when pages can be shown here, else why not. It only looks for files; Load is what
// tries.
func Status() string {
	loaded.mu.Lock()
	done, failed := loaded.done, loaded.failed
	loaded.mu.Unlock()
	if done {
		return failed
	}
	if v := os.Getenv(sandboxOff); v != "" && v != "0" {
		return noSandbox
	}
	if !installed() {
		return noLibrary
	}
	// Without these WebKit ends the whole program instead of reporting an error.
	if _, err := exec.LookPath("bwrap"); err != nil {
		return noBwrap
	}
	if _, err := exec.LookPath("xdg-dbus-proxy"); err != nil {
		return noProxy
	}
	return ""
}

// installed looks for the library where the dynamic loader does.
func installed() bool {
	dirs := append(filepath.SplitList(os.Getenv("LD_LIBRARY_PATH")), "/usr/lib", "/usr/lib64", "/lib64")
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(d, library)); err == nil {
			return true
		}
	}
	cache, err := os.ReadFile("/etc/ld.so.cache")
	return err == nil && bytes.Contains(cache, []byte(library))
}

// Load opens the library and tries the sandbox, once. It takes a moment the first time, so call
// it from any thread but GTK's.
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// As WebKit starts its own processes. Some systems forbid user namespaces.
	out, err := exec.CommandContext(ctx, "bwrap", "--unshare-all", "--die-with-parent",
		"--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "true").CombinedOutput()
	if err != nil {
		why := strings.TrimSpace(string(out))
		if why == "" {
			why = err.Error()
		}
		return badBwrap + ": " + why
	}
	if why := open(); why != "" {
		return badLibrary + ": " + why
	}
	return ""
}
