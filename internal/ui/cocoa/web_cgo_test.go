//go:build darwin && cgo

package cocoa

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/ui/webview/page"
	"github.com/nathabonfim59/fazai/internal/ui/webview/page/pagetest"
	"github.com/nathabonfim59/fazai/internal/ui/webview/webkit"
)

// Proof of plugins' own pages with the real WKWebView:
//
//	FAZAI_LIVE_MACOS_WEBKIT=1 go test -run TestLiveWebKit -v ./internal/ui/cocoa
//
// It asks for no permission: its clicks and keys stay inside the test. It uses the clipboard and puts
// the text on it back. The page lies in a small view in a corner for a while,
// since WebKit holds one that is on no screen still.

type liveWeb struct {
	t        *testing.T
	win      *View
	posts    chan func()
	messages []string
	states   []page.State
	v        *webkit.View
	web      *Web
}

// pump runs the main thread until ok, or for so long.
func (l *liveWeb) pump(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); {
		done := false
		onMain(func() {
			runLoop(5 * time.Millisecond)
			for more := true; more; {
				select {
				case fn := <-l.posts:
					fn()
				default:
					more = false
				}
			}
			done = ok()
		})
		if done {
			return true
		}
	}
	return false
}

func (l *liveWeb) open(html, assets string) {
	l.t.Helper()
	l.drop()
	onMain(func() {
		l.messages, l.states = nil, nil
		l.v = webkit.New(page.Options{
			HTML: html, Assets: assets, Keys: true, Post: func(fn func()) bool { l.posts <- fn; return true },
			Message: func(s string) { l.messages = append(l.messages, s) }, State: func(s page.State) { l.states = append(l.states, s) },
		}, func(s webkit.Settings, ev webkit.Events) (webkit.Web, error) {
			w, err := l.win.NewWeb(s, ev)
			if err != nil {
				l.t.Errorf("make a web view: %v", err)
				return nil, err
			}
			l.web = w.(*Web)
			return w, nil
		})
		l.v.Place(webkit.Rect{X: 0, Y: 40, W: 500, H: 360})
		l.v.Show(true)
		l.v.Window(true, false)
	})
}

func (l *liveWeb) drop() {
	onMain(func() {
		if l.v != nil {
			l.v.Close()
			l.v = nil
		}
	})
}

func (l *liveWeb) message() string {
	l.t.Helper()
	if !l.pump(60*time.Second, func() bool { return len(l.messages) > 0 || len(l.states) > 0 }) || len(l.messages) == 0 {
		l.t.Fatalf("no message; states %v, refused %q", l.states, page.Refused())
	}
	s := l.messages[0]
	l.messages = l.messages[1:]
	return s
}

func (l *liveWeb) became(want page.State, d time.Duration) {
	l.t.Helper()
	if !l.pump(d, func() bool { return l.v.State() == want }) {
		l.t.Errorf("the page is %v, want %v", l.v.State(), want)
	}
}

