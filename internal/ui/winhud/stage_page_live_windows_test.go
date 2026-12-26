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

// look leaves time for a picture taken from outside, which waits for the file.
func look(name string) {
	if d := os.Getenv("FAZAI_LIVE_SHOTS"); d != "" {
		_ = os.WriteFile(d+`\`+name, nil, 0o600)
		time.Sleep(2500 * time.Millisecond)
	}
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
	look("full")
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
	look("question")
	for len(l.events) > 0 {
		<-l.events
	}
	if err := l.h.Overlay().HideForCapture(ctx, func() error {
		if windows.IsWindowVisible(windows.HWND(w.hwnd)) {
			t.Error("the page's view is in the capture")
		}
		look("capture")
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
		t.Error("fazai's click did not reach the window under the page")
	}
	l.ctl.Cancel()
	l.until("the keyboard back", func() bool { return !busyState(l.ctl.Status().State) && w.foreground() })
	l.press("esc")
	l.wait(core.ViewClosed)
	l.until("the view gone", func() bool { return l.view() == nil })

	// A list the page opens is a window of its own: under the HUD, and gone from captures.
	w, p = l.showPage(core.ViewFullscreen, "<select><option>One<option>Two<option>Three</select>")
	l.until("the keyboard", w.foreground)
	l.clickMiddle(w)
	l.until("the list", func() bool { return len(p.Popups()) == 1 })
	look("list")
	l.ui(func() {
		if list, low := uintptr(p.Popups()[0]), lowestHUD(); low == 0 || !above(low, list) || !above(list, w.hwnd) {
			t.Errorf("the list is %t under the HUD and %t over its view", above(low, list), above(list, w.hwnd))
		}
	})
	if err := l.h.Overlay().HideForCapture(ctx, func() error {
		l.ui(func() {
			if n := len(p.Popups()); n != 0 {
				t.Errorf("%d lists are in the capture", n)
			}
		})
		return nil
	}); err != nil {
		t.Errorf("capture: %v", err)
	}
	l.h.Stage().CloseView("p", "v")
	l.until("the view gone", func() bool { return l.view() == nil })

	w, _ = l.showPage(core.ViewPanel, "Copying")
	look("panel")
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
	look("window")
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
