package winhud

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/winsys/wintest"
)

// liveStage is a HUD on a real desktop with a plugin's views over a plain window.
type liveStage struct {
	t      *testing.T
	h      *HUD
	ctl    *fake.Controller
	in     desktop.Input
	under  *wintest.Window
	events chan core.ViewEvent
	hand   *liveHand
}

func startLiveStage(t *testing.T) *liveStage {
	t.Helper()
	wintest.RequireLiveInput(t)
	if err := win32.EnableDPIAwareness(); err != nil {
		t.Log("DPI awareness:", err)
	}
	under, err := wintest.Open("under the views", 40, 40, 500, 400)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = under.Close() })
	l := &liveStage{t: t, h: New(), ctl: fake.New(), in: win32.NewInput(), under: under, events: make(chan core.ViewEvent, 64), hand: &liveHand{}}
	l.h.esc = func(notify func()) handWatch { l.hand.notify = notify; return l.hand }
	t.Cleanup(func() { _ = l.in.ReleaseAll(context.Background()) })
	// The user works in the window under the views: fazai gives the keyboard back to it.
	l.click(float64(under.OriginX)+200, float64(under.OriginY)+200)
	for end := time.Now().Add(5 * time.Second); uintptr(windows.GetForegroundWindow()) != under.Hwnd; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a click didn't bring the window under the views forward")
		}
	}
	under.Drain()
	l.h.Stage().SetViewEvents(func(e core.ViewEvent) { l.events <- e })
	ctx, stop := context.WithCancel(context.Background())
	ran := make(chan error, 1)
	go func() { ran <- l.h.Run(ctx, l.ctl) }()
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
	return l
}

func (l *liveStage) ui(fn func()) {
	l.t.Helper()
	done := make(chan struct{})
	if err := l.h.q.post(func() { defer close(done); fn() }); err != nil {
		l.t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		l.t.Fatal("the UI thread is stuck")
	}
}

func (l *liveStage) until(what string, ok func() bool) {
	l.t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var yes bool
		l.ui(func() { yes = ok() })
		if yes {
			return
		}
		if time.Now().After(end) {
			l.t.Fatalf("never happened: %s", what)
		}
	}
}

// view is the window of the view opened last. UI thread.
func (l *liveStage) view() *winView {
	st := l.h.views.views
	if st == nil || len(st.open) == 0 {
		return nil
	}
	return st.open[len(st.open)-1].win.(*winView)
}

func (l *liveStage) show(v core.View) *winView {
	l.t.Helper()
	if err := l.h.Stage().ShowView(v); err != nil {
		l.t.Fatal(err)
	}
	var w *winView
	l.until("the view on screen", func() bool {
		w = l.view()
		return w != nil && w.mode == v.Mode && w.visible && windows.IsWindowVisible(windows.HWND(w.hwnd))
	})
	return w
}

func (l *liveStage) wait(k core.ViewEventKind) core.ViewEvent {
	l.t.Helper()
	select {
	case e := <-l.events:
		if e.Kind != k {
			l.t.Fatalf("got %+v, want %s", e, k)
		}
		return e
	case <-time.After(5 * time.Second):
		l.t.Fatalf("no %s event", k)
		return core.ViewEvent{}
	}
}

func (l *liveStage) quiet() {
	l.t.Helper()
	time.Sleep(200 * time.Millisecond)
	select {
	case e := <-l.events:
		l.t.Errorf("unexpected %+v", e)
	default:
	}
}

func (l *liveStage) press(key string) {
	l.t.Helper()
	if err := l.in.Keys(context.Background(), []string{key}); err != nil {
		l.t.Fatal(err)
	}
}

func (l *liveStage) clickMiddle(w *winView) {
	l.t.Helper()
	r := windowRect(w.hwnd)
	l.click(float64(r.left+r.right)/2, float64(r.top+r.bottom)/2)
}

func (l *liveStage) click(x, y float64) {
	l.t.Helper()
	at := desktop.Point{X: x, Y: y}
	if err := l.in.Move(context.Background(), at); err != nil {
		l.t.Fatal(err)
	}
	if err := l.in.Click(context.Background(), at, desktop.ButtonLeft, 1); err != nil {
		l.t.Fatal(err)
	}
}

// above reports whether window a is over b.
func above(a, b uintptr) bool {
	for h, _ := call(procGetWindow, a, gwHwndNext); h != 0; h, _ = call(procGetWindow, h, gwHwndNext) {
		if h == b {
			return true
		}
	}
	return false
}

func (l *liveStage) underHUD(w *winView) {
	l.t.Helper()
	l.ui(func() {
		n := 0
		windowsMu.Lock()
		var hud []uintptr
		for h := range byHandle {
			hud = append(hud, h)
		}
		windowsMu.Unlock()
		for _, h := range hud {
			if !windows.IsWindowVisible(windows.HWND(h)) {
				continue
			}
			n++
			if !above(h, w.hwnd) {
				l.t.Errorf("HUD window %x is under a view", h)
			}
		}
		if n == 0 {
			l.t.Error("no HUD window is on screen")
		}
	})
}

func (l *liveStage) grid(mode core.ViewMode) core.View {
	l.t.Helper()
	v := gridView(mode, 9)
	v.Items[0] = core.ViewItem{Kind: core.ItemImage, Title: "A picture", Path: writePNG(l.t, "a.png", 640, 400, color.NRGBA{R: 60, G: 140, B: 220, A: 255})}
	return v
}

