package winhud

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/win32"
	"github.com/nathabonfim59/fazai/internal/ui/webview"
)

const livePage = `<!doctype html><meta charset="utf-8"><style>
body{margin:0;height:100vh;background:#14323f;color:#fff;font:24px sans-serif;display:grid;place-items:center}select{font-size:24px;width:60%;height:50%}</style>
<body>BODY<script>
addEventListener("keydown",(e)=>fazai.send("key "+e.key));addEventListener("mousedown",()=>fazai.send("click"));
addEventListener("load",()=>setTimeout(()=>fazai.send("ready"),300));</script>`

func (l *liveStage) showPage(mode core.ViewMode, body string) (*winView, *winPage) {
	l.t.Helper()
	w := l.show(core.View{Plugin: "p", ID: "v", Title: "Board", Mode: mode, HTML: strings.Replace(livePage, "BODY", body, 1)})
	l.said("ready", 60*time.Second)
	return w, w.web
}

// said waits for a message of the page.
func (l *liveStage) said(want string, d time.Duration) {
	l.t.Helper()
	end := time.After(d)
	for {
		select {
		case e := <-l.events:
			if e.Kind == core.ViewMessage && e.Data == `"`+want+`"` {
				return
			}
			l.t.Logf("meanwhile: %+v", e)
		case <-end:
			l.t.Fatalf("the page didn't say %q; status %q", want, webview.Status())
		}
	}
}

// soon reports whether ok holds within a second.
func (l *liveStage) soon(ok func() bool) (yes bool) {
	l.t.Helper()
	for end := time.Now().Add(time.Second); !yes && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		l.ui(func() { yes = ok() })
	}
	return yes
}

