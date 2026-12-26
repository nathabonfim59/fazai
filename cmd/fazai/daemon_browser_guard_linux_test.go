package main

// Who may be the browser: one that launch_app or open_url started, not one from a command. The
// programs that start it are scripts here; the runner, the socket and the tracing are real.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/browser"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ipc"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// TestBrowserHelper is the browser's host: once told to go, it connects as the extension's does.
func TestBrowserHelper(t *testing.T) {
	i := slices.Index(os.Args, "browser-helper")
	if i < 0 {
		t.Skip("only as a helper")
	}
	sock, dir, name := os.Args[i+1], os.Args[i+2], os.Args[i+3]
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "go-"+name)); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("never told to go")
		}
	}
	c, err := ipc.Dial(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	answers := map[string]string{}
	call := func(method string, params, out any) {
		answers[method] = ""
		if err := c.Call(t.Context(), "browser."+method, params, out); err != nil {
			answers[method] = err.Error()
		}
	}
	var at browser.AttachResult
	call("attach", browser.AttachParams{Version: browser.ProtocolVersion}, &at)
	call("status", nil, nil)
	if at.Token == "" {
		at.Token = "made-up"
		call("poll", browser.PollParams{Token: at.Token}, nil)
		call("reply", browser.ReplyParams{Token: at.Token, ID: "1", Result: json.RawMessage(`{}`)}, nil)
	}
	call("detach", browser.DetachParams{Token: at.Token}, nil)
	data, err := json.Marshal(answers)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "out-"+name)
	if err := os.WriteFile(file+".new", data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".new", file); err != nil {
		t.Fatal(err)
	}
}

func TestWhoMayBeTheBrowser(t *testing.T) {
	dir := t.TempDir()
	outs := make(chan toolOut, 3)
	set := core.DefaultSettings()
	set.Approvals = core.ApproveYolo
	m := newM2(t, m2Opts{settings: &set, tune: func(d *coreDeps) {
		d.Exec = tools.Exec{Environ: func() []string { return []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir} }, Dir: dir}
	}}, func(ctx context.Context, call callFn) {
		outs <- call(ctx, "launch_app", `{"app":"browser"}`)
		outs <- call(ctx, "open_url", `{"url":"https://example.org/"}`)
		// The two connect while this command runs, and then one of its own.
		outs <- call(ctx, "run_command", `{"command":"sh ./command.sh"}`)
	})
	host := func(name string) string {
		return fmt.Sprintf("%s -test.run='^TestBrowserHelper$' browser-helper %s %s %s", os.Args[0], m.sock, dir, name)
	}
	one := func(name string) string {
		return "touch go-" + name + "; until test -e out-" + name + "; do sleep 0.02; done\n"
	}
	for name, text := range map[string]string{
		// gtk-launch starts it and exits, xdg-open becomes it.
		"gtk-launch": "#!/bin/sh\n" + host("launched") + " >/dev/null 2>&1 &\n",
		"xdg-open":   "#!/bin/sh\nexec " + host("opened") + "\n",
		"command.sh": one("launched") + one("opened") + host("command") + " &\n" + one("command"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	c := m.subscribe()
	m.ctl.Submit("open the browser")
	c.untilState(core.StateDone)
	for range 3 {
		if o := recvOut(t, outs); o.failed() {
			t.Errorf("%q", o.text())
		}
	}
	for name, methods := range map[string][]string{
		"launched": nil, "opened": nil, "command": {"attach", "poll", "reply"},
	} {
		data, err := os.ReadFile(filepath.Join(dir, "out-"+name))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]string
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{"attach", "status", "poll", "reply"} {
			if refused := strings.Contains(got[method], "can't stand in for the browser"); refused != slices.Contains(methods, method) {
				t.Errorf("%s, %s: %q", name, method, got[method])
			}
		}
		if methods == nil && (got["attach"] != "" || got["detach"] != "") {
			t.Errorf("%s couldn't connect: %q", name, got)
		}
	}
}
