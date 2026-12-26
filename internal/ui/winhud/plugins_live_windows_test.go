package winhud

import (
	"context"
	"fmt"
	"image"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/winsys/wintest"
)

// TestLivePluginsWindow drives the plugins window on a real desktop with real clicks and keys:
// first the user's, then fazai's own under its guard.
func TestLivePluginsWindow(t *testing.T) {
	wintest.RequireLiveInput(t)
	if err := win32.EnableDPIAwareness(); err != nil {
		t.Log("DPI awareness:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	in := win32.NewInput()
	t.Cleanup(func() { _ = in.ReleaseAll(context.Background()) })
	host := fake.NewPlugins()
	h := New()
	h.SetPlugins(host)
	runCtx, stop := context.WithCancel(ctx)
	ran := make(chan error, 1)
	go func() { ran <- h.Run(runCtx, fake.New()) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-ran:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Run did not return")
		}
	})
	p := h.prefs.plugs
	on := func(fn func()) {
		t.Helper()
		done := make(chan struct{})
		if err := h.prefs.q.post(func() { defer close(done); fn() }); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("settings thread stuck")
		}
	}
	settle := func() { time.Sleep(300 * time.Millisecond) }
	has := func(key string) (ok bool) {
		on(func() { ok = p.form != nil && p.form.ids[key] != 0 })
		return ok
	}
	centre := func(key string) (at desktop.Point) {
		t.Helper()
		on(func() {
			id := p.form.ids[key]
			if id == 0 {
				t.Errorf("no control %q", key)
				return
			}
			p.form.reveal(id)
			r := windowRect(p.rows.ctls[id])
			at = desktop.Point{X: float64(r.left+r.right) / 2, Y: float64(r.top+r.bottom) / 2}
		})
		return at
	}
	click := func(key string) {
		t.Helper()
		if err := in.Click(ctx, centre(key), desktop.ButtonLeft, 1); err != nil {
			t.Fatal(err)
		}
		settle()
	}
	key := func(chord ...string) {
		t.Helper()
		if err := in.Keys(ctx, chord); err != nil {
			t.Fatal(err)
		}
		settle()
	}
	focus := func() (k string) {
		on(func() { k = p.form.keys[p.rows.ids[getFocus()]] })
		return k
	}
	visible := func(hwnd uintptr) bool { return windows.IsWindowVisible(windows.HWND(hwnd)) }
	frame := func(scene string) {
		t.Helper()
		var img *image.NRGBA
		onHUDThread(t, h, func() { call(procSetWindowDisplayAffinity, p.hwnd, 0) })
		time.Sleep(200 * time.Millisecond)
		s := &win32.Screen{GDIOnly: true}
		c, err := s.Capture(ctx, "")
		s.Close()
		if err != nil {
			t.Fatal(err)
		}
		r := windowRect(p.hwnd)
		img = image.NewNRGBA(image.Rect(0, 0, int(r.right-r.left), int(r.bottom-r.top)))
		for y := range img.Rect.Dy() {
			for x := range img.Rect.Dx() {
				img.Set(x, y, c.Image.At(int(r.left)+x, int(r.top)+y))
			}
		}
		onHUDThread(t, h, func() { _ = (win32OverlayPlatform{}).exclude(p.hwnd) })
		emitFrame(t, scene, img)
	}

	p.open()
	sbWaitFor(ctx, t, "the window", func() bool { return has("gallery/row") && visible(p.hwnd) })
	settle()
	traceInput(t, on, p.since.Load, p.on.host.guarded, func() string { return fmt.Sprintf("the focus is on %#x", getFocus()) })
	frame("plugins-01-closed")
	click("gallery/row")
	frame("plugins-02-folders")
	click("gallery/row")

	// Turning one on asks, with the focus on Cancel; Enter there grants nothing.
	click("steps/on")
	frame("plugins-03-question")
	if got := focus(); got != "steps/cancel" {
		t.Fatalf("the focus is on %q", got)
	}
	key("enter")
	if host.List()[1].Enabled || has("steps/yes") {
		t.Fatal("Enter on the question granted it, or left it open")
	}
	click("steps/on")

	// fazai's own click, where the button that grants is.
	yes := centre("steps/yes")
	if err := h.Overlay().PassThrough(ctx, func() error {
		if visible(p.hwnd) {
			t.Error("the window stays up for fazai's input")
		}
		return in.Click(ctx, yes, desktop.ButtonLeft, 1)
	}); err != nil {
		t.Fatal(err)
	}
	settle()
	if host.List()[1].Enabled {
		t.Fatal("fazai granted a permission to a plugin")
	}
	sbWaitFor(ctx, t, "the window back", func() bool { return visible(p.hwnd) })
	click("steps/yes")
	sbWaitFor(ctx, t, "the user's own yes", func() bool { return host.List()[1].Enabled })

	click("clips/row")
	frame("plugins-04-settings")
	click("clips/setting/seconds")
	key("ctrl", "a")
	if err := in.Type(ctx, "12"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond) // the list is read again meanwhile
	if got := focus(); got != "clips/setting/seconds" || host.List()[2].Settings[1].Value != 8.0 {
		t.Errorf("reading the list again moved the focus to %q or sent the text", got)
	}
	key("tab")
	sbWaitFor(ctx, t, "the number", func() bool { return host.List()[2].Settings[1].Value == 12.0 })
	from := centre("clips/setting/quality")
	if err := in.Click(ctx, from, desktop.ButtonLeft, 1); err != nil {
		t.Fatal(err)
	}
	key("home")
	sbWaitFor(ctx, t, "the slider", func() bool { return host.List()[2].Settings[2].Value == 10.0 })
	click("clips/setting/shape/pick/square")
	sbWaitFor(ctx, t, "the choice", func() bool { return host.List()[2].Settings[4].Value == "square" })
	click("clips/setting/style/open")
	frame("plugins-05-changed")
	centre("clips/setting/drafts/add")
	settle()
	frame("plugins-06-paths")

	// The system's chooser goes before fazai clicks anything, and what it held is dropped.
	click("clips/setting/photos/add")
	chooser := func() (open []uintptr) {
		on(func() {
			if c := p.chooser; c != nil {
				c.mu.Lock()
				thread := c.thread
				c.mu.Unlock()
				if thread != 0 {
					open = threadWindows(thread)
				}
			}
		})
		return open
	}
	sbWaitFor(ctx, t, "the chooser", func() bool { return len(chooser()) > 0 })
	settle()
	frame("plugins-07-chooser")
	dialogs := chooser()
	if err := h.Overlay().PassThrough(ctx, func() error {
		if slices.ContainsFunc(dialogs, visible) {
			t.Error("the chooser stays up for fazai's input")
		}
		if uintptr(windows.GetForegroundWindow()) == p.hwnd {
			t.Error("the hidden window has the keyboard during fazai's input")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sbWaitFor(ctx, t, "the chooser forgotten", func() bool { return len(chooser()) == 0 })
	if n := len(host.List()[2].Settings[6].Value.([]string)); n != 2 {
		t.Errorf("the closed chooser changed the list to %d paths", n)
	}
	// The keyboard stays where fazai worked. The user comes back to the window, and to the button
	// that opened the chooser.
	// With a click on nothing, in the margin: a program may not take the keyboard back by itself.
	r := windowRect(p.hwnd)
	if err := in.Click(ctx, desktop.Point{X: float64(r.left) + 14, Y: float64(r.top+r.bottom) / 2}, desktop.ButtonLeft, 1); err != nil {
		t.Fatal(err)
	}
	sbWaitFor(ctx, t, "the button again", func() bool { return focus() == "clips/setting/photos/add" })
	key("escape")
	sbWaitFor(ctx, t, "Esc", func() bool { return !visible(p.hwnd) })
}
