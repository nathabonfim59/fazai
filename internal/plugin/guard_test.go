package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ipc"
	"github.com/nathabonfim59/fazai/internal/ownproc"
)

// socketCall is what TestSocketHelper does: the test binary run again as a program that calls
// fazai's socket.
type socketCall struct {
	Socket, Method, Out string
	Params              json.RawMessage
	Sleep               time.Duration
}

func TestSocketHelper(t *testing.T) {
	i := slices.Index(os.Args, "socket-call")
	if i < 0 {
		t.Skip("only as a helper")
	}
	data, err := os.ReadFile(os.Args[i+1])
	if err != nil {
		t.Fatal(err)
	}
	var c socketCall
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	time.Sleep(c.Sleep)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out := "ok"
	cl, err := ipc.Dial(ctx, c.Socket)
	if err == nil {
		defer cl.Close()
		err = cl.Call(ctx, c.Method, c.Params, nil)
	}
	if err != nil {
		out = err.Error()
	}
	if err := os.WriteFile(c.Out+".new", []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(c.Out+".new", c.Out); err != nil {
		t.Fatal(err)
	}
}

type guardRig struct {
	*controlled
	socket, dir string
	caller      string // the test binary
	n           int
}

func newGuardRig(t *testing.T, mode core.ApprovalMode) *guardRig {
	c := newControlled(t, mode)
	dir, err := os.MkdirTemp("", "fz") // a socket's path must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	srv := &ipc.Server{}
	c.Register(srv)
	g := &guardRig{controlled: c, socket: filepath.Join(dir, "run", "s"), dir: dir, caller: callerIn(t, dir)}
	if err := srv.Listen(g.socket); err != nil {
		if strings.Contains(err.Error(), "10047") {
			t.Skip("Wine has no such sockets: ", err)
		}
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	c.add("sh", `{"tools":["run_command"]}`, `
fazai.phrase { match = "run {line}", run = function(c)
  local ok, r = pcall(fazai.call, "run_command", { command = c.line, timeout_seconds = 20 })
  return tostring(ok)
end }`)
	return g
}

// callerIn puts the test binary in dir under another name. Its own is plugin.test, and a line with
// "plugin" that also has "fazai", as in the user's name or the temp folder's, is asked about by itself.
func callerIn(t *testing.T, dir string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		at := filepath.Join(dir, "caller")
		if err := os.Symlink(self, at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	at := filepath.Join(dir, "caller.exe") // a copy: not every account can make links to files
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, program, 0o700); err != nil {
		t.Fatal(err)
	}
	return at
}

// line is a command line that makes the call, and out where its answer will be.
func (g *guardRig) line(method string, params any, sleep time.Duration) (line, out string) {
	g.t.Helper()
	g.n++
	raw, err := json.Marshal(params)
	if err != nil {
		g.t.Fatal(err)
	}
	out = filepath.Join(g.dir, fmt.Sprintf("out%d", g.n))
	req, err := json.Marshal(socketCall{Socket: g.socket, Method: method, Out: out, Params: raw, Sleep: sleep})
	if err != nil {
		g.t.Fatal(err)
	}
	file := filepath.Join(g.dir, fmt.Sprintf("req%d", g.n))
	if err := os.WriteFile(file, req, 0o600); err != nil {
		g.t.Fatal(err)
	}
	return fmt.Sprintf("%s -test.run=TestSocketHelper socket-call %s", g.caller, file), out
}

func (g *guardRig) answer(out string) string {
	g.t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if data, err := os.ReadFile(out); err == nil {
			return string(data)
		}
	}
	g.t.Fatal("the call was never answered")
	return ""
}

func (g *guardRig) on(id string) bool {
	g.t.Helper()
	i, err := g.Info(id)
	if err != nil {
		g.t.Fatal(err)
	}
	return i.Enabled
}

// A yes to a command is no yes to what it then asks of fazai, also in yolo mode.
func TestCommandAsksThroughTheSocket(t *testing.T) {
	for _, mode := range []core.ApprovalMode{core.ApproveConsequential, core.ApproveYolo} {
		t.Run(string(mode), func(t *testing.T) {
			g := newGuardRig(t, mode)
			g.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
			if err := g.SetEnabled("notes", false); err != nil {
				t.Fatal(err)
			}
			work := filepath.Join(g.opt.Home, "Work")
			if err := os.MkdirAll(work, 0o700); err != nil {
				t.Fatal(err)
			}
			for name, tc := range map[string]struct {
				method string
				params params
				want   string // in the question
				done   func() bool
			}{
				"enable": {"plugin.enable", params{ID: "notes"}, "id notes", func() bool { return g.on("notes") }},
				"folder": {"plugin.folder", params{ID: "sh", Path: work, On: true, Write: true}, "read AND CHANGE the files in", func() bool {
					i, _ := g.Info("sh")
					return len(i.Folders) == 1
				}},
			} {
				line, out := g.line(tc.method, tc.params, 0)
				if _, asked := g.say("run "+line, false); len(asked) == 0 || tc.done() {
					t.Fatalf("%s: asked %q, done %v after a no", name, asked, tc.done())
				}
				if mode != core.ApproveYolo { // the no was to the command itself
					continue
				}
				if got := g.answer(out); !strings.Contains(got, "didn't agree") {
					t.Errorf("%s: a no was answered with %q", name, got)
				}
				line, out = g.line(tc.method, tc.params, 0)
				_, asked := g.say("run "+line, true)
				if len(asked) != 1 || !strings.Contains(asked[0], tc.want) || !strings.Contains(asked[0], "A command asked for this, not you.") {
					t.Errorf("%s: asked %q", name, asked)
				}
				if got := g.answer(out); got != "ok" || !tc.done() {
					t.Errorf("%s: a yes was answered with %q, done %v", name, got, tc.done())
				}
			}
			if mode == core.ApproveYolo {
				return
			}
			line, out := g.line("plugin.enable", params{ID: "notes"}, 0)
			if _, asked := g.say("run "+line, true); len(asked) != 2 || g.answer(out) != "ok" || !g.on("notes") {
				t.Errorf("asked %q", asked)
			}
		})
	}
}

// What only takes something away, or reads, is free.
func TestCommandMayDoHarmlessThings(t *testing.T) {
	g := newGuardRig(t, core.ApproveYolo)
	g.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	for _, method := range []string{"plugin.list", "plugin.get", "plugin.disable", "plugin.remove"} {
		line, out := g.line(method, params{ID: "notes"}, 0)
		if _, asked := g.say("run "+line, false); len(asked) != 0 || g.answer(out) != "ok" {
			t.Errorf("%s: asked %q, answered %q", method, asked, g.answer(out))
		}
	}
}

// The user's own programs are served as ever, also while a command runs.
func TestUsersOwnCallIsNotAsked(t *testing.T) {
	g := newGuardRig(t, core.ApproveYolo)
	g.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	if err := g.SetEnabled("notes", false); err != nil {
		t.Fatal(err)
	}
	slow, slowOut := g.line("plugin.list", params{}, 1500*time.Millisecond)
	g.ctl.Submit("run " + slow)
	time.Sleep(500 * time.Millisecond)
	line, out := g.line("plugin.enable", params{ID: "notes"}, 0)
	args := strings.Fields(line)
	if b, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if got := g.answer(out); got != "ok" || !g.on("notes") {
		t.Errorf("answered %q", got)
	}
	g.answer(slowOut)
}

// A program that got away from its command's group and parent is still the command's, and on Linux
// also without the mark: everything it starts stays below the keeper.
func TestEscapedCommandIsAsked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nothing leaves the job")
	}
	ways := map[string]string{"two forks": "(sh -c '%s &' &)"}
	if runtime.GOOS == "linux" {
		ways["setsid"] = "setsid -f %s"
		ways["two forks and setsid"] = "(sh -c 'setsid %s &' &)"
		ways["without the mark"] = "(sh -c 'env -u FAZAI_COMMAND setsid %s &' &)"
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			g := newGuardRig(t, core.ApproveYolo)
			g.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
			if err := g.SetEnabled("notes", false); err != nil {
				t.Fatal(err)
			}
			line, out := g.line("plugin.enable", params{ID: "notes"}, 300*time.Millisecond)
			// In a script: a line that names fazai and plugin is asked about by itself.
			script := filepath.Join(filepath.Dir(out), "escape.sh")
			cmd := fmt.Sprintf(way, line) + " >/dev/null 2>&1; until test -e " + out + "; do sleep 0.05; done"
			if err := os.WriteFile(script, []byte(cmd), 0o600); err != nil {
				t.Fatal(err)
			}
			_, asked := g.say("run sh "+script, true)
			if len(asked) != 1 || !strings.Contains(asked[0], "A command asked for this, not you.") {
				t.Errorf("asked %q", asked)
			}
			if got := g.answer(out); got != "ok" || !g.on("notes") {
				t.Errorf("answered %q", got)
			}
		})
	}
}

