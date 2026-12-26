//go:build darwin

// Package webview shows an untrusted HTML page with the web engine of the system, which is opened
// at run time and may be missing: WebKitGTK 6 in a GTK widget, WebView2 in a window on Windows
// and WKWebView in a view on macOS, where package webkit has the page. What a page may do is in
// package page.
package webview

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/nathabonfim59/fazai/internal/ui/cocoa"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
	"github.com/nathabonfim59/fazai/internal/ui/webview/webkit"
)

var loaded struct {
	mu     sync.Mutex
	done   bool
	failed string
}

// Status is "" when pages can be shown here, else why not. WebKit is part of macOS; Load is what
// tries whether this one can be held to the rules.
func Status() string {
	if why := page.Refused(); why != "" {
		return why
	}
	if err := cocoa.Available(); err != nil {
		return err.Error()
	}
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	return loaded.failed
}

// Load prepares WebKit, once. It takes a moment and waits for the main thread, so call it from
// another.
func Load() error {
	if s := Status(); s != "" {
		return errors.New(s)
	}
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	if !loaded.done {
		if err := load(); err != nil {
			loaded.failed = "WebKit can't be used for pages: " + err.Error()
		}
		loaded.done = true
	}
	if loaded.failed != "" {
		return errors.New(loaded.failed)
	}
	return nil
}

// load has WebKit compile the block list. It insists on a folder for that; the list is always the
// same, and nothing of a page goes there.
func load() error {
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(cache, "fazai", "page-rules")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("make a folder: %w", err)
	}
	return cocoa.PrepareWeb(webkit.Rules(), dir)
}