// TestLiveStage is a full screen with real keys and clicks: over everything but the HUD, out of
// captures and of fazai's own clicks, and with the keyboard only while nothing else needs it.
func TestLiveStage(t *testing.T) {
	l := startLiveStage(t)
	w := l.show(l.grid(core.ViewFullscreen))
	l.until("the keyboard", w.foreground)
	l.press("right")
	if e := l.wait(core.ViewKey); e.Key != "right" {
		t.Errorf("Right sent %+v", e)
	}
	l.press("n")
	if e := l.wait(core.ViewKey); e.Key != "n" {
		t.Errorf("n sent %+v", e)
	}
	var x, y int
	l.ui(func() {
		n := l.h.views.views.open[0]
		x, y = middle(n, n.body.hits[0].box)
		x, y = x+n.x, y+n.y
	})
	l.click(float64(x), float64(y))
	l.wait(core.ViewSelect)

	l.ctl.Submit("delete the old invoices")
	l.until("fazai at work", func() bool { return busyState(l.ctl.Status().State) })
	l.until("the keyboard given back", func() bool { return !w.foreground() && w.visible })
	l.until("a question", func() bool { return l.ctl.Status().State == core.StateWaiting })
	time.Sleep(500 * time.Millisecond)
	l.underHUD(w)
	l.clickMiddle(w) // a click on the view must not raise it over the question
	l.underHUD(w)
	for len(l.events) > 0 {
		<-l.events
	}

	ctx := context.Background()
	if err := l.h.Overlay().HideForCapture(ctx, func() error {
		if windows.IsWindowVisible(windows.HWND(w.hwnd)) {
			var a uint32
			call(procGetWindowDisplayAffinity, w.hwnd, uintptr(unsafe.Pointer(&a)))
			if a != wdaExcludeFromCapture {
				t.Errorf("the view is in the capture (affinity %#x)", a)
			}
		}
		return nil
	}); err != nil {
		t.Errorf("capture: %v", err)
	}
	if err := l.h.Overlay().PassThrough(ctx, func() error {
		at := desktop.Point{X: float64(l.under.OriginX) + 200, Y: float64(l.under.OriginY) + 200}
		if err := l.in.Move(ctx, at); err != nil {
			return err
		}
		return l.in.Click(ctx, at, desktop.ButtonLeft, 1)
	}); err != nil {
		t.Errorf("click through: %v", err)
	}
	l.quiet()
	if !l.gotPress() {
		t.Error("fazai's click did not reach the window under the view")
	}
	l.ctl.Cancel()
	l.until("fazai idle", func() bool { return !busyState(l.ctl.Status().State) })
	l.until("the keyboard back", w.foreground)
	l.press("esc")
	l.wait(core.ViewClosed)
	l.until("the view gone", func() bool { return l.view() == nil })
}

func (l *liveStage) gotPress() bool {
	end := time.After(3 * time.Second)
	for {
		select {
		case e, ok := <-l.under.Events:
			if !ok {
				return false
			}
			if e.Msg == wintest.WMLButtonDown {
				return true
			}
		case <-end:
			return false
		}
	}
}

// TestLiveStageWindow is a view in a frame of Windows': sized, dragged and closed like any window.
func TestLiveStageWindow(t *testing.T) {
	l := startLiveStage(t)
	w := l.show(l.grid(core.ViewWindow))
	l.ui(func() {
		if r, _ := call(procSetWindowPos, w.hwnd, 0, 0, 0, 700, 520, swpNoMove|swpNoZOrder|swpNoActivate); r == 0 {
			t.Error("the window was not sized")
		}
	})
	l.until("the content at the new size", func() bool {
		var rc rect
		call(procGetClientRect, w.hwnd, uintptr(unsafe.Pointer(&rc)))
		return w.frame != nil && w.frame.w == int(rc.right) && w.frame.h == int(rc.bottom)
	})
	// The HUD keeps working while the title bar is held.
	r := windowRect(w.hwnd)
	ctx := context.Background()
	bar := desktop.Point{X: float64(r.left+r.right) / 2, Y: float64(r.top) + 12}
	if err := l.in.Drag(ctx, bar, desktop.Point{X: bar.X + 80, Y: bar.Y + 60}); err != nil {
		t.Fatal(err)
	}
	l.until("the window moved", func() bool { return windowRect(w.hwnd).left > r.left+40 })
	l.ui(func() { call(procPostMessageW, w.hwnd, wmClose, 0, 0) })
	l.wait(core.ViewClosed)
}

// TestLiveStagePanel never takes the keyboard.
func TestLiveStagePanel(t *testing.T) {
	l := startLiveStage(t)
	v := core.View{Plugin: "p", ID: "v", Title: "Copying", Mode: core.ViewPanel, Layout: core.LayoutStack, Items: []core.ViewItem{
		{Kind: core.ItemProgress, Title: "Files", Value: -1}, {Kind: core.ItemButton, Text: "Stop", ID: "stop"},
	}}
	w := l.show(v)
	for i := range 20 {
		v.Items[0].Value, v.Items[0].Caption = float64(i)/20, fmt.Sprintf("%d of 20", i)
		if err := l.h.Stage().ShowView(v); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	l.clickMiddle(w)
	l.ui(func() {
		if w.foreground() {
			t.Error("a panel took the keyboard")
		}
	})
	if d := os.Getenv("FAZAI_LIVE_HOLD"); d != "" { // time to look at it
		if hold, err := time.ParseDuration(d); err == nil {
			time.Sleep(hold)
		}
	}
}
