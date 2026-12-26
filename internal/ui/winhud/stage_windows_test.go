package winhud

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
)

// viewRig is a view's window on this goroutine's thread. Its messages are sent to it directly: no
// input is injected and nothing takes the focus.
func viewRig(t *testing.T, mode core.ViewMode, nested func() bool) (*winView, *[]viewInput) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	var got []viewInput
	w, err := newWinView(mode, false, func(ev viewInput) { got = append(got, ev) }, nested)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.destroy(); err != nil {
			t.Errorf("destroy: %v", err)
		}
	})
	return w, &got
}

// corner shows one window of the HUD as a pixel, for a moment.
func corner(t *testing.T) *hudWindow {
	t.Helper()
	h, err := newHUDWindow(rolePassive, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.destroy() })
	if err := h.present(&canvas{pix: make([]byte, 4), w: 1, h: 1}, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := h.setVisible(true); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestViewStaysUnderTheHUD(t *testing.T) {
	w, _ := viewRig(t, core.ViewFullscreen, nil)
	h := corner(t)
	c := &canvas{pix: make([]byte, 4), w: 1, h: 1}
	if err := w.draw(c, 0, 0, pxRect{0, 0, 1, 1}); err != nil {
		t.Fatal(err)
	}
	if err := w.setVisible(true); err != nil {
		t.Fatal(err)
	}
	under := func(what string) {
		t.Helper()
		for at, _ := call(procGetWindow, h.handle(), gwHwndNext); at != 0; at, _ = call(procGetWindow, at, gwHwndNext) {
			if at == w.hwnd {
				return
			}
		}
		t.Errorf("%s put a view over the HUD", what)
	}
	under("showing it")
	for _, after := range []uintptr{hwndTopmost, 0} { // 0 is HWND_TOP
		call(procSetWindowPos, w.hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		under("raising it")
	}
	if err := w.setVisible(false); err != nil || windows.IsWindowVisible(windows.HWND(w.hwnd)) {
		t.Errorf("hiding it: %v", err)
	}
}

func TestViewLetsClicksThrough(t *testing.T) {
	for _, mode := range []core.ViewMode{core.ViewFullscreen, core.ViewWindow, core.ViewPanel} {
		w, got := viewRig(t, mode, nil)
		ex := func() uint32 {
			r, _ := call(procGetWindowLongW, w.hwnd, uintptr(gwlExStyleArg))
			return uint32(r)
		}
		if ex()&wsExLayered == 0 || ex()&wsExTransparent != 0 || (ex()&wsExNoActivate != 0) != (mode == core.ViewPanel) {
			t.Errorf("%s: style %#x", mode, ex())
		}
		if err := w.setPassThrough(true); err != nil {
			t.Fatal(err)
		}
		if r := sendMsg(w.hwnd, wmNCHitTest, 0, 0); ex()&wsExTransparent == 0 || r != htTransparent {
			t.Errorf("%s: a guard leaves style %#x, hit test %d", mode, ex(), int(r))
		}
		sendMsg(w.hwnd, wmLButtonDown, 0, 0)
		sendMsg(w.hwnd, wmMouseWheel, 120<<16, 0)
		if len(*got) != 0 {
			t.Errorf("%s took %+v under a guard", mode, *got)
		}
		if err := w.setPassThrough(false); err != nil || ex()&wsExTransparent != 0 {
			t.Errorf("%s: after a guard %v, style %#x", mode, err, ex())
		}
	}
}

func TestViewMessages(t *testing.T) {
	w, got := viewRig(t, core.ViewWindow, nil)
	last := func() viewInput {
		if len(*got) == 0 {
			return viewInput{key: "nothing"}
		}
		return (*got)[len(*got)-1]
	}
	for vk, name := range viewKeys {
		if sendMsg(w.hwnd, wmKeyDown, vk, 1); last().kind != viewKey || last().key != name || last().repeat {
			t.Errorf("key %#x sent %+v, want %s", vk, last(), name)
		}
	}
	if sendMsg(w.hwnd, wmKeyDown, vkLeft, 1|1<<30); !last().repeat {
		t.Error("a held key is not a repeat")
	}
	sendMsg(w.hwnd, wmChar, 'k', 1)
	if last().key != "k" {
		t.Errorf("k sent %+v", last())
	}
	for _, half := range []uintptr{0xD83D, 0xDE00} {
		sendMsg(w.hwnd, wmChar, half, 1)
	}
	if last().key != "\U0001F600" {
		t.Errorf("a character in two halves sent %+v", last())
	}
	if sendMsg(w.hwnd, wmClose, 0, 0); last().kind != viewCloseAsked || w.hwnd == 0 {
		t.Errorf("the close button sent %+v", last())
	}
	n := len(*got)
	sendMsg(w.hwnd, wmSysCommand, scKeyMenu, 0)
	sendMsg(w.hwnd, wmContextMenu, w.hwnd, 0)
	if len(*got) != n {
		t.Error("a menu key reached the view")
	}
	if err := w.open(pxRect{100, 100, 700, 500}); err != nil {
		t.Fatal(err)
	}
	var rc rect
	call(procGetClientRect, w.hwnd, uintptr(unsafe.Pointer(&rc)))
	if ev := last(); ev.kind != viewResized || ev.w != 600 || ev.h != 400 || int(rc.right) != 600 || int(rc.bottom) != 400 || ev.sc.dpi < baseDPI {
		t.Errorf("opened at 600×400: %+v, content %v", ev, rc)
	}
}

// While Windows handles a press on the frame it doesn't return to the HUD's loop.
func TestViewWorksWhileItsFrameIsHeld(t *testing.T) {
	runs := 0
	w, _ := viewRig(t, core.ViewWindow, func() bool { runs++; return false })
	call(procSetTimer, w.hwnd, holdTimer, 10, 0)
	defer call(procKillTimer, w.hwnd, holdTimer)
	var m msg
	for end := time.Now().Add(3 * time.Second); runs == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if r, _ := call(procPeekMessageW, uintptr(unsafe.Pointer(&m)), w.hwnd, 0, 0, 1); r != 0 {
			call(procDispatchMessageW, uintptr(unsafe.Pointer(&m)))
		}
	}
	if runs == 0 {
		t.Error("the HUD stood still")
	}
}

func TestGDIFacesMeasureAndDraw(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f, err := newGDIFaces(mustScale(t, 144))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.close(); err != nil {
			t.Error(err)
		}
	}()
	small, err1 := f.width("Words", face{size: 14, weight: 400})
	large, err2 := f.width("Words", face{size: 40, weight: 700})
	if err1 != nil || err2 != nil || small < 20 || large < 2*small {
		t.Fatalf("widths %d and %d: %v %v", small, large, err1, err2)
	}
	m := mask{cov: make([]byte, large*3/2*90), w: large * 3 / 2, h: 90}
	if err := f.draw(m, "Words", face{size: 40, weight: 700}); err != nil {
		t.Fatal(err)
	}
	ink := 0
	for _, c := range m.cov {
		if c > 128 {
			ink++
		}
	}
	if ink < 300 {
		t.Errorf("%d pixels of ink", ink)
	}
}
