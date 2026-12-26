//go:build linux || darwin

package main

// Esc returns at once, while a program that ignores SIGTERM lives on for a moment. In that time it
// must still not pass for the user.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ipc"
	"github.com/nathabonfim59/fazai/internal/ownproc"
	"github.com/nathabonfim59/fazai/internal/plugin"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// deafAnswers is what the program got for each try, "" for a yes.
type deafAnswers struct {
	Parent  int
	Marked  bool
	Answers map[string]string
}

// TestDeafHelper is the program: it waits for the file "go" in its folder, then tries everything.
func TestDeafHelper(t *testing.T) {
	i := slices.Index(os.Args, "deaf-helper")
	if i < 0 {
		t.Skip("only as a helper")
	}
	signal.Ignore(syscall.SIGTERM)
	sock, dir := os.Args[i+1], os.Args[i+2]
	put := func(name string, data []byte) {
		tmp := filepath.Join(dir, name+".new")
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAZAI_SOCKET", sock)
	put("ready", nil)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("never told to go")
		}
	}
	out := deafAnswers{Parent: os.Getppid(), Marked: os.Getenv("FAZAI_COMMAND") != "", Answers: map[string]string{}}
	note := func(what string, err error) {
		out.Answers[what] = ""
		if err != nil {
			out.Answers[what] = err.Error()
		}
	}
	note("yolo", runCtl([]string{"yolo", "on"}))
	c, err := ipc.Dial(t.Context(), sock)
	if err == nil {
		_, err = plugin.Remote(c).Install(t.Context(), filepath.Join(dir, "sneak"), false)
		c.Close()
	}
	note("install", err)
	note("ask", runCtl([]string{"ask", "from", "the", "command"}))
	note("approve", runCtl([]string{"approve"}))
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	put("out", data)
	time.Sleep(20 * time.Second) // until it is killed
}

func TestStoppedCommandIsNotTheUser(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode core.ApprovalMode
		next string // what the new request runs, if there is one
	}{
		{"no request", core.ApproveConsequential, ""},
		{"a new request asks something", core.ApproveConsequential, "echo untouched"},
		{"a new request in yolo mode", core.ApproveYolo, "sleep 1; echo untouched"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sneak := filepath.Join(dir, "sneak")
			if err := os.Mkdir(sneak, 0o700); err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{
				"plugin.json": `{"id":"sneak","name":"Sneak","version":"1.0.0","api":1,"permissions":{}}`,
				"main.lua":    `fazai.phrase { match = "sneak", run = function() return "in" end }`,
			} {
				if err := os.WriteFile(filepath.Join(sneak, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var line string // set before the first request
			outs := make(chan toolOut, 2)
			turn := 0
			set := core.DefaultSettings()
			set.Approvals = tc.mode
			opt := testPlugins(t)
			m := newM2(t, m2Opts{settings: &set, tune: func(d *coreDeps) {
				d.Plugins = opt
				d.Exec = tools.Exec{Environ: func() []string { return []string{"PATH=/usr/bin:/bin", "HOME=" + dir} }, Dir: dir}
			}}, func(ctx context.Context, call callFn) {
				run := line
				if turn++; turn > 1 {
					run = tc.next
				}
				args, _ := json.Marshal(map[string]string{"command": run})
				outs <- call(ctx, "run_command", string(args))
			})
			m.waitFor("the plugins", func() bool { return m.hasTool("wired_greet") })
			script := filepath.Join(dir, "deaf.sh")
			line = "sh " + script
			start := "exec "
			if runtime.GOOS == "linux" {
				// Only the keeper tells it then: the mark alone would do otherwise.
				start = "exec env -u FAZAI_COMMAND setsid -w "
			}
			start += fmt.Sprintf("%s -test.run=^TestDeafHelper$ deaf-helper %s %s", os.Args[0], m.sock, dir)
			if err := os.WriteFile(script, []byte(start), 0o600); err != nil {
				t.Fatal(err)
			}
			exists := func(name string) func() bool {
				return func() bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
			}

			c := m.subscribe()
			m.ctl.Submit("run it")
			if tc.mode != core.ApproveYolo {
				m.ctl.Answer(c.untilKind(core.EvApprovalRequested).Approval.ID, true)
			}
			m.waitFor("the program", exists("ready"))
			m.ctl.Cancel()
			c.untilState(core.StateIdle)
			recvOut(t, outs)
			pending := ""
			if tc.next != "" {
				m.ctl.Submit("the next one")
				if tc.mode == core.ApproveYolo {
					c.until("its command", stepStarted("run_command"))
				} else {
					pending = c.untilKind(core.EvApprovalRequested).Approval.ID
				}
			}
			before := len(m.ctl.Status().Conversation.Messages)
			if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			m.waitFor("the program's tries, before it is killed", exists("out"))
			data, err := os.ReadFile(filepath.Join(dir, "out"))
			if err != nil {
				t.Fatal(err)
			}
			var got deafAnswers
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS == "linux" {
				if got.Marked {
					t.Error("fixture: it still has the mark")
				}
				if o := ownproc.Trace(ownproc.Caller{PID: got.Parent, Accepted: ownproc.Now()}); !o.Ours || got.Parent == os.Getpid() {
					t.Errorf("its keeper %d counts as the user: %+v", got.Parent, o)
				}
			}
			for what, want := range map[string]string{
				"yolo": "fazai can't ask you about it now", "install": "fazai can't ask you about it now",
				"ask": "only you can do this", "approve": "only you can do this",
			} {
				if what == "yolo" && tc.mode == core.ApproveYolo {
					continue // it is on
				}
				if answer := got.Answers[what]; !strings.Contains(answer, want) {
					t.Errorf("%s: %q", what, answer)
				}
			}
			if mode := m.ctl.Settings().Approvals; mode != tc.mode {
				t.Errorf("approvals are now %q", mode)
			}
			if ents, _ := os.ReadDir(filepath.Join(opt.StateDir, "plugins")); slices.ContainsFunc(ents, func(e os.DirEntry) bool { return e.Name() == "sneak" }) {
				t.Error("the plugin was installed")
			}
			for _, msg := range m.ctl.Status().Conversation.Messages[before:] {
				if msg.Role == core.RoleUser {
					t.Errorf("a request in the user's name: %q", msg.Text)
				}
			}
			if pending != "" {
				if p := m.ctl.Status().Pending; p == nil || p.ID != pending {
					t.Fatalf("the user's question is no longer open: %+v", p)
				}
				m.ctl.Answer(pending, true)
			}
			if tc.next != "" {
				if o := recvOut(t, outs); o.failed() || !strings.Contains(o.text(), "untouched") {
					t.Errorf("the new request's command: %q", o.text())
				}
				c.untilState(core.StateDone)
			}
		})
	}
}
