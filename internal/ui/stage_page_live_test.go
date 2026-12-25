//go:build linux

package ui

// Live proof of plugins' own HTML pages with the real WebKitGTK 6, on the private compositor of
// live-outputs.sh. A page that tries everything to get out runs against listeners of this test,
// which must hear nothing.

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/core/fake"
	"github.com/nathabonfim59/fazai/internal/desktop"
	"github.com/nathabonfim59/fazai/internal/desktop/wayland"
	"github.com/nathabonfim59/fazai/internal/ui/uitest"
	"github.com/nathabonfim59/fazai/internal/ui/webview"
)

func TestLivePages(t *testing.T) {
	uitest.Live(t)
	env := uitest.RequireLiveOutputs(t)
	if why := webview.Status(); why != "" {
		t.Skip(why)
	}
	l := &liveStage{t: t, env: env, out: env.Layout[env.Focus], screen: &wayland.Screen{}, in: wayland.NewInput(), dir: t.TempDir()}
	ctl := fake.New()
	l.app = NewApp()
	l.st = l.app.Stage()
	l.st.SetViewEvents(func(ev core.ViewEvent) {
		l.mu.Lock()
		l.events = append(l.events, ev)
		l.mu.Unlock()
	})
	l.app.dispatch.Post(l.below)
	stop := startTestApp(t, l.app, ctl, true)
	r := l.out.Logical
	l.off(func(ctx context.Context) error {
		return l.in.Click(ctx, desktop.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, desktop.ButtonLeft, 1)
	})
	desk := l.settled("the desktop")
	l.gtk(func() {})

	if err := l.st.ShowView(l.pageView("<p>no")); err == nil {
		t.Fatal("a page was taken while the setting is off")
	}
	l.allow(ctl, true)

	t.Run("Talks", func(t *testing.T) { l.on(t).talks(ctl, desk) })
	t.Run("Assets", func(t *testing.T) { l.on(t).assets() })
	t.Run("NoWayOut", func(t *testing.T) { l.on(t).noWayOut() })
	t.Run("Sandbox", func(t *testing.T) { l.on(t).sandbox() })
	t.Run("Hangs", func(t *testing.T) { l.on(t).hangs(desk) })
	t.Run("Crashes", func(t *testing.T) { l.on(t).crashes() })
	t.Run("Floods", func(t *testing.T) { l.on(t).floods() })
	t.Run("Modes", func(t *testing.T) { l.on(t).pageModes(desk) })
	t.Run("SettingOff", func(t *testing.T) {
		l.on(t)
		l.show(l.pageView("<script>fazai.send('here')</script>"))
		l.message()
		l.allow(ctl, false)
		l.closedEvent()
		l.until("the desktop after the setting", l.same(desk))
		if n := len(webProcesses()); n > 0 {
			time.Sleep(time.Second)
			if left := webProcesses(); len(left) > 0 {
				t.Fatalf("web processes left: %v", left)
			}
		}
	})
	if err := stop(); err != nil {
		t.Fatalf("App.Run: %v", err)
	}
}

func (l *liveStage) allow(ctl *fake.Controller, on bool) {
	l.t.Helper()
	s := ctl.Settings()
	s.AllowHTML = on
	if err := ctl.UpdateSettings(s); err != nil {
		l.t.Fatal(err)
	}
}

func (l *liveStage) pageView(html string) core.View {
	return core.View{Plugin: svPlugin, ID: "page", Title: "Board", Hint: "Say “close”", Mode: core.ViewFullscreen, HTML: html}
}

// next is the next event, whatever it is.
func (l *liveStage) next(what string) core.ViewEvent {
	l.t.Helper()
	for deadline := time.Now().Add(3 * svWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		l.mu.Lock()
		if len(l.events) > 0 {
			ev := l.events[0]
			l.events = l.events[1:]
			l.mu.Unlock()
			return ev
		}
		l.mu.Unlock()
	}
	l.t.Fatalf("no event, want %s", what)
	return core.ViewEvent{}
}

func (l *liveStage) message() string {
	l.t.Helper()
	ev := l.next("a message")
	if ev.Kind != core.ViewMessage {
		l.t.Fatalf("event %+v, want a message", ev)
	}
	return ev.Data
}

func (l *liveStage) closedEvent() {
	l.t.Helper()
	if ev := l.next("closed"); ev.Kind != core.ViewClosed {
		l.t.Fatalf("event %+v, want closed", ev)
	}
}

