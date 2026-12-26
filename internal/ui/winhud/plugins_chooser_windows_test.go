package winhud

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ui/plugins"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// slowChooser is a chooser whose dialog is a plain window, far off the screen: it appears after
// opening, and only looks at its messages once busy is over. It tells owner that it ends, as the
// system's does. entered closes when the dialog is asked for, before it is on screen.
func slowChooser(t *testing.T, owner uintptr, opening time.Duration, busy <-chan struct{}) (c *fileChooser, entered chan struct{}) {
	t.Helper()
	keepGUIThread()
	c, entered = newFileChooser(owner, plugins.Pick{}), make(chan struct{})
	c.answer = func(paths []string, err error) {
		if len(paths) != 0 || err != nil {
			t.Errorf("a closed chooser answered %q, %v", paths, err)
		}
	}
	c.open = func(winsys.Object) winsys.HRESULT {
		close(entered)
		time.Sleep(opening)
		class, _ := windows.UTF16PtrFromString("STATIC")
		h, err := call(procCreateWindowExW, wsExToolWindow|wsExNoActivate, uintptr(unsafe.Pointer(class)), 0, wsPopup|wsVisible,
			^uintptr(4999), 0, 50, 50, 0, 0, 0, 0)
		runtime.KeepAlive(class)
		if h == 0 {
			t.Errorf("make the dialog: %v", err)
			return hrCancelled
		}
		select {
		case <-busy:
		case <-time.After(testWait):
			t.Error("the dialog was never let go")
		}
		var m msg
		for deadline := time.Now().Add(testWait); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			r, _ := call(procPeekMessageW, uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove)
			if r != 0 && m.message == wmCommand && m.wParam == idCancel {
				break
			}
		}
		if owner != 0 {
			sendMsg(owner, wmNull, 0, 0)
		}
		call(procDestroyWindow, h)
		return hrCancelled
	}
	t.Cleanup(func() {
		c.close()
		select {
		case <-c.ended:
		case <-time.After(2 * testWait):
			t.Error("the chooser never ended")
		}
	})
	return c, entered
}

func (c *fileChooser) onScreen() bool {
	c.mu.Lock()
	thread := c.thread
	c.mu.Unlock()
	return thread != 0 && len(threadWindows(thread)) > 0
}

func openChooser(t *testing.T, r *testRig, c *fileChooser) {
	t.Helper()
	ref, err := r.o.register(roleWindow, c)
	if err != nil {
		t.Fatal(err)
	}
	r.plat.failExcluding(0, errFake)
	if err := ref.setIntended(true); err != nil {
		t.Fatal(err)
	}
}

// A dialog that needs longer than any other window to answer holds neither the HUD's thread nor
// the guard back for good, and is never there while fazai acts.
func TestGuardsWaitForASlowChooser(t *testing.T) {
	for k := range guardKinds {
		for name, opening := range map[string]time.Duration{"busy": 0, "still opening": guardSendWait / 2} {
			t.Run(k.String()+" "+name, func(t *testing.T) {
				r := newRig(t)
				busy := make(chan struct{})
				c, entered := slowChooser(t, 0, opening, busy)
				openChooser(t, r, c)
				prefsReceive(t, entered, "the dialog asked for")
				if opening == 0 {
					waitUntil(t, "the dialog", c.onScreen)
				}
				time.AfterFunc(guardSendWait+guardSendWait/2, func() { close(busy) })
				g := startGuard(r.o, context.Background(), k, nil)
				r.loop.waitQueued(t, 1)
				start := time.Now()
				r.loop.pump()
				if d := time.Since(start); d > guardSendWait/2 {
					t.Errorf("the HUD's thread stood still for %v", d)
				}
				g.enter(t, r.loop)
				if c.onScreen() {
					t.Error("fazai acts with the chooser on screen")
				}
				if err := g.finish(t, r.loop); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// A dialog that takes no notice fails the action, and closes as soon as it can, so that the next
// one works.
func TestAChooserThatStaysFailsTheGuard(t *testing.T) {
	r := newRig(t)
	busy := make(chan struct{})
	c, _ := slowChooser(t, 0, 0, busy)
	c.wait = 100 * time.Millisecond
	openChooser(t, r, c)
	waitUntil(t, "the dialog", c.onScreen)
	g := startGuard(r.o, context.Background(), guardPointer, nil)
	if err := g.wait(t, r.loop); !errors.Is(err, errChooserOpen) || g.ran.Load() {
		t.Fatalf("got %v, fn ran %t", err, g.ran.Load())
	}
	close(busy)
	waitUntil(t, "the dialog gone by itself", func() bool { return !c.onScreen() })
	g = startGuard(r.o, context.Background(), guardPointer, nil)
	g.enter(t, r.loop)
	if err := g.finish(t, r.loop); err != nil {
		t.Fatal(err)
	}
}

// The owner's thread can close the dialog too, though the dialog has to reach the owner to end.
func TestTheOwnersThreadClosesTheChooser(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	owner, err := call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(class)), 0, wsPopup, 0, 0, 10, 10, 0, 0, 0, 0)
	runtime.KeepAlive(class)
	if owner == 0 {
		t.Fatal(err)
	}
	defer call(procDestroyWindow, owner)
	busy := make(chan struct{})
	close(busy)
	c, _ := slowChooser(t, owner, 0, busy)
	c.begin()
	waitUntil(t, "the dialog", c.onScreen)
	start := time.Now()
	c.closeWithOwner()
	if d := time.Since(start); d > guardSendWait/2 || c.onScreen() {
		t.Errorf("after %v the dialog is on screen: %t", d, c.onScreen())
	}
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(testWait); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not in time", what)
		}
	}
}
