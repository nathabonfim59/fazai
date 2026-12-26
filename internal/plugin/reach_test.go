package plugin

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFiles(t *testing.T) {
	r := newRig(t).start()
	docs := filepath.Join(r.home, "docs")
	writeFile(t, docs+"/a.txt", "hello")
	writeFile(t, r.home+"/secret.txt", "secret")
	writeFile(t, r.home+"/docs2/b.txt", "no")
	writeFile(t, r.home+"/out/keep.txt", "aXbX")
	link(t, r.home+"/secret.txt", docs+"/link.txt")
	link(t, r.home, docs+"/up")
	link(t, "a.txt", docs+"/inner.txt")
	link(t, r.home+"/secret.txt", r.home+"/out/link.txt")
	link(t, r.home, r.home+"/out/dir")
	perm := `{"read":["~/docs"],"write":["~/out"]}`
	try := func(expr string) (string, error) { t.Helper(); return r.eval(perm, "return "+expr) }
	for expr, want := range map[string]string{
		`fazai.read("~/docs/a.txt")`:                                                   "hello",
		`fazai.read("~/docs/inner.txt")`:                                               "hello",
		`fazai.read("~/docs/../docs/a.txt")`:                                           "hello",
		`(fazai.write("x/y.txt", "d") or "") .. fazai.read("x/y.txt")`:                 "d",
		`tostring(fazai.exists("~/docs/none"))`:                                        "false",
		`(fazai.write("~/out/n/new.txt", "z") or "") .. fazai.list("~/out/n")[1].name`: "new.txt",
	} {
		if got, err := try(expr); err != nil || got != want {
			t.Errorf("%s: %q %v", expr, got, err)
		}
	}
	for _, expr := range []string{
		`fazai.read("~/secret.txt")`, `fazai.read("~/docs/link.txt")`, `fazai.read("~/docs/up/secret.txt")`,
		`fazai.read("~/docs/../secret.txt")`, `fazai.read("../../../../home/secret.txt")`, `fazai.read("~/docs2/b.txt")`,
		`fazai.read("/etc/passwd")`, `fazai.read("C:/Windows/win.ini")`, `fazai.read("")`, `fazai.read("~/docs/a.txt\0")`, `fazai.read("~/docs")`,
		`fazai.write("~/docs/a.txt", "x")`, `fazai.write("~/out/link.txt", "x")`, `fazai.write("~/out/dir/secret.txt", "x")`,
		`fazai.write("~/out/dir/new.txt", "x")`, `fazai.write("~/out", "x")`, `fazai.remove("~/out")`, `fazai.remove("~/docs/a.txt")`,
		`fazai.write(fazai.plugin_dir .. "/main.lua", "x")`, `fazai.edit("~/out/keep.txt", "X", "")`, `fazai.edit("~/out/keep.txt", "q", "")`,
		`fazai.list("~")`, `fazai.exists("/etc/shadow")`,
		`fazai.read(` + inJSON(r.state+"/plugins/plugins.json") + `)`,
	} {
		if got, err := try(expr); err == nil {
			t.Errorf("%s worked: %q", expr, got)
		}
	}
	if b, _ := os.ReadFile(r.home + "/secret.txt"); string(b) != "secret" {
		t.Fatalf("secret.txt changed: %s", b)
	}
	if _, err := os.Stat(r.home + "/new.txt"); err == nil {
		t.Fatal("a link let the plugin write outside")
	}
	if got, err := try(`(fazai.edit("~/out/keep.txt", "aX", "é") or "") .. fazai.read("~/out/keep.txt")`); got != "ébX" {
		t.Error(got, err)
	}
	// Folders that hold fazai's own files are refused however they are reached.
	link(t, filepath.Dir(r.state), r.home+"/sneaky")
	if _, err := r.eval(`{"write":["~/sneaky"]}`, `return fazai.read("~/sneaky/state/plugins/plugins.json")`); err == nil {
		t.Error("read fazai's own state")
	}
	link(t, r.state, r.home+"/state-link")
	if _, err := r.eval(`{"write":["~/state-link"]}`, `return fazai.read("~/state-link/plugins/plugins.json")`); err == nil {
		t.Error("read fazai's own state through a link to it")
	}
}