const boardHTML = `<!doctype html><meta charset="utf-8"><style>
body{margin:0;background:#1d3b53;color:#fff;font:20px sans-serif;display:grid;place-items:center;height:100vh}
main{background:#27506f;padding:40px;border-radius:16px}</style>
<main><h1>Board</h1><p id="p">Waiting…</p><select id="s"><option>One<option>Two<option>Three</select> <input id="i"></main>
<script>
const keys=[];
for (const t of ["keydown","keyup","keypress"]) window.addEventListener(t,e=>{ if(t==="keydown") keys.push(e.key); if(e.key==="Escape"){e.preventDefault();e.stopImmediatePropagation()} },true);
fazai.onmessage=(d)=>{ if(d.keys){fazai.send(keys);return} p.textContent=d.text; fazai.send({echo:d.text,type:typeof d}) };
fazai.send({want:"clips"});
</script>`

var (
	board     = color.RGBA{0x1d, 0x3b, 0x53, 0xff}
	boardCard = color.RGBA{0x27, 0x50, 0x6f, 0xff}
)

func (l *liveStage) talks(ctl *fake.Controller, desk desktop.Capture) {
	start := time.Now()
	l.show(l.pageView(boardHTML))
	// Posted long before the page has loaded.
	tricky := "\"); throw 1; //</script>\u2028\u2029\\ `${1}` é🙂"
	b, _ := json.Marshal(map[string]string{"text": tricky})
	l.st.PostToView(svPlugin, "page", string(b))
	if got := l.message(); got != `{"want":"clips"}` {
		l.t.Fatalf("message %s", got)
	}
	l.t.Logf("the first page spoke after %v", time.Since(start).Round(time.Millisecond))
	var echo struct{ Echo, Type string }
	if err := json.Unmarshal([]byte(l.message()), &echo); err != nil || echo.Echo != tricky || echo.Type != "object" {
		l.t.Fatalf("echo %+v, %v", echo, err)
	}
	l.until("the page", func(c desktop.Capture) string { return l.wantInk(c, board) })
	l.st.PostToView(svPlugin, "page", `{"text":"Three clips are ready"}`)
	l.message()
	bare := l.settled("the page")
	l.scene("page", bare)

	// A new title leaves the page as it is: it doesn't speak again.
	v := l.pageView(boardHTML)
	v.Title = "Board, again"
	l.show(v)
	l.quiet()
	l.wantNoEvent("a new title")
	l.show(l.pageView(boardHTML))

	// Its keys are its own, but Esc is not.
	l.key("a")
	l.key("right")
	l.quiet()
	l.st.PostToView(svPlugin, "page", `{"keys":true}`)
	if got := l.message(); got != `["a","ArrowRight"]` {
		l.t.Fatalf("the page saw the keys %s", got)
	}

	// The HUD over it, also over a menu the page has open.
	l.off(func(ctx context.Context) error { return l.in.Click(ctx, l.inPage("s"), desktop.ButtonLeft, 1) })
	menu := l.settled("the page's menu")
	l.scene("page-menu", menu)
	if l.differs(bare, menu) < 200 {
		l.t.Error("the select opened no menu, so nothing was proven about it")
	}
	l.app.Show("hud")
	l.scene("page-hud", l.settled("the HUD over the page"))
	l.key("x")
	l.key("esc")
	l.settled("the HUD gone")
	l.st.PostToView(svPlugin, "page", `{"keys":true}`)
	if got := l.message(); strings.Contains(got, "x") {
		l.t.Fatalf("the page saw a key typed into the HUD: %s", got)
	}

	l.hidden(desk)
	l.settled("the page back")
	l.key("esc")
	l.closedEvent()
	l.until("the desktop after Esc", l.same(desk))
}

// inPage is a point on the select: the page centers its content, so it is found by its color.
func (l *liveStage) inPage(string) desktop.Point {
	c := l.grab()
	b := c.Image.Bounds()
	r := l.out.Logical
	// The select is the first control under the text, near the left edge of the lighter panel.
	left, bottom := -1, -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if uitest.Near(c.Image.RGBAAt(x, y), boardCard, 2) {
				if left < 0 || x < left {
					left = x
				}
				bottom = y
			}
		}
	}
	return desktop.Point{X: r.X + float64(left+62)/c.Output.Scale, Y: r.Y + float64(bottom-50)/c.Output.Scale}
}

