//go:build linux || darwin

package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/agent"
	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/mcp"
	"github.com/nathabonfim59/fazai/internal/takeover"
	"github.com/nathabonfim59/fazai/internal/tools"
)

// atOnce is far below the 2 s a program gets to end politely, with room for a busy computer.
const atOnce = 500 * time.Millisecond

// realCommand makes name a tool that really runs script with the runner of run_command.
func (h *harness) realCommand(name, dir, script string) {
	h.tools.plugin(name, toolSpec{mutates: true}, func(ctx context.Context) (mcp.CallResult, error) {
		res, err := tools.RunProcess(ctx, tools.Cmd{Argv: []string{"/bin/sh", "-c", script}, Dir: dir,
			Env: []string{"PATH=/usr/bin:/bin"}, MaxOutput: 1 << 10, Lifetime: tools.ReapAll})
		if err != nil {
			return mcp.CallResult{}, err
		}
		return mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: string(res.Stdout)}}}, nil
	})
}

// deafScript ignores SIGTERM, records its pid in file and would stay for 15 seconds.
func deafScript(file string) string {
	return `trap '' TERM; echo $$ > ` + file + `.tmp; mv ` + file + `.tmp ` + file + `; i=0; while [ $i -lt 300 ]; do sleep 0.05; i=$((i+1)); done`
}

func deafPid(t *testing.T, file string) int {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if b, err := os.ReadFile(file); err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	t.Fatal("the command didn't start")
	return 0
}

func running(pid int) bool { return syscall.Kill(pid, 0) == nil }

func goneWithin(t *testing.T, pid int, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); running(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d still runs", pid)
		}
	}
}

// Esc and a takeover look and are immediate while a command ignores SIGTERM, a new request runs a
// new command meanwhile, and ending the old one's programs doesn't touch the new one's.
func TestStopOfADeafCommandIsImmediate(t *testing.T) {
	for name, stop := range map[string]func(h *harness){
		"esc": func(h *harness) { h.c.Cancel(); h.untilState(core.StateIdle) },
		"takeover": func(h *harness) {
			h.c.HandleTakeover(takeover.Event{Kind: takeover.Key})
			h.untilState(core.StatePaused)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			dir := t.TempDir()
			oldFile, newFile := filepath.Join(dir, "old"), filepath.Join(dir, "new")
			h.realCommand("click", dir, deafScript(oldFile))
			// Leaves on its own once the old one is certainly gone.
			h.realCommand("send", dir, "echo $$ > new.tmp; mv new.tmp new; sleep 3; echo untouched")
			a, ft := h.startTurn("one")
			out := h.call(a, "r1", "click")
			old := deafPid(t, oldFile)

			start := time.Now()
			stop(h)
			shown := time.Since(start)
			h.result(out)
			if name == "takeover" {
				h.c.Cancel()
				h.untilState(core.StateIdle)
			}
			h.finish(ft, agent.Result{}, context.Canceled)
			h.c.Submit("two")
			h.untilState(core.StateThinking)
			h.nextTurn(a)
			accepted := time.Since(start)
			out = h.call(a, "r2", "send")
			fresh := deafPid(t, newFile)
			acting := time.Since(start)
			t.Logf("shown after %s, new request after %s, its command runs after %s", shown, accepted, acting)
			if shown > atOnce || accepted > atOnce || acting > 2*atOnce {
				t.Error("the stop isn't immediate")
			}
			if !running(old) {
				t.Error("the old command ended at once: it isn't deaf, so this test shows nothing")
			}
			goneWithin(t, old, 5*time.Second)
			if !running(fresh) {
				t.Error("the new command ended with the old one")
			}
			if r := h.result(out); r.err != nil || text(r.res) != "untouched\n" {
				t.Errorf("the new command: %+v", r)
			}
		})
	}
}

// Closing waits until a stopped command's programs are gone, also when the stop came before.
func TestCloseEndsADeafCommand(t *testing.T) {
	for _, before := range []bool{true, false} {
		h := newHarness(t)
		file := filepath.Join(t.TempDir(), "old")
		h.c.t.CloseTimeout = 5 * time.Second
		h.realCommand("click", filepath.Dir(file), deafScript(file))
		a, ft := h.startTurn("one")
		out := h.call(a, "r1", "click")
		pid := deafPid(t, file)
		if before {
			h.c.Cancel()
			h.result(out)
		}
		time.AfterFunc(10*time.Millisecond, func() { h.finish(ft, agent.Result{}, context.Canceled) })
		if err := h.c.Close(); err != nil {
			t.Errorf("stopped before %t: %v", before, err)
		}
		if running(pid) {
			t.Errorf("stopped before %t: it outlived fazai", before)
		}
	}
}

// What could not be ended is still said, though the call is long over.
func TestLateKillFailureIsReported(t *testing.T) {
	h := newHarness(t)
	over := make(chan error, 1)
	h.c.endBehind(over)
	over <- errors.Join(context.Canceled, &tools.GroupKillError{Err: errors.New("still running: x")})
	if e := h.untilKind(core.EvNotice); e.Text != strayCmdNotice {
		t.Errorf("notice %q", e.Text)
	}
	h.c.endBehind(over)
	over <- context.Canceled
	if q := h.quiet(50 * time.Millisecond); len(q) != 0 {
		t.Errorf("events %s", seq(q))
	}
}