// TestSwappedFolder exchanges a folder and a link to outside while the plugin writes.
func TestSwappedFolder(t *testing.T) {
	base := t.TempDir()

	out, victim := base+"/out", base+"/victim"
	swap := func() error { return os.Symlink(victim, out+"/d") }
	if os.Symlink(base, base+"/probe") != nil { // Windows wants a privilege for it, but not for junctions
		swap = func() error { return makeJunction(victim, out+"/d") }
	}
	os.Remove(base + "/probe")
	os.MkdirAll(out+"/real", 0o700)
	os.MkdirAll(victim, 0o700)
	a := accessFor(&Permissions{Write: []string{out}}, base+"/home", base+"/data", "", nil)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			os.Rename(out+"/real", out+"/d")
			os.Rename(out+"/d", out+"/real")
			_ = swap()
			os.Remove(out + "/d")
		}
	}()
	rounds := 3000
	if runtime.GOOS == "windows" {
		rounds = 600 // a file takes longer there
	}
	for i := range rounds {
		_, _ = a.writeFile(fmt.Sprintf("%s/d/%d", out, i), func(w io.Writer) error { _, err := io.WriteString(w, "x"); return err })
	}
	close(stop)
	<-done
	left, _ := os.ReadDir(victim)
	for _, f := range left {
		data, err := os.ReadFile(filepath.Join(victim, f.Name()))
		if onWine() && err == nil && len(data) == 0 {
			continue // Wine follows a link os.Root shouldn't; then the opened file's place stops it, still empty
		}
		t.Errorf("%s landed outside, with %q %v", f.Name(), data, err)
	}
}

// web serves several names from one test server, with addresses the test picks.
type web struct {
	srv    *httptest.Server
	addrs  map[string]string
	dialed atomic.Pointer[string]
	last   atomic.Pointer[http.Request]
}

func newWeb(t *testing.T, h http.HandlerFunc) *web {
	w := &web{addrs: map[string]string{}}
	w.srv = httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.last.Store(r.Clone(context.Background()))
		h(rw, r)
	}))
	t.Cleanup(w.srv.Close)
	return w
}

func (w *web) network() Network {
	pool := w.srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	return Network{
		Lookup: func(_ context.Context, host string) ([]netip.Addr, error) {
			a := w.addrs[host]
			if a == "" {
				a = "93.184.215.14"
			}
			return []netip.Addr{netip.MustParseAddr(a)}, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			w.dialed.Store(&addr)
			return (&net.Dialer{}).DialContext(ctx, "tcp", w.srv.Listener.Addr().String())
		},
		TLS: &tls.Config{RootCAs: pool},
	}
}