func TestLiveWebKit(t *testing.T) {
	if os.Getenv("FAZAI_LIVE_MACOS_WEBKIT") != "1" {
		t.Skip("set FAZAI_LIVE_MACOS_WEBKIT=1 to start the real WebKit")
	}
	l := &liveWeb{t: t, posts: make(chan func(), 10000)}
	prepared := make(chan error, 1)
	go func() { prepared <- PrepareWeb(webkit.Rules(), t.TempDir()) }()
	var err error
	if !l.pump(30*time.Second, func() bool {
		select {
		case err = <-prepared:
			return true
		default:
			return false
		}
	}) || err != nil {
		t.Fatalf("prepare WebKit: %v", err)
	}
	onMain(func() {
		if l.win, err = NewView(ViewFull, ViewEvents{Allow: func(Input) bool { return true }, Pointer: func(Pointer) {}, Tell: func(ViewEvent) {}}); err != nil {
			return
		}
		if err = l.win.Present(make([]byte, 500*400*4), 500, 400, Rect{X: 40, Y: 60, W: 500, H: 400}); err == nil {
			_, _, _, err = l.win.Show(true, true)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer onMain(func() { l.win.Close() })
	defer l.drop()

	for _, step := range []struct {
		name string
		fn   func()
	}{
		{"talks", l.talks}, {"files", l.files}, {"no way out", l.escapes}, {"clipboard", l.clipboard}, {"pointer", l.mute}, {"nothing is kept", l.forgets},
		{"hangs", l.hangs}, {"crashes", l.crashes}, {"floods", l.floods}, {"windows", l.windows},
	} {
		start := time.Now()
		step.fn()
		t.Logf("%s: %v", step.name, time.Since(start).Round(time.Millisecond))
		if t.Failed() {
			t.FailNow()
		}
	}
}

func (l *liveWeb) talks() {
	l.open(`<meta charset="utf-8"><h1>Board</h1><script>
fazai.onmessage=(d)=>fazai.send({echo:d.text,type:typeof d});fazai.send({want:"clips"})</script>`, "")
	tricky := "\"); throw 1; //</script>\u2028\u2029\\ `${1}` \u00e9\U0001F642"
	b, _ := json.Marshal(map[string]string{"text": tricky})
	onMain(func() { l.v.Post(string(b)) }) // long before the page has loaded
	if got := l.message(); got != `{"want":"clips"}` {
		l.t.Fatalf("message %s", got)
	}
	var echo struct{ Echo, Type string }
	if err := json.Unmarshal([]byte(l.message()), &echo); err != nil || echo.Echo != tricky || echo.Type != "object" {
		l.t.Fatalf("echo %+v, %v", echo, err)
	}
	l.pump(12*time.Second, func() bool { return false }) // longer than a page may go without answering
	if len(l.states) != 0 {
		l.t.Errorf("an idle page became %v", l.states)
	}
	onMain(func() {
		if n, err := l.web.Memory(); err != nil || n < 1<<20 {
			l.t.Errorf("the page's memory: %d, %v", n, err)
		}
		l.v.Load(`<script>fazai.send([typeof fazai.send, location.href, document.title, isSecureContext])</script>`, "")
	})
	if got := l.message(); got != `["function","fazai-view://page/","",true]` {
		l.t.Errorf("another page: %s", got)
	}
}

func (l *liveWeb) files() {
	dir, out := l.t.TempDir(), l.t.TempDir()
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			l.t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "list.json"), `{"n":3}`)
	write(filepath.Join(dir, "a name.txt"), "spaced")
	write(filepath.Join(dir, "lib.js"), `export const n = 4`)
	write(filepath.Join(dir, "s.css"), `p{color:rgb(1,2,3)}`)
	write(filepath.Join(dir, "big.txt"), strings.Repeat("0123456789abcdef", 1<<19)) // 8 MB
	write(filepath.Join(out, "secret.txt"), "secret")
	if err := os.Symlink(filepath.Join(out, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		l.t.Fatal(err)
	}
	l.open(`<!doctype html><link rel=stylesheet href="s.css"><p id=p>x</p><script type=module>
import {n} from "./lib.js";
const get = async (u, o) => { try { const r = await fetch(u, o); return r.ok ? await r.text() : "status " + r.status } catch (e) { return "refused" } };
fazai.send({n, css: getComputedStyle(p).color, json: await get("list.json"), named: await get("a name.txt"), big: (await get("big.txt")).length,
  part: await get("big.txt", {headers: {Range: "bytes=1-4"}}),
  bad: await Promise.all(["../secret.txt","%2e%2e/secret.txt","..%2fsecret.txt","link.txt","nothing","file:///etc/passwd"].map((u) => get(u)))});
</script>`, dir)
	var got struct {
		N, Big                 int
		CSS, JSON, Named, Part string
		Bad                    []string
	}
	if err := json.Unmarshal([]byte(l.message()), &got); err != nil {
		l.t.Fatal(err)
	}
	if got.N != 4 || got.CSS != "rgb(1, 2, 3)" || got.JSON != `{"n":3}` || got.Named != "spaced" || got.Big != 8<<20 || got.Part != "1234" {
		l.t.Errorf("the page's own files: %+v", got)
	}
	for i, s := range got.Bad {
		if s != "refused" {
			l.t.Errorf("file %d it must not have: %q", i, s)
		}
	}
}

func (l *liveWeb) escapes() {
	ears := pagetest.Listen(l.t)
	l.open(ears.Page(), "")
	pagetest.CheckAccount(l.t, l.message())
	l.pump(time.Second, func() bool { return false })
	ears.Silent()
	if len(l.messages) != 0 || len(l.states) != 0 {
		l.t.Errorf("the page went on: %q %v", l.messages, l.states)
	}

	// A frame that never loaded anything runs none of fazai's scripts, only WebKit's settings.
	l.open(`<iframe id=f></iframe><script>const w=f.contentWindow;
fazai.send(["RTCPeerConnection","webkitRTCPeerConnection","WebTransport","WebSocket","SharedWorker","Notification","webkitSpeechRecognition","ApplePaySession"].filter((n)=>n in w)
 .concat(["clipboard","serviceWorker","mediaDevices","geolocation","credentials","share","sendBeacon"].filter((n)=>w.navigator[n]!==undefined)))</script>`, "")
	if got := l.message(); got != `[]` {
		l.t.Errorf("a frame still has %s", got)
	}
}

// clipboard clicks through every way a page could write to it, as seen from another program.
func (l *liveWeb) clipboard() {
	set := func(s string) {
		c := exec.Command("pbcopy")
		c.Stdin = strings.NewReader(s)
		if err := c.Run(); err != nil {
			l.t.Fatal(err)
		}
	}
	get := func() string {
		l.pump(300*time.Millisecond, func() bool { return false })
		b, err := exec.Command("pbpaste", "-Prefer", "txt").Output()
		if err != nil {
			l.t.Fatal(err)
		}
		return string(b)
	}
	defer set(get())
	click := func() { onMain(func() { l.web.click(250, 300) }) }
	focus := func() { onMain(func() { l.v.Focus() }) }
	l.open(pagetest.CopyPage, "")
	pagetest.CheckCopy(l.t, l.message, click, pagetest.Clipboard{Set: set, Get: func() []string { return []string{get()} }})

	// The user's own keys copy and paste. A paste gives the page nothing to write to.
	l.open(`<textarea id=a>picked by the user</textarea><script>
const steal=()=>{const t=document.body.appendChild(document.createElement("iframe")).contentDocument;const b=t.body.appendChild(t.createElement("textarea"));
b.value="stolen";b.focus();b.select();return t.execCommand("copy")};
addEventListener("copy",()=>setTimeout(()=>fazai.send("copied"),100),{once:true});
addEventListener("paste",(e)=>{const s=e.clipboardData.getData("text/plain");steal();setTimeout(()=>fazai.send(s),100)});
a.focus();a.select();fazai.send("ready")</script>`, "")
	l.message()
	focus()
	set("mine")
	onMain(func() { l.web.press("c", 8) })
	if got := l.message(); got != `"copied"` || get() != "picked by the user" {
		l.t.Errorf("after the user's copy: %s, %q", got, get())
	}
	set("mine")
	onMain(func() { l.web.press("v", 9) })
	if got := l.message(); got != `"mine"` {
		l.t.Errorf("the user pasted %s", got)
	}
	if got := get(); got != "mine" {
		l.t.Errorf("a page wrote %q while the user pasted", got)
	}

	// fazai's own Copy button works while a page is open. The paste above ended the moment in which
	// a page's copy is let through, so this passes only because fazai is the one that asks.
	onMain(func() {
		if !l.web.copyText("copied by fazai") {
			l.t.Error("the clipboard didn't take fazai's text")
		}
	})
	if got := get(); got != "copied by fazai" {
		l.t.Errorf("after fazai's own copy with a page open the clipboard has %q", got)
	}
}

// mute checks that WebKit hears nothing of the pointer while fazai uses it.
func (l *liveWeb) mute() {
	l.open(`<script>fazai.send(1)</script>`, "")
	l.message()
	onMain(func() {
		before := l.web.areas()
		l.v.Window(true, true)
		during := l.web.areas()
		l.v.Window(true, false)
		if after := l.web.areas(); before == 0 || during != 0 || after != before {
			l.t.Errorf("tracking areas: %d, then %d, then %d", before, during, after)
		}
	})
}

func (l *liveWeb) forgets() {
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

// pid is the page's process.
func (l *liveWeb) pid() (pid int) {
	l.t.Helper()
	onMain(func() { pid, _ = l.web.pids() })
	if pid <= 0 {
		l.t.Fatal("the page has no process")
	}
	return pid
}

func (l *liveWeb) ends(pid int) {
	l.t.Helper()
	if !l.pump(10*time.Second, func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH }) {
		l.t.Errorf("process %d is still there", pid)
	}
}

func (l *liveWeb) hangs() {
	l.open(`<script>fazai.send(1);setTimeout(()=>{for(;;);},300)</script>`, "")
	l.message()
	l.became(page.Hung, 20*time.Second)
	pid := l.pid()
	l.drop()
	l.ends(pid)
}

func (l *liveWeb) crashes() {
	l.open(`<script>fazai.send(1)</script>`, "")
	l.message()
	if err := syscall.Kill(l.pid(), syscall.SIGKILL); err != nil {
		l.t.Fatal(err)
	}
	l.became(page.Failed, 10*time.Second)
	onMain(func() {
		l.v.Post("1")
		l.states = nil
		l.v.Load(`<script>fazai.send(2)</script>`, "")
	})
	l.pump(60*time.Second, func() bool { return len(l.messages) > 0 })
	if len(l.messages) == 0 || l.messages[0] != "2" {
		l.t.Errorf("after a crash the next page said %q", l.messages)
	}
}

func (l *liveWeb) floods() {
	l.open(`<script>setTimeout(()=>{for(;;) webkit.messageHandlers.fazai.postMessage("1")},100)</script>`, "")
	l.became(page.Flooded, 30*time.Second)
	if n := len(l.messages); n == 0 || n > 1000 {
		l.t.Errorf("%d messages passed", n)
	}
	l.open(`<script>try{fazai.send("x".repeat(2<<20))}catch(e){fazai.send(e.name)}</script>`, "")
	if got := l.message(); got != `"RangeError"` {
		l.t.Errorf("a message over the limit: %.80s", got)
	}
}

// windows checks that a page opens none of its own while menus are held.
func (l *liveWeb) windows() {
	l.open(`<title>x</title><p title="a tooltip">x</p><input type=date id=d><input type=color id=c><script>
for (const i of [d, c]) try { i.showPicker() } catch (e) {} fazai.send(c.type)</script>`, "")
	onMain(func() { l.v.HoldMenus(true) })
	if got := l.message(); got != `"text"` {
		l.t.Errorf("a color field is a %s", got)
	}
	l.pump(time.Second, func() bool { return false })
	ws, err := Windows()
	if err != nil || len(ws) != 1 {
		l.t.Errorf("%d windows on screen, want the view's: %v", len(ws), err)
	}
}

// A page is made only by a WebKit that can be held to the rules, and only with all of them.
func TestWebNeedsItsRules(t *testing.T) {
	onMain(func() {
		v, err := NewView(ViewPanel, ViewEvents{Allow: func(Input) bool { return true }, Pointer: func(Pointer) {}, Tell: func(ViewEvent) {}})
		if err != nil {
			t.Error(err)
			return
		}
		defer v.Close()
		if _, err := v.NewWeb(webkit.Settings{}, webkit.Events{}); err == nil {
			t.Error("a page without callbacks was made")
		}
	})
}
