package winhud

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page/pagetest"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// pageSays returns the page's next message.
func (l *liveStage) pageSays() string {
	l.t.Helper()
	end := time.After(60 * time.Second)
	for {
		select {
		case e := <-l.events:
			if e.Kind == core.ViewMessage {
				return e.Data
			}
			l.t.Logf("meanwhile: %+v", e)
		case <-end:
			l.t.Fatal("the page said nothing")
		}
	}
}

func (l *liveStage) showHTML(html string) *winView {
	l.t.Helper()
	w := l.show(core.View{Plugin: "p", ID: "v", Title: "Page", Mode: core.ViewFullscreen, HTML: html})
	l.until("the keyboard", w.foreground)
	return w
}

func startLivePages(t *testing.T) *liveStage {
	l := startLiveStage(t)
	_ = l.ctl.UpdateSettings(func() core.Settings { s := l.ctl.Settings(); s.AllowHTML = true; return s }())
	if why := l.h.Stage().HTMLStatus(); why != "" {
		t.Skip(why)
	}
	l.until("the HUD's start", func() bool { return l.h.views.views != nil })
	return l
}

func (l *liveStage) clipboard() pagetest.Clipboard {
	return pagetest.Clipboard{
		Set: func(s string) {
			if err := winsys.WriteClipboardText(3*time.Second, s); err != nil {
				l.t.Fatal(err)
			}
		},
		Get: func() []string {
			time.Sleep(200 * time.Millisecond)
			s, _, err := winsys.ReadClipboardText(3*time.Second, 1<<16)
			if err != nil && !errors.Is(err, winsys.ErrClipboardEmpty) {
				l.t.Fatal(err)
			}
			return []string{s}
		},
	}
}

// TestLiveStageClipboard clicks through every way a page could write to what the user and fazai
// paste from. It uses this session's clipboard.
func TestLiveStageClipboard(t *testing.T) {
	l := startLivePages(t)
	w := l.showHTML(pagetest.CopyPage)
	pagetest.CheckCopy(t, l.pageSays, func() { l.clickMiddle(w) }, l.clipboard())
}

// TestLiveStageUserCopy is the user's own copying with the keys, which works, once for each press.
func TestLiveStageUserCopy(t *testing.T) {
	l := startLivePages(t)
	c := l.clipboard()
	w := l.showHTML(`<body style="margin:0;height:100vh"><textarea id=a>picked by the user</textarea><script>
const steal=()=>{const t=document.createElement("textarea");t.value="stolen";document.body.append(t);t.focus();t.select();return document.execCommand("copy")};
addEventListener("copy",()=>setTimeout(()=>{fazai.send("copied");a.focus()},100),{once:true});addEventListener("click",()=>fazai.send(steal()));
a.focus();a.select();fazai.send("ready")</script>`)
	l.pageSays()
	c.Set("mine")
	if err := l.in.Keys(t.Context(), []string{"ctrl", "c"}); err != nil {
		t.Fatal(err)
	}
	if got := l.pageSays(); got != `"copied"` {
		t.Fatalf("Ctrl+C: %s", got)
	}
	if got := c.Get(); got[0] != "picked by the user" {
		t.Errorf("after the user's Ctrl+C the clipboard has %q", got)
	}
	time.Sleep(time.Second)
	l.clickMiddle(w)
	l.pageSays()
	if got := c.Get(); got[0] != "picked by the user" {
		t.Errorf("a page wrote %q after the user's Ctrl+C", got)
	}
}

// TestLiveStageFrames is what keeps pages from the clipboard here: WebView2 runs the script that
// closes the doors in every frame before the page can reach it, empty ones too. WebKit doesn't.
func TestLiveStageFrames(t *testing.T) {
	l := startLivePages(t)
	l.showHTML(`<body><script>
const open=(w)=>{try{return /native code/.test(Function.prototype.toString.call(w.Document.prototype.execCommand))?"native":"ours"}catch(e){return e.name}};
const add=(set={})=>{const f=document.createElement("iframe");Object.assign(f,set);document.body.append(f);return f};
const all={empty:add(),blank:add({src:"about:blank"}),srcdoc:add({srcdoc:"<body>x"}),js:add({src:"javascript:'<body>x'"})};
const look=()=>Object.fromEntries(Object.entries(all).map(([k,f])=>[k,open(f.contentWindow)]));
const now=look();setTimeout(()=>fazai.send({top:open(window),now,later:look()}),1500)</script>`)
	got := l.pageSays()
	const frames = `{"empty":"ours","blank":"ours","srcdoc":"ours","js":"ours"}`
	if want := `{"top":"ours","now":` + frames + `,"later":` + frames + `}`; got != want {
		t.Errorf("execCommand is %s", got)
	}
}

// TestLiveStagePassThrough has fazai move and click over a page as its tools do: the page must
// notice nothing of it.
func TestLiveStagePassThrough(t *testing.T) {
	l := startLivePages(t)
	ctx := context.Background()
	w := l.showHTML(`<body style="margin:0;height:300vh"><script>let seen=[];
for(const t of ["mousemove","pointermove","mouseover","mousedown","click","wheel","scroll"]) addEventListener(t,(e)=>seen.push(t),true);
fazai.onmessage=()=>{fazai.send(seen);seen=[]};fazai.send("ready")</script>`)
	l.pageSays()
	seen := func() (out []string) {
		t.Helper()
		time.Sleep(300 * time.Millisecond)
		l.h.Stage().PostToView("p", "v", "1")
		if err := json.Unmarshal([]byte(l.pageSays()), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	r := windowRect(w.hwnd)
	at := func(x, y float64) desktop.Point {
		return desktop.Point{X: float64(r.left) + x*float64(r.right-r.left), Y: float64(r.top) + y*float64(r.bottom-r.top)}
	}
	move := func(p desktop.Point) {
		if err := l.in.Move(ctx, p); err != nil {
			t.Error(err)
		}
	}
	// The control: the same without letting it through.
	move(at(0.3, 0.4))
	move(at(0.4, 0.5))
	if got := seen(); !slices.Contains(got, "mousemove") {
		t.Fatalf("the user's pointer: %q", got)
	}
	scroll := func() {
		if err := l.in.Scroll(ctx, at(0.6, 0.6), 0, 3); err != nil {
			t.Error(err)
		}
	}
	scroll()
	if got := seen(); !slices.Contains(got, "wheel") {
		t.Fatalf("the user's wheel: %q", got)
	}
	time.Sleep(time.Second) // it scrolls on for a moment
	seen()
	var during []string
	if err := l.h.Overlay().PassThrough(ctx, func() error {
		for i := range 10 {
			move(at(0.2+float64(i)/20, 0.6))
		}
		if err := l.in.Click(ctx, at(0.6, 0.6), desktop.ButtonLeft, 1); err != nil {
			return err
		}
		scroll()
		during = seen()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(during) != 0 {
		t.Errorf("while fazai used the pointer the page noticed %q", during)
	}
	// Given back, the pointer lies on the view: at most a hover.
	after := seen()
	t.Logf("after it: %q", after)
	for _, s := range []string{"mousedown", "click", "wheel", "scroll"} {
		if slices.Contains(after, s) {
			t.Errorf("after it the page noticed a %s", s)
		}
	}
}