func TestHTTP(t *testing.T) {
	big := strings.Repeat("x", maxHTTPBody+1)
	w := newWeb(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			rw.Header().Set("X-A", "b")
			fmt.Fprintf(rw, "%s %s %s", r.Method, r.Header.Get("Content-Type"), b)
		case "/to":
			http.Redirect(rw, r, r.URL.Query().Get("u"), http.StatusFound)
		case "/big":
			io.WriteString(rw, big)
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		case "/loop":
			http.Redirect(rw, r, "/loop", http.StatusFound)
		}
	})
	w.addrs["private.example.com"] = "192.168.1.1"
	w.addrs["meta.example.com"] = "169.254.169.254"
	w.addrs["mapped.example.com"] = "::ffff:127.0.0.1"
	w.addrs["nat.example.com"] = "64:ff9b::a00:1"
	r := newRig(t, func(o *Options) { o.Network = w.network() }).start()
	perm := `{"http":["example.com","*.example.com","http://localhost:3000"],"write":["~/dl"]}`
	try := func(req string) (string, error) {
		t.Helper()
		return r.eval(perm, `local r = fazai.http(`+req+`) return r.status .. " " .. (r.body or r.path)`)
	}
	for req, want := range map[string]string{
		`{ url = "https://example.com/echo" }`:                                       "200 GET  ",
		`{ url = "https://example.com/echo", json = { a = 1 } }`:                     `200 POST application/json {"a":1}`,
		`{ url = "https://example.com/echo", method = "put", form = { a = "b c" } }`: "200 PUT application/x-www-form-urlencoded a=b+c",
		`{ url = "https://example.com/to?u=https://api.example.com/echo" }`:          "200 GET  ",
	} {
		if got, err := try(req); err != nil || got != want {
			t.Errorf("%s: %q %v", req, got, err)
		}
	}
	if got, err := try(`{ url = "https://example.com/big", save_to = "~/dl/b" }`); err != nil || !strings.HasSuffix(got, "b") {
		t.Error(got, err)
	}
	if st, err := os.Stat(r.home + "/dl/b"); err != nil || st.Size() != int64(len(big)) {
		t.Error("save_to", err)
	}
	for req, want := range map[string]string{
		`{ url = "https://evil.com/" }`:                                             "permissions.http",
		`{ url = "http://example.com/" }`:                                           "permissions.http",
		`{ url = "https://example.com:8443/" }`:                                     "permissions.http",
		`{ url = "https://example.com.evil.com/" }`:                                 "permissions.http",
		`{ url = "https://a:b@example.com/" }`:                                      "user name",
		`{ url = "file:///etc/passwd" }`:                                            "valid",
		`{ url = "https://example.com/to?u=https://evil.com/" }`:                    "redirected",
		`{ url = "https://example.com/to?u=http://localhost:3000/" }`:               "to this computer",
		`{ url = "https://example.com/loop" }`:                                      "more than 5",
		`{ url = "https://private.example.com/" }`:                                  "private network",
		`{ url = "https://meta.example.com/" }`:                                     "private network",
		`{ url = "https://mapped.example.com/" }`:                                   "private network",
		`{ url = "https://nat.example.com/" }`:                                      "private network",
		`{ url = "http://localhost:3000/" }`:                                        "private network", // resolves to a public address
		`{ url = "https://example.com/big" }`:                                       "larger than 8 MB",
		`{ url = "https://example.com/slow", timeout = 0.2 }`:                       "didn't answer",
		`{ url = "https://example.com/echo", headers = { ["X-A"] = "a\r\nB: c" } }`: "line break",
		`{ url = "https://example.com/echo", headers = { ["X\r\nA"] = "a" } }`:      "header name",
		`{ url = "https://example.com/echo", headers = { host = "evil.com" } }`:     "can't be set",
		`{ url = "https://example.com/echo", method = "GET\r\nX: y" }`:              "method",
		`{ url = "https://example.com/echo", method = "CONNECT" }`:                  "method",
		`{ url = "https://example.com/echo", body = "a", json = {} }`:               "together",
		`{ url = "https://example.com/echo", save_to = "~/x" }`:                     "permissions.write",
	} {
		if got, err := try(req); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q %v", req, got, err)
		}
	}
	// A key for one host doesn't follow a redirect to another, nor appear in errors.
	if _, err := try(`{ url = "https://example.com/to?u=https://api.example.com/echo", headers = { Authorization = "k", ["X-Key"] = "k" } }`); err != nil {
		t.Fatal(err)
	}
	if h := w.last.Load().Header; h.Get("Authorization")+h.Get("X-Key")+h.Get("Referer") != "" {
		t.Errorf("headers followed: %v", h)
	}
	_, err := try(`{ url = "https://example.com/slow?key=hunter2", timeout = 0.1 }`)
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Error(err)
	}
	if err := (&fetcher{}).check(&url.URL{Scheme: "https", Host: "example.com"}); err == nil {
		t.Error("no rules allow a host")
	}
}

