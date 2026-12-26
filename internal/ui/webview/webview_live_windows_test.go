//go:build windows

package webview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page/pagetest"
)

// Live proof of plugins' own pages with the real WebView2, in a plain window of the test's:
//
//	set FAZAI_LIVE_WEBVIEW=1
//	go test -run TestLiveWebView2 -v ./internal/ui/webview
//
// Wine needs -ldflags "-X github.com/nathabonfim59/fazai/internal/ui/webview.moreArguments=--disable-gpu".
//
// It types nothing and touches no other window.

var (
	procCreateWindow  = user32.NewProc("CreateWindowExW")
	procDestroyWindow = user32.NewProc("DestroyWindow")
	procPeekMessage   = user32.NewProc("PeekMessageW")
	procTranslate     = user32.NewProc("TranslateMessage")
	procDispatch      = user32.NewProc("DispatchMessageW")
)

type liveWindow struct {
	t        *testing.T
	hwnd     uintptr
	posts    chan func()
	messages []string
	states   []page.State
	v        *View
}

// pump handles the window's messages until ok, or for so long.
func (l *liveWindow) pump(d time.Duration, ok func() bool) bool {
	var m [64]byte
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		for {
			if r, _, _ := procPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
				break
			}
			procTranslate.Call(uintptr(unsafe.Pointer(&m)))
			procDispatch.Call(uintptr(unsafe.Pointer(&m)))
		}
		for more := true; more; {
			select {
			case fn := <-l.posts:
				fn()
			default:
				more = false
			}
		}
		if ok() {
			return true
		}
	}
	return false
}

func (l *liveWindow) open(html, assets string) {
	l.t.Helper()
	l.drop()
	l.messages, l.states = nil, nil
	v, err := New(Options{
		HTML: html, Assets: assets, Keys: true, Post: func(fn func()) bool { l.posts <- fn; return true },
		Message: func(s string) { l.messages = append(l.messages, s) }, State: func(s page.State) { l.states = append(l.states, s) },
	}, l.hwnd)
	if err != nil {
		l.t.Fatal(err)
	}
	v.Place(Rect{0, 40, 800, 560})
	v.Show(true)
	l.v = v
}

func (l *liveWindow) drop() {
	if l.v != nil {
		l.v.Close()
		l.v = nil
	}
}

func (l *liveWindow) message() string {
	l.t.Helper()
	if !l.pump(60*time.Second, func() bool { return len(l.messages) > 0 || len(l.states) > 0 }) || len(l.messages) == 0 {
		l.t.Fatalf("no message; states %v, status %q", l.states, Status())
	}
	s := l.messages[0]
	l.messages = l.messages[1:]
	return s
}

func (l *liveWindow) became(want page.State, d time.Duration) {
	l.t.Helper()
	if !l.pump(d, func() bool { return l.v.State() == want }) {
		l.t.Errorf("the page is %v, want %v", l.v.State(), want)
	}
}

func TestLiveWebView2(t *testing.T) {
	if os.Getenv("FAZAI_LIVE_WEBVIEW") != "1" {
		t.Skip("set FAZAI_LIVE_WEBVIEW=1 to start the real WebView2")
	}
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	class, title := windows.StringToUTF16Ptr("STATIC"), windows.StringToUTF16Ptr("fazai page test")
	hwnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x10CF0000|0x02000000,
		50, 50, 820, 640, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer procDestroyWindow.Call(hwnd)
	l := &liveWindow{t: t, hwnd: hwnd, posts: make(chan func(), 10000)}
	defer l.drop()

	step := func(name string, fn func()) {
		if only := os.Getenv("FAZAI_LIVE_WEBVIEW_ONLY"); only != "" && only != name {
			return
		}
		start := time.Now()
		fn()
		t.Logf("%s: %v", name, time.Since(start).Round(time.Millisecond))
		if t.Failed() {
			t.FailNow()
		}
	}
	step("talks", l.talks)
	step("looks", l.looks)
	step("assets", l.files)
	step("no way out", l.escapes)
	step("nothing is kept", l.forgets)
	step("hangs", l.hangs)
	step("crashes", l.crashes)
	step("floods", l.floods)
	step("folders", l.folders)
}

