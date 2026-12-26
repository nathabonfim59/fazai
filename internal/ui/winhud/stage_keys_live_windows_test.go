package winhud

import (
	"context"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
)

// liveHand stands in for the takeover watcher, which hears nothing of keys a test makes.
type liveHand struct {
	mu     sync.Mutex
	at     time.Time
	notify func()
}

func (h *liveHand) Last(int) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.at
}
func (h *liveHand) Ready() error { return nil }
func (h *liveHand) Stop()        {}

// esc is the user pressing Esc. The key goes first: with the view closed before it is sent, it would
// go to whatever has the keyboard then.
func (l *liveStage) esc() {
	l.t.Helper()
	at := time.Now()
	l.press("esc")
	if h := l.hand; h != nil {
		h.mu.Lock()
		h.at = at
		notify := h.notify
		h.mu.Unlock()
		notify()
	}
}

// TestLiveStageKeys takes the keyboard from a full screen: Esc closes it all the same, unless the
// user can see the window that has it, and that window gets its Esc either way.
func TestLiveStageKeys(t *testing.T) {
	l := startLiveStage(t)
	open := func() *winView {
		t.Helper()
		w := l.show(gridView(core.ViewFullscreen, 6))
		l.until("the keyboard", w.foreground)
		return w
	}
	steal := func() { call(procSetForegroundWindow, l.under.Hwnd) }
	lose := func(w *winView) {
		t.Helper()
		time.Sleep(settleKeys + 300*time.Millisecond)
		steal()
		l.until("the keyboard gone", func() bool { return !w.foreground() })
	}
	closes := func(what string) {
		t.Helper()
		l.esc()
		l.wait(core.ViewClosed)
		l.until(what, func() bool { return l.view() == nil })
	}
	passedOn := func() {
		t.Helper()
		for end := time.After(3 * time.Second); ; {
			select {
			case e := <-l.under.Events:
				if e.Msg == wmKeyDown {
					return
				}
			case <-end:
				t.Error("the window with the keyboard got no Esc")
				return
			}
		}
	}

	w := open()
	steal()
	l.until("the keyboard back, lost at once", w.foreground)
	lose(w)
	closes("closed with Esc, without the keyboard")
	passedOn()

	// During a turn Esc stops fazai and isn't for the view.
	w = open()
	l.ctl.Submit("delete the old invoices")
	l.until("given back", func() bool { return !w.foreground() })
	l.esc()
	// Whatever gives it the keyboard now, fazai types into the window underneath.
	l.ui(func() { call(procSetForegroundWindow, w.hwnd) })
	l.until("given back again", func() bool { return !w.foreground() })
	l.ctl.Cancel()
	l.until("idle", func() bool { return !busyState(l.ctl.Status().State) })
	l.quiet()
	closes("closed with Esc after a turn")

	// A window over the full screen is what the user looks at: its Esc is its own.
	w = open()
	put := func(after uintptr) {
		call(procSetWindowPos, l.under.Hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
	lose(w)
	put(hwndTopmost)
	time.Sleep(500 * time.Millisecond)
	if !above(l.under.Hwnd, w.hwnd) || w.foreground() {
		t.Fatal("the window isn't over the view with the keyboard, so this shows nothing")
	}
	l.esc()
	l.quiet()
	if !windows.IsWindowVisible(windows.HWND(w.hwnd)) {
		t.Error("an Esc for the window above closed the view")
	}
	passedOn()
	put(^uintptr(1)) // HWND_NOTOPMOST
	closes("closed with Esc once that is underneath")

	// fazai's own Esc is no press of the user's.
	w = open()
	lose(w)
	if err := l.h.Overlay().PassThrough(context.Background(), func() error {
		l.press("esc")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	l.quiet()
	closes("closed with the user's Esc")
}