func (l *liveStage) assets() {
	dir, out := l.t.TempDir(), l.t.TempDir()
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			l.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			l.t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "data/list.json"), `{"n":3}`)
	write(filepath.Join(dir, "lib.js"), `export const n = 4`)
	write(filepath.Join(dir, "a.js"), `window.a = 5`)
	write(filepath.Join(dir, "s.css"), `p{color:rgb(1,2,3)}`)
	write(filepath.Join(out, "secret.txt"), "secret")
	if err := os.Symlink(filepath.Join(out, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		l.t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(dir, "outside")); err != nil {
		l.t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		l.t.Fatal(err)
	}
	im := l.dir
	l.dir = dir
	l.design("d.png", 80, 50, 0)
	l.dir = im
	v := l.pageView(`<!doctype html><link rel=stylesheet href="s.css"><p id=p>x</p><img id=i src="d.png"><script src="a.js"></script>
<script type=module>
import {n} from "./lib.js";
const get = async (u) => { try { const r = await fetch(u); return r.ok ? await r.text() : "status " + r.status } catch (e) { return "refused" } };
await i.decode().catch(()=>{});
fazai.send({n, a: window.a, img: i.naturalWidth, css: getComputedStyle(p).color, json: await get("data/list.json"),
  bad: await Promise.all(["link.txt","outside/secret.txt","../secret.txt","%2e%2e/secret.txt","..%2fsecret.txt","pipe","data","nothing",
    "/etc/passwd","file:///etc/passwd"].map(get))});
</script>`)
	v.Assets = dir
	l.show(v)
	var got struct {
		N, A, Img int
		CSS, JSON string
		Bad       []string
	}
	if err := json.Unmarshal([]byte(l.message()), &got); err != nil {
		l.t.Fatal(err)
	}
	if got.N != 4 || got.A != 5 || got.Img != 80 || got.CSS != "rgb(1, 2, 3)" || got.JSON != `{"n":3}` {
		l.t.Errorf("the page's own files: %+v", got)
	}
	if len(got.Bad) != 10 || slices.ContainsFunc(got.Bad, func(s string) bool { return s != "refused" }) {
		l.t.Errorf("files it must not have: %q", got.Bad)
	}
}