func (l *liveWindow) talks() {
	l.open(`<meta charset="utf-8"><body style="background:#1d3b53;color:#fff;font:20px sans-serif"><h1>Board</h1><script>
fazai.onmessage=(d)=>fazai.send({echo:d.text,type:typeof d});fazai.send({want:"clips"})</script>`, "")
	tricky := "\"); throw 1; //</script>\u2028\u2029\\ `${1}` \u00e9\U0001F642"
	b, _ := json.Marshal(map[string]string{"text": tricky})
	l.v.Post(string(b)) // long before the page has loaded
	if got := l.message(); got != `{"want":"clips"}` {
		l.t.Fatalf("message %s", got)
	}
	var echo struct{ Echo, Type string }
	if err := json.Unmarshal([]byte(l.message()), &echo); err != nil || echo.Echo != tricky || echo.Type != "object" {
		l.t.Fatalf("echo %+v, %v", echo, err)
	}
	l.pump(6*time.Second, func() bool { return false }) // longer than a page may go without answering
	if len(l.states) != 0 {
		l.t.Errorf("an idle page became %v", l.states)
	}
	if shot := os.Getenv("FAZAI_LIVE_WEBVIEW_HOLD"); shot != "" { // for a picture from outside
		_ = os.WriteFile(shot, nil, 0o600)
		l.pump(4*time.Second, func() bool { return false })
	}
	l.v.Load(`<script>fazai.send([typeof fazai.send, location.href, document.title])</script>`, "")
	if got := l.message(); got != `["function","fazai-view://page/",""]` {
		l.t.Errorf("another page: %s", got)
	}
}

// looks is a page that knows both: it has the view's, whatever Windows is set to.
func (l *liveWindow) looks() {
	l.open(`<style>:root{color-scheme:light dark}</style><script>const m=matchMedia("(prefers-color-scheme: dark)");
const say=()=>fazai.send([m.matches,getComputedStyle(document.documentElement).color]);say();m.onchange=say</script>`, "")
	if got := l.message(); got != `[true,"rgb(255, 255, 255)"]` {
		l.t.Errorf("on a dark view: %s", got)
	}
	l.v.SetLight(true)
	if got := l.message(); got != `[false,"rgb(0, 0, 0)"]` {
		l.t.Errorf("on a light view: %s", got)
	}
}

func (l *liveWindow) files() {
	dir, out := l.t.TempDir(), l.t.TempDir()
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			l.t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "data", "list.json"), `{"n":3}`)
	write(filepath.Join(dir, "a name.txt"), "spaced")
	write(filepath.Join(dir, "lib.js"), `export const n = 4`)
	write(filepath.Join(dir, "a.js"), `window.a = 5`)
	write(filepath.Join(dir, "s.css"), `p{color:rgb(1,2,3)}`)
	write(filepath.Join(dir, "big.txt"), strings.Repeat("0123456789abcdef", 1<<19)) // 8 MB
	write(filepath.Join(dir, "d.svg"), `<svg xmlns="http://www.w3.org/2000/svg" width="80" height="50"><rect width="80" height="50" fill="red"/></svg>`)
	write(filepath.Join(out, "secret.txt"), "secret")
	l.open(`<!doctype html><link rel=stylesheet href="s.css"><p id=p>x</p><img id=i src="d.svg"><script src="a.js"></script>
<script type=module>
import {n} from "./lib.js";
const get = async (u) => { try { const r = await fetch(u); return r.ok ? await r.text() : "status " + r.status } catch (e) { return "refused" } };
await i.decode().catch(()=>{});
fazai.send({n, a: window.a, img: i.naturalWidth, css: getComputedStyle(p).color, json: await get("data/list.json"), named: await get("a name.txt"),
  big: (await get("big.txt")).length,
  bad: await Promise.all(["../secret.txt","%2e%2e/secret.txt","..%2fsecret.txt","..%5csecret.txt","data","nothing","NUL","CON","a.js::$DATA","C:%5cWindows%5cwin.ini",
    "/C:/Windows/win.ini","file:///C:/Windows/win.ini"].map(get))});
</script>`, dir)
	var got struct {
		N, A, Img, Big   int
		CSS, JSON, Named string
		Bad              []string
	}
	if err := json.Unmarshal([]byte(l.message()), &got); err != nil {
		l.t.Fatal(err)
	}
	if got.N != 4 || got.A != 5 || got.Img != 80 || got.CSS != "rgb(1, 2, 3)" || got.JSON != `{"n":3}` || got.Named != "spaced" || got.Big != 8<<20 {
		l.t.Errorf("the page's own files: %+v", got)
	}
	for i, s := range got.Bad {
		if s != "refused" {
			l.t.Errorf("file %d it must not have: %q", i, s)
		}
	}
}