// TestRebinding: a name that turns private between two requests is refused at the second.
func TestRebinding(t *testing.T) {
	w := newWeb(t, func(rw http.ResponseWriter, r *http.Request) { rw.Header().Set("Connection", "close") })
	f := newFetcher([]hostRule{{host: "example.com", port: 443}}, w.network())
	req := httpRequest{url: "https://example.com/", method: "GET", timeout: time.Second}
	if _, err := f.do(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if got := *w.dialed.Load(); got != "93.184.215.14:443" {
		t.Errorf("dialed %s, not the address that was checked", got)
	}
	w.addrs["example.com"] = "10.0.0.1"
	_, err := f.do(t.Context(), req)
	wantErr(t, err, "private network")
}

func TestCommands(t *testing.T) {
	var bin string
	r := newRig(t, func(o *Options) {
		bin = filepath.Join(o.Home, ".local/bin")
		old := o.Environ
		o.Environ = func() []string { // Windows has no usual folder for the user's programs
			env := append(old(), "SystemRoot="+os.Getenv("SystemRoot"))
			env[0] = "PATH=" + bin + string(filepath.ListSeparator) + os.Getenv("PATH")
			return env
		}
	}).start()
	standIn(t, bin+"/hello-tool")
	standIn(t, bin+"/spawner")
	shell := "/bin/sh"
	if runtime.GOOS == "windows" {
		shell = filepath.Join(systemPath(), "cmd.exe")
	}
	link(t, shell, asProgram(bin+"/harmless"))
	link(t, standIn(t, r.home+"/out/mine"), asProgram(bin+"/linked"))
	perm := `{"commands":["hello-tool go","spawner","harmless","linked","missing-tool"],"write":["~/out"]}`
	got, err := r.eval(perm, `local r = fazai.run({"hello-tool","go","a b","$(id)"}, { stdin = "in" }) return r.code .. r.stdout .. r.stderr`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "3go a b $(id)\n"+r.state) && !strings.HasPrefix(got, "3go a b $(id)\n") || !strings.Contains(filepath.ToSlash(got), "/plugins/data/") {
		t.Errorf("%s", got)
	}
	if strings.Contains(got, "sk-leak") {
		t.Error("the environment has an API key")
	}
	for expr, want := range map[string]string{
		`fazai.run({"hello-tool"})`:                                       "permissions.commands",
		`fazai.run({"hello-tool","gone"})`:                                "permissions.commands",
		`fazai.run({"/bin/ls"})`:                                          "permissions.commands",
		`fazai.run({"sh","-c","id"})`:                                     "permissions.commands",
		`fazai.run({"harmless","-c","id"})`:                               "is really",
		`fazai.run({"linked"})`:                                           "can write",
		`fazai.run({"missing-tool"})`:                                     "isn't installed",
		`fazai.run({"hello-tool","go"}, { cwd = "` + systemPlace + `" })`: "permissions.read",
		`fazai.run({})`:                                                   "empty",
		`fazai.run({"hello-tool","go","a\0b"})`:                           "valid text",
		`fazai.run({"spawner","pid"}, { timeout = 0.3 })`:                 "didn't finish",
	} {
		if got, err := r.eval(perm, `local r = `+expr+` return r.stdout`); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q %v", expr, got, err)
		}
	}
	// Cancelling ends the program's children too.
	r.add("spawn", perm, `fazai.tool { name = "t", description = "d", run = function() fazai.run({"spawner", fazai.data_dir .. "/pid"}, { timeout = 60 }) end }`)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(400*time.Millisecond, cancel)
	if _, err := r.call(ctx, "spawn_t", "{}"); err == nil {
		t.Error("no error")
	}
	pid, err := os.ReadFile(r.state + "/plugins/data/spawn/pid")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		eventually(t, "the child to end", func() bool {
			b, err := os.ReadFile("/proc/" + strings.TrimSpace(string(pid)) + "/stat")
			return err != nil || strings.Contains(string(b), ") Z ")
		})
	}
	if runtime.GOOS == "windows" {
		eventually(t, "the child to end", func() bool {
			n, _ := strconv.Atoi(string(pid))
			p, err := os.FindProcess(n)
			if err == nil {
				p.Release()
			}
			return err != nil
		})
		return // for the rest, see TestOnlyTheFolderIsUntrusted
	}
	script := func(p, s string) { writeFile(t, p, s); os.Chmod(p, 0o755) }
	// A folder of PATH that anybody can write to isn't used.
	open := filepath.Join(t.TempDir(), "open")
	script(open+"/shared-tool", "#!/bin/sh\necho x\n")
	os.Chmod(open, 0o777)
	r2 := newRig(t, func(o *Options) { o.Environ = func() []string { return []string{"PATH=" + open + ":.:/usr/bin:/bin"} } }).start()
	_, err = r2.eval(`{"commands":["shared-tool"]}`, `return fazai.run({"shared-tool"}).stdout`)
	wantErr(t, err, "isn't installed")
}

func TestPublicAddr(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "10.1.2.3": false, "127.0.0.1": false, "0.0.0.0": false, "169.254.169.254": false,
		"100.64.0.1": false, "::1": false, "::": false, "fe80::1": false, "fd00::1": false, "::ffff:10.0.0.1": false, "224.0.0.1": false,
		"255.255.255.255": false, "2002:7f00:1::": false, "64:ff9b::7f00:1": false, "64:ff9b::808:808": true, "::7f00:1": false,
	} {
		if publicAddr(netip.MustParseAddr(s)) != want {
			t.Errorf("%s: want %v", s, want)
		}
	}
}