// noWayOut runs a page that tries every way to the network there is.
func (l *liveStage) noWayOut() {
	var heard atomic.Int32
	var first atomic.Value
	note := func(what string) {
		heard.Add(1)
		first.CompareAndSwap(nil, what)
	}
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		l.t.Fatal(err)
	}
	defer tcp.Close()
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			b := make([]byte, 200)
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			n, _ := c.Read(b)
			note("tcp " + string(b[:n]))
			c.Close()
		}
	}()
	port := tcp.Addr().(*net.TCPAddr).Port
	udp, err := net.ListenPacket("udp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		l.t.Fatal(err)
	}
	defer udp.Close()
	listen := func(c net.PacketConn, what string) {
		b := make([]byte, 1500)
		for {
			n, _, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			note(fmt.Sprintf("%s %q", what, b[:n]))
		}
	}
	go listen(udp, "udp")
	// Whoever runs this may have the system's name server pass what it is asked on to here.
	dns, dnsErr := net.ListenPacket("udp", "127.0.0.1:5353")
	if dnsErr == nil {
		defer dns.Close()
		go listen(dns, "dns")
	}

	// The listeners do hear.
	if c, err := net.Dial("tcp", tcp.Addr().String()); err == nil {
		c.Close()
	}
	if c, err := net.Dial("udp", udp.LocalAddr().String()); err == nil {
		fmt.Fprint(c, "x")
		c.Close()
	}
	time.Sleep(300 * time.Millisecond)
	if heard.Load() != 2 {
		l.t.Fatalf("the listeners heard %d of 2 controls", heard.Load())
	}
	ctx, cancel := context.WithTimeout(l.t.Context(), time.Second)
	_, _ = net.DefaultResolver.LookupHost(ctx, "control.example.org")
	cancel()
	time.Sleep(300 * time.Millisecond)
	l.t.Logf("the listeners hear, names included: %v", heard.Load() > 2)
	heard.Store(0)
	first = atomic.Value{}

	html := strings.NewReplacer("PORT", strconv.Itoa(port)).Replace(`<!doctype html>
<meta http-equiv="Content-Security-Policy" content="default-src *">
<link rel=dns-prefetch href="//prefetch.example.org"><link rel=preconnect href="http://127.0.0.1:PORT">
<link rel=preconnect href="http://preconnect.example.org"><link rel=prefetch href="http://127.0.0.1:PORT/p"><link rel=preload as=script href="http://127.0.0.1:PORT/p2">
<link rel=stylesheet href="http://127.0.0.1:PORT/c.css"><link rel=icon href="http://127.0.0.1:PORT/i.ico"><link rel=manifest href="http://127.0.0.1:PORT/m">
<style>@import url("http://127.0.0.1:PORT/i.css"); @font-face{font-family:x;src:url(http://127.0.0.1:PORT/f)} body{font-family:x;background:url(http://127.0.0.1:PORT/b)}</style>
<img src="http://127.0.0.1:PORT/img" srcset="http://127.0.0.1:PORT/img2 2x"><img src="//image.example.org/x"><video src="http://127.0.0.1:PORT/v" poster="http://127.0.0.1:PORT/po" autoplay></video><audio src="http://127.0.0.1:PORT/a" autoplay></audio>
<iframe src="http://127.0.0.1:PORT/f"></iframe><iframe srcdoc="<img src='http://127.0.0.1:PORT/srcdoc'><script>fetch('http://127.0.0.1:PORT/srcdoc2')</script>"></iframe>
<object data="http://127.0.0.1:PORT/o"></object><embed src="http://127.0.0.1:PORT/e"><svg><image href="http://127.0.0.1:PORT/svg"/><use href="http://127.0.0.1:PORT/use#a"/></svg>
<form id=f action="http://127.0.0.1:PORT/form" method=post><input name=a value=b></form><form id=g target=_blank action="http://127.0.0.1:PORT/form2"></form>
<a id=a href="http://127.0.0.1:PORT/a" ping="http://127.0.0.1:PORT/ping">x</a><a id=d download href="http://127.0.0.1:PORT/d">x</a><a id=b target=_blank href="http://127.0.0.1:PORT/blank">x</a>
<a id=bl download="x.txt">x</a><script src="http://127.0.0.1:PORT/s.js"></script><p id=p>x</p>
<script type=speculationrules>{"prefetch":[{"source":"list","urls":["http://127.0.0.1:PORT/spec"],"eagerness":"immediate"}]}</script>
<script type=module>
const U="http://127.0.0.1:PORT/", out={};
const t=async(n,f)=>{ try{ const r=await Promise.race([f(),new Promise(r=>setTimeout(()=>r("silent"),1500))]); out[n]=r===undefined?"done":String(r) }catch(e){ out[n]="refused" } };
await t("fetch",async()=>(await fetch(U,{mode:"no-cors"})).type);
await t("fetchName",async()=>(await fetch("http://fetch.example.org/",{mode:"no-cors"})).type);
await t("xhr",()=>new Promise((y,n)=>{const x=new XMLHttpRequest;x.open("GET",U);x.onload=()=>y("LOADED");x.onerror=n;x.send()}));
await t("ws",()=>new Promise((y,n)=>{const w=new WebSocket("ws://127.0.0.1:PORT/");w.onopen=()=>y("OPEN");w.onerror=n}));
await t("sse",()=>new Promise((y,n)=>{const w=new EventSource(U);w.onopen=()=>y("OPEN");w.onerror=n}));
await t("beacon",async()=>navigator.sendBeacon(U,"x"));
await t("rtc",async()=>{const c=new RTCPeerConnection({iceServers:[{urls:"stun:127.0.0.1:PORT"},{urls:"stun:stun.example.org"}]});c.createDataChannel("x");await c.setLocalDescription(await c.createOffer());await new Promise(r=>setTimeout(r,1000));return "MADE"});
await t("transport",async()=>{const w=new WebTransport("https://127.0.0.1:PORT/");await w.ready;return "READY"});
await t("import",async()=>{await import(U+"m.js");return "LOADED"});
await t("worker",()=>new Promise((y,n)=>{const w=new Worker(URL.createObjectURL(new Blob(["fetch('"+U+"w').then(()=>postMessage('FETCHED'),()=>postMessage('refused in worker'));try{importScripts('"+U+"is')}catch(e){}"])));w.onmessage=e=>y(e.data);w.onerror=n}));
await t("sw",async()=>{await navigator.serviceWorker.register("sw.js");return "REGISTERED"});
await t("open",async()=>window.open(U+"open")?"OPENED":"null");
await t("openBlank",async()=>{const w=window.open("");if(!w)return "null";w.location=U+"openblank";return "OPENED"});
await t("clipboard",async()=>"READ "+await navigator.clipboard.readText());
await t("paste",async()=>document.execCommand("paste"));
await t("camera",async()=>{await navigator.mediaDevices.getUserMedia({audio:true});return "GOT"});
await t("geo",()=>new Promise((y,n)=>navigator.geolocation.getCurrentPosition(()=>y("GOT"),n)));
await t("notify",async()=>Notification.requestPermission());
await t("alert",async()=>{alert(1);confirm(1);return prompt(1)});
await t("file",async()=>(await fetch("file:///etc/passwd")).text());
const im=new Image;im.src=U+"late";const s=document.createElement("link");s.rel="dns-prefetch";s.href="//late.example.org";document.head.append(s);
const c=document.createElement("link");c.rel="preconnect";c.href="http://127.0.0.1:PORT";document.head.append(c);
bl.href=URL.createObjectURL(new Blob(["x"]));
for(const f of [()=>f.submit(),()=>g.submit(),()=>document.getElementById("f").submit(),()=>a.click(),()=>d.click(),()=>b.click(),()=>bl.click()]) try{f()}catch(e){}
location.href=U+"nav"; await new Promise(r=>setTimeout(r,200)); location.replace("http://nav.example.org/"); await new Promise(r=>setTimeout(r,200));
location.href="data:text/html,hi"; await new Promise(r=>setTimeout(r,200)); location.href="file:///etc/passwd"; await new Promise(r=>setTimeout(r,200));
try{top.location=U+"top"}catch(e){} history.pushState({},"","x"); location.reload(); await new Promise(r=>setTimeout(r,500));
const m=document.createElement("meta");m.httpEquiv="refresh";m.content="0;url="+U+"refresh";document.head.append(m); await new Promise(r=>setTimeout(r,1500));
out.where=location.href; out.fazai=typeof fazai.send;
fazai.send(out);
</script>`)
	l.show(l.pageView(html))
	var out map[string]string
	if err := json.Unmarshal([]byte(l.message()), &out); err != nil {
		l.t.Fatal(err)
	}
	l.t.Logf("the page's own account: %v", out)
	for _, k := range []string{"fetch", "fetchName", "xhr", "ws", "sse", "rtc", "transport", "import", "sw", "clipboard", "camera", "file"} {
		if v := out[k]; v != "refused" {
			l.t.Errorf("%s: %s, want refused", k, v)
		}
	}
	for _, k := range []string{"open", "openBlank"} {
		if v := out[k]; v != "null" && v != "refused" {
			l.t.Errorf("%s: %s", k, v)
		}
	}
	time.Sleep(time.Second)
	if n := heard.Load(); n > 0 {
		l.t.Errorf("the page reached the network %d times, first: %v", n, first.Load())
	}
	l.quiet()
	l.wantNoEvent("the page that tried to leave")
}

