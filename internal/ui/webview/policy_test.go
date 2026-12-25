package webview

import (
	"strings"
	"testing"
	"time"
)

// Whatever isn't named falls to default-src 'none', and no named source is a network one.
func TestPolicyHasNoNetwork(t *testing.T) {
	if !strings.HasPrefix(csp, "default-src 'none'; ") {
		t.Fatalf("policy %q", csp)
	}
	for _, d := range strings.Split(csp, "; ") {
		f := strings.Fields(d)
		if f[0] == "sandbox" {
			for _, bad := range []string{"allow-popups", "allow-forms", "allow-downloads", "allow-top-navigation", "allow-modals"} {
				if strings.Contains(d, bad) {
					t.Errorf("the sandbox has %s", bad)
				}
			}
			continue
		}
		for _, src := range f[1:] {
			switch src {
			case "'none'", scheme + ":", "blob:", "data:", "'unsafe-inline'", "'unsafe-eval'":
			default:
				t.Errorf("%s allows %s", f[0], src)
			}
		}
	}
}

func TestAddresses(t *testing.T) {
	for uri, want := range map[string]bool{
		pageURI: true, pageURI + "lib.js": true, scheme + "://page.example.org/": false, scheme + "://other/": false,
		"https://page/": false, "file:///etc/passwd": false, "about:blank": false, "": false,
	} {
		if own(uri) != want {
			t.Errorf("own(%q) = %v", uri, !want)
		}
	}
	if isPage(pageURI + "x") {
		t.Error("a file is taken for the page")
	}
}

func TestAssetNames(t *testing.T) {
	for p, want := range map[string]string{
		"/a.png": "a.png", "/d/./a.png": "d/a.png", "/../../etc/passwd": "etc/passwd", "//etc/passwd": "etc/passwd",
		"/": "", "": "", "/..": "", "/a\x00b": "",
	} {
		if got := asset(p); got != want {
			t.Errorf("asset(%q) = %q, want %q", p, got, want)
		}
	}
	for name, want := range map[string]string{"A.JS": "text/javascript; charset=utf-8", "x.svg": "image/svg+xml", "none": "application/octet-stream"} {
		if got := typeOf(name); got != want {
			t.Errorf("typeOf(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newLimiter(now)
	for i := range burst {
		if v := l.take(now, 10); v != pass {
			t.Fatalf("message %d: %v", i, v)
		}
	}
	if v := l.take(now, 10); v != drop {
		t.Fatalf("over the burst: %v", v)
	}
	if v := l.take(now.Add(time.Second), 10); v != pass {
		t.Errorf("a second later: %v", v)
	}
	// Steady use never ends a page.
	for i := range 100 * perSecond {
		if v := l.take(now.Add(time.Second+time.Duration(i)*time.Second/perSecond), 100); v == stop {
			t.Fatalf("a steady page was stopped at %d", i)
		}
	}
	now = now.Add(time.Hour)
	for i := 0; ; i++ {
		if i > burst+floodCount+1 {
			t.Fatal("a flood isn't stopped")
		}
		if l.take(now, 10) == stop {
			break
		}
	}
	if v := newLimiter(now).take(now, MaxMessage+1); v != drop {
		t.Errorf("a message over the limit: %v", v)
	}
	l = newLimiter(now)
	sent := 0
	for l.take(now, MaxMessage) == pass {
		sent++
	}
	if sent != bytesBurst/MaxMessage {
		t.Errorf("%d of the largest messages at once, want %d", sent, bytesBurst/MaxMessage)
	}
}