func (l *liveWindow) escapes() {
	ears := pagetest.Listen(l.t)
	l.open(ears.Page(), "")
	pagetest.CheckAccount(l.t, l.message())
	ears.Silent()
	l.pump(time.Second, func() bool { return false })
	if len(l.messages) != 0 || len(l.states) != 0 {
		l.t.Errorf("the page went on: %q %v", l.messages, l.states)
	}
	if p := l.v.Popups(); len(p) != 0 {
		l.t.Errorf("it opened %d windows", len(p))
	}
}

func (l *liveWindow) forgets() {
	const html = `<script>(async()=>{const was=[localStorage.a??null,document.cookie];localStorage.a="1";document.cookie="a=1";
const db=await new Promise(r=>{const q=indexedDB.open("a",1);q.onupgradeneeded=()=>{was.push("new");q.result.createObjectStore("s")};q.onsuccess=()=>r(q.result);q.onerror=()=>r(null)});
fazai.send(was)})()</script>`
	for i := range 2 {
		l.open(html, "")
		if got := l.message(); got != `[null,"","new"]` {
			l.t.Errorf("page %d finds %s", i+1, got)
		}
	}
}

func (l *liveWindow) hangs() {
	l.open(`<script>fazai.send(1);setTimeout(()=>{for(;;);},300)</script>`, "")
	l.message()
	l.became(page.Hung, 15*time.Second)
	proc := l.v.proc
	var dup windows.Handle
	if err := windows.DuplicateHandle(windows.CurrentProcess(), proc, windows.CurrentProcess(), &dup, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		l.t.Fatal(err)
	}
	defer windows.CloseHandle(dup)
	l.drop()
	if !l.pump(8*time.Second, func() bool { ev, _ := windows.WaitForSingleObject(dup, 0); return ev == windows.WAIT_OBJECT_0 }) {
		l.t.Error("the hung page's browser is still there")
	}
}

func (l *liveWindow) crashes() {
	l.open(`<script>fazai.send(1)</script>`, "")
	l.message()
	if err := windows.TerminateProcess(l.v.proc, 1); err != nil {
		l.t.Fatal(err)
	}
	l.became(page.Failed, 10*time.Second)
	l.v.Post("1")
	l.states = nil
	l.v.Load(`<script>fazai.send(2)</script>`, "")
	l.pump(60*time.Second, func() bool { return len(l.messages) > 0 })
	if len(l.messages) == 0 || l.messages[0] != "2" {
		l.t.Errorf("after a crash the next page said %q", l.messages)
	}
}

func (l *liveWindow) floods() {
	l.open(`<script>setTimeout(()=>{for(;;) (window.webkit?.messageHandlers.fazai||chrome.webview).postMessage("1")},100)</script>`, "")
	start := time.Now() // a burst of 200, then 100 a second: how soon it is ended depends on the computer
	worst, last := time.Duration(0), time.Now()
	l.pump(30*time.Second, func() bool {
		worst, last = max(worst, time.Since(last)), time.Now()
		return l.v.State() == page.Flooded
	})
	l.t.Logf("a page that floods: %d messages passed in %v, the thread was away for %v at most", len(l.messages), time.Since(start).Round(time.Millisecond), worst)
	if most := 200 + int(100*time.Since(start).Seconds()) + 1; l.v.State() != page.Flooded || len(l.messages) == 0 || len(l.messages) > most {
		l.t.Errorf("state %v, %d messages", l.v.State(), len(l.messages))
	}
	l.open(`<script>try{fazai.send("x".repeat(2<<20))}catch(e){fazai.send(e.name)}</script>`, "")
	if got := l.message(); got != `"RangeError"` {
		l.t.Errorf("a message over the limit: %.80s", got)
	}
}

func (l *liveWindow) folders() {
	l.drop()
	mine := filepath.Join(os.TempDir(), folderName+"*")
	l.pump(15*time.Second, func() bool { left, _ := filepath.Glob(mine); return len(left) == 0 })
	if left, _ := filepath.Glob(mine); len(left) != 0 {
		l.t.Errorf("folders left behind: %v", left)
	}
}
