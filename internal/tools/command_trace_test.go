package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nathabonfim59/fazai/internal/ownproc"
)

// TestTraceHelper is a program that says who it is and stays a while. With another argument left
// it is only the parent of such a program.
func TestTraceHelper(t *testing.T) {
	i := slices.Index(os.Args, "trace-pid")
	if i < 0 {
		t.Skip("only as a helper")
	}
	if len(os.Args) > i+2 {
		_ = exec.Command(os.Args[0], "-test.run=TestTraceHelper", "trace-pid", os.Args[i+1]).Run()
		return
	}
	file := os.Args[i+1]
	if err := os.WriteFile(file+".new", []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".new", file); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
}

func waitPID(t *testing.T, file string) int {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(file); err == nil {
			pid, err := strconv.Atoi(string(b))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	t.Fatal("the helper never started")
	return 0
}

// What a real run_command starts is told apart from a program of the user's, with the system's own
// answers: groups, parents and marks, or the Job Object.
func TestCommandIsTraced(t *testing.T) {
	dir := t.TempDir()
	r, err := New(Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "child")
	line := fmt.Sprintf("%s -test.run=TestTraceHelper trace-pid %s parent", os.Args[0], file)
	raw := fmt.Sprintf(`{"command":%q,"timeout_seconds":20}`, line)
	p, err := r.Prepare(t.Context(), "run_command", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _, _ = p.Run(ctx) }()
	defer func() { cancel(); <-done }()

	trace := func(pid int) ownproc.Origin {
		return ownproc.Trace(ownproc.Caller{PID: pid, Accepted: ownproc.Now()})
	}
	if o := trace(waitPID(t, file)); !o.Ours || o.Command == nil || o.Command.Name != "A command" {
		t.Errorf("a grandchild of the command: %+v", o)
	}
	mine := filepath.Join(dir, "mine")
	cmd := exec.Command(os.Args[0], "-test.run=TestTraceHelper", "trace-pid", mine)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	if o := trace(waitPID(t, mine)); o.Ours {
		t.Errorf("the user's own program: %+v", o)
	}
	if strings.Contains(strings.Join(os.Environ(), "\n"), "FAZAI_COMMAND") {
		t.Error("the mark reached fazai's own environment")
	}
}
