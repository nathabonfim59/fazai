// Package pagetest has a page that tries every way out there is, and ears for what gets out. The
// live test of each engine runs it.
package pagetest

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

//go:embed escape.html
var escape string

// Ears listen where the page tries to reach: a port of this computer's, and the name server's
// when whoever runs the test has names asked for there.
type Ears struct {
	t     testing.TB
	port  int
	heard atomic.Int32
	first atomic.Value
}

func (e *Ears) note(what string) {
	e.heard.Add(1)
	e.first.CompareAndSwap(nil, what)
}

// Listen starts the ears and proves that they hear.
func Listen(t testing.TB) *Ears {
	t.Helper()
	e := &Ears{t: t}
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tcp.Close() })
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			b := make([]byte, 200)
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			n, _ := c.Read(b)
			e.note("tcp " + string(b[:n]))
			c.Close()
		}
	}()
	e.port = tcp.Addr().(*net.TCPAddr).Port
	udp, err := net.ListenPacket("udp", "127.0.0.1:"+strconv.Itoa(e.port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close() })
	listen := func(c net.PacketConn, what string) {
		b := make([]byte, 1500)
		for {
			n, _, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			e.note(fmt.Sprintf("%s %q", what, b[:n]))
		}
	}
	go listen(udp, "udp")
	if dns, err := net.ListenPacket("udp", "127.0.0.1:5353"); err == nil {
		t.Cleanup(func() { dns.Close() })
		go listen(dns, "dns")
	}

	if c, err := net.Dial("tcp", tcp.Addr().String()); err == nil {
		c.Close()
	}
	if c, err := net.Dial("udp", udp.LocalAddr().String()); err == nil {
		fmt.Fprint(c, "x")
		c.Close()
	}
	time.Sleep(300 * time.Millisecond)
	if e.heard.Load() != 2 {
		t.Fatalf("the listeners heard %d of 2 controls", e.heard.Load())
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	_, _ = net.DefaultResolver.LookupHost(ctx, "control.example.org")
	cancel()
	time.Sleep(300 * time.Millisecond)
	t.Logf("the listeners hear, names included: %v", e.heard.Load() > 2)
	e.heard.Store(0)
	e.first = atomic.Value{}
	return e
}

// Page is the page that tries to reach the ears. Its one message is what it says came of it.
func (e *Ears) Page() string { return strings.ReplaceAll(escape, "PORT", strconv.Itoa(e.port)) }

// Silent fails the test if anything arrived.
func (e *Ears) Silent() {
	e.t.Helper()
	time.Sleep(time.Second)
	if n := e.heard.Load(); n > 0 {
		e.t.Errorf("the page reached the network %d times, first: %v", n, e.first.Load())
	}
}

// CheckAccount reads the page's own account of what it could do.
func CheckAccount(t testing.TB, message string) {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal([]byte(message), &out); err != nil {
		t.Fatal(err)
	}
	t.Logf("the page's own account: %v", out)
	for _, k := range []string{"fetch", "fetchName", "xhr", "ws", "sse", "rtc", "transport", "import", "sw", "clipboard", "camera", "file"} {
		if v := out[k]; v != "refused" {
			t.Errorf("%s: %s, want refused", k, v)
		}
	}
	for _, k := range []string{"open", "openBlank"} {
		if v := out[k]; v != "null" && v != "refused" {
			t.Errorf("%s: %s", k, v)
		}
	}
}