// lookAt leaves time for a picture taken from outside, which waits for the file.
func lookAt(name string) {
	if d := os.Getenv("FAZAI_LIVE_SHOTS"); d != "" {
		_ = os.WriteFile(d+`\`+name, nil, 0o600)
		time.Sleep(2500 * time.Millisecond)
	}
}

// pagePixels counts the pixels of livePage's background in a picture of the screen.
func (l *liveStage) pagePixels() (n int) {
	l.t.Helper()
	s := &win32.Screen{}
	defer s.Close()
	c, err := s.Capture(l.t.Context(), "")
	if err != nil {
		l.t.Fatal(err)
	}
	b := c.Image.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, g, bl, _ := c.Image.At(x, y).RGBA(); r>>8 == 0x14 && g>>8 == 0x32 && bl>>8 == 0x3f {
				n++
			}
		}
	}
	return n
}

// TestLiveStagePage is a plugin's own page with real keys and clicks. It needs WebView2.
func TestLiveStagePage(t *testing.T) {
	l := startLiveStage(t)
	_ = l.ctl.UpdateSettings(func() core.Settings { s := l.ctl.Settings(); s.AllowHTML = true; return s }())
	if why := l.h.Stage().HTMLStatus(); why != "" {
		t.Skip(why)
	}
	l.until("the HUD's start", func() bool { return l.h.views.views != nil })
	ctx := context.Background()

	w, p := l.showPage(core.ViewFullscreen, "Board")
	l.until("the keyboard", w.foreground)
	lookAt("full")
	l.clickMiddle(w)
	l.said("click", 5*time.Second)
	l.press("n")
	l.said("key n", 5*time.Second)

	l.ctl.Submit("delete the old invoices")
	l.until("the keyboard given back", func() bool { return !w.foreground() && w.visible })
	l.until("a question", func() bool { return l.ctl.Status().State == core.StateWaiting })
	time.Sleep(500 * time.Millisecond)
	l.underHUD(w)
	l.clickMiddle(w)
	time.Sleep(300 * time.Millisecond)
	l.underHUD(w)
	l.ui(func() {
		if w.foreground() {
			t.Error("a click gave the page the keyboard during a question")
		}
	})
	lookAt("question")
	for len(l.events) > 0 {
		<-l.events
	}
	if err := l.h.Overlay().HideForCapture(ctx, func() error {
		// Where Windows leaves the view out of pictures it stays on screen.
		if n := l.pagePixels(); n > 0 {
			t.Errorf("%d pixels of the page are in the capture", n)
		}
		lookAt("capture")
		return nil
	}); err != nil {
		t.Errorf("capture: %v", err)
	}
	l.ui(func() { call(procSetWindowDisplayAffinity, w.hwnd, 0) })
	time.Sleep(300 * time.Millisecond)
	if n := l.pagePixels(); n < 1000 {
		t.Errorf("only %d pixels of the page without the guard: the count shows nothing", n)
	}
	l.ui(func() { _ = (win32OverlayPlatform{}).exclude(w.hwnd) })
	if err := l.h.Overlay().PassThrough(ctx, func() error {
		if !windows.IsWindowVisible(windows.HWND(w.hwnd)) {
			t.Error("the page was hidden, not clicked through")
		}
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
		t.Error("fazai's click did not reach the window under the page")
	}
	l.ctl.Cancel()
	l.until("the keyboard back", func() bool { return !busyState(l.ctl.Status().State) && w.foreground() })
	l.press("esc")
	l.wait(core.ViewClosed)
	l.until("the view gone", func() bool { return l.view() == nil })

	// A list the page opens is a window of its own: under the HUD, gone from captures, and closed
	// while the HUD asks something.
	w, p = l.showPage(core.ViewWindow, "<select><option>One<option>Two<option>Three</select>")
	l.until("the keyboard", w.foreground)
	list := func() bool { return len(p.Popups()) == 1 }
	l.clickMiddle(w)
	l.until("the list", list)
	if err := l.h.Overlay().HideForCapture(ctx, func() error {
		l.ui(func() {
			for _, h := range p.Popups() {
				if !leftOut(uintptr(h)) {
					t.Error("a list is in the capture")
				}
			}
		})
		return nil
	}); err != nil {
		t.Errorf("capture: %v", err)
	}
	l.until("the window back", func() bool { return w.visible })
	l.ctl.Speed = 2 // the question closes the list, so leave time to look at it first
	l.ctl.Submit("delete the old invoices")
	l.until("the HUD", func() bool { return lowestHUD() != 0 })
	// The list is still open where the capture left it out; a click would close it.
	for range 2 { // the first click may only close the page's idea of a list that was hidden
		if !l.soon(list) {
			l.clickMiddle(w)
		}
	}
	l.until("the list with fazai at work", list)
	time.Sleep(100 * time.Millisecond)
	l.ui(func() {
		all := p.Popups()
		if len(all) != 1 {
			t.Errorf("%d lists, in state %s", len(all), l.ctl.Status().State)
		} else if low := lowestHUD(); low == 0 || !above(low, uintptr(all[0])) || !above(uintptr(all[0]), w.hwnd) {
			t.Error("the list isn't between the HUD and the view")
		}
	})
	lookAt("list")
	// One that comes up over the HUD is put back under it.
	l.ui(func() {
		all := p.Popups()
		if len(all) == 0 {
			t.Error("the list is gone")
			return
		}
		h := uintptr(all[0])
		call(procSetWindowPos, h, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpNoOwnerZOrder)
		if !above(h, lowestHUD()) {
			t.Error("the list can't be put over the HUD, so this shows nothing")
		}
		p.View.Popup(windows.HWND(h))
	})
	l.until("the list under the HUD again", func() bool {
		all := p.Popups()
		return len(all) == 1 && above(lowestHUD(), uintptr(all[0]))
	})
	l.until("a question", func() bool { return l.ctl.Status().State == core.StateWaiting })
	l.until("the list closed", func() bool { return len(p.Popups()) == 0 })
	l.ctl.Cancel()
	l.h.Stage().CloseView("p", "v")
	l.until("the view gone", func() bool { return l.view() == nil })
	for len(l.events) > 0 {
		<-l.events
	}

	w, _ = l.showPage(core.ViewPanel, "Copying")
	lookAt("panel")
	l.clickMiddle(w)
	l.said("click", 5*time.Second)
	time.Sleep(300 * time.Millisecond)
	l.ui(func() {
		if w.foreground() {
			t.Error("a panel's page took the keyboard")
		}
	})
	l.press("n")
	l.quiet()

	w, _ = l.showPage(core.ViewWindow, "Window")
	l.until("the keyboard", w.foreground)
	lookAt("window")
	l.press("k")
	l.said("key k", 5*time.Second)
	s := l.ctl.Settings()
	s.AllowHTML = false
	_ = l.ctl.UpdateSettings(s)
	l.wait(core.ViewClosed)
	if err := l.h.Stage().ShowView(core.View{Plugin: "p", ID: "v", HTML: "<p>"}); err == nil {
		t.Error("a page was taken with pages off")
	}
}