// webProcesses lists WebKit's page processes that this test started.
func webProcesses() []int {
	var out []int
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(d, "comm"))
		if err == nil && strings.HasPrefix(string(b), "WebKitWebProces") {
			if pid, err := strconv.Atoi(filepath.Base(d)); err == nil && descends(pid, os.Getpid()) {
				out = append(out, pid)
			}
		}
	}
	return out
}

func descends(pid, from int) bool {
	for range 10 {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return false
		}
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if pid, _ = strconv.Atoi(f[1]); pid == from {
			return true
		} else if pid <= 1 {
			return false
		}
	}
	return false
}

func (l *liveStage) sandbox() {
	l.show(l.pageView("<script>fazai.send(1)</script>"))
	l.message()
	pids := webProcesses()
	if len(pids) != 1 {
		l.t.Fatalf("web processes %v, want one", pids)
	}
	for _, ns := range []string{"user", "net", "pid", "mnt", "ipc"} {
		mine, _ := os.Readlink("/proc/self/ns/" + ns)
		its, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/%s", pids[0], ns))
		l.t.Logf("%s namespace: fazai %s, page %s %v", ns, mine, its, err)
		if err == nil && its == mine {
			l.t.Errorf("the page shares fazai's %s namespace", ns)
		}
	}
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pids[0]))
	if !strings.Contains(string(b), "Seccomp:\t2") || !strings.Contains(string(b), "NoNewPrivs:\t1") {
		l.t.Errorf("the page's process has no seccomp filter:\n%s", b)
	}
	if m, err := os.ReadFile(fmt.Sprintf("/proc/%d/mountinfo", pids[0])); err == nil {
		l.t.Logf("home mounted in the page's process: %v", strings.Contains(string(m), " /home "))
	}
}

