package winhud

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
)

// TestLiveStageKeys takes the keyboard from a full screen: Esc closes it all the same, unless the
// user can see the window that has it.
func TestLiveStageKeys(t *testing.T) {
	l := startLiveStage(t)
	open := func() *winView {
		t.Helper()
		w := l.show(gridView(core.ViewFullscreen, 6))
		l.until("the keyboard", w.foreground)
		return w
	}
	steal := func() { call(procSetForegroundWindow, l.under.Hwnd) }
	asked := func(w *winView) (yes bool) {
		l.ui(func() { yes = w.escAsked })
		return yes
	}
	closes := func(what string) {
		t.Helper()
		l.press("esc")
		l.wait(core.ViewClosed)
		l.until(what, func() bool { return l.view() == nil })
	}

	w := open()
	steal()
	l.until("the keyboard back, lost at once", w.foreground)
	time.Sleep(settleKeys + 300*time.Millisecond)

	steal()
	l.until("Esc without the keyboard", func() bool { return w.escAsked && !w.foreground() })
	if err := l.h.Overlay().PassThrough(context.Background(), func() error {
		if asked(w) {
			t.Error("the view would take an Esc of fazai's own")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(settleKeys + 300*time.Millisecond)
	steal()
	l.until("Esc without the keyboard again", func() bool { return w.escAsked && !w.foreground() })
	closes("closed with Esc, without the keyboard")

	// During a turn Esc stops fazai and isn't for the view.
	w = open()
	l.ctl.Submit("delete the old invoices")
	l.until("given back", func() bool { return !w.foreground() })
	if asked(w) {
		t.Error("the view takes Esc during a turn")
	}
	// Whatever gives it the keyboard now, fazai types into the window underneath.
	l.ui(func() { call(procSetForegroundWindow, w.hwnd) })
	l.until("given back again", func() bool { return !w.foreground() })
	l.ctl.Cancel()
	l.until("idle", func() bool { return !busyState(l.ctl.Status().State) && (w.foreground() || w.escAsked) })
	closes("closed with Esc after a turn")

	// A window over the full screen is what the user looks at: its Esc is its own.
	w = open()
	time.Sleep(settleKeys + 300*time.Millisecond)
	put := func(after uintptr) {
		call(procSetWindowPos, l.under.Hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
	put(hwndTopmost)
	steal()
	l.until("the keyboard gone", func() bool { return !w.foreground() })
	time.Sleep(500 * time.Millisecond)
	if !above(l.under.Hwnd, w.hwnd) {
		t.Fatal("the window isn't over the view, so this shows nothing")
	}
	l.press("esc")
	l.quiet()
	if !windows.IsWindowVisible(windows.HWND(w.hwnd)) || asked(w) {
		t.Error("an Esc for the window above closed the view")
	}
	put(^uintptr(1)) // HWND_NOTOPMOST
	l.until("Esc once it is underneath", func() bool { return w.escAsked })
	closes("closed with Esc")
}