// The command isn't stopped for the time the user takes to answer.
func TestQuestionStopsTheClock(t *testing.T) {
	g := newGuardRig(t, core.ApproveYolo)
	g.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	g.add("quick", `{"tools":["run_command"]}`, `
fazai.phrase { match = "hurry {line}", run = function(c)
  return fazai.call("run_command", { command = c.line, timeout_seconds = 3 }) and "done"
end }`)
	if err := g.SetEnabled("notes", false); err != nil {
		t.Fatal(err)
	}
	line, out := g.line("plugin.enable", params{ID: "notes"}, 0)
	g.ctl.Submit("hurry " + line)
	for ev := range g.evs {
		if ev.Kind == core.EvApprovalRequested {
			time.Sleep(3500 * time.Millisecond)
			g.ctl.Answer(ev.Approval.ID, true)
		}
		if ev.Kind == core.EvTurnDone || ev.Kind == core.EvError {
			if ev.Kind == core.EvError {
				t.Error("the command failed: ", ev.Text)
			}
			break
		}
	}
	if got := g.answer(out); got != "ok" || !g.on("notes") {
		t.Errorf("answered %q", got)
	}
}

// A plugin's own command would wait for a question that waits for the command, and one that runs
// outside a request has nobody to ask.
func TestPluginsOwnCommand(t *testing.T) {
	g := newGuardRig(t, core.ApproveYolo)
	g.add("notes", `{}`, `fazai.phrase { match = "note", run = function() return "noted" end }`)
	if err := g.SetEnabled("notes", false); err != nil {
		t.Fatal(err)
	}
	for owner, want := range map[string]string{"notes": errOwnPlugin.Error(), "sh": "a command asked for this"} {
		line, out := g.line("plugin.enable", params{ID: "notes"}, 500*time.Millisecond)
		args := strings.Fields(line)
		cmd := exec.Command(args[0], args[1:]...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_, own := ownproc.Begin(t.Context(), "A command of "+owner, owner)
		own.Started(cmd.Process.Pid, nil)
		if got := g.answer(out); !strings.Contains(got, want) || g.on("notes") {
			t.Errorf("%s: answered %q, on %v", owner, got, g.on("notes"))
		}
		own.End()
		_ = cmd.Wait()
	}
}