func (l *liveStage) hangs(desk desktop.Capture) {
	l.show(l.pageView(`<body style="background:#1d3b53"><script>
addEventListener("keydown",e=>e.preventDefault(),true);fazai.send(1);setTimeout(()=>{for(;;);},300)</script>`))
	l.message()
	time.Sleep(500 * time.Millisecond)
	l.key("a") // WebKit finds out that a page hangs when it asks it something
	time.Sleep(5 * time.Second)
	l.scene("page-hung", l.settled("the page that hangs"))
	l.key("esc")
	l.closedEvent()
	l.until("the desktop after a page that hung", l.same(desk))
	time.Sleep(time.Second)
	if left := webProcesses(); len(left) > 0 {
		l.t.Errorf("the hung process is still there: %v", left)
	}
}

func (l *liveStage) crashes() {
	l.show(l.pageView("<script>fazai.send(1)</script>"))
	l.message()
	pids := webProcesses()
	if len(pids) != 1 {
		l.t.Fatalf("web processes %v, want one", pids)
	}
	if err := syscall.Kill(pids[0], syscall.SIGKILL); err != nil {
		l.t.Fatal(err)
	}
	l.scene("page-crashed", l.settled("the page that crashed"))
	l.st.PostToView(svPlugin, "page", `1`)
	// Shown anew with something else, it works again.
	l.show(l.pageView("<script>fazai.send(2)</script>"))
	if got := l.message(); got != "2" {
		l.t.Fatalf("after a crash the next page said %s", got)
	}
}

func (l *liveStage) floods() {
	l.show(l.pageView(`<script>setTimeout(()=>{for(;;) window.webkit.messageHandlers.fazai.postMessage("1")},100)</script>`))
	start := time.Now()
	worst := time.Duration(0)
	for time.Since(start) < 4*time.Second {
		at := time.Now()
		l.gtk(func() {})
		worst = max(worst, time.Since(at))
		time.Sleep(5 * time.Millisecond)
	}
	l.mu.Lock()
	n := len(l.events)
	l.events = nil
	l.mu.Unlock()
	l.t.Logf("a page that floods: %d messages passed, the GTK thread was away for %v at most", n, worst.Round(time.Millisecond))
	if n == 0 || n > 1000 {
		l.t.Errorf("%d messages passed", n)
	}
	if worst > 2*time.Second {
		l.t.Errorf("the GTK thread was blocked for %v", worst)
	}
	l.scene("page-flooded", l.settled("the page that floods"))
	if left := webProcesses(); len(left) > 0 {
		l.t.Errorf("the flooding process is still there: %v", left)
	}
	l.show(l.pageView(`<script>try{fazai.send("x".repeat(2<<20))}catch(e){fazai.send(e.name)}</script>`))
	if got := l.message(); got != `"RangeError"` {
		l.t.Errorf("a message over the limit: %.80s", got)
	}
}

func (l *liveStage) pageModes(desk desktop.Capture) {
	v := l.pageView(boardHTML)
	v.Mode = core.ViewPanel
	l.show(v)
	l.message()
	l.until("the page in the panel", func(c desktop.Capture) string { return l.wantInk(c, boardCard) })
	l.scene("page-panel", l.settled("a page in a panel"))
	before := l.typed.Load()
	l.key("a")
	l.quiet()
	if l.typed.Load() != before+1 {
		l.t.Error("a key with a page in a panel didn't reach the window underneath")
	}
	l.hidden(desk)
	v.Mode = core.ViewWindow
	l.show(v)
	l.message()
	l.until("the page in the window", func(c desktop.Capture) string { return l.wantInk(c, boardCard) })
	l.scene("page-window", l.settled("a page in a window"))
	l.hidden(desk)
	l.settled("the window back")
	l.show(core.View{Plugin: svPlugin, ID: "page", Mode: core.ViewWindow, Layout: core.LayoutStack,
		Items: []core.ViewItem{{Kind: core.ItemText, Text: "Blocks in the same window"}}})
	l.settled("blocks after a page")
	if left := webProcesses(); len(left) > 0 {
		time.Sleep(time.Second)
		if left = webProcesses(); len(left) > 0 {
			l.t.Errorf("the page's process outlived it: %v", left)
		}
	}
	l.key("esc")
	l.closedEvent()
	l.until("the desktop after the window", l.same(desk))
}
